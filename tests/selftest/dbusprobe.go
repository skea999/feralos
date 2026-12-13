// dbusprobe — the live D-Bus supervision probes, MERGED into the selftest
// (owner 2026-12-12: "il dbus probe verrà fuso con questo nuovo programma").
// The companion of feralos-dbus-audit: the audit DECIDES what is supposed
// to work (its --list mode = the covered-target contract), these probes
// PROVE the services actually work on a live target. Four easy probes per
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
//     substitution uses the context user); dirty lines are
//     a WARNING, not a failure
//
// The inventory comes from the local feralos-dbus-audit --list --json.
// The exemptions = the checks.yaml `dbusprobe:` key (readable, embedded —
// the kcookiejar5 precedent: a reason printed, never silent).
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// probeTarget = one COVERED activation target from the audit --list
// contract.
type probeTarget struct {
	Name    string `json:"name"`
	Scope   string `json:"scope"`
	Unit    string `json:"unit"`
	Logfile string `json:"logfile"`
}

// probeResult = the four-probe verdict for one service.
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

// inventory fetches the covered-target list from the local
// feralos-dbus-audit --list --json.
func inventory(auditPath string) ([]probeTarget, error) {
	// #nosec G204 — exec-ing the LOCAL audit binary IS the design: the
	// path = the installed /usr/libexec/dinit/feralos-dbus-audit (the
	// --audit-path override = the operator's own), the --list mode =
	// read-only. There is no safer form short of not existing.
	out, err := exec.Command(auditPath, "--list", "--json").Output()
	if err != nil {
		return nil, fmt.Errorf("feralos-dbus-audit --list: %w (installed? check feralos-dbus-audit >= 0.1.6)", err)
	}
	var targets []probeTarget
	if err := json.Unmarshal(out, &targets); err != nil {
		return nil, fmt.Errorf("audit --list json: %w", err)
	}
	return targets, nil
}

// probeOne runs the four probes for one target. The activation FIRST (it
// triggers the on-demand start), the supervision poll SECOND (the started
// marker appears while the daemon serves), then the ownership and the log.
func probeOne(t probeTarget, opts *probeOptions) probeResult {
	r := probeResult{Name: t.Name, Scope: t.Scope}
	busFlag := "--session"
	if t.Scope == "system" {
		busFlag = "--system"
	}

	// 1. activation: the Peer.Ping round-trip (THE BUS FLAG IS REQUIRED —
	//    without it dbus-send defaults to the session bus and a root-run
	//    system probe fails EVERY ping; live-caught run 19-34-00Z, the
	//    existing dbus_activation_units_live check carries --system)
	args := []string{"dbus-send", busFlag, "--print-reply", "--dest=" + t.Name, "/org/freedesktop/DBus", "org.freedesktop.DBus.Peer.Ping"}
	env := probeEnv(t, opts)
	if err := sh(opts, env, args[0], args[1:]...); err != nil {
		r.Detail = "activation ping: " + err.Error()
		return r
	}
	r.Activation = true

	// 2. supervision: the started marker within the window, OR a clean stop
	//    (the idle-exit lifecycle — exit 0 = designed, not a failure)
	r.Supervised = supervisedWindow(t, opts, &r)

	// 3. the name is owned after activation
	namesArgs := []string{"dbus-send", busFlag, "--print-reply", "--dest=org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus.ListNames"}
	if names, err := shOut(opts, env, namesArgs[0], namesArgs[1:]...); err == nil {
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
func probeEnv(t probeTarget, opts *probeOptions) []string {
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
	// ONLY the two session variables — NEVER the caller's whole
	// environment: the su prefix inline assignments break on values with
	// spaces (SSH_CONNECTION=… from the ssh env — the "50000" token = the
	// phantom command = the 127s, run 00-59-12Z). The su login sets the
	// user's own environment; the direct (user-context) path inherits the
	// caller's env + these two.
	return []string{
		"DBUS_SESSION_BUS_ADDRESS=unix:path=" + rt + "/bus",
		"XDG_RUNTIME_DIR=" + rt,
	}
}

// supervisedWindow polls dinitctl for the unit's started marker; on a stop
// within the window it accepts exit 0 (the idle-exit design) and rejects
// anything else (exit ≠ 0 = the real crash).
func supervisedWindow(t probeTarget, opts *probeOptions, r *probeResult) bool {
	deadline := time.Now().Add(opts.timeout)
	unitName := unitBaseName(t)
	args := dinitctlArgs(t.Scope)
	for {
		out, err := shOut(opts, probeEnv(t, opts), args[0], args[1:]...)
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

// unitBaseName = the dinit unit's last path element (org.x.y.user → the
// marker line carries it).
func unitBaseName(t probeTarget) string {
	if i := strings.LastIndex(t.Unit, "/"); i >= 0 {
		return t.Unit[i+1:]
	}
	return t.Unit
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

// dinitctlArgs per TARGET scope: the system units = the system dinit (root),
// the session units = the USER dinit (the probe runs in the session-user
// context — the harness/debug_run wrap it in `su -l`).
func dinitctlArgs(scope string) []string {
	if scope == "system" {
		return []string{"dinitctl", "--system", "list"}
	}
	return []string{"dinitctl", "--user", "list"}
}

// logPresent resolves the unit's logfile template (the dinit $USER
// substitution) and checks existence; dirty tail lines = a WARNING. The
// session scope checks the FLAT path too (the known dinit quirk: a unit
// env without $USER collapses /var/log/dinit/$USER/x.log to
// /var/log/dinit/x.log).
func logPresent(t probeTarget, opts *probeOptions, warnings string) (bool, string) {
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

func joinWarn(a, b string) string {
	if a == "" {
		return b
	}
	return a + "; " + b
}

func sh(opts *probeOptions, env []string, name string, args ...string) error {
	cmd := probeExec(opts, env, name, args)
	out, err := cmd.CombinedOutput()
	if err != nil {
		// the diagnostics = the probe's own stderr (the su/login errors are
		// invisible without it — run 00-59-12Z: exit 127 with zero output)
		return fmt.Errorf("%w: %s", err, trunc(strings.TrimSpace(string(out)), 300))
	}
	return nil
}

func shOut(opts *probeOptions, env []string, name string, args ...string) (string, error) {
	cmd := probeExec(opts, env, name, args)
	b, err := cmd.Output()
	return string(b), err
}

// probeExec = the session-scope execs MUST run as the session user when the
// selftest runs as root: the user session bus DROPS root's replies
// ("Did not receive a reply" on every ping — live-caught run 00-29-54Z:
// 0/18 as root, 18/18 as the user via su). The wrap = su -l with the env
// assignments inlined in the command string; the args = the fixed,
// validated probe vocabulary (bus names, flags, well-known paths). The
// system scope (env nil) = direct.
func probeExec(opts *probeOptions, env []string, name string, args []string) *exec.Cmd {
	if env != nil && opts.asRoot {
		prefix := ""
		for _, kv := range env {
			prefix += kv + " "
		}
		quoted := make([]string, len(args))
		for i, a := range args {
			quoted[i] = "'" + strings.ReplaceAll(a, "'", "'\\''") + "'"
		}
		// the COMMAND (name) itself + the args — the caller passes them
		// split (sh(name, args…)); without quote(name) the inner shell
		// would try the FIRST FLAG as the command (the 127s).
		// #nosec G204 — the su wrap = the DESIGNED session-user context
		// (the user session bus drops root's replies; the args = the fixed
		// probe vocabulary, single-quote-escaped). No safer form short of
		// not probing.
		return exec.Command("su", "-l", opts.user, "-s", "/bin/sh", "-c", prefix+"'"+name+"' "+strings.Join(quoted, " "))
	}
	cmd := exec.Command(name, args...)
	if env != nil {
		cmd.Env = env
	}
	return cmd
}
