# Harness — Artifacts

> Canonical path docs. Pointer shim: `tests/harness/README.md`. Global: `AGENTS.md`.

## Root

All harness outputs under repo-relative `tests/artifacts/harness/` (resolved via `detectRepoRoot` in `cmd/skea_harness/main.go`, `artifactsRoot = <repo>/tests/artifacts/harness`). Created on demand; structure preserved by `.gitkeep`.

```text
tests/artifacts/harness/
├── cache/
│   ├── base-images/        # Debian genericcloud qcow2 (downloaded once)
│   ├── runner-images/      # skea-runner.qcow2 (overlay+resized 8G)
│   ├── keys/               # id_ed25519 / id_ed25519.pub (guest.EnsureKeyPair)
│   ├── web/alpine/         # cache-first Alpine mirror (cache.HTTPMirrorServer)
│   └── web/flathub/        # cache-first Flathub mirror — the flatpak cache (2026-12-12)
├── prepare/<timestamp>/    # one per prepare-runner (keep last 1)
│   ├── serial.log, qemu.log
│   ├── seed.iso, user-data, meta-data
│   └── qmp.sock
├── runs/<timestamp>/       # one per run (keep last 2, cleanOldRuns)
│   ├── install-disk-1.qcow2 [, install-disk-2.qcow2]  # 32G default (qemu.CreateDisk)
│   ├── runner-serial.log, runner-qemu.log, runner-qmp.sock
│   ├── installer.log, post-install.log, harness.log (phase log + run summary), sbctl.log, tpm-post-install.log
│   ├── target-serial.log, target-qemu.log, target-firmware.log, tser.sock, target-qmp.sock
│   ├── verify.md (markdown summary table — converted from verify.log; SSH warnings stripped, detail truncated; `| Check | Status | Source | Detail |` — Source = selftest vs harness, SKIP rows ⚪), OVMF_VARS.fd
│   ├── tpm.sock, tpm.sock.ctrl, tpm-state/, tpm.pid, tpm.log
│   ├── repo.tgz, variables.yaml, git/bash/fdisk shims
│   ├── target-serial-clevis-reboot.offset
│   ├── screens/                       # desktop screenshots (niriAshell, 2026-12-22)
│   │   ├── desktop.png                # fresh desktop + bar (screen_desktop)
│   │   ├── raffi.png                  # raffi launcher overlay open (screen_raffi)
│   │   ├── desktop_settings.png       # desktop-settings GUI window (screen_desktop_settings)
│   │   └── ursine.png                 # ursine GUI window (screen_ursine)
│   └── tests/                        # verification results (per-run)
│       ├── summary.md                # markdown table: check | status | detail
│       └── <check_name>.txt          # individual check: PASS/FAIL + detail
└── state/active.json       # runstate.Store — ActiveRun{RunID, Mode, Phase, RunDir, QMP paths, serial logs, SSH ports}
```

## Retention

- `prepare/` keeps last **1**, `runs/` keeps last **2** (`service.cleanOldRuns`). Older dirs pruned at start of next `prepare-runner` / `run`.
- `cache/` never pruned automatically — delete manually to force re-download/rebuild.

## Screens (the consultable captures)

The four `screen_*` selftest checks (`checks.yaml`, `desktopEnvironment: niriAshell`) capture the WHOLE screen with `niri msg action screenshot-screen` (the `niri_screenshot` pattern: new-file-in-Pictures poll, PNG magic check) plus a 50 KB size floor, and move the result to `/tmp/feralos-screens/<name>.png` on the target. After the checks run, the harness pulls the directory into `<runDir>/screens/` via `guest.CopyFromGuest` (best-effort — a transport failure never fails the run; a capture failure DOES fail the check). The apps (`raffi`, `desktop-settings`, `ursine`) launch detached on the live session and are killed after the shot — `pkill -f` on the absolute path (NOT `-x`: comm truncates at 15 chars, live-proven). File order in `checks.yaml` = execution order: desktop first (fresh), the app shots after. A locked session (stasis idle → veila lock) silently drops the capture — the verify boot photographs the desktop BEFORE any idle lock can arm.

## Gitignore

All outputs gitignored; only `.gitkeep` tracked:

```gitignore
# .gitignore (root)
tests/artifacts/**/*
!tests/artifacts/**/
!tests/artifacts/**/.gitkeep
tests/harness/skea-harness
*.qcow2
*.iso
feralos_installer
feralos_create_config
```

The `tests/artifacts/**` pattern covers `cache/`, `prepare/`, `runs/`, `state/` — never commit `*.qcow2`, `*.iso`, `*.log`, or `state/active.json`. See [building.md](building.md) for binary placement.

## Inspecting logs

Per-run logs listed above; `service.Logs` tails them:

```bash
# via binary
go run ./cmd/skea_harness -- logs --log installer --run-dir tests/artifacts/harness/runs/2026-08-27T10-00-00Z --lines 200
# or compiled
./skea-harness logs --log installer
./skea-harness logs --log target-serial --lines 500
./skea-harness logs --log verify
```

Log names: `installer`, `post-install`, `runner-serial`, `runner-qemu`, `target-serial`, `target-qemu`, `verify`, `harness` (`parseLogsArgs` in `cmd/skea_harness/main.go`). Without `--run-dir`, resolves latest run via `runstate`.

Raw inspect: `cat tests/artifacts/harness/runs/<ts>/installer.log`, `tail -f target-serial.log`, `cat verify.md`.

## Config marker checks

Each run produces per-check result files under `tests/`. 4 marker checks verify installer wrote config files — grep each file for `# Generated by FeralOS Installer`, `grep -c` must be > 0:

- `cmdline_marker` — `/etc/kernel/cmdline`
- `booster_marker` — `/etc/booster.yaml`
- `fstab_marker` — `/etc/fstab`
- `network_marker` — `/etc/network/interfaces`

All 4 layouts PASS 35/35 with markers enabled. Markers appended at END of each config file (single-point verification). See `tests/harness/internal/checks/` for implementation.

## Additional harness checks (post-2026-09-02, updated 2026-11-21 — selective list; the full set lives in `tests/harness/internal/service/service.go`)

| Check | What it verifies | Pass condition |
|-------|------------------|----------------|
| `trusted_users_clean` | No per-user `trusted-users` injection in nix.conf | `! grep -q "<user>" /etc/nix/nix.conf` (trust is group-based: `trusted-users = root @wheel`, NixOS default). `when: enableNix` — SKIPped on nix-less installs (run 2026-12-13T02-50-01Z: it passed by accident on a missing file) |
| `nix_trusted_wheel` | `trusted-users = root @wheel` present | `grep -q 'trusted-users = root @wheel' /etc/nix/nix.conf` (gated `enableNix`) |
| `nix_packages_missing` | Expected nix profile packages installed | Unique package-name count (`grep -oE \| sort -u \| wc -l`) >= `len(cfg.NixPackages)` (0 when fixture sets only `enableNix` — no profile packages expected). `when: enableNix`; the harness-side post-processing skips rows the selftest SKIPped (`selftestSkipped`). Post-processing strips `\r` + SSH warning, takes last line before Atoi; FAIL messages embed raw output |
| `nix_tmp_exec` | `/tmp` mounted exec | `mount \| grep ' /tmp '` has NO `noexec` (nix builds use upstream default build dir `/tmp`; old `/nix/var/nix/build/tmp` workaround removed) |
| `chmod_77_check` | No insecure chmod in installer.log | Count `chmod 777`/`chmod 1777` excluding `/nix/var/nix/build/tmp` (which SHOULD be 1777) must be 0; previous check flagged `775` false positive |
| `works_in_real_life` | No ignored errors | `installer.log` must NOT contain `[WARNING] Non-interactive mode: ignoring error and continuing.` |
| `podman_*` | Podman functional | `podman info`, `podman ps` etc. when `enablePodman=true` |
| `niri_*` | Niri desktop valid | `niri_config_valid` (validate both kdl), `niri_power_key_disabled` (disable-power-key-handling in bases + greeter config), `greetd_config` (greeter files +x), `niri_greeter` (pgrep niri), `dms_installed` (apk check — `dms-shell`/`quickshell` native apks from feralos-aports) |
| `niri_msg_version` | niri IPC version query (runtime) | `niri msg version` via discovered `niri*.sock` — rc 0 + first 2 lines as detail; sharper binary+IPC proof than `niri_ipc` (gated niri, 90s poll) |
| `niri_windows` | niri compositor state query (runtime) | `niri msg windows` rc 0 (window list may be tiny — pass on rc, head -5 detail) (gated niri, 90s poll) |
| `niri_outputs_count` | niri output count | `niri msg outputs` must show ≥1 `^Output` line — REAL on every host (QEMU skip-gate removed 2026-10-09: virtio-vga-gl + egl-headless,gl=on + guest mesa edge 26.2.4 with virgl restored renders — QEMU reports `Output "Red Hat, Inc. QEMU Monitor" (Virtual-1)` 1280x800; run 2026-10-09T18-21-04Z 86/86 zero skips) (gated niri) |
| `dms_ipc` | DMS IPC liveness (runtime) | `dms ipc call outputs status` (EMPIRICALLY VERIFIED live: answers rc 0; post bug-3 fix outputs exist — `outputs: ["Virtual-1"]`; dms answers unknown targets like `widget list` rc 0 too, so only real target/function pairs are valid proof) via `su - <user> -s /bin/sh` (dms REFUSES root), `XDG_RUNTIME_DIR` + `NIRI_SOCKET` from discovered `niri*.sock`, 60s poll, `timeout 10` (gated niri) |
| `flatpak_installed` | Flatpak apps installed | Only when `flatpakPackages` is set (per-fixture or per-rule, e.g. niriWayle → `app.drey.KeyRack`): `flatpak list \| wc -l` |
| `keyrack_flatpak` | Key Rack secrets GUI (niriWayle) | `flatpak info app.drey.KeyRack` rc 0 + user `niri-portals.conf` pins `org.freedesktop.impl.portal.Secret=oo7-portal` |
| `oo7_pam_unlock` | oo7 login auto-unlock (niriWayle) | statics (pam_oo7.so + both greetd PAM lines + passwd override + recovery wrapper + live listener socket + `python3`) + authenticated PAM login on service `greetd` + NEW "Received unlock request" line in `secrets.log` (count-delta, `enableDebug`) — full chain in `docs/guides/niriwayle.md` |
| `wayle_session_actions` | Wayle session-action seed (niriWayle) | `~/.config/wayle/config.toml` carries lock/logout commands (reboot/poweroff use Wayle defaults via feralos-power shim) + `left-click = "dropdown:dashboard"` on the power module + the power button in the bar layout `right` list (reboot command init-aware: `sudo -n /usr/bin/reboot` dinit / `loginctl reboot` OpenRC) |
| `stasis_idle` | stasis context-aware idle manager (niriWayle) | `apk info -e stasis` + `/etc/dinit.d/user/stasis.user` + FeralOS system config `/etc/stasis/stasis.rune` (contains `veila lock` + `loginctl suspend`) + `-c /etc/stasis/stasis.rune` in the stasis-session wrapper + NO `~/.config/stasis/stasis.rune` (proves the bootstrap was skipped) + `stasis.user` started marker (90s poll) + `stasis info` IPC as the session user |
| `power_polkit_rule` | wheel login1 + power-profiles rule (niri family, both inits) | `/etc/polkit-1/rules.d/49-feralos-power.rules` exists + `isInGroup` guard + covers `login1.power-off`, `login1.suspend` AND `org.freedesktop.UPower.PowerProfiles.switch-profile` (NoSessionForPID under dinit would otherwise turn every loginctl power/suspend action into an auth prompt and deny power-profile switches; written for both inits) |
| `power_profiles` | power-profiles-daemon round trip (niri family, both inits) | dbus-activation wiring (BOTH `net.hadess.PowerProfiles.service` alias + `org.freedesktop.UPower.PowerProfiles.service`, each `Exec=/usr/libexec/power-profiles-daemon` — Alpine's no-systemd patch) + `power-profiles-daemon.policy` with `org.freedesktop.UPower.PowerProfiles.switch-profile` + REAL switch as the session user (`powerprofilesctl get` → `set power-saver` → assert effect → restore; the placeholder driver still offers power-saver + balanced) |
| `veila_daemon` | Veila lock daemon via env wrapper (niriWayle) | `veilad-session` wrapper on disk + `veila.user` runs it + wrapper execs `veilad` + `veilad` process alive for the session user (90s poll) |
| `veila_unlock_pam` | Lock-screen UNLOCK path through pam_unix (niriWayle + niriAshell; feralos-aports issue #4) | `/usr/sbin/unix_chkpwd` is `2755 root:shadow` AFTER the final boot (the `set-permissions` r2 boot posture restores the setgid bit its `a-st` sweep strips; with hardening off the package is absent and the upstream mode stands) + the REAL helper protocol as the session user: `su - user` (caller uid must match the target — the helper refuses otherwise), `argv = <user> nullok`, password on stdin NUL-terminated (`printf "%s\0"` — a trailing newline becomes part of the password, pam_read_passwords splits on `\0`), rc 0 = the whole non-root veilad unlock chain works for the fixture password |
| `power_layer` / `dinit_power_helpers` / `elogind_buttons_ignored` | unified power layer wired | `feralos-power` helper + standard `/usr/bin/{reboot,poweroff,halt,shutdown,soft-reboot,systemctl}` on both inits; `acpid-config` handler; obsolete `feralos-reboot`/`dinit-config`/`zz-power`/hook absent; dinit helpers present; elogind buttons ignored (`elogind-config`) |
| `gnome_keyring` | gnome-keyring secrets service (niri) | `apk info -e gnome-keyring` + `/usr/share/dbus-1/services/org.freedesktop.secrets.service` exists + `pam_gnome_keyring` in `/etc/pam.d/greetd` (gated niri) |
| `logging_config_packages` | ADR-013 R1: logging config ownership | The 6 sinks (`messages`, `auth.log`, `daemon.log`, `kern.log`, `sudo.log`, `user-session.log`) exist and are `vector`-owned (shipped by `vector-config`'s post-install); `/etc/logrotate.d/feralos` carries the generic `/var/log/*.log` rule; the vendor `/etc/logrotate.d/fail2ban` is stubbed (no uncommented path); `/usr/lib/dinit/vector` contains no `chown`/`touch` — a service wrapper creating configuration FAILS the run |
| `btrbk_config` | btrbk 0.32 config parse gate | `btrbk -c /etc/btrbk/btrbk.conf dryrun` rc 0 as root (the old config used pre-0.32 options — run_as/compact/logdir/compare/keep_* — and btrbk refused it: ZERO snapshots ever) |
| `btrbk_snapshot` | REAL snapshot end-to-end | `btrbk snapshot` runs, a new directory appears in `/btrbk/snapshots` and `btrfs subvolume show` proves it is a snapshot (first-ever: `ROOT.20261122T0045`) |
| `config_packages_hardening` | ADR-013 hardening family (hardening-gated) | sysctl 93 (tcp_syncookies) + 94 (printk=3 3 3 3) + 98 (io_uring_disabled=1) + 99 (dmesg_restrict=1) + bridging + modprobe blacklist present; `set-permissions` initd + dinit unit both on disk |
| `dbus_audit_coverage` | ADR-010 supervision gate (dinit-gated) | parses the LAST feralos-dbus-audit REPORT summary in installer.log: `missing > 0` FAILS with the MISS/GAP lines (caught the PolicyKit1 gap — polkit-dinit never pulled); OpenRC installs exempt (vendor dbus activation) |
| `security_switches` | Every verify reports WHERE its security switches came from — and FAILS LOUD when the switches are unknown (issue #11) | HARNESS-SIDE metadata, registered conditionally on the switches, NEVER a target command: switches known (runDir or explicit flags) = pass, detail `security switches from <src>: base=... complete=... hardening=...`; no runDir + all flags false = rc-fail with the SKIPPED diagnosis (the security-stack checks are absent — the verify must not green-light a machine with none of the stack). It must never live in the checks map: every map entry is EXECUTED on the target (the bare prose died `sh: security: not found` exit 127, run 2026-12-06T23-19-30Z) |
| `secureboot_conf` | — COMMENTED OUT (owner decision 2026-12-07): Secure Boot does not work under QEMU — the feralos-secureboot firstboot best-effort cannot deliver the uefi key pair in the VM (no real efivarfs; sbctl enrollment non-fatal). Re-enable on real-hardware runs; the REAL-ASSERT design (hook conf lines + key pair on disk) is kept commented in the code — a bare cat passed on ANY file content |
| `user_dinit_no_crash` | NO crashed unit (`{X}`) in the live user dinit session (every DE with a session; server installs skip) | `dinitctl --user list` as the session user: no `{X}` line — a failed dinitctl call is itself a failure (unknown state is not proof). It caught the ashell NoCompositor crash (run 2026-12-07T01-19-26Z — ashell-session r9 wrapper fix) and drives the portal/wrapper socket work |
| `config_packages_static` | ADR-013 wave A config packages | `93-ipv4Configs.conf` (tcp_syncookies) + `bridging.conf` present, `disabledModules.conf` carries `install dccp`, `pager.sh`/`editor.sh` carry the PAGER/EDITOR defaults, `smartd.conf` carries `DEVICESCAN` — a package dropped from the rules fails the run |

**Nix build sandbox:** upstream default build dir (`/tmp`) — `/tmp` is mounted exec (no `noexec`), so the old `@nix-var-nix-build` tmp workaround (777 tmp + scoped temp dir) is gone. `trusted-users = root @wheel` is permanent (NixOS default — wheel is root-equivalent, no escalation). Nix SSL: `NIX_SSL_CERT_FILE=/etc/ssl/certs/ca-certificates.crt` prefixed to all `su - user` nix client cmds.

**Podman storage driver:** `btrfs` via `sed` on `/etc/containers/storage.conf` (keep Alpine's full config, override only `driver` line). `cgroups` service enabled alongside `podman`. `fuse-overlayfs` kept as fallback for rootless overlay. `iptables` added to package set.

**Niri + NetworkManager + wayvnc:** `regreet.toml` `reboot = ["reboot"]` / `poweroff = ["poweroff"]` (not `systemctl` — Alpine OpenRC); `xdg-user-dirs` in `standardPackages` (flatpak portal); `/lib/modules` mkdir before `apk update` in `chrootPhase/internal/packages.go`; RustDesk removed (flatpak + spawn + firewall ports) — remote desktop = wayvnc (`wayvnc-user-dinit`, user dinit, loopback 127.0.0.1:5900 default); NetworkManager replaces ifupdown (`/etc/network/interfaces` lo-only, `10-manage.conf managed=true`, plugdev/netdev groups); `/tmp` mounted exec (nosuid kept — OpenTUI/Bun `.so` extraction); `/var/tmp` created `1777` (O_TMPFILE — exempt in chmod-777 log scan); dinit conversion skips session/NM-managed services (pipewire stack, wpa_supplicant, wireguard-tools).

**Log allowlist:** `log_errors` allowRe expanded 2026-09-09 to `commitpartial|bwrap.*pivot_root|To enable access to XDG directories` (flatpak XDG portal noise, was exact `commitpartial: No such file` + `bwrap: pivot_root: Invalid argument`). Base + btrfs `BTRFS error` allowlist retained. 2026-09-28: netns QEMU early-chain noise (`mount /run/netns/netns-*: Invalid argument`, matches both bare `mount` and `umount: can't unmount` variants) via `mount /run/netns.*Invalid argument`.

**Harness result (niri+dinit fixture, run 2026-09-29T22-07-20Z):** **63/63 PASS** — `niri_*` checks, `niri_user_service` (Alpine `niri-session` → `niri` user service), `login_shell_trick` (passwd shell `/usr/libexec/feralos/login-shell` → fish symlink, not in `/etc/shells`), `turnstile_pkg` + `user_services_enabled` (turnstiled service + 8 user `boot.d` links), `dinit_user_services`, `gnome_keyring` (pkg + `org.freedesktop.secrets` service file + `pam_gnome_keyring` in greetd PAM), `dms_installed` (apk check), NM + wayvnc active; rustdesk checks removed.

**Latest runs (2026-10-25 ADR-010 R1 amendment round):** kde dinit `2026-10-25T17-19-00Z` **77/77**; cosmic dinit `17-02-52Z` **77/77**; niri dinit `17-50-09Z` **113/113**; niriWayle dinit `17-57-48Z` **109/109**; niriWayle OpenRC `18-16-31Z` **92/92** (finale) — full matrix green after the initd-name amendment (fwupd/PPD on-demand). **(earlier 2026-10-25):** cosmic-on-elogind `14-19-46Z` **77/77**; kde session-bus `03-41-55Z` **77/77**. **(2026-10-24 autologin round):** kde dinit `2026-10-24T23-35-39Z` **74/74**; cosmic dinit `23-50-51Z` **74/74**. **(2026-10-20/21 full-feature round):** niriWayle dinit `2026-10-20T23-49-44Z` **109/109**; niriWayle OpenRC `23-57-22Z` **92/92**; DE matrix — niri `23-30-11Z` **113/113**, kde `23-37-50Z` **73/73**, cosmic `23-43-40Z` **73/73**.

## Cache reuse

- `cache/base-images/<file>` keyed by URL basename; `cache.EnsureDownloaded` skips if present.
- `cache/runner-images/skea-runner.qcow2` reused unless `--force`.
- `cache/keys/id_ed25519` generated once, reused for runner+target SSH.
- `cache/web/alpine/` persists upstream Alpine APKs; `StartHTTPMirrorServer` serves it guest-side to avoid re-downloading.
- `cache/web/flathub/` (2026-12-12) — **the flatpak cache**: a second `StartHTTPMirrorServer` instance proxies `https://flathub.org/repo`; ostree objects are immutable and cached forever, the `summary` (+`summary.gz`, `/sub/*.idx`) revalidates with the same TTL rule as APKINDEX (a stale summary = pulls of deleted objects — the moor-404 shape). The installer's `SetupFlatpak` imports the official descriptor (GPG key included) then `flatpak remote-modify --url=<mirror> flathub` when the harness injected `flathubMirrorUrl` — the ~18 flagship apps + the GNOME runtime pull from the persistent cache instead of re-downloading every run. A flathub outage degrades to stale-serve, never a broken install.
