# niriAshell — the flagship desktop

> **Flagship since 2026-12-03** (the flagship switch from niriWayle — user
> directive). niriWayle ships as the previous flagship; nothing was removed.

## Stack

| Piece | Component | Package |
|---|---|---|
| Compositor | niri | `niri` (Alpine) |
| Bar / tray / notifications | Ashell 0.12.1 (Rust, iced_layershell, niri-native) | `ashell` (feralos-aports) |
| Wallpaper | awww-daemon (the swww successor) — the FeralOS default seeded ONCE per user home (marker `~/.config/wayle/.wallpaper-seeded`) with `--resize stretch` (= fill, matching ReGreet `fit = "Fill"`) | `awww` (Alpine) + `awww-session` |
| Lock screen | Veila (ext-session-lock; the veilad daemon supervised by `veila.user`) | `veila` + `veila-session` |
| Idle manager | stasis (`~/.config/stasis/stasis.rune`, skel-seeded: lock → niri dpms → loginctl suspend) | `stasis` |
| Secrets | oo7 (gnome-keyring replacement) + PAM login auto-unlock + Key Rack GUI (native apk since 2026-12-31) + krytis-prompter unlock dialog; turnstile session resolved to the display session by the FeralOS `elogind` override (ADR-024) | `oo7`, `oo7-pam`, `oo7-server-user-dinit`, `key-rack` (+ `key-rack-user-dinit` via the D-Bus audit), `krytis-prompter` (+ `krytis-prompter-user-dinit`), `elogind` (989 override) |
| Screensharing | ScreenCast/Screenshot via real `xdg-desktop-portal-gnome` (niri `org.gnome.Mutter.ScreenCast` + `org.gnome.Shell.Screenshot`), `default=gtk` for FileChooser — OBS/Discord work (ADR-025) | `xdg-desktop-portal-gnome` (+ `xdg-desktop-portal-gnome-user-dinit` via the D-Bus audit), `xdg-desktop-portal-gtk` |
| Settings GUI | desktop-settings (Rust + iced; the global theme apply + the ashell/niri/veila/stasis/raffi editors) | `desktop-settings` |
| Launcher | Raffi 0.26.0 + `raffi-toggle`; minimal skel config `raffi-config` (Veila lock + hibernate hidden; other actions use standard defaults) | `raffi`, `raffi-toggle`, `raffi-config` |
| Greeter | greetd + regreet on plain niri (background `fit = "Fill"`, shared `greetd-config`) | `greetd`, `greetd-regreet`, `greetd-ashell-config`, `ashell-config` |
| Session | `ashell-session` launcher (thin — the shared mechanics in `/usr/share/feralos/session-common.sh`) | `ashell-session` + `niri-user-dinit` |
| Statics | skel config.toml (zero-config ready, hot-reload), niri base include, portals | `ashell-config`, `niri-base-config` |

## Config layout (ADR-013 + the 2026-12-03 splits)

- `/etc/greetd/config.toml` + `/etc/greetd/greeter-ashell.sh` — `greetd-ashell-config` (one greetd package per DE; `greetd-config` keeps only the general regreet.toml + the greeter provisioning).
- `/etc/greetd/regreet.toml` — shared `greetd-config`: background `fit = "Fill"` (GTK ContentFit.Fill: scale to fill, may stretch aspect ratio; needs GTK >= 4.8). No `[commands]`: ReGreet's default `reboot`/`poweroff` work through `/usr/bin` wrappers + polkit greeter rule (both inits).
- `/etc/skel/.config/ashell/config.toml` — `ashell-config` (every user incl. future ones via the adduser skel copy). `[logging]`: `level = "warn"`, `target = "file"`, `directory = "/var/log/dinit/$USER"`; the installer flips `level` to `"debug"` when `enableDebug: true` (the wrapper unsets `RUST_LOG`, which would otherwise shadow the config level). Ashell self-rotates (1 day or 10 MB, keeps 7). `[settings]` carries only `lock_cmd = "veila lock"`; shutdown/reboot/suspend/logout use Ashell defaults through `feralos-power`'s standard wrappers + systemctl shim + patched elogind.
- Updates module: `[updates] check_cmd = "feralos-update --list"` — Ashell 0.12.1 expects one `package version_from -> version_to` line per upgradable APK and derives the bar count from the parsed lines. `--list` is read-only (`apk version -l '<'` on local indexes) and works as the session user; `update_cmd = "alacritty -e feralos-update"` opens the full updater terminal, where `feralos-update` calls `sudo` for privileged apk/flatpak/nix steps.
- `/etc/skel/.config/raffi/raffi.yaml` — `raffi-config`: minimal Raffi config (`lock: [veila, lock]`, hibernate hidden; suspend/reboot/shutdown/logout use defaults through `feralos-power`'s systemctl shim).
- `/usr/libexec/feralos-power` + `/usr/bin/{reboot,poweroff,halt,shutdown,soft-reboot,systemctl}` — `feralos-power` on all installs; `acpid-config` handler is the single ACPI owner; `elogind-config` silences elogind buttons/lid; patched elogind (0012) routes `loginctl` power/logout through the helper — ADR-026.
- `/usr/share/niri/base.kdl` — `niri-base-config` (the ONE static niri base; the per-user `~/.config/niri/config.kdl` includes it per-property). It sets `input { disable-power-key-handling }` (ADR-026: acpid owns the power button; niri does not send `Manager.Suspend` on `KEY_XF86PowerOff`). Launcher binds: `Mod+D` and `Mod+Space` (Super+Space on a TTY, Alt+Space in a nested window) run `/usr/bin/raffi-toggle` — the same toggle as the Ashell Raffi/Start button click.
- `/var/log/ashell-session.log` — the session launcher log (ADR-015: ALL FeralOS logs under /var/log; installer pre-created, logrotated).
- `/var/log/dinit/$USER/*.log` — the user dinit service logs; the Ashell built-in logger writes `/var/log/dinit/$USER/ashell_rCURRENT.log` (rotated timestamps + `ashell.log` for dinit stdout/stderr).

## Session startup

greetd `[initial_session]` on harness runs, regreet on real installs →
`ashell-session` → the shared session-common wait/env/start flow → the
existence-filtered units loop: `ashell.user`, `awww.user`, `veila.user`,
`polkit-agent.user`, `wayvnc.user`, `stasis.user` → `session_hold` holds the
script as the greetd session lifetime.

## Theme

The GLOBAL THEME = applied at INSTALL by desktop-settings, not by ursine
(the runtime assistant applies only what the user asks it at runtime):
after the user home is seeded, the installer runs `dsctl theming apply
--no-minimize` AS THE USER — desktop-settings reads the palette from the
Ashell config (seeded by `ashell-config` BEFORE the user) and applies it
to every desktop target (Gtk3/4/2, Qt, the decoration layout); the
minimize button is dropped from the GTK/KDE decoration layout
(owner 2026-12-21). The code = `niriFamilyDE.postUserSetup` (the per-DE
hook in niri_family.go, set only by SetupNiriAshell).

## Harness verification

`tests/fixtures/variables/btrfs_standard_niriashell.yaml` — 103 checks incl.
`wayle_wallpaper` (the DE-aware probe: `awww img` with the compositor socket
resolved), `niri_user_dinit_runtime` (the DE stack), `greeter_config` (the
split greetd packages). The reference fixture for the flagship.

## Wayle differences

No Wayle shell (no OSD/launcher/Raffi): Ashell owns bar/tray/notifications;
the wallpaper = awww (the Wayle shell ships its own wallpaper management).
Everything else = the shared niri-family infra: turnstile + per-user dinit,
pipewire via `*-user-dinit`, portals, polkit agent, wayvnc, stasis, oo7.
