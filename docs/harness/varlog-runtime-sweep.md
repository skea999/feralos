# /var/log runtime error sweep — the harvest + the allowlist analysis

> The `final_varlog_runtime_errors` selftest check (the LAST checks.yaml row
> before `final_disk_usage`). Purpose: the ONLY runtime-error evidence that
> does not depend on our own checks — every text line in `/var/log` matching
> `err|fail|don't|do not|crash|can not|can't|warn` (case-insensitive,
> binaries skipped) must be either allowlisted (benign, classified here) or
> the check FAILS and shows it.

## Reference harvest

- Run: `2026-12-17T00-15-31Z` — btrfsStandard + niriAshell + dinit, `enableDebug: false`, pinned mesa 26.3.2-r0, 165 checks (the sweep included), everything else green.
- Harvest: **39 lines**, ALL classified benign below. `messages`, `dmesg`, `kern.log`, `auth.log` = completely clean.

## The allowlist classes

| # | Log | Line(s) | Class | Why benign |
|---|-----|---------|-------|------------|
| 1 | apk.log | `libgpg-error (1.61-r0)`, `libcom_err (1.47.4-r0)` | pkg-name substring | package names containing "err" — not errors. apk.log EXCLUDED from the sweep entirely (infinitely many package names can match). |
| 2 | apk.log | `modprobe: can't change directory to '6.12.122+deb13-cloud-amd64'` | foreign kernel | apk installing kmod deps evaluated against the DEBIAN RUNNER kernel, not ours. apk.log excluded. |
| 3 | greetd-session.log | `error binding wl-display in EGL: EglExtensionNotSupported(["EGL_WL_bind_wayland_display"])` | niri EGL probe | niri probes for the EGL_WL extension, falls back cleanly; the session + wallpaper work (the render checks pass). |
| 4 | greetd-session.log | `error loading xcursor default@24: no default icon` | no "default" cursor theme | FIXED 2026-12-17, shipped: `niri-base-config` r6 now installs `/usr/share/icons/default/index.theme` (`Inherits=Adwaita` — no Alpine package ships a theme named "default") + the skel `config.kdl` carries the explicit `cursor { xcursor-theme "Adwaita"; xcursor-size 24 }` block (niri exports `XCURSOR_THEME`/`XCURSOR_SIZE` to children). Expect the line GONE from future harvests; aports `ff6d2a7`. |
| 5 | greetd-session.log | `error receiving initial properties: ServiceUnknown("org.freedesktop.locale1")` | no locale1 | locale1 is a systemd/logind service — absent on dinit BY DESIGN; locale comes from the installer keymap. |
| 6 | greetd-session.log | `output Virtual-1 running faster than expected, throttling vblanks` | QEMU virtual display | virtio-gpu reports a higher vblank rate than the mode requests; niri throttles — pure virtual-hardware noise. |
| 7 | greetd-session.log | `picking mode: Mode { ... }` (DEBUG) | pattern noise | contains no error word — matched only as part of the surrounding debug block; harmless. |
| 8 | dinit/greeter/secrets.log | `WARN oo7_daemon::capability: No process capabilities, insecure memory might get used` | greeter oo7 | the GREETER session's oo7 daemon: no keyring secrets stored there; the real user session's oo7 runs with capabilities. |
| 9 | dinit/greeter/org.freedesktop.portal.Desktop.log | `Choosing gtk.portal for org.freedesktop.impl.portal.<IFace> as a last-resort fallback` ×14 | portal fallback | per-interface portal backends absent; gtk.portal implements every interface generically. Cosmetic. |
| 10 | dinit/greeter/org.freedesktop.portal.Desktop.log | `Failed to load RealtimeKit property: ServiceUnknown (RealtimeKit1)` ×3 | no rtkit — FIXED AT SOURCE 2026-12-19 | rtkit now WIRED (aports `rtkit-dinit`, bus-named unit `org.freedesktop.RealtimeKit1`, dbus-activated on demand; `rtkit` in every desktop): the portal reads succeed → expect the lines GONE. |
| 11 | dinit/greeter/pipewire.log, pipewire-pulse.log, wireplumber.log | `RTKit error: org.freedesktop.DBus.Error.ServiceUnknown` ×9 | no rtkit — FIXED AT SOURCE 2026-12-19 | pipewire WANTED rtkit and failed (audio ran non-RT). rtkit now wired (aports `rtkit-dinit`): pipewire gets SCHED_RR on request → no audio crackles under load + expect these lines GONE. |
| 12 | dinit/greeter/wireplumber.log | `optional component 'support.logind [module: libwireplumber-module-logind]' failed to load` | logind module — FIXED AT SOURCE 2026-12-19 | Alpine splits the module into `wireplumber-logind` (auto-installed only with GDM); now in EVERY desktop list — the module loads (elogind runs on all our desktops), the GDM BT-profile hijack prevention comes free. Expect the line GONE. |
| 13 | dinit/greeter/wireplumber.log | `Failed to create BLE MIDI server (bluez-midi.lua)` + `can't create node: No such file or directory` + `failed to create node from factory 'spa-node-factory'` (one root cause) | missing pipewire-spa-bluez — FIXED AT SOURCE 2026-12-19 | Alpine splits the BlueZ5 SPA plugin into the opt-in `pipewire-spa-bluez` subpackage (NO install_if — never auto-installed even with bluez present). Measured live: `/usr/lib/spa-0.2/` carried no `bluez5` dir and wireplumber logged "BlueZ SPA plugin is missing or broken" before the failed node creation. Added to EVERY desktop — consequence beyond the noise: BT audio (A2DP/HFP) was NOT functional before. The plugin present + no adapter in QEMU = server creates and idles, zero lines expected. |
| 14 | dinit/greeter/wireplumber.log | `can't create node: No such file or directory` + `failed to create node from factory 'spa-node-factory'` | greeter audio sink | the GREETER session has no audio device opened (no seat/audio grant for the greeter user); pipewire/wireplumber work for the real user. |
| 15 | dinit/greeter/wireplumber.log | `ERROR DmaBufAllocator dma_buf_allocator.cpp:119 Could not open any dma-buf provider` | libcamera vs virtio-gpu — QEMU-only (ACCEPTED) | libcamera v0.7.1 (present in `/usr/lib/spa-0.2/libcamera`) starts its camera monitor and probes a dmabuf provider; the virtual GPU cannot export dmabuf. Perms verified fine (`renderD128` = 666, sessions in `video`). On real GPUs this disappears. |
| 16 | dinit/dbus.log | `dinitctl: cannot start/restart/wake service, shutdown is in progress.` | shutdown race | a service fired during the session teardown at the verify boundary; benign one-off per boot. |
| 17 | dinit/incusd.log | `AppArmor support has been disabled because of lack of kernel support` ×4 | fixture-gated | the nodebug probe has `enableBaseSecurity: false` — AppArmor not configured → incusd's probe honestly reports it. RE-CHECK on a security-stack run (the `lsm=` UKI cmdline when baseSecurity=true) before calling it clean. |
| 18 | dinit/org.freedesktop.fwupd.log | `Failed to instantiate TCTI` (tss2) + `failed to add device ata3...` | QEMU artifacts | the fixture boots without TPM (swtpm passed but unused) and disks are virtio (no SATA target) — fwupd's tpm2 plugin and ATA probe fail into their fallbacks. |
| 19 | dinit/org.freedesktop.Avahi.log | `No NSS support for mDNS` + `avahi_server_add_address() failed: Bad state` | QEMU + advisory | nss-mdns not shipped (advisory only); the Bad state = the QEMU interface reconfig race on boot. |
| 20 | user-session.log (ashell/wgpu) | `VK_EXT_physical_device_drm` missing, wgpu GL re-init, `enumerate_adapters: Initialization failed`, `i18n: language it-IT is not supported`, `No temperature sensor found for Cpu` | QEMU virtio-gpu + cosmetic | Vulkan probe falls back to GL on virtio-gpu; the temperature sensor does not exist in QEMU; the it-IT locale line = ashell's i18n table lacks it-IT (upstream cosmetic). |
| 21 | dinit/daemon.log | `Cannot change IRQ 25/32 affinity: Operation not permitted` | QEMU | irqbalance vs the QEMU interrupt layout — no-op in the VM. |
| 22 | dinit/log-notify-grant.log, ca.desrt.dconf.log, org.freedesktop.Flatpak.log, org.gnome.Epiphany.*, org.gnome.Snapshot.log | assorted launch/teardown warnings of the user-session daemons | session lifecycle | same families as the greeter session (portal fallbacks, GLib-GIO teardown noise); snapshot = the largest single file (16 hits, upstream). |
| 23 | dinit/skea999/niri.log | `error inhibiting power key: org.freedesktop.DBus.Error.AccessDenied` | polkit subject resolution — FIXED AT SOURCE 2026-12-19 | the session processes carry NO kernel loginuid (turnstiled spawns them outside the PAM chain, measured -1) → polkit cannot bind niri to the active seat session → `allow_any=no` denies the call despite `allow_active=yes`. `niri-base-config` r7 ships `/etc/polkit-1/rules.d/50-feralos-login-inhibit.rules` (inhibit-* = self-scoped revocable locks, no system-changing capability). Expect the line GONE. |
| 24 | dinit/greeter/org.freedesktop.portal.Documents.log | `GLib-GIO-WARNING: Error releasing name org.freedesktop.portal.Documents: La connessione è chiusa` | session teardown ordering | xdg-document-portal (the flatpak FUSE doc bridge — used only by sandboxed apps) exits while its session bus is ALREADY gone (the greeter session is torn down right after login), so the exit-path name release fails. One line per session end, no functional impact; not config-controllable (GLib exit-path emission). |
| 25 | dmesg | ~27 ACPI `Interrupt link LNKx configured for IRQ` lines | pattern-substring noise | "intERRupt" contains "err" — these are INFORMATIONAL ACPI interrupt-routing lines. Pure regex-substring false positives. |
| 26 | dinit.log | earlyoom banner mirror, incusd AppArmor mirror, `dinitctl: cannot start... shutdown is in progress` ×3, `USER-OPEN DENIED: /var/log/fail2ban.log` | aggregate boot/shutdown log | dinit.log mirrors service stdout at boot+teardown — duplicates of already-classified classes; USER-OPEN DENIED = the log-notify grant system correctly refusing an unregistered opener (it WORKING, not failing). |
| 27 | feralos-dbus-audit.log | `--- Session overrides (user: root) ---` | audit's own output | the dbus-audit's own section header matching the sweep pattern — advisory tool output, by definition. |
| 28 | wireplumber (both sessions) | `upower.c:54: Failed to get percentage properties` | no UPower — FIXED AT SOURCE 2026-12-19 | the bluez5 SPA's battery-percentage integration asks org.freedesktop.UPower — UPower added to EVERY desktop AND boot-enabled the ADR-010 R1 ROW-2 way: `upower-dinit` r6 ships OUR OWN OpenRC initd (`/etc/init.d/upower`, Alpine has none) so the unit carries the INITD NAME `upower` and the services-map key = `upower` drives BOTH inits (rc-update + boot.d); the D-Bus override aliases org.freedesktop.UPower onto it (the bluetooth pattern). WHY boot-enabled at all: the SPA queries at wireplumber START with NO_AUTO_START — on-demand never runs then (measured live). BT device battery % works; SPA-BLUEZ ITSELF LOADS (the BLE MIDI trio is gone since `5438607`). |
| 29 | dinit/skea999/awww.log | `failed to open cache dir at ~/.cache/awww: No such file or directory` ×2 | upstream first-run order — FIXED AT SOURCE 2026-12-20 | awww-daemon READS its cache at startup (to restore the last wallpaper) but only CREATES the dir at the first `awww img` — on a fresh user home the read lands first (LGFae/awww read-before-create order; verified we do NOT package awww — Alpine community, Hoang Nguyen — and our wrapper never touched its paths). `awww-session` r4 pre-creates the dir before the daemon. Expect the lines GONE. |
| 30 | dinit/skea999/log-notify.log | `cannot open dropped log /var/log/log-notify.log: Permission denied; using stderr` | upstream default path — FIXED AT SOURCE 2026-12-20 | the dropped-event log's compiled default = the SYSTEM path `/var/log/log-notify.log`, but the daemon = user-session (never root) → EACCES → stderr fallback (dinit-captured, no functional loss). `log-notify` 0.2.8 (upstream 028917e): the default resolves like the queue (`$XDG_STATE_HOME` → `$HOME/.local/state`, `/var/log` = last resort for system deployments) + the state dirs are created on first run. Expect the line GONE. |

## Exclusions baked into the check

- `/var/log/apk.log` — EXCLUDED from the sweep entirely (`--exclude=apk.log`; package names can contain `err`/`fail` arbitrarily).
- `-I` — binary logs skipped.
- 50-line cap on the reported hits.

## The failure contract

The check FAILS (exit 1) when a line matches the pattern, is not in the
allowlist, and is not in an excluded file. Any NEW runtime error class
appearing in `/var/log` on any install = the harness goes red with the
exact lines. When a benign class turns out to matter, remove its row from
the allowlist + the table above.
