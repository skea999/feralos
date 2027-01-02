package desktops

import (
	"feralos/src/utils/config"
	"feralos/src/utils/shell"
	"fmt"
	"strings"
)

// niriFamilyDE: the per-DE strings of the niri-family session desktops
// (niriWayle | niriAshell — same install flow, different shell + package
// names). Extracted 2026-12-03 so the flow lives ONCE (the golangci-lint
// dupl gate flagged the former copy-paste files as 230 duplicate lines).
type niriFamilyDE struct {
	// the DE name as internal_rules/verify know it ("niriWayle" | "niriAshell")
	label string
	// the static niri base include dir the DE config package ships
	baseInclude string
	// the DE config package (the skel config.toml + the portals + the base.kdl)
	configPkg string
	// the DE greetd package (config.toml + the greeter script — the
	// 2026-12-03 greetd split)
	greetdPkg string
	// the DE greeter script (the default_session command)
	greeterScript string
	// the /var/log session launcher log name
	sessionLog string
	// per-DE post-user hook: runs as the USER against the seeded home,
	// after the final chown sweep (nil = none)
	postUserSetup func(chroot string, user string) error
}

func setupNiriFamilySessionDE(conf *config.Config, v *niriFamilyDE) error {
	chroot := conf.Internal.ChrootDir
	u := conf.User
	// greeter groups + user dinit boot.d units live in the rules.
	deRules := conf.Internal.DesktopEnvironments[u.DesktopEnvironment]

	fmt.Printf("[INFO] Configuring %s desktop environment...\n", v.label)

	// the greetd configuration is package-shipped (ADR-013, the 2026-12-03
	// split): v.greetdPkg ow	// regreet.toml (greetd-config): static, no timezone key — regreet uses
	// the system tz. Branding: niri-base-config.

	// hide the bare upstream `niri` session from regreet (NoDisplay; the
	// local edit survives niri upgrades as .apk-new).
	if _, err := shell.ExecuteCmd(chroot, `grep -q '^NoDisplay=true' /usr/share/wayland-sessions/niri.desktop 2>/dev/null || printf 'NoDisplay=true\n' >> /usr/share/wayland-sessions/niri.desktop`); err != nil {
		return fmt.Errorf("hide bare niri session from regreet: %w", err)
	}

	// greeter provisioning = greetd-config post-install. The greeter niri
	// config stays installer-written (only variable: the layout).
	greeterNiri := fmt.Sprintf(`input {
    keyboard {
        xkb {
            layout "%s"
        }
    }
    disable-power-key-handling
}

hotkey-overlay {
    skip-at-startup
}
`, u.Keymap)
	if err := writeFile(chroot, "/var/lib/greetd/.config/niri/config.kdl", greeterNiri); err != nil {
		return fmt.Errorf("write greeter niri config: %w", err)
	}

	// login-shell trick (per-user, idempotent): passwd shell = the
	// login-shell proxy so niri-session skips its bash re-exec; re-point
	// it to fish + list in /etc/shells (pkexec requirement).
	if _, err := shell.ExecuteCmd(chroot, fmt.Sprintf("usermod -s /usr/libexec/login-shell %s", u.UserName)); err != nil {
		fmt.Printf("[WARNING] Failed to set %s shell to login-shell: %v\n", u.UserName, err)
	}
	if _, err := shell.ExecuteCmd(chroot, "ln -sf /usr/bin/fish /usr/libexec/login-shell"); err != nil {
		fmt.Printf("[WARNING] Failed to re-point login-shell to fish: %v\n", err)
	}
	if _, err := shell.ExecuteCmd(chroot, "grep -qxF '/usr/libexec/login-shell' /etc/shells || echo '/usr/libexec/login-shell' >> /etc/shells"); err != nil {
		fmt.Printf("[WARNING] Failed to list login-shell in /etc/shells: %v\n", err)
	}

	// session env via /etc/environment (pam_env). XDG_SESSION_DESKTOP stays
	// "niri": portal resolution + the xdg-su wrapper match on it.
	// XDG_CURRENT_DESKTOP = the PORTAL lever: WITHOUT it xdg-desktop-portal
	// reads NO portals conf (niri-portals.conf is keyed on this variable)
	// and falls back per interface with a WARNING each — 12× per session
	// (run 2026-12-23T00-32-57Z target). ANY value makes it read our
	// /etc/xdg-desktop-portal/niri-portals.conf, whose [preferred] resolves
	// every interface: default=gtk, ScreenCast/Screenshot=gnome (the real
	// xdg-desktop-portal-gnome backend — niri implements
	// org.gnome.Mutter.ScreenCast + org.gnome.Shell.Screenshot), Secret=oo7-portal.
	// Live-proven on the target: no-CURRENT = 12 warnings; niri,
	// niri:wlroots, niri:gnome:wlroots = 0 — the "gnome" element dropped as
	// pointless in XDG_CURRENT_DESKTOP (the portals conf selects the backend).
	//
	// XDG_DATA_DIRS = TWO-LAYER split, NO /etc/security/pam_env.conf (see
	// niri.go for the full WHY + the pam_setcred ABORT bisect). (1)
	// /etc/environment = the SHARED home-free value (system flatpak exports
	// + local + usr — greeter-safe: its dbus-daemon scans the servicedirs
	// with this env and the list can never EACCES — the old leak had the
	// PRIMARY USER's home paths, run 2026-12-24T00-42-55Z). (2) the USER's
	// home additions (~/.local/share/flatpak/exports/share +
	// ~/.nix-profile/share) enter the graphical session via the profile.d
	// snippet shipped by niri-base-config (0.4.0-r8,
	// /etc/profile.d/feralos-xdg-data-dirs.sh — /etc/profile is sourced by
	// the turnstile dinit backend before `exec dinit --user`, so user-dinit
	// services like pipewire inherit them; $HOME expansion per login user)
	// AND the compositor config environment block for niri-spawned apps.
	environmentFile := `XDG_SESSION_DESKTOP=niri
XDG_CURRENT_DESKTOP=niri:wlroots
XDG_DATA_DIRS=/var/lib/flatpak/exports/share:/usr/local/share:/usr/share
`
	if err := writeFile(chroot, "/etc/environment", environmentFile); err != nil {
		return fmt.Errorf("write /etc/environment: %w", err)
	}

	// portals: the ADMIN-path override ships in v.configPkg
	// (/etc/xdg-desktop-portal/niri-portals.conf: default=gtk, gnome
	// Screenshot/ScreenCast, Secret=oo7-portal — no gnome-keyring here, so
	// the org.freedesktop.secrets D-Bus name must be owned by oo7's
	// portal). Precedence: user > /etc > /usr/share. The vendor
	// /usr/share conf (Alpine's niri-portalsconf subpackage:
	// gnome;gtk + gnome-keyring) is shadowed for the interfaces we pin;
	// the real xdg-desktop-portal-gnome backend (FeralOS override) serves
	// ScreenCast/Screenshot via niri's org.gnome.Mutter.ScreenCast and
	// org.gnome.Shell.Screenshot; FileChooser stays on gtk (no nautilus).

	// user niri config = per-install parts only (layout + user-path
	// XDG_DATA_DIRS); the static base (environment, xwayland, the full binds
	// set; CSD/headerbars enabled - no prefer-no-csd) ships in v.configPkg
	// and merges PER-PROPERTY via the absolute include (niri >=25.11). User edits here merge per-key
	// over the base; never package-re-asserted on updates. Session
	// services are supervised by the USER dinit instance turnstile starts
	// at login — not spawned here.
	// ONE config lineage: the SKEL config (niri-base-config, shipped BEFORE
	// the adduser copy) = the entry file (the base include); the installer
	// APPENDS the per-install parts (the keymap from variables + the
	// user-path XDG_DATA_DIRS) — the skel config is never overwritten
	// (owner 2026-12-14: "voglio solo la config nella skel").
	perInstall := fmt.Sprintf(`
input {
    keyboard {
        xkb {
            rules "evdev"
            model "pc105"
            layout "%s"
        }
    }
}

environment {
    XDG_DATA_DIRS "/home/%s/.local/share/flatpak/exports/share:/var/lib/flatpak/exports/share:/usr/local/share:/usr/share:/home/%s/.nix-profile/share"
}
`, u.Keymap, u.UserName, u.UserName)
	if _, err := shell.ExecuteCmd(chroot, fmt.Sprintf("mkdir -p /home/%s/.config/niri", u.UserName)); err != nil {
		return fmt.Errorf("mkdir user niri config dir: %w", err)
	}
	if err := shell.WriteFileAppend(chroot, fmt.Sprintf("/home/%s/.config/niri/config.kdl", u.UserName), []byte(perInstall), 0o644); err != nil {
		return fmt.Errorf("append per-install niri config: %w", err)
	}
	// user dinit log files live under ~/.local/share/dinit (dinit logfile):
	// dinit does NOT mkdir the parent, so the empty dir ships in the
	// niri-base-config skel (0.4.0-r1) — busybox adduser copies empty
	// skel dirs, so EVERY user (install-time via the adduser skel copy +
	// future users) gets it; nothing to create here.
	// Ownership BEFORE the seeds below: the mkdir/writes above ran as root.
	if _, err := shell.ExecuteCmd(chroot, fmt.Sprintf("chown -R %s:%s /home/%s/.config /home/%s/.local", u.UserName, u.UserName, u.UserName, u.UserName)); err != nil {
		return fmt.Errorf("chown user config: %w", err)
	}

	// the DE session config.toml: the SKEL copy (v.configPkg) lands at
	// adduser — identical content, nothing to write here.

	// NO DMS block in this DE (niri.go seeds settings.json/plugin_settings
	// here): no dux-shell, no customPowerActionReboot, no session.json, no
	// xdg-terminals.list/mimeapps.list seeds. Apps and defaults are
	// per-install concerns for niriWayle v1.

	// Power commands use the shared feralos-power layer (ADR-026) — no
	// DE-specific wrapper/sudoers seed here.

	// gsettings INFRASTRUCTURE — FULLY package-materialized now:
	// /etc/dconf/profile/user ships in niri-base-config AND its post-install
	// compiles the (empty) system db at PACKAGE-install time — the edge/
	// flatpak install runs BEFORE the desktop setup and the flatpak
	// dconf writes need the compiled db (proof 2026-11-23T23-15-08Z:
	// Key Rack hit "unable to open file /etc/dconf/db/local" when the
	// materialization lived here). Nothing left in the installer.

	// 8. NetworkManager is the network service for the niriWayle desktop
	// (Wayle network module talks to NM): both statics ship in
	// niri-base-config — /etc/NetworkManager/conf.d/10-manage.conf
	// (managed=true) and /etc/network/interfaces reduced to loopback (it
	// OVERWRITES the eth0-dhcp file internal.setupInterfaces wrote earlier;
	// that write is dead in the niri-family flow).

	// 10. groups: the session user's groups come from the rules (DE `groups`
	// — incl. audio for /dev/snd, PipeWire); the greeter joins the DE
	// `greeterGroups` (greetd re-owns /var/lib/greetd 0750 at boot —
	// traversal needed). seat access via elogind D-Bus; render group absent
	// on Alpine.
	if _, err := shell.ExecuteCmd(chroot, fmt.Sprintf("usermod -aG %s greeter", strings.Join(deRules.GreeterGroups, ","))); err != nil {
		fmt.Printf("[WARNING] Failed to add greeter to greeterGroups: %v\n", err)
	}

	// oo7 PAM wiring (the gnome-keyring analogue): greetd `auth` stashes
	// the password, `session auto_start` (appended LAST so /run/user
	// exists) hands it to the daemon's socket listener and unlocks the
	// keyrings; a missing socket → the module execs /usr/bin/oo7-daemon =
	// OUR recovery wrapper (dinitctl --user only — never unsupervised).
	// /etc/pam.d/passwd override: a user `passwd` re-encrypts all keyrings
	// (root chpasswd resets cannot sync — universal limit).
	// first use: the daemon auto-creates an empty default keyring — any
	// password binds it, the first secret persists it encrypted.
	// the two pam_oo7 lines are ensured DETERMINISTICALLY in Go (exact-line
	// dedupe, one write — never shell appends: user directive 2026-11-28,
	// shared with niri.go since the DMS runs the same oo7 stack now).
	if err := ensureOO7PamLines(chroot); err != nil {
		fmt.Printf("[WARNING] Failed to ensure the oo7 greetd PAM lines: %v\n", err)
	}
	// /etc/pam.d/passwd ships in niri-base-config (SHARED by both niri-family
	// desktops — one owner per path; Alpine ships none).
	// Daemon log level — the INFO line "Received unlock request" is the
	// end-to-end delivery proof (the harness oo7_pam_unlock runtime check
	// greps it), but per user directive only enableDebug installs carry
	// INFO logging. Written into the ADR-008 config the secrets wrapper
	// (aports oo7-user-dinit) sources and exports before exec'ing the
	// daemon, so it survives user-dinit respawns (dinitctl setenv would
	// apply too late — boot.d starts the daemon before the session
	// scripts run). Idempotent: set in place or append.
	if err := ensureSecretsLogLevel(chroot, u.EnableDebug); err != nil {
		fmt.Printf("[WARNING] Failed to set RUST_LOG for the oo7 daemon: %v\n", err)
	}
	// veilad (both niri-family DEs run the veila lock chain): the same
	// gating — WARN in non-debug, INFO under enableDebug.
	if err := ensureVeilaLogLevel(chroot, u.EnableDebug); err != nil {
		fmt.Printf("[WARNING] Failed to set RUST_LOG for the veilad daemon: %v\n", err)
	}

	// 12. turnstiled enablement is RULES-DRIVEN: the DE `services` map
	// carries "turnstiled": "default" (internal_rules.yaml) — services.go
	// enables it on both inits (OpenRC: rc-update default, unconditional;
	// dinit: boot.d symlink resolving /lib/dinit.d first, /etc/dinit.d
	// fallback — turnstiled ships in /etc/dinit.d). Nothing desktop-specific
	// left here.

	// 13. user session services: NOTHING to enable here — boot.d is
	// self-declared by the packages (owner rule): every *-user-dinit that
	// must autostart ships its own /usr/lib/dinit.d/user/boot.d link, so
	// membership = "the package is installed" (the DE package lists
	// already decide that). Session apps (polkit-agent/wayle/veila/wayvnc)
	// are NOT in boot.d either — the session script (wayle-session, via
	// niri-session's add-wants model) starts them after niri, so the
	// greetd greeter session (greeter.sh, which never runs wayle-session)
	// never gets desktop apps.

	// 14. Final ownership sweep — seeded configs must never stay root-owned
	// (per-seed chowns cover FILES; the mkdir-created DIRECTORIES need this
	// sweep AFTER every seed).
	if _, err := shell.ExecuteCmd(chroot, fmt.Sprintf("chown -R %s:%s /home/%s/.config /home/%s/.local", u.UserName, u.UserName, u.UserName, u.UserName)); err != nil {
		return fmt.Errorf("final chown user config: %w", err)
	}

	// the /var/log session logs (the 2026-12-03 logs policy): the user-dinit
	// dir + the launcher log, owned by the primary user + logrotate.
	if err := ensureSessionLogs(chroot, u.UserName, v.sessionLog); err != nil {
		fmt.Printf("[WARNING] Failed to provision /var/log session logs: %v\n", err)
	}

	// per-DE hook, AFTER the user config is seeded and chowned: anything
	// that must run as the USER against the seeded home (niriAshell: the
	// desktop-settings theming apply — the Ashell palette to the targets
	// + the decoration layout without the minimize button).
	if v.postUserSetup != nil {
		if err := v.postUserSetup(chroot, u.UserName); err != nil {
			fmt.Printf("[WARNING] %s post-user setup: %v\n", v.label, err)
		}
	}

	fmt.Printf("[INFO] %s desktop environment configured.\n", v.label)
	return nil
}
