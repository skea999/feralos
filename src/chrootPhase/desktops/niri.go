package desktops

import (
	"feralos/src/utils/config"
	"feralos/src/utils/shell"
	"fmt"
	"strings"
)

// SetupNiri configures the niri desktop environment:
// greetd (greeter), regreet, niri configs (greeter + user), session startup
// through turnstile + Alpine's unmodified niri-session (user dinit service),
// DMS (native apk, spawned by the niri session), PipeWire audio, and the
// polkit agent.
//
// Real hardware only — the VirtualBox/Hyper-V software-rendering workarounds
// (LIBGL_ALWAYS_SOFTWARE, QT_QUICK_BACKEND=software, WLR_NO_HARDWARE_CURSORS,
// eglfilter, fixed custom-mode spawns) are intentionally absent. Reference:
// references/niri-alpine/niri-real-hardware.md + installer-gaps.md.
//
// DMS = the feralos-aports native package (musl, no nix). Spawned by the
// niri session (needs WAYLAND_DISPLAY + seat) — an OpenRC service hung
// boot and duplicated the shell, so none exists.
func SetupNiri(conf *config.Config) error {
	chroot := conf.Internal.ChrootDir
	u := conf.User
	// DE rules block (internal_rules desktopEnvironments.niri): greeter
	// groups + user dinit boot.d infrastructure units live there.
	deRules := conf.Internal.DesktopEnvironments[u.DesktopEnvironment]

	fmt.Println("[INFO] Configuring niri desktop environment...")

	// the greetd configuration is package-shipped (ADR-013, the 2026-12-03
	// split): greetd-dux-config owns config.toml + greeter-niri.sh for the
	// niri DE; greetd-config keeps the general bits (regreet.toml + the
	// greeter provisioning post-install).

	// regreet.toml (greetd-config): ONE shared static file, no timezone
	// key — regreet uses the system tz. Branding + greeter provisioning:
	// niri-base-config / greetd-config post-install.

	// greeter niri config stays installer-written (only variable: the
	// layout; per-home config, not /etc/xdg — overlay off at login).
	greeterNiri := fmt.Sprintf(`input {
    keyboard {
        xkb {
            layout "%s"
        }
    }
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
	// the shipped ash symlink to fish ("applet not found" otherwise) +
	// list in /etc/shells (pkexec RC=127 without it).
	if _, err := shell.ExecuteCmd(chroot, fmt.Sprintf("usermod -s /usr/libexec/login-shell %s", u.UserName)); err != nil {
		fmt.Printf("[WARNING] Failed to set %s shell to login-shell: %v\n", u.UserName, err)
	}
	if _, err := shell.ExecuteCmd(chroot, "ln -sf /usr/bin/fish /usr/libexec/login-shell"); err != nil {
		fmt.Printf("[WARNING] Failed to re-point login-shell to fish: %v\n", err)
	}
	if _, err := shell.ExecuteCmd(chroot, "grep -qxF '/usr/libexec/login-shell' /etc/shells || echo '/usr/libexec/login-shell' >> /etc/shells"); err != nil {
		fmt.Printf("[WARNING] Failed to list login-shell in /etc/shells: %v\n", err)
	}

	// session: upstream /usr/bin/niri-session unmodified (login-shell proxy
	// skips its bash re-exec; turnstile starts the user dinit, `dinitctl
	// --user start niri` starts the compositor). Session env via
	// /etc/environment (pam_env). XDG_CURRENT_DESKTOP = the PORTAL lever:
	// without it xdg-desktop-portal reads NO portals conf and falls back
	// per interface with a WARNING each (12× per session); ANY value makes
	// it read our niri-portals.conf, which resolves everything (live-proven
	// on the 2026-12-23T00-32-57Z target: no-CURRENT = 12, any value = 0).
	// niri:wlroots = the honest minimal pair (the wlr portal stays
	// available for Screenshot/ScreenCast; no fake "gnome" identity).
	//
	// XDG_DATA_DIRS = TWO-LAYER split, NO /etc/security/pam_env.conf:
	// (1) /etc/environment carries the SHARED, home-free value (system
	// flatpak exports + local + usr — the greeter session needs exactly
	// this: its dbus-daemon scans the servicedirs with the pam_env env,
	// and the home-free list can never EACCES — the old leak had the
	// PRIMARY USER's home paths here, run 2026-12-24T00-42-55Z inotify
	// EACCES + isolation leak). (2) the USER's home additions
	// (~/.local/share/flatpak/exports/share + ~/.nix-profile/share) enter
	// the graphical session through TWO mechanisms: the profile.d snippet
	// below (writeSessionXDGProfile) expands $HOME for the target user
	// when the turnstile dinit backend sources /etc/profile before
	// `exec dinit --user` — so every user-dinit service started at login
	// (pipewire, portals) sees them — AND the compositor config environment
	// block below for niri-spawned apps. The compositor env ALONE is not
	// enough: niri-session only imports the greetd login env into dinit,
	// and pipewire is already started at user-dinit boot (the reason
	// `user_session_env` failed after the two-layer split removed the
	// hardcoded primary-user path from /etc/environment). $HOME expansion
	// keeps the greeter safe: at most /home/greeter/... (nonexistent) is
	// appended for it, never the primary user's home.
	//
	// NEVER create /etc/security/pam_env.conf: Alpine base-auth = `auth
	// required pam_env.so`, and with that file PRESENT the greeter's
	// pam_setcred returns PAM_ABORT at first boot → greetd "restarting too
	// quickly" → NO session at all (harness run 2026-12-25T00-30-11Z,
	// 7/10; root-caused by boot bisect on the debug_run target
	// 2026-12-25: file present = abort ×4, file absent = clean boot, same
	// content targeting another user, same limits).
	environmentFile := `XDG_SESSION_DESKTOP=niri
XDG_CURRENT_DESKTOP=niri:wlroots
XDG_DATA_DIRS=/var/lib/flatpak/exports/share:/usr/local/share:/usr/share
`
	if err := writeFile(chroot, "/etc/environment", environmentFile); err != nil {
		return fmt.Errorf("write /etc/environment: %w", err)
	}
	if err := writeSessionXDGProfile(chroot); err != nil {
		return err
	}

	// portals: NO per-user conf anymore — the ADMIN-path conf ships in
	// niri-base-config (0.4.0-r2, /etc/xdg-desktop-portal/niri-portals.conf,
	// SHARED by both niri-family desktops: default=gtk, wlr owns
	// Screenshot/ScreenCast, Secret=oo7-portal). One owner per path (the
	// smoke CI installs every apk into ONE accumulated root); the old
	// per-variant Secret pin problem is gone (both DEs run oo7 now).

	// 8. niri config for the real user — keymap, wayland env, XWayland.
	// Session services live in the user dinit instance started by turnstile
	// at login; RustDesk removed — remote desktop = wayvnc (user dinit
	// service, round 37/43).
	// DMS static base (prefer-no-csd, environment minus the per-install
	// XDG_DATA_DIRS, xwayland-satellite, the xdg-user-dirs spawn) ships in
	// dux-config (/usr/share/dux/niri/base.kdl) and merges PER-PROPERTY
	// (niri >=25.11 include). The fragment below = the per-install parts
	// ONLY (input keymap + the user-path XDG_DATA_DIRS) + the per-version
	// DMS fragments (`dms setup` generates them per user — relative
	// includes, NOT static, NOT package content).
	// 8. niri config for the real user — keymap, wayland env, XWayland,
	// and the per-version DMS fragments (dms/*.kdl — GENERATED per user by
	// `dms setup` via su, see below). The DMS static base
	// (/usr/share/dux/niri/base.kdl) ships in dux-config and merges
	// PER-PROPERTY via the absolute include. Session services live in the
	// user dinit instance started by turnstile at login.
	userNiri := fmt.Sprintf(`// FeralOS niri (DMS) — your niri config (installer-written, user-editable).
	// The STATIC base ships in dux-config and merges PER-PROPERTY (niri >=25.11):
	//     include "/usr/share/dux/niri/base.kdl"
	// it carries prefer-no-csd, the session env (Qt/Electron/SDL/Clutter/Java/
	// Winit overrides), xwayland-satellite and the xdg-user-dirs spawn — user
	// edits here NEVER re-assert package keys. Only the PER-INSTALL parts live
	// in THIS file: keymap layout, user-path XDG_DATA_DIRS and the per-user
	// DMS fragment includes (dms setup generates ~/.config/niri/dms/*.kdl).
	include "/usr/share/dux/niri/base.kdl"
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
	// NOTE: no hotkey-overlay skip-at-startup — the "Important Hotkeys"
	// overlay is wanted (user request); the base documents it too.
	include "dms/binds.kdl"
	include "dms/layout.kdl"
	include "dms/colors.kdl"
`, u.Keymap, u.UserName, u.UserName)
	if _, err := shell.ExecuteCmd(chroot, fmt.Sprintf("mkdir -p /home/%s/.config/niri", u.UserName)); err != nil {
		return fmt.Errorf("mkdir user niri config dir: %w", err)
	}
	if err := writeFile(chroot, fmt.Sprintf("/home/%s/.config/niri/config.kdl", u.UserName), userNiri); err != nil {
		return fmt.Errorf("write user niri config: %w", err)
	}
	// user dinit log files live under ~/.local/share/dinit (dinit logfile):
	// dinit does NOT mkdir the parent, so the empty dir ships in the
	// niri-base-config skel (0.4.0-r1) — busybox adduser copies empty
	// skel dirs, so EVERY user (install-time via the adduser skel copy +
	// future users) gets it; nothing to create here.
	// Ownership BEFORE dms setup: the mkdir/writes above ran as root —
	// without this, `dms setup` (su <user>) cannot create
	// .config/niri/dms/ and every fragment setup fails (run 2026-09-26).
	if _, err := shell.ExecuteCmd(chroot, fmt.Sprintf("chown -R %s:%s /home/%s/.config /home/%s/.local", u.UserName, u.UserName, u.UserName, u.UserName)); err != nil {
		return fmt.Errorf("chown user config: %w", err)
	}
	// dms fragments (binds/layout/colors) must exist before niri validates
	// the includes — pre-create with the packaged CLI (chroot, root is fine:
	// fragments land in the invoking user's config only via su; use su).
	for _, setup := range []string{"binds", "layout", "colors"} {
		if _, err := shell.ExecuteCmd(chroot, fmt.Sprintf("su - %s -c 'dms setup %s'", u.UserName, setup)); err != nil {
			fmt.Printf("[WARNING] dms setup %s failed: %v\n", setup, err)
		}
	}
	// DMS theme seed: green (Settings → Theme & Colors → Generic grid), bar
	// on TOP. settings.json does not exist until DMS's first launch —
	// writing it pre-seeds the keys DMS loads and merges on startup. Bar
	// position uses the v1→v2 MIGRATION path (configVersion 1): DMS builds
	// the FULL default barConfigs itself — seeding a partial barConfigs
	// would replace the whole default array (raw assignment, no deep merge)
	// and break the bar, and duplicating the full default would drift with
	// DMS versions. dankBarLeftWidgets swaps the focused-window widget for
	// running apps; dankBarRightWidgets pins the right section + appends the
	// dmsWindowButtons plugin (Windows-style maximize/fullscreen/close for
	// the focused window — system-wide plugin under
	// /etc/xdg/quickshell/dms-plugins, package dux-window-buttons).
	// The DMS seed files ship in dux-config 0.3.2 via /etc/skel
	// (settings.json with the dinit reboot command baked — zz-power ships
	// unconditionally in feralos-reboot so the command is correct under
	// both inits —, plugin_settings.json enabling dmsWindowButtons,
	// session.json dark mode). Copied at adduser for the install-time
	// user and inherited by future users. Nothing to write here.
	// default apps: GLOBAL since dux-config 0.3.0 (/etc/xdg/mimeapps.list +
	// /etc/xdg/xdg-terminals.list — every user inherits; the DMS Default
	// Apps tab reads/writes the USER files on first change). Nothing to
	// seed. Desktop IDs verified against Alpine.
	// no theme seeds: dms-theme-sync owns theming (it propagates to GTK/Qt/
	// KDE/Flatpak — manual seeds conflict). dconf: fully package-
	// materialized (profile + compiled db in niri-base-config post-install
	// — the edge/flatpak install runs BEFORE the desktop setup and the
	// dconf writes need the compiled db). mimeapps/terminals: /etc/xdg
	// globals in dux-config. Nothing to seed here.
	// strip `background-effect { xray false }`: a niri node newer than the
	// Alpine 3.24 niri — it breaks the whole include (blur unsupported here
	// anyway).
	layoutKdl := fmt.Sprintf("/home/%s/.config/niri/dms/layout.kdl", u.UserName)
	awk := `awk '/background-effect[[:space:]]*\{/{skip=1; next} skip{ if (/\}/) skip=0; next } {print}'`
	if _, err := shell.ExecuteCmd(chroot, fmt.Sprintf("%s '%s' > '%s.tmp' && mv '%s.tmp' '%s'", awk, layoutKdl, layoutKdl, layoutKdl, layoutKdl)); err != nil {
		fmt.Printf("[WARNING] failed to strip background-effect from layout.kdl: %v\n", err)
	}

	// 7. NetworkManager is the network service (the DMS widget talks to NM,
	// rounds 30/44 — DMS network/VPN UI needs the NM backend): both statics
	// ship in niri-base-config — /etc/NetworkManager/conf.d/10-manage.conf
	// (managed=true) and /etc/network/interfaces reduced to loopback (it
	// OVERWRITES the eth0-dhcp file internal.setupInterfaces wrote earlier;
	// that write is dead in the niri-family flow).

	// 8. CUPS printer admin: SystemGroup stays at the Alpine default
	// (lpadmin, in cups-files.conf) — the session user is added to the
	// lpadmin group instead of widening CUPS admin to all of wheel
	// (round 24: without membership, CUPS answers 403 on CUPS-Get-Devices).

	// 10. groups: the session user's groups come from the rules (DE `groups`
	// — incl. audio for /dev/snd, PipeWire); the greeter joins the DE
	// `greeterGroups` (greetd re-owns /var/lib/greetd 0750 at boot —
	// traversal needed). seat access via elogind D-Bus; render group absent
	// on Alpine.
	if _, err := shell.ExecuteCmd(chroot, fmt.Sprintf("usermod -aG %s greeter", strings.Join(deRules.GreeterGroups, ","))); err != nil {
		fmt.Printf("[WARNING] Failed to add greeter to greeterGroups: %v\n", err)
	}

	// 11. oo7 secrets (gnome-keyring + seahorse REMOVED from the DE list —
	// same stack as niriWayle): the login keyrings unlock with the login
	// password when the greetd PAM session opens. The two pam_oo7 lines
	// are ensured DETERMINISTICALLY in Go (exact-line dedupe, one write —
	// never shell appends: user directive 2026-11-28). /etc/pam.d/passwd
	// (re-sync on password change) ships in niri-base-config; the secrets
	// daemon = oo7-server-user-dinit (boot.d self-declaration + the
	// dbus-services override, both shipped by that package).
	if err := ensureOO7PamLines(chroot); err != nil {
		fmt.Printf("[WARNING] Failed to ensure the oo7 greetd PAM lines: %v\n", err)
	}
	// Daemon log level: the INFO delivery line the harness runtime proof
	// greps (shared helper — same semantics as niriWayle).
	if err := ensureSecretsLogLevel(chroot, u.EnableDebug); err != nil {
		fmt.Printf("[WARNING] Failed to set RUST_LOG for the oo7 daemon: %v\n", err)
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
	// already decide that). Session apps (polkit-agent/dms/wayvnc) are
	// NOT in boot.d either — upstream "add-wants niri.service" model:
	// niri-session starts them after niri (aports niri-user-dinit), so
	// the greetd greeter session (greeter.sh, which never runs
	// niri-session) never gets desktop apps.

	// 14. Final ownership sweep — user-reported: seeded configs were
	// root-owned in places. The per-seed chowns cover the FILES, but the
	// DIRECTORIES created by the seeds' mkdir run as root (the general
	// chown -R at step 13 runs BEFORE the seeds), leaving e.g.
	// ~/.config/DankMaterialShell, ~/.config/gtk-4.0 and
	// ~/.local/state/DankMaterialShell root-owned → DMS (user) could not
	// create/save files there. Sweep AFTER every seed.
	if _, err := shell.ExecuteCmd(chroot, fmt.Sprintf("chown -R %s:%s /home/%s/.config /home/%s/.local", u.UserName, u.UserName, u.UserName, u.UserName)); err != nil {
		return fmt.Errorf("final chown user config: %w", err)
	}

	// /var/log session logs (the 2026-12-03 logs policy): the user-dinit
	// dir (the niri DE has no launcher script log).
	if err := ensureSessionLogs(chroot, u.UserName, ""); err != nil {
		fmt.Printf("[WARNING] Failed to provision /var/log session logs: %v\n", err)
	}
	fmt.Println("[INFO] niri desktop environment configured.")
	return nil
}

// sessionXDGProfile: per-user XDG_DATA_DIRS tails for the session env.
// Sourced by /etc/profile — login shells AND the turnstile dinit backend
// (upstream backend/dinit sources /etc/profile before `exec dinit --user`),
// so the user-dinit services started at login (pipewire, portals) inherit
// the user's flatpak exports + nix profile. $HOME expands to the login
// user's home: /etc/environment stays home-free, the greeter gets only its
// own (nonexistent) paths appended, never the primary user's.
const sessionXDGProfile = `# FeralOS: per-user XDG_DATA_DIRS tails (flatpak exports + nix profile).
: "${XDG_DATA_DIRS:=/usr/local/share:/usr/share}"
case ":$XDG_DATA_DIRS:" in
  *":$HOME/.local/share/flatpak/exports/share:"*) ;;
  *) XDG_DATA_DIRS="$HOME/.local/share/flatpak/exports/share:$XDG_DATA_DIRS" ;;
esac
case ":$XDG_DATA_DIRS:" in
  *":$HOME/.nix-profile/share:"*) ;;
  *) XDG_DATA_DIRS="$HOME/.nix-profile/share:$XDG_DATA_DIRS" ;;
esac
export XDG_DATA_DIRS`

// writeSessionXDGProfile installs the sessionXDGProfile snippet.
func writeSessionXDGProfile(chroot string) error {
	if err := writeFile(chroot, "/etc/profile.d/feralos-xdg-data-dirs.sh", sessionXDGProfile); err != nil {
		return fmt.Errorf("write session XDG profile snippet: %w", err)
	}
	return nil
}

// writeFile writes a file inside the chroot (logged direct write — logging
// rule amendment P2-5: the escaped `echo '<content>' > path` pattern is gone;
// the log carries path + size, never the content). The trailing newline
// reproduces the old `echo` byte-for-byte. Files needing another mode are
// chmod'ed by the caller right after (unchanged behavior).
func writeFile(chroot, path, content string) error {
	return shell.WriteFile(chroot, path, []byte(content+"\n"), 0644)
}
