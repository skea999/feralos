# Backlog — Ideas & Roadmap

Source: `ROADMAP.md` Phases + Pipeline (double docs — `AGENTS.md#Roadmap` is source of truth, this copy is reference). Status reflects `ROADMAP.md` as of 2026-08-10 + `AGENTS.md#Roadmap` (Completed for btrfsRaid0/Standard/Server, Generator, Harness, Nix).

## Phase 1 — Installer

Build standard, hackable Go installer for Alpine with RAID + Btrfs.

| Ver | Feature | Prio | Status | Notes |
|-----|---------|------|--------|-------|
| v0.1 | Shell script installer working | P0 | Done | Legacy `internal/` reference |
| v0.2 | Go installer — btrfsStandardServer (2-disk RAID1) | P0 | Done | Dual EFI, LUKS swap, Btrfs RAID1, 21 subvolumes |
| v0.3 | Go installer — btrfsStandard (single disk) | P0 | Done | LUKS root, swapfile in @swap, 25 subvolumes |
| v0.4 | Generator (interactive + standalone) | P1 | Done | `src/utils/createConfig/` + `feralos_create_config` |
| v0.5 | Test suite: harness + debug_run | P2 | Done | QEMU harness, 14 fixtures, 22/22 checks |
| v0.6 | Nix integration | P1 | Done | `chrootPhase/features/nix.go`, subvolumes, daemon |
| v0.7 | **btrfsRaid0** (2-disk RAID0) | P0 | Done | Pure RAID0, 2 LUKS swap p2 (`swapSize/2` gated `EnableSwap`), per `AGENTS.md` Completed |
| v0.8 | **btrfsStandardUnencrypted** (VM, no LUKS) | P0 | Planned | Single disk, no encryption, swapfile |
| v0.8 | **Refining**: fix real-hardware errors (harness ignores) | P0 | Planned | QEMU-only `smartd`/`fsck` whitelisted → fix remaining |
| v1.0 | Stable installer release | P0 | Planned | Milestone |

### Phase 1 Pipeline (detailed)

| Feature | Prio | Status | Notes |
|---------|------|--------|-------|
| Go installer — btrfsStandardServer | P0 | Done | 2-disk RAID1 layout |
| Go installer — btrfsStandard | P0 | Done | Single disk, no RAID |
| Go installer — btrfsRaid0 | P0 | Done | 2-disk RAID0 (ROADMAP says Planned, AGENTS marks Completed) |
| Go installer — btrfsStandardUnencrypted | P0 | Planned | Single disk, no LUKS (VMs) |
| Essential packages (hardcoded) | P0 | Done | micro, doas, mdadm, grub, etc. |
| Dynamic rules engine | P0 | Done | `internal_rules.yaml` + `logic.go` |
| Generator (interactive) | P1 | Done | Interactive questions, guided defaults |
| Generator (standalone) | P1 | Done | Pre-configured `variables.yaml` |
| APK hooks (kernel + EFI) | P1 | Done | `hooks.go` |
| GRUB dual EFI → UKI | P1 | Done | `configurator.go` → `uki.go` (booster + signed UKI) |
| Fstab generation | P1 | Done | `fstab.go` per layout |
| Nix integration | P1 | Done | `nix.go`, subvolumes, daemon config |
| Test suite | P2 | Done | harness (QEMU) + debug_run, fixtures 14 templates |

## Phase 2 — Desktop

Install and configure niri + wayvnc.

| Ver | Feature | Prio | Status | Notes |
|-----|---------|------|--------|-------|
| v2.0 | **niri** Wayland compositor | P0 | Planned | Install + config |
| v2.1 | **wayvnc** VNC server | P0 | Planned | Install + config |

| Feature | Prio | Status | Notes |
|---------|------|--------|-------|
| niri Wayland compositor | P0 | Planned | Install + config |
| wayvnc VNC server | P0 | Planned | Install + config |

## Phase 3 — Distribution

Transform installer output into complete FeralOS distribution.

| Ver | Feature | Prio | Status | Notes |
|-----|---------|------|--------|-------|
| v3.0 | **Dinit** init system (replace OpenRC) | P0 | Planned | Service manager, parallel startup |
| v3.1 | **Custom FeralOS repository** | P0 | Planned | Alpine-style repo for FeralOS services |
| v3.2 | **Full FeralOS distribution release** | P0 | Planned | Milestone |
| — | Full desktop environment (KDE/other DEs) | P2 | Planned | Beyond niri |
| — | Server services (Web, DB, container runtimes) | P2 | Planned | Incus, etc. |

| Feature | Prio | Status | Notes |
|---------|------|--------|-------|
| Dinit init system | P0 | Planned | Replace OpenRC |
| Custom FeralOS repository | P0 | Planned | Alpine-style repo |
| Full desktop environment | P2 | Planned | KDE/other DEs |
| Server services | P2 | Planned | Web, DB, container runtimes |

## Priorities

- **P0**: Must — blocks release (layouts, core installer, Dinit, repo).
- **P1**: Should — important but not blocking (Generator, hooks, GRUB/EFI, Nix, fstab).
- **P2**: Nice — enhancements (test suite, extra DEs, server services).

## References

- `ROADMAP.md` (source — Phases, Milestones, Pipelines, Timeline)
- `AGENTS.md#Roadmap` (compressed roadmap, status Completed vs Planned)
- `CONTEXT.md#Memory-Safe Alternatives` (alternatives table)
- `ROADMAP.md`
- `CHANGELOG.md` (history)

## Declared future goals (2026-11-14 — from `docs/intent/goals.md#Future work`)

- Memory-safe aports replacement: APKBUILD-compatible, **bootstraps the distro FROM NOTHING** (self-host from zero like Chimera's cports — Alpine lacks this, as do most distros), isolated builds, LLVM max-static + per-package independent tests + CVE integration. Blocked on donations → infra + maintainers. When we own the kernel build: switch module compression to `CONFIG_MODULE_COMPRESS_ZSTD=y` + enable `CONFIG_MODULE_DECOMPRESS=y` (Alpine lts ships gzip, decompression disabled — 2026-11-15 modprobe/sig_enforce noise diagnosis; kmod userspace decompression already handles either format).
- apk ported to Go (remove one of the last critical non-memory-safe system components).
- Smart TV desktop (TV = first-class target).
- Desktop: GTK removal; cross-DE heavy-dependency elimination.
- Chroot installation like Arch Linux, documented in the wiki; standard configuration moved into aports packages.
- Security standards conformance + enterprise observability out of the box (open TODO — hardening already shipped; **2026-11-15: base security stack landed** — auditd + AIDE + fail2ban + Tracee + lynis, ADR-012; the two items below are the remaining follow-ups).
- **CrowdSec offline port** (replaces fail2ban): port engine (Alpine testing 1.8.2) + `cs-firewall-bouncer` 0.0.38 (Go, nftables via netlink, absent from Alpine) + hub baked into the package (collections linux/sshd/auditd, versions pinned; offline = hub content + symlinks shipped, CAPI/console disabled — research done 2026-11-15, ADR-012 references). Owner decision pending on timing.
- **firewalld replacement** — DONE (ADR-021): plain Alpine nftables with nested `firewall.enable`/`firewall.allowSsh`. Future follow-up: a minimal FeralOS router firewall controller (zones/NAT/forwarding) for the OpenWrt-replacement goal.
- **feralos-localed — our own locale1 provider** (owner decision 2026-11-18: Alpine's `openrc-settingsd` rejected — "copy it but do it better"; research archived in `tests/artifacts/harness/locale1-facts.md` + `locale1-parser-facts.md`). WHY: niri fetches its XKB keymap from org.freedesktop.locale1 when the niri config has no xkb block (FeralOS: empty = the dynamic path); without a provider the query errors ServiceUnknown → keymap stuck at defaults. openrc-settingsd limitations that "better" must fix: (1) NO file watching — locale/keymap read once at daemon init, external file edits need a daemon restart → our provider must inotify-watch and emit PropertiesChanged on external edits too; (2) shell-format locale file with parser traps (export prefix kills the whole parse; ${...} values stored LITERALLY, no expansion — verified v1.5.0 src/utils.c) → our provider reads systemd-format `/etc/locale.conf` instead; (3) X11-named properties are pure legacy naming — the X11Layout/Variant/Options/Model are XKB semantics, consumed fine by Wayland compositors (niri verified: reads ONLY those four, subscribes to PropertiesChanged, uses them ONLY when the niri config has no xkb block, connect is blocking-but-error-tolerant). Minimal shape (verified): bus name org.freedesktop.locale1, object /org/freedesktop/locale1, properties Locale(as)/X11Layout/X11Model/X11Variant/X11Options via org.freedesktop.DBus.Properties, methods SetLocale(as,b)/SetX11Keyboard(s,s,s,s,b,b)/SetVConsoleKeyboard, polkit actions org.freedesktop.locale1.set-locale/set-keyboard, activation file WITHOUT SystemdService key (plain dbus-daemon activation — or dinit-driven per ADR-010). Language: Rust (memory-safe). Reference to copy+improve: openrc-settingsd v1.5.0 (postmarketOS GitLab; Alpine community 1.5.0-r2 in 3.24-stable). Until it lands: niri keymap = static defaults, the WARN at every niri start is known-cosmetic.
- **log-notify integration** (security stack notifications): standalone Rust repo (spec: `artifacts/log-notify-spec.md` — log-tail → freedesktop notifications, editable per-source patterns) — WHEN the upstream repo is built, integrate into FeralOS: aports package (cargo vendored, tag-pinned), user dinit unit + wrapper (ADR-008/009), enable per-DE via rules `userServices` (niriWayle/niri first), shipped default config = the repo's (already FeralOS-shaped paths for the 5 security-stack sources).

## desktop-settings aports package — DONE (2026-12-14)
DONE: the upstream tags exist now (up to v0.28.0); packaged as `aports/src/desktop-settings` (TAG-PINNED v0.28.0: the GUI + dsctl + ashell-validate, the .desktop + the hicolor icon, the rust-toolchain file dropped) and wired into niriAshell (the internal_rules packages += desktop-settings). The stale block note below = kept for the history.
Package [skea999/desktop-settings](https://github.com/skea999/desktop-settings) (the Daemon-free Rust + iced settings GUI for ashell and Niri, GPL-3.0 — the in-development ashell settings GUI by skea999) as `src/desktop-settings` for **niriAshell only** (it replaces the settings GUI niriWayle gets from the Wayle shell).

**BLOCKED on the upstream first release tag**: the feralos-aports source-pinning policy requires TAG archives (never commit archives) and the repo has no tags yet (the HEAD at the time of writing = 866cebc53a, the workspace 0.1.0, pure-Rust: iced/wgpu, no C deps → `makedepends="cargo"` only, the bins = desktop-settings-gui / desktop-settings-cli (dsctl) / ashell-validate, all three to ship). Everything is ready to package in minutes once the tag exists: the draft APKBUILD pattern = the ashell one (cargo fetch --locked / build --frozen), the rust on v3.24 = 1.96.1 ≥ the workspace's 1.89.

## niriAshell dock — the open-apps bar (Windows-like) (2026-12-12)

The owner wants a DOCK for niriAshell: the Windows-style bar showing ALL open
applications (like the wayle `custom-windows` module — the live niri IPC
window list: count + app-id summary, click = Raffi window switcher with the
`-i 'win '` prefill). Options, to evaluate when picked up:

1. **ashell CustomModule (Text + listen_cmd)** — the wayle `custom-windows`
   shape ported to ashell: a `listen_cmd` looping on `niri msg event-stream`
   emitting the Waybar JSON (`text` = the app list, `alt` = active/idle),
   left-click = `raffi -i 'win '`. Pure config, zero new code; renders inside
   the ashell bar (not a separate dock layer).
2. **A dedicated dock layer** (a niri layer-shell surface at the bottom,
   windows-sorted, per-app icons) — needs a new aports package (a small Rust
   tool on iced/wgpu) or an upstream dock tool ported to Alpine. Heavier, the
   real Windows-like look.

Parked until the owner picks the shape; the wayle `custom-windows` module +
the ashell `custom_module.rs` (in `references/ashell`) = the reference code.

### Container GPU: guest virgl renderer with NATIVE QEMU 10.1.5 on Alpine 3.24 (dedicated branch)

**Goal**: make the in-container guest receive a WORKING virgl renderer from native Alpine QEMU 10.1.5 (alpine 3.24 userland) — no vendored QEMU 8.2, no ubuntu:24.04 stage.

**State (2026-12-14)**: the container flow ships two variants — `distro: debian` = the VENDORED ubuntu QEMU 8.2 pair (the proven 164/164, run `2026-12-13T22-52-57Z`) and `distro: alpine` = native QEMU 11.0.5/10.1.5 (161/164: the 3 render-sensitive checks red, guest niri `Error::NoDevice(DrmNode)` = the renderer creation fails on the virtio-gpu DRM node — the compositor falls back to in-guest software). TPM = unconditional everywhere; the harness-exact swtpm invocation (`--flags not-need-init,startup-clear`) makes CMD_SET_DATAFD work on every tested stack.

**Evidence collected**:
- The guest drm on the alpine spike (`+virgl +edid` with `virtio-gpu-gl-pci` + `egl-headless,gl=on`, alpine qemu 11) = the device EXPOSES virgl, yet niri still fails the renderer creation → the failure is past the feature advertisement (context/DMABUF/venus-vs-virgl capset?).
- QEMU 8.2 (vendored ubuntu pair) = the guest renderer WORKS with the same guest image and the same guest mesa (v3.24, virgl restored 26.2.4) → the guest side is fine; the HOST-side QEMU version is the variable.
- Debian native QEMU 10.1.5 in-container = the same failure → not musl, not alpine packaging: QEMU 10/11 GL-to-guest changed vs 8.2.
- The done probes: docker seccomp=unconfined, privileged, apparmor=unconfined, cap-add ALL, podman rootless + rootful — all identical; NOT the container runtime security layer.

**Starting hypotheses for the branch**:
1. QEMU 10/11 virtio-gpu-gl wants VENUS (virtio-native contexts) or a newer capset negotiation — check the QEMU 10 release notes for the virtio-gpu-gl changes vs 8.2 and whether the guest mesa (alpine 3.24, 26.2.4) needs the venus ICD (the docs mention "venus is NOT used (3.24+ guest mesa lacks virgl…)" — re-verify against the CURRENT guest mesa).
2. The egl-headless GL context creation fails silently on QEMU 10/11 in-container (the host-side GL worked in the earlier runs: no EGL errors logged) — trace with QEMU_DEBUG/egl debug env.
3. Try `virtio-gpu-gl-pci,venus=on` and the `blob`/`host_visible` resource options (the guest drm showed `-resource_blob -host_visible` — QEMU 8.2 runs the same guest WITH those features absent and still renders; the delta might be the blob-path expectations of the newer virglrenderer).

**Branch plan**: `alpine-qemu10-gpu` off develop — the alpine variant only (`distro: alpine`), one variable at a time (device model, then blob flags, then venus, then virglrenderer version), each step = one boot + the guest drm features line + niri renderer result; the goal = `niri_screenshot` green on the alpine image. The vendored debian variant stays the shipped default until this lands.

### niri 26.04 — `include optional=true` for the system drop-ins (profile.d-like)
The skel drop-in pattern (per-DE bases, the assistant key, portals) = BLOCKED on the shipped niri 25.11: `include optional=true` = verified REJECTED live on the guest ("unexpected property optional", 2026-12-14, debug_run + niri validate). The skel was carrying it (latent breakage for future users) — fixed to the required include of the always-present /usr/share/niri/base.kdl. At the niri 26.04 bump: restore the optional pattern (the skel + the assistant include) = the profile.d-like drop-ins become uninstall-safe. Pairs with alpine-qemu10-gpu (same bump window).

## Cleanup watchlist (remove when upstream fixes)
| Item | Trigger (check first) | Notes |
|------|----------------------|-------|
| **vector-initd ship** in `vector-config` r9+ | `vector-openrc` on `v3.25/community` ships `etc/init.d/vector` again (check the apk listing) | Alpine 3.25 dropped the initd (0.62 = logrotate-only, verified in the apk). We ship the proven Alpine 0.55 initd verbatim (sha512-pinned). Remove: the file + the source entry + the sha + the install block, bump pkgrel. Context: run 2026-12-21T00-21-50Z, commit d1306ea. |
| **`liblowdown-4`** compat package (aports) | Alpine rebuilds nix on 3.25 (`2.31.5-r4+` or `2.36`) against lowdown 3.2.1 (`so:liblowdown.so.5`) — check the nix apk's `depend` list | nix 2.31.5-r3 needs `so:liblowdown.so.4` = uninstallable on 3.25 (Alpine's soname-bump gap). Fix = our `liblowdown-4` package (lowdown 3.1.1 = the last so.4 release, wired into NixPackages). Remove: the aports package + the NixPackages entry. The bug report draft = `docs/ideas/alpine-nix-325-issue.md`. nix is verified working on 3.25 with it (container). |
