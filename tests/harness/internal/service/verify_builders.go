// verify_builders.go — the SPECIAL checks that STAY harness-side (owner
// 2026-12-13: every TARGET-executed check moved to tests/selftest/
// checks.yaml — the selftest runner executes them in ONE process; what
// remains here = the flows needing the harness context):
//   - oo7_pam_unlock   = the direct PAM-chain login (verifyOO7PamUnlock,
//     python3+ctypes libpam over exec SSH; embeds the fixture password)
//   - veila_unlock_pam = the unix_chkpwd unlock chain (embeds the fixture
//     password; the runner = the Go-side special case)
//   - login_readiness  = the placeholder for the special-cased
//     verifyLoginReadiness real-login flow (login_readiness.go; the
//     string is NEVER executed as a shell command — the verify loop
//     intercepts the name before guest.Output)
//   - session_logs     = the ADR-015 diagnostic (the launcher milestones
//     survive the session death); the script = written by the verify
//     pre-pass to /tmp/session-logs-check.sh, executed AFTER the login
//     flow (the evidence = the LIVE session, not a pre-login snapshot —
//     run 2026-12-05T14-56-46Z).
//
// Everything else registered here = DEAD: the selftest merge DELETES every
// name checks.yaml carries (the round 2026-12-13 audit — the 7 stale
// registrations removed: ashell_layout, config_packages_ashell,
// dbus_probe_system/session, feralos_update_count, raffi_installed,
// stasis_idle — the merged selftest rows always won).
//
// The check conditions = unchanged (the DE gates below).
package service

import "fmt"

// buildSpecialChecks registers the harness-side special checks.
func buildSpecialChecks(cfg *VerifyConfig, checks map[string]string) {
	// the niri family: oo7 = the secrets daemon (pam_oo7 + the recovery
	// wrapper + the greetd wiring)
	if isNiriFamilyDE(cfg.DesktopEnvironment) {
		checks["oo7_pam_unlock"] = fmt.Sprintf("uid=$(id -u %s); i=0; while [ $i -lt 30 ]; do test -S /run/user/$uid/oo7-pam.sock && break; sleep 1; i=$((i+1)); done; test -f /usr/lib/security/pam_oo7.so || { echo 'pam_oo7.so missing'; exit 1; }; grep -q 'auth.*pam_oo7.so' /etc/pam.d/greetd || { echo 'greetd auth line missing'; exit 1; }; grep -q 'session.*pam_oo7.so' /etc/pam.d/greetd || { echo 'greetd session line missing'; exit 1; }; grep -q 'password.*pam_oo7.so' /etc/pam.d/passwd || { echo 'passwd override missing'; exit 1; }; test -f /usr/bin/oo7-daemon && test -x /usr/bin/oo7-daemon || { echo 'oo7-daemon recovery wrapper missing/not executable'; exit 1; }; grep -q 'dinitctl --user start' /usr/bin/oo7-daemon || { echo 'recovery wrapper does not delegate to dinitctl --user start (unsupervised daemon risk)'; exit 1; }; test -f /etc/dinit.d/config/secrets.conf || { echo 'secrets.conf missing'; exit 1; }; %s test -S /run/user/$uid/oo7-pam.sock || { echo 'oo7 PAM listener socket missing'; exit 1; }; command -v python3 >/dev/null || { echo 'python3 missing (remote PAM login client needs it)'; exit 1; }; echo 'oo7 PAM static wiring OK'", cfg.InstalledUser, debugRUSTLogAssert(cfg))
		// Real-login timing: measured by the special-cased verifyLoginReadiness
		// (login_readiness.go) — a real greetd->regreet->niri-family login with
		// QMP keyboard input. This string is a placeholder (never executed as a
		// shell command; Verify intercepts it before guest.Output).
		checks["login_readiness"] = "special-case: verifyLoginReadiness"
		// session_logs: the launcher's own milestones (the /var/log policy =
		// ADR-015: the logs SURVIVE the session death — this check = why).
		// The DE diagnostic script = written in the harness pre-pass to
		// /tmp/session-logs-check.sh (verbatim heredoc — the target root shell
		// is fish and rejects inline POSIX loops/substitutions). Executed
		// inside the login_readiness gate (AFTER the login — the evidence =
		// the LIVE session, run 2026-12-05T14-56-46Z).
		checks["session_logs"] = "sh /tmp/session-logs-check.sh"
	}
	// veila_unlock_pam: the unix_chkpwd unlock chain (the fixture password)
	if cfg.DesktopEnvironment == desktopNiriWayle || cfg.DesktopEnvironment == desktopNiriAshell {
		checks["veila_unlock_pam"] = fmt.Sprintf(`fail=0
	[ "$(stat -c '%%a %%U %%G' /usr/sbin/unix_chkpwd 2>/dev/null)" = '2755 root shadow' ] || { echo 'FAIL: /usr/sbin/unix_chkpwd is not 2755 root:shadow (setgid shadow bit missing)'; fail=1; }
	if su - %s -s /bin/sh -c 'printf "%%s\0" "%s" | /usr/sbin/unix_chkpwd %s nullok'; then
		echo 'pam_unix unlock path OK (the session user validates through the setgid shadow helper)'
	else
		echo 'FAIL: the session-user password check failed (setgid/shadow path broken)'
		fail=1
	fi
	exit $fail`, cfg.InstalledUser, cfg.InstalledPassword, cfg.InstalledUser)
	}
}
