// dbusprobe — the standalone D-Bus supervision probe (ADR-010 live tests).
//
// The companion of feralos-dbus-audit: the audit DECIDES what is supposed
// to work (its --list mode = the covered-target contract), this tool
// PROVES the services actually work on a live target. Four easy probes per
// service:
//
//  1. activation   — dbus-send Peer.Ping to the bus name (TRIGGERS the
//     D-Bus activation; the response = the name serves)
//  2. supervision  — poll dinitctl for the unit's started marker within
//     the timeout; a stopped unit counts as supervised when
//     it exited CLEANLY (0) — the idle-exit lifecycle
//     (nm-dispatcher, evolution factories, the Epiphany
//     providers) is the DESIGNED behavior, not a failure
//  3. name owned   — the bus name appears in ListNames after activation
//  4. log present  — the unit's logfile exists (the dinit $USER
//     substitution uses --user); dirty lines are a WARNING,
//     not a failure (daemons log legitimate warnings)
//
// Scopes: system (run as root) and session (run AS the session user —
// dinitctl --user and the session bus need the user context; the harness
// and debug_run wrap it in `su -l`). The inventory comes from the local
// feralos-dbus-audit --list --json.
//
// Exit code = the number of failed services (0 = all green).
package main

import (
	"bufio"
	_ "embed"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// exemptions.yaml = the DOCUMENTED skips (readable in the repo, the harness
// kcookiejar5 precedent: an exemption = a reason + a printed message, never
// silence). Embedded = the binary carries it (debug_run needs no extra
// files); --exemptions overrides with an external file.
//
//go:embed exemptions.yaml
var exemptionsYAML []byte

type exemptionsFile struct {
	Exemptions []exemption `yaml:"exemptions"`
}

type exemption struct {
	Name   string `yaml:"name"`
	Reason string `yaml:"reason"`
	Date   string `yaml:"date"`
}

type probeTarget struct {
	Name    string `json:"name"`
	Scope   string `json:"scope"`
	Unit    string `json:"unit"`
	Logfile string `json:"logfile"`
}

type probeResult struct {
	Name       string `json:"name"`
	Scope      string `json:"scope"`
	Activation bool   `json:"activation"`
	Supervised bool   `json:"supervised"`
	Owned      bool   `json:"owned"`
	LogPresent bool   `json:"logPresent"`
	Warnings   string `json:"warnings,omitempty"`
	Detail     string `json:"detail,omitempty"`
}

func (r probeResult) ok() bool {
	return r.Activation && r.Supervised && r.Owned && r.LogPresent
}

type options struct {
	auditPath   string
	scope       string
	user        string
	uid         string
	timeout     time.Duration
	asJSON      bool
	listOnly    bool
	exemptPath  string
	exemptNames map[string]string // name → reason (the embedded or the override file)
}

func main() {
	audit := flag.String("audit-path", "/usr/libexec/dinit/feralos-dbus-audit", "the feralos-dbus-audit binary (the --list inventory source)")
	scope := flag.String("scope", "all", "which scope to probe: system, session, all")
	user := flag.String("user", "", "the session user (the dinit $USER substitution; default $USER)")
	uid := flag.String("uid", "", "the session user's uid (the /run/user/<uid> bus path; default: probe by `id -u --user`)")
	timeoutSec := flag.Int("timeout", 15, "the activation→started-marker poll window in seconds")
	asJSON := flag.Bool("json", false, "emit the results as JSON")
	listOnly := flag.Bool("list-only", false, "print the inventory and exit (no probes)")
	exemptPath := flag.String("exemptions", "", "an external exemptions YAML (default: the embedded cmd/dbusprobe/exemptions.yaml)")
	flag.Parse()

	if *user == "" {
		*user = os.Getenv("USER")
	}
	if *uid == "" {
		*uid = currentUID()
	}
	exemptNames, err := loadExemptions(*exemptPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "dbusprobe: exemptions: %v\n", err)
		os.Exit(1)
	}
	opts := options{auditPath: *audit, scope: *scope, user: *user, uid: *uid, timeout: time.Duration(*timeoutSec) * time.Second, asJSON: *asJSON, listOnly: *listOnly, exemptPath: *exemptPath, exemptNames: exemptNames}
	os.Exit(run(&opts))
}

// loadExemptions parses the exemptions file (the embedded default, or the
// --exemptions override) into name → reason. A missing OVERRIDE file = an
// error (the operator asked for it); an EMPTY embedded set = valid.
func loadExemptions(path string) (map[string]string, error) {
	data := exemptionsYAML
	if path != "" {
		b, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", path, err)
		}
		data = b
	}
	var f exemptionsFile
	if err := yaml.Unmarshal(data, &f); err != nil {
		return nil, fmt.Errorf("parse the exemptions yaml: %w", err)
	}
	out := make(map[string]string, len(f.Exemptions))
	for _, e := range f.Exemptions {
		out[e.Name] = e.Reason
	}
	return out, nil
}

func currentUID() string {
	if u, err := exec.Command("id", "-u").Output(); err == nil {
		return strings.TrimSpace(string(u))
	}
	return ""
}

// run = the testable entry: fetch the inventory, probe, report, exit code.
func run(opts *options) int {
	if (opts.scope == "session" || opts.scope == "all") && os.Geteuid() == 0 {
		fmt.Fprintln(os.Stderr, "dbusprobe: WARNING session probes need the session-user context (dinitctl --user + the session bus) — wrap in `su -l <user>`; the session-scope results may be meaningless as root")
	}
	targets, err := inventory(opts)
	if err != nil {
		fmt.Fprintf(os.Stderr, "dbusprobe: %v\n", err)
		return 1
	}
	if opts.listOnly {
		for _, t := range targets {
			fmt.Printf("%-12s %-45s unit=%s log=%s\n", t.Scope, t.Name, t.Unit, t.Logfile)
		}
		fmt.Printf("\n%d targets\n", len(targets))
		return 0
	}

	// the exempted targets = SKIP rows (the reason printed, never silent)
	// and OUT of the probe set — the failures stay the failures only
	live := make([]probeTarget, 0, len(targets))
	for _, t := range targets {
		if reason, exempt := opts.exemptNames[t.Name]; exempt {
			fmt.Printf("SKIP %-12s %-45s (exempt) %s\n", t.Scope, t.Name, firstLine(reason))
			continue
		}
		live = append(live, t)
	}

	results := probeAll(live, opts)
	failed := 0
	for _, r := range results {
		status := "OK  "
		detail := joinWarn(r.Warnings, r.Detail)
		if !r.ok() {
			status = "FAIL"
			failed++
			if r.Detail != "" {
				detail = joinWarn(detail, r.Detail)
			}
		}
		fmt.Printf("%s %-12s %-45s act=%v sup=%v owned=%v log=%v %s\n", status, r.Scope, r.Name, r.Activation, r.Supervised, r.Owned, r.LogPresent, detail)
	}
	fmt.Printf("\n%d/%d services green, %d skipped (exempt)\n", len(results)-failed, len(results), len(targets)-len(live))
	if opts.asJSON {
		enc := json.NewEncoder(os.Stdout)
		_ = enc.Encode(results)
	}
	return failed
}

// inventory fetches the covered-target list from the local
// feralos-dbus-audit --list --json and filters by scope.
func inventory(opts *options) ([]probeTarget, error) {
	// #nosec G204 — exec-ing the LOCAL audit binary IS the design: the path
	// comes from the operator's own --audit-path flag (default = the
	// installed /usr/libexec/dinit/feralos-dbus-audit), the --list mode =
	// read-only. There is no safer form of this tool short of not existing.
	out, err := exec.Command(opts.auditPath, "--list", "--json").Output()
	if err != nil {
		return nil, fmt.Errorf("feralos-dbus-audit --list: %w (installed? try --audit-path)", err)
	}
	var targets []probeTarget
	if err := json.Unmarshal(out, &targets); err != nil {
		return nil, fmt.Errorf("audit --list json: %w", err)
	}
	var kept []probeTarget
	for _, t := range targets {
		if opts.scope == "all" || t.Scope == opts.scope {
			kept = append(kept, t)
		}
	}
	sort.Slice(kept, func(i, j int) bool { return kept[i].Name < kept[j].Name })
	return kept, nil
}

func probeAll(targets []probeTarget, opts *options) []probeResult {
	results := make([]probeResult, 0, len(targets))
	for _, t := range targets {
		results = append(results, probeOne(t, opts))
	}
	return results
}

// dinitctlArgs per TARGET scope: the system units = the system dinit (root),
// the session units = the USER dinit (the probe runs in the session-user
// context — the harness/debug_run wrap it in `su -l`).
func dinitctlArgs(scope string) []string {
	if scope == "system" {
		return []string{"dinitctl", "--system", "list"}
	}
	return []string{"dinitctl", "--user", "list"}
}

// probeOne runs the four probes for one target. The activation FIRST (it
// triggers the on-demand start), the supervision poll SECOND (the started
// marker appears while the daemon serves), then the ownership and the log.
func probeOne(t probeTarget, opts *options) probeResult {
	r := probeResult{Name: t.Name, Scope: t.Scope}
	busFlag := "--session"
	env := probeEnv(t, opts)
	if t.Scope == "system" {
		busFlag = "--system"
	}

	// 1. activation: the Peer.Ping round-trip (THE BUS FLAG IS REQUIRED —
	//    without it dbus-send defaults to the session bus and a root-run
	//    system probe fails EVERY ping; live-caught run 19-34-00Z, the
	//    existing dbus_activation_units_live check carries --system)
	args := []string{"dbus-send", busFlag, "--print-reply", "--dest=" + t.Name, "/org/freedesktop/DBus", "org.freedesktop.DBus.Peer.Ping"}
	if err := sh(env, args[0], args[1:]...); err != nil {
		r.Detail = "activation ping: " + err.Error()
		return r
	}
	r.Activation = true

	// 2. supervision: the started marker within the window, OR a clean stop
	//    (the idle-exit lifecycle — exit 0 = designed, not a failure)
	r.Supervised = supervisedWindow(t, opts, &r)

	// 3. the name is owned after activation
	namesArgs := []string{"dbus-send", busFlag, "--print-reply", "--dest=org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus.ListNames"}
	if names, err := shOut(env, namesArgs[0], namesArgs[1:]...); err == nil {
		r.Owned = strings.Contains(names, "string \""+t.Name+"\"")
	} else {
		r.Warnings = joinWarn(r.Warnings, "ListNames: "+err.Error())
	}

	// 4. the logfile exists ($USER substituted)
	r.LogPresent, r.Warnings = logPresent(t, opts, r.Warnings)
	return r
}

// probeEnv = the exec env for one target's probes. The SESSION scope needs
// TWO variables an `su -l` wrapper does NOT carry (live-caught run
// 20-11-40Z: 0/18 session supervisions blind):
//   - DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/<uid>/bus (dbus-send
//     --session autodetects NOTHING without it — the SSH login shell ≠ the
//     graphical session)
//   - XDG_RUNTIME_DIR=/run/user/<uid> (dinitctl --user finds the user dinit
//     socket through it — the user_dinit_no_crash check's precedent)
//
// The system scope = inherit (libdbus autodetects the system socket).
func probeEnv(t probeTarget, opts *options) []string {
	if t.Scope != "session" {
		return nil
	}
	uid := opts.uid
	if uid == "" {
		// #nosec G204 — the uid probe of OUR OWN --user flag value; no
		// shell, argv-form, and the user name never reaches a command
		// string. The probe's whole contract = running things as/for this
		// user.
		if out, err := exec.Command("id", "-u", opts.user).Output(); err == nil {
			uid = strings.TrimSpace(string(out))
		}
	}
	if uid == "" {
		return nil
	}
	rt := "/run/user/" + uid
	return append(os.Environ(),
		"DBUS_SESSION_BUS_ADDRESS=unix:path="+rt+"/bus",
		"XDG_RUNTIME_DIR="+rt)
}

// supervisedWindow polls dinitctl for the unit's started marker; on a stop
// within the window it accepts exit 0 (the idle-exit design) and rejects
// anything else (exit ≠ 0 = the real crash).
func supervisedWindow(t probeTarget, opts *options, r *probeResult) bool {
	deadline := time.Now().Add(opts.timeout)
	unitName := filepath.Base(t.Unit)
	args := dinitctlArgs(t.Scope)
	for {
		out, err := shOut(probeEnv(t, opts), args[0], args[1:]...)
		if err == nil && unitStarted(out, unitName) {
			return true
		}
		if stoppedCleanly(out, unitName) {
			return true
		}
		if time.Now().After(deadline) {
			r.Detail = "no started marker and no clean stop within " + opts.timeout.String()
			return false
		}
		time.Sleep(500 * time.Millisecond)
	}
}

// unitStarted matches the dinitctl list marker for a STARTED unit: [[+]]
// (explicit start) or [{+} (dependency start, the closing ] carries run
// padding) — the console_keymap check's precedent.
func unitStarted(list, unit string) bool {
	for _, line := range strings.Split(list, "\n") {
		if !strings.Contains(line, unit) {
			continue
		}
		if strings.Contains(line, "[[+]") || strings.Contains(line, "[{+}") {
			return true
		}
	}
	return false
}

// stoppedCleanly matches a STOPPED unit whose last exit = 0: `{-}] <unit>
// (exit status: 0)`.
func stoppedCleanly(list, unit string) bool {
	for _, line := range strings.Split(list, "\n") {
		if strings.Contains(line, unit) && strings.Contains(line, "{-}") && strings.Contains(line, "exit status: 0") {
			return true
		}
	}
	return false
}

// logPresent resolves the unit's logfile template (the dinit $USER
// substitution) and checks existence; dirty tail lines = a WARNING. The
// session scope checks the FLAT path too (the known dinit quirk: a unit
// env without $USER collapses /var/log/dinit/$USER/x.log to
// /var/log/dinit/x.log).
func logPresent(t probeTarget, opts *options, warnings string) (bool, string) {
	if t.Logfile == "" {
		return false, joinWarn(warnings, "unit carries no logfile")
	}
	path := strings.ReplaceAll(t.Logfile, "$USER", opts.user)
	if _, err := os.Stat(path); err != nil {
		flat := "/var/log/dinit/" + filepath.Base(path)
		if flat != path {
			if _, err2 := os.Stat(flat); err2 == nil {
				path = flat
			}
		}
	}
	if _, err := os.Stat(path); err != nil {
		return false, joinWarn(warnings, "logfile missing: "+t.Logfile)
	}
	if dirty := tailDirty(path); dirty != "" {
		return true, joinWarn(warnings, dirty)
	}
	return true, warnings
}

// tailDirty scans the last 20 lines for hard failure markers; legitimate
// daemon warnings are NOT failures (the probes must not false-positive).
func tailDirty(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	var lines []string
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1024*1024), 1024*1024)
	for sc.Scan() {
		lines = append(lines, sc.Text())
		if len(lines) > 20 {
			lines = lines[1:]
		}
	}
	for _, line := range lines {
		low := strings.ToLower(line)
		if strings.Contains(low, "panic") || strings.Contains(low, "fatal") {
			return "log tail has: " + trunc(line, 120)
		}
	}
	return ""
}

func trunc(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// firstLine = the exemptions' folded reason rendered compactly in the SKIP
// row (the full text lives in the file).
func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	return trunc(s, 100)
}

func joinWarn(a, b string) string {
	if a == "" {
		return b
	}
	return a + "; " + b
}

func sh(env []string, name string, args ...string) error {
	cmd := exec.Command(name, args...)
	if env != nil {
		cmd.Env = env
	}
	return cmd.Run()
}

func shOut(env []string, name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	if env != nil {
		cmd.Env = env
	}
	b, err := cmd.Output()
	return string(b), err
}
