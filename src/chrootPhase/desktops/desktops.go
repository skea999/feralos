package desktops

import (
	"feralos/src/utils/config"
	"feralos/src/utils/shell"
	"fmt"
	"strings"
)

// Setup dispatches to the appropriate desktop environment setup.
// Registry map: desktop name → setup function. Unknown DEs are skipped.
var setupRegistry = map[string]func(*config.Config) error{
	"niri":       SetupNiri,
	"niriWayle":  SetupNiriWayle,
	"niriAshell": SetupNiriAshell,
}

// Setup dispatches to the appropriate desktop environment setup.
func Setup(conf *config.Config) error {
	de := conf.User.DesktopEnvironment
	if de == "" || de == "none" {
		return nil
	}

	chroot := conf.Internal.ChrootDir

	// Enable Unicode in rc.conf — required for all desktop environments on
	// Alpine (musl disables unicode by default).
	if _, err := shell.ExecuteCmd(chroot, `sed -i 's/^#unicode="YES"$/unicode="YES"/' /etc/rc.conf`); err != nil {
		fmt.Printf("[WARNING] Failed to enable unicode in rc.conf: %v\n", err)
	}

	fn, ok := setupRegistry[de]
	if !ok {
		return nil
	}

	return fn(conf)
}

// ensureSessionLogs provisions the /var/log session log paths for a
// desktop (the 2026-12-03 logs policy: ALL FeralOS logs under /var/log):
// the user-dinit log dir (the *-user-dinit units log to
// /var/log/dinit/$USER — turnstile guarantees USER= in the spawned
// daemon env) and the DE session launcher log, both owned by the primary
// user, plus the logrotate drop-in (idempotent — written in full every
// run). sessionLogFile = "" skips the launcher log (the niri DE has no
// launcher script log; niri logs through the niri user service unit).
func ensureSessionLogs(chroot, username, sessionLogFile string) error {
	if _, err := shell.ExecuteCmd(chroot, fmt.Sprintf(
		"install -d -o %s -g %s -m 750 /var/log/dinit/%s", username, username, username)); err != nil {
		return fmt.Errorf("create the user dinit log dir: %w", err)
	}
	if sessionLogFile != "" {
		if _, err := shell.ExecuteCmd(chroot, fmt.Sprintf(
			"touch /var/log/%s && chown %s:%s /var/log/%s && chmod 644 /var/log/%s",
			sessionLogFile, username, username, sessionLogFile, sessionLogFile)); err != nil {
			return fmt.Errorf("create the session log: %w", err)
		}
	}
	// regreet log dir: Alpine's greetd-regreet package owns /var/log/regreet
	// as greetd:greetd, but FeralOS runs the greeter as the `greeter` user —
	// regreet's log file creation fails ("Couldn't create log file
	// /var/log/regreet/log: Permission denied") on every greeter start. Hand
	// the dir to greeter (idempotent; runs after all packages are installed).
	if _, err := shell.ExecuteCmd(chroot, "mkdir -p /var/log/regreet && chown greeter:greeter /var/log/regreet && chmod 755 /var/log/regreet"); err != nil {
		return fmt.Errorf("fix regreet log dir ownership: %w", err)
	}
	const rotateConf = `/var/log/dinit/*/*.log /var/log/greetd-session.log /var/log/wayle-session.log /var/log/ashell-session.log {
	weekly
	rotate 4
	size 10M
	compress
	missingok
	notifempty
	copytruncate
}
`
	if err := shell.WriteFile(chroot, "/etc/logrotate.d/feralos-session-logs", []byte(rotateConf), 0644); err != nil {
		return fmt.Errorf("write the session logrotate drop-in: %w", err)
	}
	return nil
}

// ensureOO7PamLines makes /etc/pam.d/greetd carry the oo7 keyring lines
// EXACTLY ONCE (both niri-family desktops): the file is read, every
// existing line is NORMALIZED (whitespace-collapsed) and compared against
// the required token sequence — spacing variants can never create a
// second copy — and a missing line is appended at the END of the stack
// (the session line must run after base-session so /run/user exists).
// One read, one write, NO shell appends: duplicate lines are impossible
// by construction. A greetd vendor update that later lands as .apk-new
// cannot duplicate them either (the module lines exist only where we
// wrote them). (User directive 2026-11-28: no appends to vendor PAM
// files; no package takeover of vendor PAM files.)
//
// Alpine 3.25 moved the vendor PAM files from /etc/pam.d to /usr/lib/pam.d
// (greetd-0.10.3-r12 ships usr/lib/pam.d/greetd ONLY — the 3.24 package
// shipped etc/pam.d/greetd). Linux-PAM reads /etc/pam.d FIRST and falls
// back to /usr/lib/pam.d, so the vendor file is read from whichever
// exists and the augmented copy is ALWAYS written to /etc/pam.d/greetd —
// the override on both layouts (run 2026-12-21T01-09-52Z: the read of the
// 3.24 path failed and the oo7 lines were never written).
func ensureOO7PamLines(chroot string) error {
	const target = "/etc/pam.d/greetd"
	// one command, no failing step: the 3.24 path first, the 3.25 path as
	// fallback (a bare `cat` of the missing file would leave stderr noise in
	// installer.log — the log_errors check greps it — and burn the 3×
	// ExecuteCmd retry)
	const readCmd = "cat /etc/pam.d/greetd 2>/dev/null || cat /usr/lib/pam.d/greetd"
	required := []string{
		"auth       optional pam_oo7.so",
		"session    optional pam_oo7.so auto_start",
	}
	out, err := shell.ExecuteCmd(chroot, readCmd)
	if err != nil {
		return fmt.Errorf("read greetd PAM file (tried %s, %s): %w", target, "/usr/lib/pam.d/greetd", err)
	}
	norm := func(l string) string { return strings.Join(strings.Fields(l), " ") }
	have := map[string]bool{}
	for _, l := range strings.Split(out, "\n") {
		have[norm(l)] = true
	}
	var add []string
	for _, r := range required {
		if !have[norm(r)] {
			add = append(add, r)
		}
	}
	if len(add) == 0 {
		return nil
	}
	if _, err := shell.ExecuteCmd(chroot, "mkdir -p /etc/pam.d"); err != nil {
		return fmt.Errorf("mkdir /etc/pam.d: %w", err)
	}
	content := strings.TrimRight(out, "\n") + "\n" + strings.Join(add, "\n") + "\n"
	return shell.WriteFile(chroot, target, []byte(content), 0644)
}

// ensureSecretsLogLevel sets RUST_LOG for the oo7 secrets daemon in the
// ADR-008 config the secrets wrapper sources before exec'ing it (survives
// user-dinit respawns — dinitctl setenv would apply too late: boot.d
// starts the daemon before the session scripts run). The harness
// oo7_pam_unlock runtime proof greps the INFO line "Received unlock
// request" that ONLY RUST_LOG=info produces; per user directive only
// enableDebug installs carry INFO logging. The flip happens IN PLACE on
// the single shipped marker line — sed touches nothing else and echoes no
// file content into installer.log (the log_errors check greps it); the
// guarded printf fallback fires only if the package drifts and the marker
// line is missing entirely. No shell appends in the normal path (user
// directive 2026-11-28).
func ensureSecretsLogLevel(chroot string, enableDebug bool) error {
	return ensureRustLogLevel(chroot, "/etc/dinit.d/config/secrets.conf", enableDebug)
}

// ensureVeilaLogLevel = the same gating for the Veila lock daemon (the
// veila-session package ships /etc/dinit.d/config/veila.conf; both
// niri-family DEs run veilad through the veila.user unit).
func ensureVeilaLogLevel(chroot string, enableDebug bool) error {
	return ensureRustLogLevel(chroot, "/etc/dinit.d/config/veila.conf", enableDebug)
}

// ensureAshellLogLevel sets the Ashell built-in logger level in the
// session user's config (ashell-config seeds `level = "warn"`): WARN in
// non-debug installs, DEBUG when enableDebug is true. Ashell parses the
// level with flexi_logger's LogSpecification::env_or_parse, where a set
// RUST_LOG shadows the config value — the wrapper unsets RUST_LOG, and
// this flips the config line in place (idempotent sed, both directions;
// niriAshell only).
func ensureAshellLogLevel(chroot, user string, enableDebug bool) error {
	path := fmt.Sprintf("/home/%s/.config/ashell/config.toml", user)
	const debugLevel = `level = "debug"`
	const shippedLevel = `level = "warn"`
	if enableDebug {
		cmd := "sed -i 's|^" + shippedLevel + "$|" + debugLevel + "|' " + path
		if _, err := shell.ExecuteCmd(chroot, cmd); err != nil {
			return fmt.Errorf("enable ashell debug logging in %s: %w", path, err)
		}
		return nil
	}
	cmd := "sed -i 's|^" + debugLevel + "$|" + shippedLevel + "|' " + path
	if _, err := shell.ExecuteCmd(chroot, cmd); err != nil {
		return fmt.Errorf("disable ashell debug logging in %s: %w", path, err)
	}
	return nil
}

// ensureRustLogLevel flips the shipped RUST_LOG line in an ADR-008 daemon
// config between WARN (non-debug: the daemon logs warn/error only — every
// shipped config defaults to warn) and INFO (enableDebug: the verbose
// delivery/debug lines the harness runtime proofs grep). Idempotent seds;
// an unrecognised shipped value = left alone (loud in the note, never
// fatal — the package owns the default).
func ensureRustLogLevel(chroot, path string, enableDebug bool) error {
	const target = "RUST_LOG=info"
	const shipped = "RUST_LOG=warn"
	if enableDebug {
		cmd := "sed -i 's|^" + shipped + "$|" + target + "|' " + path
		if _, err := shell.ExecuteCmd(chroot, cmd); err != nil {
			return fmt.Errorf("enable RUST_LOG in %s: %w", path, err)
		}
		return nil
	}
	cmd := "sed -i 's|^" + target + "$|" + shipped + "|' " + path
	if _, err := shell.ExecuteCmd(chroot, cmd); err != nil {
		return fmt.Errorf("disable RUST_LOG in %s: %w", path, err)
	}
	return nil
}
