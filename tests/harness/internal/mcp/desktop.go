package mcp

// desktop.go — the GRAPHICAL interaction tools for the MCP server: the agent
// SEES and DRIVES the target desktop over the target's QMP socket (the same
// socket the harness owns — no VNC protocol, no X stack, no xdotool; the
// container flow's usb-tablet = the absolute pointer this needs).
//
//	 desktop_screenshot — QMP screendump → PPM → PNG → the MCP image content
//	 desktop_click      — absolute pointer move + press/release (usb-tablet)
//	 desktop_type       — a string typed key-by-key (US-keyboard qcode map)
//	 desktop_key        — a single named key press+release (enter/tab/esc/…)
//	 desktop_combo      — a modifier chord, e.g. "meta_l,d"
//
// The runDir = the explicit argument or the ACTIVE run (the harness state
// file). The target must be RUNNING (a live run or debug_run --keep-running).

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// desktopRunDir resolves the QMP socket dir: the explicit runDir argument or
// the active run's directory from the harness state file.
func (server *Server) desktopRunDir(arg string) (string, error) {
	if strings.TrimSpace(arg) != "" {
		return arg, nil
	}
	candidates := []string{
		filepath.Join(server.artifactsRoot, "state", "active.json"),
		filepath.Join(server.repoRoot, "tests", "artifacts", "harness", "state", "active.json"),
	}
	for _, statePath := range candidates {
		blob, err := os.ReadFile(statePath)
		if err != nil {
			continue
		}
		var state struct {
			RunDir string `json:"runDir"`
		}
		if json.Unmarshal(blob, &state) == nil && strings.TrimSpace(state.RunDir) != "" {
			return state.RunDir, nil
		}
	}
	// no active state file (the debug_run flow writes none): fall back to
	// the LATEST run directory under the artifacts runs root
	runsRoots := []string{
		filepath.Join(server.artifactsRoot, "runs"),
		filepath.Join(server.repoRoot, "tests", "artifacts", "harness", "runs"),
	}
	var best string
	for _, root := range runsRoots {
		entries, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			live := false
			for _, name := range []string{"target-qmp.sock", "d-qmp.sock"} {
				if c, derr := net.DialTimeout("unix", filepath.Join(root, e.Name(), name), time.Second); derr == nil {
					c.Close()
					live = true
					break
				}
			}
			if !live {
				continue
			}
			if e.Name() > best {
				best = filepath.Join(root, e.Name())
			}
		}
	}
	if best != "" {
		return best, nil
	}
	return "", errors.New("no running target found (no active state, no run dir with target-qmp.sock) — pass runDir")
}

// desktopQMP = one command/response over the target QMP unix socket.
// desktopQMPPath picks the LIVE QMP socket of a run dir: the harness one
// (target-qmp.sock) or the debug_run one (d-qmp.sock).
func desktopQMPPath(runDir string) (string, error) {
	for _, name := range []string{"target-qmp.sock", "d-qmp.sock"} {
		p := filepath.Join(runDir, name)
		if c, err := net.DialTimeout("unix", p, 2*time.Second); err == nil {
			c.Close()
			return p, nil
		}
	}
	return "", fmt.Errorf("no live QMP socket in %s (neither target-qmp.sock nor d-qmp.sock answers)", runDir)
}

func desktopQMP(sock, cmd string, args map[string]any) error {
	// the QEMU chardev listener re-accepts after a disconnect with a short
	// dead window — retry the dial instead of failing the whole tool
	var c net.Conn
	var err error
	for attempt := 0; attempt < 3; attempt++ {
		c, err = net.DialTimeout("unix", sock, 5*time.Second)
		if err == nil {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	if err != nil {
		return fmt.Errorf("connect QMP %s: %w", sock, err)
	}
	defer c.Close()
	if dErr := c.SetDeadline(time.Now().Add(30 * time.Second)); dErr != nil {
		return fmt.Errorf("set QMP deadline: %w", dErr)
	}
	dec := json.NewDecoder(c)
	var greet json.RawMessage
	if err := dec.Decode(&greet); err != nil {
		return fmt.Errorf("qmp greeting: %w", err)
	}
	// capabilities negotiation FIRST (the QMP contract: every session starts
	// with qmp_capabilities before any command)
	if err := json.NewEncoder(c).Encode(map[string]any{"execute": "qmp_capabilities"}); err != nil {
		return err
	}
	for {
		var line map[string]any
		if err := dec.Decode(&line); err != nil {
			return err
		}
		if _, ev := line["event"]; ev {
			continue
		}
		break
	}
	req := map[string]any{"execute": cmd}
	if args != nil {
		req["arguments"] = args
	}
	if err := json.NewEncoder(c).Encode(req); err != nil {
		return err
	}
	for {
		var line map[string]any
		if err := dec.Decode(&line); err != nil {
			return err
		}
		if _, ev := line["event"]; ev {
			continue
		}
		if e, has := line["error"]; has {
			return fmt.Errorf("qmp error: %v", e)
		}
		return nil
	}
}

// ppmToPNG parses the QMP screendump P6 output into a PNG image.
func ppmToPNG(blob []byte) ([]byte, error) {
	r := bufio.NewReader(bytes.NewReader(blob))
	magic, err := readPPMToken(r)
	if err != nil || string(magic) != "P6" {
		return nil, fmt.Errorf("screendump is not PPM P6 (got %q)", string(magic))
	}
	width, err := readPPMInt(r)
	if err != nil {
		return nil, err
	}
	height, err := readPPMInt(r)
	if err != nil {
		return nil, err
	}
	maxval, err := readPPMInt(r)
	if err != nil {
		return nil, err
	}
	if maxval != 255 {
		return nil, fmt.Errorf("unsupported PPM maxval %d", maxval)
	}
	// one whitespace byte separates the header from the raster
	if _, err := r.ReadByte(); err != nil {
		return nil, err
	}
	raw := make([]byte, width*height*3)
	if _, err := readFull(r, raw); err != nil {
		return nil, fmt.Errorf("short ppm raster: %w", err)
	}
	img := image.NewNRGBA(image.Rect(0, 0, width, height))
	for i, j := 0, 0; i < len(raw); i, j = i+3, j+4 {
		img.Pix[j] = raw[i]
		img.Pix[j+1] = raw[i+1]
		img.Pix[j+2] = raw[i+2]
		img.Pix[j+3] = 255
	}
	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func readPPMToken(r *bufio.Reader) ([]byte, error) {
	var tok []byte
	for {
		b, err := r.ReadByte()
		if err != nil {
			return nil, err
		}
		if b == ' ' || b == '\n' || b == '\r' || b == '\t' {
			if len(tok) > 0 {
				return tok, nil
			}
			continue
		}
		if b == '#' { // comment line — skip to newline
			for {
				b, err = r.ReadByte()
				if err != nil || b == '\n' {
					break
				}
			}
			continue
		}
		tok = append(tok, b)
	}
}

func readPPMInt(r *bufio.Reader) (int, error) {
	tok, err := readPPMToken(r)
	if err != nil {
		return 0, err
	}
	var v int
	if _, err := fmt.Sscanf(string(tok), "%d", &v); err != nil {
		return 0, fmt.Errorf("bad ppm integer %q", string(tok))
	}
	return v, nil
}

func readFull(r *bufio.Reader, buf []byte) (int, error) {
	n := 0
	for n < len(buf) {
		m, err := r.Read(buf[n:])
		if m > 0 {
			n += m
		}
		if err != nil {
			return n, err
		}
	}
	return n, nil
}

// desktopScreenshot: screendump → PNG → the MCP image content block.
func (server *Server) desktopScreenshot(runDir string) (map[string]any, error) {
	tmp := filepath.Join(runDir, "mcp-screen.ppm")
	qmpPath, pathErr := desktopQMPPath(runDir)
	if pathErr != nil {
		return nil, pathErr
	}
	if qErr := desktopQMP(qmpPath, "screendump", map[string]any{"filename": tmp, "format": "ppm"}); qErr != nil {
		return nil, qErr
	}
	// the QMP reply precedes the guest-visible file flush through the bind
	// mount — retry the read (short/truncated rasters seen once per session)
	var blob []byte
	var readErr error
	for attempt := 0; attempt < 3; attempt++ {
		blob, readErr = os.ReadFile(tmp)
		if readErr == nil && len(blob) > 0 {
			break
		}
		time.Sleep(300 * time.Millisecond)
	}
	os.Remove(tmp)
	if readErr != nil {
		return nil, fmt.Errorf("read screendump: %w", readErr)
	}
	if len(blob) < 100 {
		return nil, fmt.Errorf("screendump suspiciously small (%d bytes)", len(blob))
	}
	pngBytes, err := ppmToPNG(blob)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"content": []map[string]any{{
			"type":     "image",
			"data":     base64.StdEncoding.EncodeToString(pngBytes),
			"mimeType": "image/png",
		}},
		"runDir": runDir,
	}, nil
}

// desktopInput sends the input events: an absolute click (usb-tablet), a
// typed string, a named key, or a modifier combo.
func (server *Server) desktopInput(runDir, action string, x, y int, text, key, combo string) (map[string]any, error) {
	qmpPath, pathErr := desktopQMPPath(runDir)
	if pathErr != nil {
		return nil, pathErr
	}
	send := func(events []map[string]any) error {
		return desktopQMP(qmpPath, "input-send-event", map[string]any{"events": events})
	}
	keyEvent := func(qcode string, down bool) map[string]any {
		return map[string]any{"type": "key", "data": map[string]any{"down": down, "key": map[string]any{"type": "qcode", "data": qcode}}}
	}
	switch action {
	case "click":
		if x < 0 || y < 0 {
			return nil, errors.New("click needs x and y")
		}
		evs := []map[string]any{
			{"type": "abs", "data": map[string]any{"x": x, "y": y}},
			{"type": "btn", "data": map[string]any{"down": true, "button": "left"}},
			{"type": "btn", "data": map[string]any{"down": false, "button": "left"}},
		}
		if err := send(evs); err != nil {
			return nil, err
		}
	case "type":
		if text == "" {
			return nil, errors.New("type needs text")
		}
		for _, r := range text {
			qc, shift, err := charToQcode(r)
			if err != nil {
				return nil, fmt.Errorf("char %q: %w", r, err)
			}
			var evs []map[string]any
			if shift {
				evs = append(evs, keyEvent("shift", true))
			}
			evs = append(evs, keyEvent(qc, true), keyEvent(qc, false))
			if shift {
				evs = append(evs, keyEvent("shift", false))
			}
			if err := send(evs); err != nil {
				return nil, err
			}
			time.Sleep(20 * time.Millisecond)
		}
	case "key":
		if key == "" {
			return nil, errors.New("key needs a key name")
		}
		qc, err := nameToQcode(key)
		if err != nil {
			return nil, err
		}
		if err := send([]map[string]any{keyEvent(qc, true), keyEvent(qc, false)}); err != nil {
			return nil, err
		}
	case "combo":
		if combo == "" {
			return nil, errors.New("combo needs modifier,keys (e.g. meta_l,d)")
		}
		var evs []map[string]any
		var order []string
		for _, part := range strings.Split(combo, ",") {
			qc, err := nameToQcode(strings.TrimSpace(part))
			if err != nil {
				return nil, err
			}
			evs = append(evs, keyEvent(qc, true))
			order = append(order, qc)
		}
		for i := len(order) - 1; i >= 0; i-- {
			evs = append(evs, keyEvent(order[i], false))
		}
		if err := send(evs); err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("unknown desktop action %q (click|type|key|combo)", action)
	}
	return map[string]any{"action": action, "runDir": runDir}, nil
}

// charToQcode maps a printable ASCII rune to the QEMU qcode (US layout) +
// whether shift is required. Unsupported runes = an explicit error (never a
// silent wrong key).
func charToQcode(r rune) (string, bool, error) {
	if r >= 'a' && r <= 'z' {
		return string(r), false, nil
	}
	if r >= 'A' && r <= 'Z' {
		return string(r + 32), true, nil
	}
	if r >= '1' && r <= '9' {
		return string(r), false, nil
	}
	m := map[rune]struct {
		q     string
		shift bool
	}{
		'0': {"0", false}, ' ': {"spc", false}, '\n': {"ret", false}, '\t': {"tab", false},
		'.': {"dot", false}, ',': {"comma", false}, ';': {"semicolon", false}, 0x27: {"apostrophe", false},
		'/': {"slash", false}, '\\': {"backslash", false}, '`': {"grave_accent", false},
		'!': {"1", true}, '@': {"2", true}, '#': {"3", true}, '$': {"4", true}, '%': {"5", true},
		'^': {"6", true}, '&': {"7", true}, '*': {"8", true}, '(': {"9", true}, ')': {"0", true},
		'_': {"minus", true}, '-': {"minus", false}, '+': {"equal", true}, '=': {"equal", false},
		'{': {"bracket_left", true}, '[': {"bracket_left", false}, '}': {"bracket_right", true}, ']': {"bracket_right", false},
		':': {"semicolon", true}, '"': {"apostrophe", true}, '<': {"less", true},
		'>': {"less", false}, '?': {"slash", true}, '|': {"backslash", true}, '~': {"grave_accent", true},
	}
	e, ok := m[r]
	if !ok {
		return "", false, fmt.Errorf("no qcode mapping")
	}
	return e.q, e.shift, nil
}

// nameToQcode accepts the friendly names (enter/tab/esc/space/super/win/
// arrows/f1..f12) — the agent's vocabulary.
func nameToQcode(name string) (string, error) {
	n := strings.ToLower(strings.TrimSpace(name))
	m := map[string]string{
		"enter": "ret", "return": "ret", "ret": "ret", "tab": "tab", "esc": "esc", "escape": "esc",
		"space": "spc", "spc": "spc", "backspace": "backspace", "bs": "backspace",
		"up": "up", "down": "down", "left": "left", "right": "right",
		"home": "home", "end": "end", "pgup": "pgup", "pgdn": "pgdn", "pagedown": "pgdn",
		"delete": "delete", "del": "delete", "insert": "insert", "ins": "insert",
		"shift": "shift", "ctrl": "ctrl", "control": "ctrl", "alt": "alt",
		"super": "meta_l", "win": "meta_l", "meta": "meta_l", "altgr": "alt_r",
		// raw qcodes pass straight through: meta_l, meta_r, ctrl_r, …

		"f1": "f1", "f2": "f2", "f3": "f3", "f4": "f4", "f5": "f5", "f6": "f6",
		"f7": "f7", "f8": "f8", "f9": "f9", "f10": "f10", "f11": "f11", "f12": "f12",
		"minus": "minus", "equal": "equal", "dot": "dot", "comma": "comma",
	}
	if qc, ok := m[n]; ok {
		return qc, nil
	}
	// plain letters/digits and the RAW QCODES pass through: meta_l, ctrl_r,
	// bracket_left, grave_accent, kp_enter, … (the QEMU qcode vocabulary is
	// a safe identifier set — anything else never reaches the VM)
	ok := true
	for _, r := range n {
		if !((r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_') {
			ok = false
		}
	}
	if ok && n != "" {
		return n, nil
	}
	return "", fmt.Errorf("unknown key %q", name)
}
