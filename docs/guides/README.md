# Guides

> `docs/guides/` holds **only user guides** — no architecture/ADR/intent. Two tracks:

## User Installer Guides (for real hardware)

- [`getting_started.md`](./getting_started.md) — **Real hardware quick start**: live USB (Alpine/Void), `setup.sh` → `feralos_installer` build, wizard (`variables.yaml`), install (<10 min), post-install checks. Entry point for end users.
- [`first_boot.md`](./first_boot.md) — **First boot post-install**: run standalone `feralos-secureboot` + `feralos-tpm` from `/opt/feralos/bin/`, enroll sbctl, bind LUKS to TPM2, rebuild UKI. QEMU harness runs these automatically; real hardware runs manually.
- [`variables.md`](./variables.md) — **Variables compilation**: full `variables.yaml` example + option tables (disks, layout, user, hostname, mirror, desktop, video, `Enable*`, `swapSize`, `extraPackages`), compilation via `logic.ApplyRules` + `internal_rules.yaml`, fixtures.
- [`standard-server-tpm-debug.md`](./standard-server-tpm-debug.md) — **Standard server + TPM known limitation**: with `enableDebug: true` the verify boot races booster's multi-device mount (~50% flaky, pending the Alpine `booster` upgrade carrying `waitForBtrfsDevicesReady`); the configuration is valid as-is once upstream ships the fix — do NOT touch the server cmdline, do NOT drop `booster.debug`/`loglevel=7` (diagnosability).

## Desktop Application Guides

- [`niriashell.md`](./niriashell.md) — **niriAshell desktop (flagship/recommended)**: niri compositor + Ashell bar + awww wallpaper + Veila lock screen + oo7 secrets; session startup, config paths, harness checks.
- [`niriwayle.md`](./niriwayle.md) — niriWayle desktop (previous flagship): niri compositor + Wayle shell (bar/notifications/OSD/wallpaper) + Veila lock screen + Raffi launcher + oo7 secrets (login auto-unlock via PAM, Key Rack GUI); session startup, PAM unlock chain, config paths, harness checks.
- [`niri.md`](./niri.md) — **Niri wayland compositor**: greetd/regreet setup, niri configs, NetworkManager (lo-only interfaces + managed=true), wayvnc remote desktop (user dinit, loopback), DMS user-dinit service, /tmp exec + /var/tmp 1777, podman integration.
- [`podman.md`](./podman.md) — **Podman rootless containers (btrfs driver)**: install, rootless config, `btrfs` storage via sed, `cgroups` service, Docker compatibility, volume management.

## Development Guides (for contributors)

- [`development.md`](./development.md) — **How to code / how things are separated**: Go conventions (snake_case files, camelCase folders), module map (`main.go` → `hostPhase`/`chrootPhase`), isolation (Entry Point, internal rule, hostPhase order), feature confinement (single-owner), logging (`shell.ExecuteCmd`), commits, build/test/harness.
- [`audit.md`](./audit.md) — **Repository Audit & History Scrub**: reusable credential-free/anonymous procedure for auditing repo history.

See also: `docs/architecture/` (deep dives), `docs/harness/` (QEMU harness full docs), `docs/INSTALLER.md` (full flow).
