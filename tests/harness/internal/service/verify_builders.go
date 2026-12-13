// verify_builders.go — the SPECIAL checks that STAY harness-side (owner
// 2026-12-13: every TARGET-executed check moved to tests/selftest/
// checks.yaml — the selftest runner executes them in ONE process; what
// remains here = the flows needing the harness context):
//   - oo7_pam_unlock  = the direct PAM-chain login (verifyOO7PamUnlock,
//     python3+ctypes libpam over exec SSH; embeds the fixture password)
//   - veila_unlock_pam = the unix_chkpwd unlock chain (embeds the fixture
//     password; the runner = the Go-side special case)
//
// The check conditions = unchanged (the DE gates below).
package service

import "fmt"

// buildSpecialChecks registers the harness-side special checks.
func buildSpecialChecks(cfg *VerifyConfig, checks map[string]string) {
	// the niri family: oo7 = the secrets daemon (pam_oo7 + the recovery
	// wrapper + the greetd wiring)
	if cfg.DesktopEnvironment == desktopNiriWayle || cfg.DesktopEnvironment == desktopNiri || cfg.DesktopEnvironment == desktopNiriAshell {
		checks["oo7_pam_unlock"] = fmt.Sprintf("uid=$(id -u %s); i=0; while [ $i -lt 30 ]; do test -S /run/user/$uid/oo7-pam.sock && break; sleep 1; i=$((i+1)); done; test -f /usr/lib/security/pam_oo7.so || { echo 'pam_oo7.so missing'; exit 1; }; grep -q 'auth.*pam_oo7.so' /etc/pam.d/greetd || { echo 'greetd auth line missing'; exit 1; }; grep -q 'session.*pam_oo7.so' /etc/pam.d/greetd || { echo 'greetd session line missing'; exit 1; }; grep -q 'password.*pam_oo7.so' /etc/pam.d/passwd || { echo 'passwd override missing'; exit 1; }; test -f /usr/bin/oo7-daemon && test -x /usr/bin/oo7-daemon || { echo 'oo7-daemon recovery wrapper missing/not executable'; exit 1; }; grep -q 'dinitctl --user start' /usr/bin/oo7-daemon || { echo 'recovery wrapper does not delegate to dinitctl --user start (unsupervised daemon risk)'; exit 1; }; test -f /etc/dinit.d/config/secrets.conf || { echo 'secrets.conf missing'; exit 1; }; %s test -S /run/user/$uid/oo7-pam.sock || { echo 'oo7 PAM listener socket missing'; exit 1; }; command -v python3 >/dev/null || { echo 'python3 missing (remote PAM login client needs it)'; exit 1; }; echo 'oo7 PAM static wiring OK'", cfg.InstalledUser, debugRUSTLogAssert(cfg))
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
		// raffi_installed: launcher package + binary on PATH + the toggle
		// script (feralos-aports raffi-toggle; raffi r1 depends on it —
		// Mod+D and the Wayle bar button both toggle, they never spawn
		// raffi directly).
		checks["raffi_installed"] = "apk info -e raffi raffi-toggle && test -x /usr/bin/raffi && test -x /usr/bin/raffi-toggle && echo 'raffi + raffi-toggle installed'"
		// stasis_idle: the stasis context-aware idle manager (feralos-aports
		// 1.6.3, dependency of wayle-session) — package + supervised
		// session service stasis.user (started by the wayle-session script
		// after niri, existence-filtered). STATIC: the FeralOS system
		// config /etc/stasis/stasis.rune (veila lock + loginctl suspend)
		// and the `-c /etc/stasis/stasis.rune` startup in the
		// stasis-session wrapper (without `-c` the daemon would bootstrap a
		// ~/.config template with swaylock/systemctl — absent on FeralOS —
		// and prefer it over the system file; the ABSENCE of that user file
		// proves `-c` was honored). RUNTIME: started marker in the user
		// dinit + `stasis info` as the session user (IPC round trip against
		// the live daemon — only possible with a loaded config).
		checks["stasis_idle"] = fmt.Sprintf("apk info -e stasis >/dev/null && test -f /etc/dinit.d/user/stasis.user || { echo 'stasis package or stasis.user service missing'; exit 1; }; test -f /etc/stasis/stasis.rune || { echo '/etc/stasis/stasis.rune missing'; exit 1; }; grep -q 'command \"veila lock\"' /etc/stasis/stasis.rune || { echo 'veila lock missing from stasis config'; exit 1; }; grep -q 'loginctl suspend' /etc/stasis/stasis.rune || { echo 'loginctl suspend missing from stasis config'; exit 1; }; grep -q -- '-c /etc/stasis/stasis.rune' /etc/dinit.d/user/scripts/stasis-session || { echo 'stasis-session does not use -c /etc/stasis/stasis.rune'; exit 1; }; test ! -f /home/%s/.config/stasis/stasis.rune || { echo 'user stasis config exists (bootstrap ran?)'; exit 1; }; uid=$(id -u %s); export XDG_RUNTIME_DIR=/run/user/$uid; i=0; ok=0; while [ $i -lt 90 ]; do out=$(dinitctl --user list 2>/dev/null) || { sleep 1; i=$((i+1)); continue; }; echo \"$out\" | grep -Eq '(\\{\\+|\\[\\+).*\\] stasis\\.user( |$)' && { ok=1; break; }; sleep 1; i=$((i+1)); done; [ \"$ok\" = 1 ] || { echo 'stasis.user not running'; exit 1; }; su - %s -s /bin/sh -c 'export XDG_RUNTIME_DIR=/run/user/$(id -u); for s in $XDG_RUNTIME_DIR/wayland-*; do [ -S \"$s\" ] && export WAYLAND_DISPLAY=\"${s##*/}\"; done; stasis info >/dev/null 2>&1' && echo 'stasis idle manager OK (system config + stasis.user started + info IPC)' || { echo 'stasis info failed'; exit 1; }", cfg.InstalledUser, cfg.InstalledUser, cfg.InstalledUser)
	}
	// niriAshell-only: the Ashell bar runtime, the awww wallpaper daemon,
	// the ashell IPC socket, the satty annotator and the ashell-config
	// statics (the Settings wiring + the skel).
	if cfg.DesktopEnvironment == desktopNiriAshell {
		checks["config_packages_ashell"] = `fail=0
	apk info -e ashell-config >/dev/null 2>&1 || { echo "FAIL: ashell-config not installed"; fail=1; }
	test -f /etc/skel/.config/ashell/config.toml || { echo "FAIL: ashell skel config.toml missing"; fail=1; }
	grep -q 'lock_cmd = "veila lock"' /etc/skel/.config/ashell/config.toml || { echo "FAIL: ashell skel lock_cmd (veila) missing"; fail=1; }
	grep -q 'suspend_cmd = "loginctl suspend"' /etc/skel/.config/ashell/config.toml || { echo "FAIL: ashell skel suspend_cmd (loginctl) missing"; fail=1; }
	grep -q 'logout_cmd = "loginctl kill-user' /etc/skel/.config/ashell/config.toml || { echo "FAIL: ashell skel logout_cmd missing"; fail=1; }
	test -f /var/log/ashell-session.log || { echo "FAIL: /var/log/ashell-session.log missing (ensureSessionLogs)"; fail=1; }
	test -d /var/log/dinit/greeter || { echo "FAIL: /var/log/dinit/greeter missing (greetd-config post-install)"; fail=1; }
	[ $fail -eq 0 ] && echo 'ashell config packages OK (skel settings wiring + /var/log session logs + greeter dinit log dir)'
	exit $fail`
		// ashell_layout: the flagship module layout — BOTH the skel AND the
		// session user's home copy (fresh install = the user gets the skel
		// at user creation). Asserts the FULL 12-module layout (the
		// upstream default shows only 5 — the flagship carries all of them,
		// owner 2026-12-12), the bottom bar, the Raffi launcher button, the
		// updates check_cmd and the power wiring (shutdown/reboot NOT
		// asserted at runtime — power actions in QEMU = destructive; the
		// config keys ARE the assertion).
		checks["ashell_layout"] = fmt.Sprintf(`fail=0
	for f in /etc/skel/.config/ashell/config.toml /home/%s/.config/ashell/config.toml; do
		test -f "$f" || { echo "FAIL: $f missing"; fail=1; continue; }
		grep -q '^position = "Bottom"' "$f" || { echo "FAIL: $f position Bottom"; fail=1; }
		grep -qF 'left = ["Raffi", "Workspaces", "MediaPlayer", "Notifications", "Updates"]' "$f" || { echo "FAIL: $f left modules"; fail=1; }
		grep -qF 'center = ["WindowTitle"]' "$f" || { echo "FAIL: $f center modules"; fail=1; }
		grep -qF 'right = ["SystemInfo", "KeyboardLayout", "KeyboardSubmap", "Tray", "Privacy", "Tempo", "Settings"]' "$f" || { echo "FAIL: $f right modules"; fail=1; }
		grep -q 'name = "Raffi"' "$f" || { echo "FAIL: $f Raffi custom module"; fail=1; }
		grep -q 'check_cmd = "feralos-update --count"' "$f" || { echo "FAIL: $f updates check_cmd"; fail=1; }
		grep -q 'shutdown_cmd = "loginctl poweroff"' "$f" || { echo "FAIL: $f shutdown_cmd"; fail=1; }
		grep -q 'reboot_cmd = "feralos-reboot"' "$f" || { echo "FAIL: $f reboot_cmd"; fail=1; }
	done
	[ $fail -eq 0 ] && echo 'ashell flagship layout OK (12 modules, bottom bar, Raffi button, updates + power wiring)'
	exit $fail`, cfg.InstalledUser)
		// feralos_update_count: the ashell Updates check_cmd actually works —
		// numeric output, exit 0, run AS the session user (the update count
		// = apk upgradable; 0 = valid, the assertion = the SHAPE).
		checks["feralos_update_count"] = fmt.Sprintf("out=$(su -l %s -s /bin/sh -c 'feralos-update --count' 2>/dev/null) || { echo \"FAIL: feralos-update --count exit nonzero\"; exit 1; }; case \"$out\" in ''|*[!0-9]*) echo \"FAIL: non-numeric count: $out\"; exit 1;; esac; echo \"feralos-update --count = $out upgradable\"", cfg.InstalledUser)
		// dbus_probe_*: the LIVE ADR-010 tests (owner 2026-12-12) — the
		// standalone dbusprobe binary (cmd/dbusprobe, delivered by the
		// verify pre-pass via SKEA_DBUSPROBE) proves every COVERED
		// activation target actually works: the Peer.Ping activation, the
		// dinit supervision (the idle-exit clean stop accepted, exit≠0 =
		// FAIL), the name ownership, the unit logfile. The inventory =
		// DERIVED from feralos-dbus-audit --list (≥ 0.1.6) — no curated
		// list, no drift. AGGREGATE rows (owner choice): one per scope.
		checks["dbus_probe_system"] = `dbusprobe --scope=system`
		checks["dbus_probe_session"] = fmt.Sprintf("su -l %s -s /bin/sh -c 'dbusprobe --scope=session --user=%s'", cfg.InstalledUser, cfg.InstalledUser)
	}
}
