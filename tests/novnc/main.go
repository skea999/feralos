// feralos-novnc — the noVNC bridge + QMP agent tools for the container
// desktop flow (docs/harness/vm-desktop.md). One binary, three modes:
//
//	feralos-novnc serve  — noVNC web client on 127.0.0.1:6080, bridged to
//	                       the target VNC (127.0.0.1:5900)
//	feralos-novnc shot   — QMP screendump → PPM file (the agent screenshot;
//	                       exits non-zero on any QMP error — never a silent
//	                       empty image)
//	feralos-novnc input  — QMP input-send-event (mouse move/button, keycode)
//
// The web client statics = the pinned noVNC tarball, baked by the
// Containerfile at /usr/share/novnc.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"golang.org/x/net/websocket"
)

// serve: the web client + the WebSocket→VNC TCP bridge.
func serve(web, vncAddr, listen string) error {
	mux := http.NewServeMux()
	mux.HandleFunc("/vnc.html", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte(vncHTML(vncAddr)))
	})
	fs := http.FileServer(http.Dir(web))
	mux.Handle("/vnc/", http.StripPrefix("/vnc/", fs))
	mux.Handle("/websockify", bridge(vncAddr))
	return http.ListenAndServe(listen, mux)
}

// vncHTML connects the noVNC client straight to the VNC port — plain TCP
// from the browser works when the port is published; the WebSocket bridge
// serves /websockify for the same-origin-only case.
func vncHTML(vncAddr string) string {
	hostPort := strings.SplitN(vncAddr, ":", 2)
	host, port := hostPort[0], "5900"
	if len(hostPort) == 2 {
		port = hostPort[1]
	}
	return `<!doctype html><html><head><title>FeralOS</title></head><body style="margin:0;background:#111">
<iframe src="/vnc/vnc.html?autoconnect=1&host=` + host + `&port=` + port + `" width="100%" height="100%" frameborder="0"></iframe>
</body></html>`
}

// bridge proxies the noVNC WebSocket to the VNC TCP server. Same-origin
// only: any web page could otherwise drive the VM through an open tab.
func bridge(vncAddr string) websocket.Server {
	return websocket.Server{
		Handshake: func(c *websocket.Config, r *http.Request) error {
			origin := r.Header.Get("Origin")
			if origin != "" {
				var host string
				if u := strings.TrimPrefix(origin, "http://"); u != origin {
					host = u
				} else if u := strings.TrimPrefix(origin, "https://"); u != origin {
					host = u
				}
				host = strings.SplitN(host, "/", 2)[0]
				if !strings.HasPrefix(host, "127.0.0.1") && !strings.HasPrefix(host, "localhost") {
					return fmt.Errorf("origin %q not allowed (loopback only)", origin)
				}
			}
			return nil
		},
		Handler: func(ws *websocket.Conn) {
			ws.PayloadType = websocket.BinaryFrame
			up, err := net.DialTimeout("tcp", vncAddr, 5*time.Second)
			if err != nil {
				return
			}
			defer up.Close()
			done := make(chan struct{}, 2)
			go func() { io(ws, up); done <- struct{}{} }()
			go func() { io(up, ws); done <- struct{}{} }()
			<-done
		},
	}
}

func io(dst net.Conn, src net.Conn) {
	buf := make([]byte, 32*1024)
	for {
		n, err := src.Read(buf)
		if n > 0 {
			if _, werr := dst.Write(buf[:n]); werr != nil {
				return
			}
		}
		if err != nil {
			return
		}
	}
}

// qmpCall — one command/response over the QMP unix socket.
func qmpCall(sock, cmd string, args map[string]any) (map[string]any, error) {
	c, err := net.DialTimeout("unix", sock, 5*time.Second)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(30 * time.Second))
	dec := json.NewDecoder(c)
	var greet json.RawMessage
	if err := dec.Decode(&greet); err != nil {
		return nil, fmt.Errorf("qmp greeting: %w", err)
	}
	req := map[string]any{"execute": cmd}
	if args != nil {
		req["arguments"] = args
	}
	if err := json.NewEncoder(c).Encode(req); err != nil {
		return nil, err
	}
	for {
		var line map[string]any
		if err := dec.Decode(&line); err != nil {
			return nil, err
		}
		if _, ev := line["event"]; ev {
			continue
		}
		if e, has := line["error"]; has {
			return nil, fmt.Errorf("qmp error: %v", e)
		}
		return line, nil
	}
}

// shot: screendump → PPM. Non-empty output + QMP success = exit 0.
func shot(qmp, out string) error {
	if _, err := qmpCall(qmp, "screendump", map[string]any{"filename": out, "format": "ppm"}); err != nil {
		return err
	}
	st, err := os.Stat(out)
	if err != nil {
		return fmt.Errorf("screendump wrote no file: %w", err)
	}
	if st.Size() < 100 {
		return fmt.Errorf("screendump suspiciously small (%d bytes)", st.Size())
	}
	fmt.Printf("%s (%d bytes)\n", out, st.Size())
	return nil
}

// qkey: a QMP keycode name (linux/input-event-codes.h) or a single rune.
func qkey(ch string) string {
	special := map[string]string{
		"enter": "ret", "ret": "ret", "\n": "ret", "tab": "tab", "esc": "esc",
		"spc": "spc", " ": "spc", "bs": "backspace", "up": "up", "down": "down",
		"left": "left", "right": "right", "shift": "shift", "ctrl": "ctrl",
		"alt": "alt_l", "super": "meta_l", "home": "home", "end": "end",
		"pgup": "pgup", "pgdn": "pgdn", "f1": "f1", "f2": "f2", "f3": "f3",
		"win": "meta_l", "super-d": "d",
	}
	if k, ok := special[strings.ToLower(ch)]; ok {
		return k
	}
	if len(ch) == 1 {
		r := []rune(strings.ToLower(ch))[0]
		if r >= 'a' && r <= 'z' {
			return string(r)
		}
		if r >= '0' && r <= '9' {
			return string(r)
		}
	}
	return ch
}

// input: QMP input-send-event. Flags: -click X Y (absolute move+press+release),
// -key NAME (one key press+release), -type TEXT, -combo MOD,KEY (press-hold-release).
func input(qmp string, clickX, clickY int, haveClick bool, keys []string, text, combo string) error {
	send := func(events []map[string]any) error {
		_, err := qmpCall(qmp, "input-send-event", map[string]any{"events": events})
		return err
	}
	var evs []map[string]any
	if haveClick {
		evs = append(evs,
			map[string]any{"type": "abs", "data": map[string]any{"x": clickX, "y": clickY}},
			map[string]any{"type": "btn", "data": map[string]any{"down": true, "button": "left"}},
			map[string]any{"type": "btn", "data": map[string]any{"down": false, "button": "left"}},
		)
		if err := send(evs); err != nil {
			return err
		}
		time.Sleep(300 * time.Millisecond)
		return nil
	}
	if combo != "" {
		parts := strings.Split(combo, ",")
		var held []map[string]any
		for _, p := range parts {
			held = append(held, map[string]any{"type": "key", "data": map[string]any{"down": true, "key": map[string]any{"type": "qcode", "data": qkey(p)}}})
		}
		for i := len(parts) - 1; i >= 0; i-- {
			held = append(held, map[string]any{"type": "key", "data": map[string]any{"down": false, "key": map[string]any{"type": "qcode", "data": qkey(parts[i])}}})
		}
		return send(held)
	}
	if text != "" {
		for _, r := range text {
			k := qkey(string([]rune{r}))
			evs = evs[:0]
			evs = append(evs,
				map[string]any{"type": "key", "data": map[string]any{"down": true, "key": map[string]any{"type": "qcode", "data": k}}},
				map[string]any{"type": "key", "data": map[string]any{"down": false, "key": map[string]any{"type": "qcode", "data": k}}},
			)
			if err := send(evs); err != nil {
				return err
			}
			time.Sleep(30 * time.Millisecond)
		}
		return nil
	}
	for _, k := range keys {
		evs = evs[:0]
		evs = append(evs,
			map[string]any{"type": "key", "data": map[string]any{"down": true, "key": map[string]any{"type": "qcode", "data": qkey(k)}}},
			map[string]any{"type": "key", "data": map[string]any{"down": false, "key": map[string]any{"type": "qcode", "data": qkey(k)}}},
		)
		if err := send(evs); err != nil {
			return err
		}
	}
	return nil
}

func main() {
	listen := flag.String("listen", "127.0.0.1:6080", "serve: HTTP listen address")
	vnc := flag.String("vnc", "127.0.0.1:5900", "VNC server address")
	web := flag.String("web", "/usr/share/novnc", "noVNC static root")
	qmp := flag.String("qmp", "", "QMP unix socket (shot/input)")
	out := flag.String("out", "/tmp/shot.ppm", "shot: output PPM path")
	clickX := flag.Int("x", -1, "input: absolute click X")
	clickY := flag.Int("y", -1, "input: absolute click Y")
	text := flag.String("type", "", "input: text to type")
	combo := flag.String("combo", "", "input: modifier,key combo (e.g. meta_l,d)")
	flag.Parse()
	mode := flag.Arg(0)
	switch mode {
	case "serve":
		if err := serve(*web, *vnc, *listen); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	case "shot":
		if *qmp == "" {
			fmt.Fprintln(os.Stderr, "shot: give -qmp")
			os.Exit(2)
		}
		if err := shot(*qmp, *out); err != nil {
			fmt.Fprintln(os.Stderr, "shot:", err)
			os.Exit(1)
		}
	case "input":
		if *qmp == "" {
			fmt.Fprintln(os.Stderr, "input: give -qmp")
			os.Exit(2)
		}
		keys := flag.Args()[1:]
		err := input(*qmp, *clickX, *clickY, *clickX >= 0 && *clickY >= 0, keys, *text, *combo)
		if err != nil {
			fmt.Fprintln(os.Stderr, "input:", err)
			os.Exit(1)
		}
	default:
		fmt.Fprintf(os.Stderr, "usage: feralos-novnc serve|shot|input [flags]\n")
		os.Exit(2)
	}
}
