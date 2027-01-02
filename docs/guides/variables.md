# Variables Reference

> **User guide** — compilation of `variables.yaml`. Template: `src/variables/variables.yaml`. Fixtures (30, full `variables.yaml` template mirror): `tests/fixtures/variables/` (see `tests/fixtures/variables/README.md`). Processed by `utils/logic.ApplyRules` + `internal_rules.yaml`.

Full example (current template):

```yaml
variables:
  unattended: true
  ignoreErrors: false               # true = log errors and continue (harness mode); false = abort on first error
  enableDebug: false
  enableSerialConsole: false        # test-only: console=ttyS0,115200 for harness boot watch + LUKS unlock
  enableDinit: true                 # true = dinit init system, false = OpenRC
  diskLayout: "btrfsStandard"       # Options: btrfsStandardServer, btrfsStandard, btrfsRaid0, btrfsUnencrypted
  disks:
    - "/dev/sda"
  userName: "skea999"
  password: "Alpine.1"
  luksPassword: "Alpine.1"
  hostname: "skea-server"
  timezone: "Europe/Rome"
  locale: "it"
  keymap: "it"
  mirror: "https://dl-cdn.alpinelinux.org/alpine"
  arch: "x86_64"                    # x86_64 only (FeralOS custom repo is x86_64)
  branch: "v3.25"
  desktopEnvironment: "niriAshell"  # none | kde | niri | niriWayle | niriAshell | cosmic (niriAshell = flagship/recommended)
  videoDriver: "virtio"             # none | amdgpu | nvidia | intel | virtio (QEMU: mesa-dri-gallium + mesa-vulkan-virtio; adds the virtio/QEMU modules)
  dns:                              # ADR-023: DNS mode
    encrypted: true                 # dnscrypt-proxy (DoH/DNSCrypt via 127.0.0.1:53), default true
    nameservers: []                 # ONLY when encrypted: false (required; IPv4/IPv6 addresses)
  defaultNetworkInterface: "eth0"
  sshAuthorizedKey: ""
  enableSecureboot: false
  enableTPM: false
  firewall:
    enable: true                    # ADR-021: nftables host firewall (default true)
    allowSsh: false                 # add TCP/22 accept when firewall enabled (default false: SSH closed unless opted in)
  enableApparmor: true              # ADR-014/ADR-022: AppArmor baseline (default true)
  enableCompleteSecurity: false     # ADR-014: auditd + AIDE + fail2ban + Tracee + lynis (default false — opt-in)
  enableHardening: false
  enableAntivirus: false            # ADR-014: ClamAV (clamd + freshclam + DB) — independent, default false
  enableNix: true
  enableFlatpak: true
  enableEdgeRepos: false
  enableSwap: true
  enableZswap: true
  swapSize: auto                    # auto = 2×RAM (via utils/swap), or explicit 8G / 4096M
  enablePodman: true
  extraPackages: []
  extraPackagesEdge: []
  extraPackagesFlatpak: []
  extraPackagesNix: []
  modules: []                       # EXTRA initramfs modules only — baseModules + videoDriver modules come from internal_rules.yaml automatically
  appendAllModaliases: true
```
## Options

### Disk Configuration

| Key | Type | Description |
|-----|------|-------------|
| `disks` | `[]string` | Target disks (`/dev/sda`, `/dev/nvme0n1`). `btrfsStandard`: 1 disk, `btrfsStandardServer`/`btrfsRaid0`: 2 disks. All data erased. |
| `diskLayout` | `string` | `btrfsStandard` (1 disk, LUKS root + swapfile), `btrfsStandardServer` (2 disks, RAID1, LUKS swap), `btrfsRaid0` (2 disks, RAID0, LUKS swap), `btrfsUnencrypted` (1 disk, no encryption, btrfs root, swapfile — VMs/testing). See `docs/architecture/storage.md`. |

### User and Security

| Key | Type | Description |
|-----|------|-------------|
| `userName` | `string` | Regular user, added to `wheel` (sudo-rs). |
| `password` | `string` | Root + user password, also LUKS passphrase. |
| `sshAuthorizedKey` | `string` | SSH public key for passwordless login (`/home/<user>/.ssh/authorized_keys`). |

### System Identity

| Key | Type | Description |
|-----|------|-------------|
| `hostname` | `string` | System hostname (`/etc/hostname`, `/etc/hosts`). |
| `timezone` | `string` | `Europe/Rome`, `America/New_York`, etc. |
| `locale` | `string` | `it`, `en`, `de`, etc. (`it` expanded to `it_IT.UTF-8` — bare `it` crashes `conmon` `setlocale` on musl) |
| `keymap` | `string` | Console keymap `it`, `us`, etc. |

### Repository and Architecture

| Key | Type | Description |
|-----|------|-------------|
| `mirror` | `string` | Alpine mirror `https://dl-cdn.alpinelinux.org/alpine`. |
| `feralosRepoUrl` | (optional) override of the FeralOS package repo base URL — the keyring filename still comes from `feralosRepo.keyringUrl` | empty = the canonical Pages URL; the harness sets it to its local mirror (pages-race hardening) |
| `arch` | `string` | `x86_64` (only tested). |
| `branch` | `string` | `latest-stable`, `v3.19`, `edge`, etc. |
| `unattended` | `bool` | `true` skips wizard, uses file as-is. `false` runs interactive `createConfig`. Skips manual input ONLY — does not affect error handling. |
| `ignoreErrors` | `bool` | `true` = best-effort install: command failures are logged (`[ERROR][IGNORED]` in `shell.ExecuteCmd`/`ExecuteCmdArgs`) and installation CONTINUES (sets `SKEA_IGNORE_ERRORS=1` at config load). `false` (default) = abort on first error. Used by the test harness (always forced `true` — the verification phase judges what actually works). |

### Desktop and Video

| Key | Type | Description |
|-----|------|-------------|
| `desktopEnvironment` | `string` | `none` (server), `kde`, `niri`, `cosmic`, `niriAshell` (flagship/recommended), `niriWayle` (previous flagship). `niri` pulls `greetd`+`elogind`+`xdg-user-dirs` plus the app set (cosmic-edit/player, eog, cups, cups-filters, avahi, libreoffice, galculator, firefox, gnome-firmware, gnome-maps, gnome-calendar, khal, simple-scan, sane*) and `ursine` as the admin control center (standalone kcron/ksystemlog/gnome-disk-utility/firewalld-gui are intentionally not installed; Flatseal stays) + dms-shell+quickshell+session stack as APK (feralos-aports); **NetworkManager** network service (`networkmanager`+`-cli`+`-tui`, `/etc/network/interfaces` lo-only, `10-manage.conf managed=true`, plugdev/netdev groups, WireGuard via NM, wpa_supplicant); **wayvnc** remote desktop (`wayvnc`+`wayvnc-user-dinit`, user dinit, loopback 127.0.0.1:5900 default — RustDesk/flatpak removed); scanner stack (`sane`/`sane-backends`/`sane-utils`/`sane-airscan`/`simple-scan`) + `qt6-qtmultimedia`/`i2c-tools`/`wtype` (DMS optdepends); polkit+cupsd+networkmanager services; audio+plugdev+netdev groups; no nix dependency (`enableNix` is now an independent feature). `cosmic` uses `seatd` (not elogind) + 19 APK packages (cosmic-session/term/greeter/edit/player/store/settings/screenshot/icons/initial-setup + elogind dependencies replaced with seatd). See `internal_rules.yaml:desktopEnvironments.niri`, `docs/guides/niri.md`. `niriWayle`: **the flagship/recommended desktop** — niri compositor + Wayle shell (bar/notifications/OSD/wallpaper) + Veila lock + Raffi launcher + oo7 secrets with login auto-unlock (PAM) + the productivity/media app set (Ursine is the admin control center; admin GUI duplicates not installed) — see `docs/guides/niriwayle.md`. |
| `videoDriver` | `string` | `none`, `amdgpu`, `nvidia`, `intel`, `virtio` (QEMU: `mesa-dri-gallium` + `mesa-vulkan-virtio`) — adds `mesa`, `vulkan`, `xf86-*` (rules-driven via `internal_rules.yaml:videoDrivers`). |

### Feature Toggles

| Key | Type | Description |
|-----|------|-------------|
| `enableSecureboot` | `bool` | Compile `feralos-secureboot` → `/opt/feralos/bin/feralos-secureboot`, enroll sbctl + sign UKI. Run manually on hardware (also printed by the end-of-installer guide), harness auto. |
| `enableTPM` | `bool` | Compile `feralos-tpm` → `/opt/feralos/bin/feralos-tpm`, bind LUKS → TPM2 via clevis. Always passes swtpm to QEMU. |
| `firewall.enable` | `bool` | Default `true`. nftables host firewall (ADR-021): Alpine `nftables` package + shipped `/etc/nftables.nft`; service `nftables` enabled on both inits through `internal_rules` packageLogic. No firewalld daemon and no iptables service. With `dns.encrypted: true` the conditional `netfilter-dns-config` drop-in also blocks plaintext DNS egress (UDP/TCP 53; loopback + dnscrypt bootstrap excepted). INDEPENDENT of the security toggles. |
| `firewall.allowSsh` | `bool` | Default `false` (owner 2026-12-30: SSH closed unless opted in). Only with `firewall.enable`: `true` writes `/etc/nftables.d/10-allow-ssh.nft` to allow TCP/22; `false` leaves Alpine’s default inbound-drop policy active (SSH blocked). |
| `enableApparmor` | `bool` | Default `true`. AppArmor baseline (ADR-014; renamed from `enableBaseSecurity`, ADR-022): the AppArmor stack (`apparmor-config`) + the LSM cmdline fragment (`40-apparmor.conf`, `apparmor=1 security=apparmor`). INDEPENDENT of the other two security toggles. |
| `enableCompleteSecurity` | `bool` | Default `false` (owner 2026-12-30: opt-in). Enterprise observability stack (ADR-014): auditd, AIDE (+ baseline at step 18), fail2ban, Tracee (~500MB RAM idle), lynis — all via `complete-security-config`. Heavy → enable only if wanted. INDEPENDENT. |
| `enableHardening` | `bool` | Static kernel hardening + posture (ADR-014): sysctls 93-99, module blacklist, `50-hardening.conf`, umask, `set-permissions` (boot). NO monitoring tools, NO AppArmor (that is `enableApparmor`), NO ClamAV (that is `enableAntivirus` — owner 2026-12-27 split). Includes `enableDebug` false path. |
| `enableAntivirus` | `bool` | Default `false`. ClamAV antivirus stack (ADR-014 amendment 2026-12-27): Alpine `clamav` meta package (pulls `clamav-daemon` + `clamav-scanner` + `freshclam` + `clamdscan`/libs) via `clamav-config`, static `clamd.conf`/`freshclam.conf` + `/etc/clamav/certs`; services `clamd` + `freshclam` enabled on both inits (dinit units auto-installed from the `-openrc` subpackages). INDEPENDENT of `enableHardening` — no layering; config needs no installer writes (package-shipped). |
| `enableZswap` | `bool` | Zswap compressed swap, `vm.min_free_kbytes` 1% RAM. Server always, others toggle. |
| `enableNix` | `bool` | Nix package manager, `/nix` subvolumes, daemon. Build sandbox: upstream default (`/tmp`, exec since round 48 — no workaround). `trusted-users = root @wheel` (NixOS default — wheel is root-equivalent). Implied automatically by a non-empty `extraPackagesNix`. |
| `enableFlatpak` | `bool` | **Default TRUE** (`ApplySecurityDefaults` — the flagship/desktop posture: the runtime + flathub remote land even with no apps; an explicit `enableFlatpak: false` wins). Implied automatically by a non-empty `extraPackagesFlatpak`. The DE lists (internal_rules `flatpakPackages`) always install the runtime when non-empty. The harness carries the fixture value EXPLICITLY in the generated yaml (an absent key would flip every harness install — minimal/server included — to the runtime). |
| `enableSwap` | `bool` | `btrfsStandard`/`btrfsUnencrypted`/`btrfsRaid0`: enable swap (file or LUKS partitions). `btrfsStandardServer`: always true (LUKS swap). `swapSize` only matters when true. |
| `swapSize` | `string` | `auto` (2×RAM) or explicit `8G`/`4096M`/`4096K`. Split `/2` per disk on `btrfsRaid0`. |
| `enableDebug` | `bool` | **Test-only flag** — real hardware must stay `false` (unsafe: weakens hardening). `true`: `loglevel=4`, `booster.debug`, `dmesg_restrict=0`, permissive printk/io_uring/memfd values (via `DebugOverrides`). `false`: hardened values. Does NOT control the serial console — see `enableSerialConsole`. All harness fixtures carry the fixture value explicitly (`debug` fixtures `true`, `nodebug` fixtures `false`). Also flips the Ashell bar's `[logging] level` (ashell-config) from `warn` to `debug`. |
| `enableSerialConsole` | `bool` | **Test-only flag** — real hardware keep `false`. `true`: `console=ttyS0,115200` appended to the kernel cmdline. The harness watches boot output and injects the LUKS passphrase over serial (`waitForTargetSSH`/`sendBootPassphrase`), so QEMU fixtures need it even with `enableDebug: false`. DECOUPLED from `enableDebug` (owner 2026-12-27): all harness fixtures set `true`; template `false`. Also gates the dinit `getty@ttyS0` boot.d symlink (enabled only when `true`; without serial console agetty exits 1 in a respawn loop). |
| `enablePodman` | `bool` | Podman rootless containers, subuid/subgid, `podman`+`cgroups` services, `btrfs` storage driver (`sed` on `storage.conf`), native nftables networking via Netavark, `podman-compose`+`podman-docker`+`fuse-overlayfs`. |
| `flatpakPackages` | `[]string` | Flatpak apps (Flathub app IDs, or `remote:appID`). Set via `variables.yaml` and/or per-rule in `internal_rules.yaml` (niri: RClone Manager + Flatseal; niriWayle: Key Rack + RClone Manager + Flatseal). Triggers `flatpak` APK + `SetupFlatpak` (flathub remote + `flatpak install -y`). `xdg-user-dirs` + `/lib/modules` before apk required. |
| `enableDinit` | `bool` | `true`: dinit init system (boot.d enablement, `/var/log/dinit/` logging, dinit-shutdown poweroff/reboot wiring). `false`: OpenRC. |
| `dns.encrypted` | `bool` | Default `true` (ADR-023). Encrypted DNS via `dnscrypt-proxy` (Alpine package, Go): loopback stub on `127.0.0.1:53`, DoH/DNSCrypt upstreams (Alpine default config), `resolv.conf` = `nameserver 127.0.0.1`; enablement via internal_rules packageLogic key `dnscrypt-proxy` (key = installed package). `false` = plain DNS using `dns.nameservers` (and no `netfilter-dns-config` port-53 egress block). |
| `dns.nameservers` | `[]string` | ONLY when `dns.encrypted: false` (required then, ≥1 entry): IPv4/IPv6 addresses written to `/etc/resolv.conf`. Ignored when encrypted. Replaces the old flat `nameservers` variable. |
| `enableEdgeRepos` | `bool` | Enables the Alpine edge repos (main/community/testing) for `extraPackagesEdge` installs. Optional to set explicitly: a non-empty `extraPackagesEdge` **auto-enables it** (see `extraPackagesEdge`). The repos stay transaction-local: the guest `/etc/apk/repositories` is never touched. |

### Extra Packages

| Key | Type | Description |
|-----|------|-------------|
| `extraPackages` | `[]string` | Additional APK packages. Triggers `internal_rules.yaml` → `logic.ApplyRules`: injects `groups`, `services` (runlevels), `modules` (`/etc/modules`), `kernelCmdline`, `mkinitfs` features. Examples: `incus-feature`, `qemu-system-x86_64`. |
| `extraPackagesEdge` | `[]string` | Packages installed from the Alpine edge repos, installed LAST (after all other package installs + final upgrade) so the base install completes from the stable repos first. A non-empty list **auto-enables `enableEdgeRepos`** (`applyImpliedFlags` in `src/utils/config/config.go`) — no separate flag needed. Entries carry their OWN exact-version pin when determinism matters (`mesa=26.3.2-r0` — the validator accepts `name=version`, the legacy `@edge` suffix, and bare names). PIN THE MESA STACK: edge is rolling and the snapshot moves under you (the 2026-12-16 lesson: mesa 26.2.4 → 26.3.2 silently). Check the edge index, bump the pin deliberately. First use: the mesa stack from edge (edge mesa 26.3.2-r0 carries the virgl gallium driver the 3.24 stable 26.1.6 build drops) for GL-on-virtio in QEMU guests. Owner: `src/chrootPhase/features/edgerepos.go` (`SetupEdgeRepos`, called from `chroot_phase.Run` step 17 — the LAST chroot step, immediately after the `feralos-dbus-audit` step 16, so the audit's `apk add` fallback resolves against stable-only repos). ONE transaction-local add: `apk add --repository <mirror>/<edge-repo> ... <packages>` (since 2026-12-16; live-tested in the alpine:3.24 container — edge mesa installs, every other world member stays stable). Why not tagged `@edge` repo lines anymore: `apk add pkg@edge` re-solves the whole world, prefers newer edge candidates for untagged world members and rejects them as "masked in: @edge" (exit 99) the moment the edge snapshot drifts past the stable branch. |
| `extraPackagesFlatpak` | `[]string` | YOUR extra flatpak apps, ON TOP of the DE list (fused `AppendUnique` in `logic.ApplyRules` — the DE defaults stay). Bare app-ID or `remote:app-ID` (default remote = flathub); validated shape-level (`ValidateFlatpakEntries` — each `:`-part matches the package charset). A non-empty list **auto-enables `enableFlatpak`** (`applyImpliedFlags`). Installed by `SetupFlatpak` (flathub remote + `flatpak install -y --noninteractive`). The dbus-activatable ones ride the feralos-dbus-audit companions — `docs/architecture/dbus-companions.md` covers what ships them. |
| `extraPackagesNix` | `[]string` | YOUR extra nix packages (the first USER path for nix installs — before this only the rules could carry `nixPackages`), installed into the LOGIN USER's profile by `SetupNix` (not root). Bare attr or `nixpkgs#attr` (the rules channel pin resolves the flake ref); validated shape-level (`ValidateNixPackageEntries`). A non-empty list **auto-enables `enableNix`** (`applyImpliedFlags` + the `NixPackages()` exception, the documented confinement exception). Fused `AppendUnique` with the rules lists in `logic.ApplyRules`. |

## Compilation

1. **Generator** (`src/utils/createConfig/create_values.go`) starts from `src/variables/variables.yaml` template + `internal_rules.yaml` (enum options). Wizard asks **every** option — general, layout, disks, user, passwords, identity, repo, network/ssh, desktop, all `Enable*` toggles, `swapSize`, `extraPackages` — validates **each answer immediately** (invalid input re-asks the same field with the error), cross-checks disk count vs layout, then prints a summary: `yes` proceeds, `no` restarts the whole loop with the previous answers as defaults. Passwords: min 6 chars, masked input (plain read when stdin is not a tty), **asked twice with confirmation** (mismatch = both re-asked); LUKS passphrase empty = reuse user password (empty skips confirmation). Writes `variables.yaml` (`0600`). The INSTALLER runs the same wizard (`createConfig.PromptForConfig`): a config file with **invalid values does not abort** — the wizard starts pre-filled from the file so values can be corrected, then the installer re-validates and aborts only if still invalid (unattended runs skip the wizard, so they abort on invalid input).
   - Per-field validators live in `src/utils/config/validators.go` — single source shared with `LoadConfig` validation (`validateConfig`). Enum options come from `internal_rules.yaml` keys (`diskLayouts`, `desktopEnvironments`, `videoDrivers` + `none`).
2. **Installer** (`src/main.go`) loads `variables.yaml` + `internal_rules.yaml`, `logic.ApplyRules(conf)` injects groups/services/modules per package, validates `len(disks)`.
3. **Harness fixtures** (`tests/fixtures/variables/*.yaml`) are 30 curated fixtures — a full `variables.yaml` template mirror covering minimal/noswap/explicit/full/isolate per layout, per-layout full-stack variants, and the desktop fixtures (`niri`, `niriWayle`, `kde`, `cosmic`).

See `docs/architecture/feature_confinement.md` for where each `Enable*` is owned.
