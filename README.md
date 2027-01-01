<div align="center">
<img src="branding/feralos-logo.svg" alt="FeralOS" width="128">

# FeralOS
</div>

**Beta Linux distribution based on Alpine Linux.**

FeralOS is not another clone. It's a different approach: take Alpine's solid foundation (musl, apk) and rebuild the userland with memory-safe alternatives. The init system is Dinit instead of OpenRC, with the ability to choose between both. The goal is a secure, modern distribution that's actually good for desktop use — something Alpine has always struggled with.

# Why choose FeralOS
FeralOS is the only distribution out there that:
- Uses Dinit as its init system without a rolling release schedule.
- Focuses on memory-safe software and replaces as much software as possible with memory-safe alternatives.
- Has a basically dependency-free installation, so you can uninstall whatever you want.
- Is really fast.
- Shows a full update indicator in the bar: you always see the available updates (count of upgradable APK packages; one click runs the full updater across apk, Flatpak and Nix) without annoying notifications.
- Has more software and integrates things better than a mainstream distribution.
- Is really secure (see below), and notifies you when something happens.
- Has the best installer out there, easy to modify or integrate; it supports unattended installs to ship the same installation everywhere, and it is a TUI installer, so you get a nice, user-friendly installer that works everywhere.
- Is tested using AI with its own containerized QEMU that boots a live disk, installs the system like you would in real life, runs a lot of tests, and has multiple MCP servers to make AI-driven testing possible.

## Getting Started

**Requirements** (measured on the harness — flagship niriAshell + full security stack + RAID0, run `2026-12-07T02-21-42Z`):

- **Disk**: **8 GB without swap**; with swap enabled add the swap size (the default `swapSize: auto` = 2× RAM, so 8 GB RAM → +16 GB). Flatpak runtimes land on the same disk — budget ~2 GB extra for a desktop with flatpak apps. Minimal server layouts run on 2×8 GB.
- **RAM**: ≥4 GB (**1.5 GB at rest** — 1580 MiB measured with the desktop + full security stack running).
- **CPU**: x86_64, UEFI boot.
- **USB stick**: ≥2 GB live ISO. Network required.

1. Download a Linux Mint live ISO
2. Write to USB and boot
3. Open a terminal and run:

```bash
wget https://raw.githubusercontent.com/skea999/feralos/main/setup.sh
sudo bash setup.sh
```

The script will automatically clone the repository, build the installer, and run it.

### Options

```bash
# Interactive (asks for configuration)
sudo bash setup.sh
```
Now wait until the generator starts asking you all the information needed to install FeralOS:
![alt text](docs/screenshots/generateConfig.png)

The default configuration will serve most users, but there are a lot of options:

```yaml
enableDinit: true              # installs FeralOS with dinit, as it is meant to be; you still have the OpenRC fallback by deleting init= from the cmdline and regenerating the initramfs
diskLayout: "btrfsStandard"    # btrfsStandard: btrfs with full-disk encryption (no bootloader — we use UKI, and you can enable Secure Boot for more security); btrfsStandardServer: RAID1 with full-disk encryption; btrfsRaid0: RAID0 with full-disk encryption; btrfsUnencrypted: btrfs without encryption
desktopEnvironment: "niriAshell" # flagship: installs more than a normal distribution with a full desktop environment, configured so you can also forget about your keyboard. Other options: none (no desktop); kde and cosmic (basic packages only — you configure everything yourself); niri (DUX shell — basically complete, configuration is minimal and you can live without touching anything); niriWayle (the first choice, but in the end we chose ashell, so it doesn't work out of the box and will probably be abandoned if no maintainer steps in)
videoDriver: "virtio"          # defaults to virtio; change it according to your hardware. Note: nvidia drivers are nouveau drivers, but they have NVK so they are usable. Options: none, amdgpu, nvidia, intel, virtio
dns:
  encrypted: true              # uses dnscrypt-proxy with the default Alpine configuration. Note: for DHCP you must configure plain DNS, or configure dnscrypt-proxy manually or with ursine, since NetworkManager can't manage it directly
enableTPM: true                # automatically unlocks LUKS with a key in the TPM
firewall:
  enable: true                 # nftables firewall (standard Alpine ruleset)
  allowSsh: false              # allow SSH (TCP/22) — default false: SSH is closed unless opted in
enableCompleteSecurity: false  # enterprise security packages (auditd, AIDE, fail2ban, Tracee, lynis) — consumes a lot of RAM; default false (opt-in)
enableAntivirus: false         # ClamAV
enableEdgeRepos: false         # leave it false: apk v3 has a bug and you can't mix tagged repositories anymore
enableSwap: true               # enables a swapfile with one disk, or creates 2 encrypted swap partitions with the same priority (like a RAID0 for swap) with 2 disks (btrfsStandardServer, btrfsRaid0)
```

There are a lot more options that are self-explanatory; these are the ones you must know if you want to modify the default configuration. Otherwise you only need to change the video driver, input your user password, and pick your disk (see `fdisk -l`).

```bash
# Non-interactive (use existing config)
sudo bash setup.sh -config variables.yaml
```

### Using the Generator

To create a custom `variables.yaml` configuration, clone the repository and run the generator:

```bash
git clone https://github.com/skea999/feralos.git
cd feralos/src/utils/createConfig/createValues
go run .
```

The generator walks you through the configuration interactively and writes a `variables.yaml`. Pass it to the installer:

```bash
sudo bash setup.sh -config variables.yaml
```

## What Makes FeralOS Different

### Actually Secure, Not Just Claiming

Every distribution claims security. FeralOS is usable and more secure than most distributions out there: memory-safe replacements for everything that has one, hardening, AppArmor, nftables firewall, encrypted DNS, enterprise security, musl, dinit, supervised services with deliberate restart semantics, a D-Bus policy where every activation starts a supervised unit, signed UKI + LUKS2 + Secure Boot tooling + TPM, btrfs with btrbk for snapshot and restore, EFI backup on update, and disk layouts with RAID1 and 2 mirrored EFI partitions, full update indicator so you can see updates everytime without boring notifications.

The security stack, by component:
- **log-notify** — audit-notification daemon: watches the logs under `/var/log` (`auth.log`, `sudo.log`, `firewall.log`, `audit.log`, plus fail2ban/clamav/tracee/AIDE sources when those stacks are enabled) with per-source patterns in `/etc/log-notify/log-notify.toml` (system default; optional per-user override `~/.config/log-notify/log-notify.toml` wins when present) and sends desktop notifications; its dropped-event log in `~/.local/state/log-notify/dropped.log` self-rotates by size (`dropped_log_max_bytes`/`dropped_log_backups`, default 1 MiB × 3 backups); runs as a supervised user-session dinit service with read access via the dedicated `log-notify` group.
- **AppArmor** — Linux Security Module MAC baseline: profiles confine applications, with the `apparmor` service enabled at boot and the AppArmor user-namespace policy (`kernel.unprivileged_userns_apparmor_policy=1`).
- **nftables** — the host firewall: standard Alpine `/etc/nftables.nft` inbound-deny ruleset, optional SSH exception, blocked packets logged (`fw-drop`/`fw-invalid`) and routed to `/var/log/firewall.log` → `log-notify` sends a desktop notification.
- **dnscrypt-proxy** — encrypted DNS: DNS-over-HTTPS / DNSCrypt stub on `127.0.0.1:53`; `resolv.conf` points only at loopback (fail-closed). Plain nameservers remain selectable per install (`dns.encrypted: false`).
- **ClamAV** (`clamd` + `freshclam`) — antivirus daemon and signature updater, optional (`enableAntivirus`).
- **auditd** — kernel audit trail with a static ruleset (sudo, ssh, ...) loaded and made immutable at boot, optional (`enableCompleteSecurity`).
- **AIDE** — file integrity database: baseline generated at install, daily cron check, optional (`enableCompleteSecurity`).
- **fail2ban** — brute-force protection: nftables ban action, watches `/var/log/auth.log` (sshd jail), optional (`enableCompleteSecurity`).
- **Tracee** — eBPF runtime security detection (events to `/var/log/dinit/tracee.log`), optional (`enableCompleteSecurity`).
- **lynis** — system hardening audit tool, optional (`enableCompleteSecurity`).
- **Kernel hardening** — static sysctls (93–99), module blacklist, umask, `set-permissions` at boot (`enableHardening`).
- **Flatpak + bubblewrap** — sandboxed user applications; **Nix** for glibc software without polluting the base system.
- **D-Bus supervision** (`feralos-dbus-audit` + `feralos-dbus-activate`) — every D-Bus activation starts a dinit-supervised unit; the audit verifies coverage at install.
- **Signed UKI + Secure Boot + TPM2** — `sbctl` enrollment/signing, LUKS2 full-disk encryption, TPM auto-unlock via clevis.
- **`feralos-firmware`** — always shipped at `/opt/feralos/bin/feralos-firmware`: detects the hardware actually present and installs only the needed `linux-firmware-*` packages (re-run it when you add hardware).
- **booster** — initramfs generator that force-loads only the kernel modules the detected hardware needs (instead of mkinitfs loading a broad set): fewer modules loaded = smaller attack surface and faster boot.
- **Btrfs + btrbk** — snapshots for data safety and restore.
- **EFI backup on update** — the EFI partition (signed UKI) is backed up automatically on every kernel/UKI update (apk hook).
- **EFI mirror on 2-disk layouts** — both disks carry an EFI partition; the ESP is mirrored across them so a disk failure leaves a bootable system.
- **Btrfs RAID1** — automatic self-healing of corrupted data: scrub repairs from the good mirror copy incrementally, without rebuilding the whole data set from scratch.

### Fast You Can Feel

Not kernel tuning, not FPS chasing — micro-gains are pointless work for minimal benefit. In FeralOS the **software is fast**, and that is what the user feels: no **bootloader** to slow you down (if you need it, you can choose where to boot with the BIOS), **UKI** and **booster** boot your system in an instant, **dinit** bootstraps the system in parallel with correct dependencies, **TPM auto-unlock** removes the password step even on full-disk encryption, **greetd + niri + ashell** start a real desktop in seconds, and **apk** is the fastest package manager out there.
On a 2-disk setup we also have basically a RAID0 swap.

### Full System

Base = Alpine repositories (audited, maintained, stripped packages). **apk guarantees the system keeps working forever** — no package-manager rot over the life of an install. Full desktop environments are deliberately not shipped: they take away control over what gets installed and can bundle good software together with bad software you are forced to install, or you need to install a lot of extra dependencies just for one package. FeralOS ships a coherent custom desktop (niri + ashell) **plus the complete software set working out of the box**; software with a lot of dependencies is shipped with flatpak, and we also choose Flatpak for software that does basically nothing on your system so it is isolated with bubblewrap. The installer will install a lot of packages and it is meant to be like that; if you don't need or don't like something, just uninstall it and nothing will break. Most software is available here: we have apk and Alpine repositories, custom apk repositories for patching or for what Alpine doesn't have yet, Flatpak and Nix — you can basically install everything available for Linux.
We also have what niri and ashell miss: ursine for system management, package management, adding users, etc., and desktop-settings to manage the desktop.

### Memory Safety First

Traditional Linux distributions ship thousands of lines of C code in core utilities. C is the root cause of entire classes of vulnerabilities: buffer overflows, use-after-free, format string attacks. FeralOS replaces most software components with memory-safe alternatives written in Rust and Go.

| Traditional (C) | FeralOS Alternative | Language |
|-----------------|---------------------|----------|
| coreutils | uutils-coreutils | Rust |
| busybox applets | uutils | Rust |
| vim/nano | micro | Go |
| sudo | sudo-rs | Rust |
| rsyslog/logrotate | vector | Rust |
| bash/zsh | fish | Rust |
| mkinitfs | booster | Go |
| less | moor | Go |
| grep | ripgrep | Rust |
| find | fd | Rust |
| sed | sd | Rust |
| ps | procs | Rust |
| top/htop | bottom | Rust |
| ping | gping | Rust |
| watch | viddy | Rust |
| webmin/cockpit | ursine | Rust |
| iftop/nethogs | bandwhich | Rust |
| earlyoom (upstream C) | earlyoom (Go port) | Go |
| lxd | incus | Go |
| plain DNS resolver | dnscrypt-proxy | Go |
| grub | signed UKI (sbctl + efi-mkuki) | Go |

This isn't about rewriting everything. It's about replacing the components already available. As the ecosystem grows, more programs will be replaced.

#### niriAshell Desktop Stack

The flagship desktop is built mostly on memory-safe components:

| Component | Role | Language |
|-----------|------|----------|
| **niri** | Wayland compositor | Rust |
| **ashell** | Shell (bar, tray, notifications, IPC) | Rust |
| **awww** | Wallpaper daemon | Rust |
| **raffi** | Application launcher (Mod+D) | Rust |
| **veila** | Lock screen (ext-session-lock + PAM) | Rust |
| **stasis** | Context-aware idle manager (lock/dpms/suspend) | Rust |
| **oo7** | Keyring daemon (secrets, PAM unlock at login) | Rust |
| **ursine** | Control center (packages, services, theming, network) | Rust |
| **cosmic-edit** | Text editor | Rust |
| **cosmic-player** | Video player | Rust |
| **cosmic-files** | File manager | Rust |
| **alacritty** | Terminal emulator | Rust |
| **wl-clipboard-rs** | Clipboard (wl-copy/wl-paste) | Rust |
| **greetd** | Login daemon (manages the greeter) | Rust |
| **regreet** | GTK4 login greeter | Rust |
| **desktop-settings** | Desktop personalization GUI | Rust |
| **log-notify** | Log watcher → desktop notifications | Rust |
| **satty** | Screenshot annotation tool | Rust |
| **gnome-firmware** | Firmware update GUI | Rust |
| **dux-shell** | DMS shell (niri desktop option) | Go |
| **wayle** | Previous flagship shell (niriWayle) | Rust |

### Runtime Efficiency Over Minimal Footprint

Alpine Linux is known for being lightweight. FeralOS doesn't chase the smallest image size. Instead, it focuses on **runtime efficiency** — doing more with less at execution time.

**Example: initramfs generation**

Alpine uses mkinitfs, which loads a broad set of modules "just in case." FeralOS uses **booster**, which analyzes your system and loads only the modules you actually need. The result: faster boot, less memory usage at runtime, smaller attack surface.

This philosophy applies across the stack: fewer things running, fewer things loaded, fewer things that can break or be exploited.

### musl + Modern Tooling

FeralOS inherits Alpine's musl libc — smaller, simpler, more auditable than glibc. Combined with memory-safe userland tools and modern components, the result is a system that's both lean and hardened.

FeralOS is not immutable — the system is fully modifiable. However, it's designed around a recommended approach: core system components are installed via apk to benefit from musl's security and Alpine's minimal design, while everything else can be installed via Nix (most software, no isolation) or Flatpak for proprietary software and isolation. This gives us the best of both worlds: a hardened, musl-based core with full glibc compatibility for user applications through Nix or Flatpak.

### Own Software
We ship **Ursine** (Rust), which will be a webmin replacement with a desktop GUI; **feralos-assistant** (Rust), a local lightweight AI assistant trained to modify what you want in the distribution with the possibility to insert external API keys; **desktop-settings** (Rust), to personalize the desktop; **iced-headerbar** (Rust), the shared iced header bar + GTK4 appearance reader used by the FeralOS GUI tools; **log-notify** (Rust), to notify you when something happens; **feralos-dbus-audit** (Go), to show which D-Bus APIs use dinit supervision; **feralos-dbus-nix-resolve** (Go), D-Bus resolution for Nix-installed services; **feralos-firmware** (Go), a tool that detects and installs only the needed firmware; **feralos-update** (POSIX sh), the full updater (apk → Flatpak → Nix) behind the bar's update counter; an **ashell Dock** (Rust) for showing open applications; and some other minor software to guarantee that everything works with the most correct configuration possible.

## Use Cases

### Desktop

FeralOS is designed to be a real desktop distribution. Alpine has always been server-focused, with poor support for desktop environments and daily use. FeralOS fixes this by:

- Using fish as default shell (Rust, modern, user-friendly)
- Using micro as editor (Go, intuitive, fast)
- Shipping **niriAshell** as the flagship desktop: niri compositor + Ashell bar, awww wallpaper, Veila lock screen, oo7 secrets — see below
- Also installable for convenience: **niri** (DMS shell), **KDE Plasma**, **COSMIC**
- Remote access via **wayvnc** (user dinit, loopback), firewall via **nftables**

**niriAshell is the flagship FeralOS experience.** Choose `desktopEnvironment: niriAshell` for the complete desktop: niri with the Ashell bar, awww wallpaper, Veila lock screen, Raffi launcher and oo7 secrets with automatic keyring unlock at login. It is the reference desktop — the harness runs it as the flagship fixture on every round (the 2026-12-05 flagship switch from niriWayle). **niriWayle** stays available and unmaintained as the previous flagship (Wayle shell with matugen dynamic theming); niri (DMS), KDE Plasma and COSMIC ship for user convenience and will never be as ready-to-use for every need as the flagship is.

The `btrfsStandard` layout is ideal for desktop machines: single disk, Btrfs with subvolumes, LUKS2 encryption, swapfile on a dedicated subvolume.

### Virtual Machines

For virtual machines, encryption is often unnecessary and adds overhead. The `btrfsUnencrypted` layout provides the same Btrfs subvolume structure without LUKS2 encryption, making it ideal for VMs where the hypervisor handles security at the host level.

Layout: single virtual disk, Btrfs with subvolumes, no encryption, swapfile on a dedicated subvolume.

### Virtualization Host

FeralOS works as a KVM/QEMU hypervisor. The `btrfsStandardServer` layout provides:

- RAID1 for OS disks (redundancy)
- Btrfs with subvolumes for snapshots
- Incus (to install) for container/VM management

For production environments, we recommend a 6-disk configuration:

```text
Disk 1-2: OS (RAID1, btrfsStandardServer)
Disk 3-4: Incus storage (RAID1, dedicated)
Disk 5-6: LINSTOR/Pirateus + ZFS (RAID1, distributed storage)
```

Stack: **k3s** + **LINSTOR/Pirateus** as distributed storage backend for **Incus**, with **ZFS** as the underlying storage for Pirateus. This gives you a hyperconverged infrastructure that competes with Proxmox and VMware, but with a modern, secure foundation.

## Prerequisites

### btrfsStandard (Desktop)
- 1 disk, 8 GB minimum
- UEFI system (for Secure Boot)
- Network connection (for package installation)

### btrfsUnencrypted (Virtual Machines)
- 1 virtual disk, 8 GB minimum
- UEFI system (for Secure Boot)
- Network connection (for package installation)

### btrfsStandardServer (Virtualization Host)
- 2 disks, 8 GB minimum each
- UEFI system (for Secure Boot)
- Network connection (for package installation)

### btrfsRaid0 (High Performance)
- 2 disks, 8 GB minimum each
- UEFI system (for Secure Boot)
- Network connection (for package installation)

## Project Status

**Refined, actively developed.** The installer works and is harness-verified (up to 180 checks per fixture via the QEMU harness — all four desktop environments green; the flagship niriAshell fixture is the reference). Remaining: open goals in `docs/intent/goals.md` (Smart TV desktop, new distribution with new package manager and new cport style bootstrap once we have more maintainers).

### Installer Status

- **btrfsStandard**: Working
- **btrfsStandardServer**: Working
- **btrfsRaid0**: Working
- **btrfsUnencrypted**: Working
- **Desktop environments**: **niriAshell** (flagship/recommended), niriWayle (not fully working), niri, KDE Plasma, COSMIC — Working
- **Secure Boot**: Working (signed UKI)
- **TPM**: Working (automatic LUKS unlock via Clevis)
- **Nix**: Working (package manager for software not in Alpine repos)
- **Podman**: Working (containers)

### FeralOS Related Repositories

[feralos-aports](https://github.com/skea999/feralos-aports) builds and publishes **signed APK packages** (abuild → GitHub Pages, CI-verified client installs).

All other related projects:
- [feralos](https://github.com/skea999/feralos) — this repository: installer, config generator, harness/selftest, docs
- [feralos-aports](https://github.com/skea999/feralos-aports) — the APK package repository (all FeralOS packages, signed)
- [feralos-dbus-audit](https://github.com/skea999/feralos-dbus-audit) — verifies every D-Bus activation target is covered by dinit supervision
- [feralos-dbus-nix-resolve](https://github.com/skea999/feralos-dbus-nix-resolve) — D-Bus resolution helper for Nix-installed services
- [ashell](https://github.com/skea999/ashell) — fork of the Ashell status bar with the FeralOS Dock module
- [desktop-settings](https://github.com/skea999/desktop-settings) — FeralOS desktop personalization tool
- [ursine](https://github.com/skea999/ursine) — FeralOS control center (packages, services, users, disks, theming, network)
- [log-notify](https://github.com/skea999/log-notify) — watches logs and sends desktop notifications (firewall, auth, ...)
- [assemble-cmdline](https://github.com/skea999/assemble-cmdline) — kernel cmdline fragment assembler (UKI rebuild trigger)
- [dms-window-buttons](https://github.com/skea999/dms-window-buttons) — window button widgets for the DMS shell
- [iced-headerbar](https://github.com/skea999/iced-headerbar) — reusable client-side iced header bar and pure GTK4 appearance reader (used by the FeralOS GUI tools)
- [feralos-assistant](https://github.com/gsalucci/feralos-assistant) — local AI assistant trained to modify FeralOS settings (Rust)

Two distinct goals — don't confuse them:

1. **Today — delta repository (live)**: per rule 0 we use Alpine packages whenever they exist, so our repository hosts **only what Alpine is missing** or what needs FeralOS patches — today that is a large set: `dinit-chimera`, `turnstile`, the whole niri-family desktop stack (`niri-user-dinit`, `ashell`, `awww`, `wayle`, `veila`, `raffi`, `stasis`, `ursine`, `niri-base-config`…), the enterprise security ports (`tracee`, `aide`, `lynis`) and the config packages (ADR-013).
2. **ISO** and installation with our own ISO.
3. **Future**: we hope Alpine Linux will ship all the packages needed and we focus only on dinit and its services.
4. **Long term goals** (requires maintainers): a complete FeralOS-built package set that would replace the Alpine repositories entirely. **Not started** — rule 0 exists precisely because we are not there yet.
5. Own memory-safe and lightweight package manager, own cport memory-safe style bootstrap, fewer C dependencies.

### Dinit Init System — Available

Dinit replaces OpenRC when `enableDinit: true` (the configuration template default): the Chimera boot suite (`dinit-chimera`) and the full `-dinit` service suite are packaged, signed and published in our repository. OpenRC stays installed and enabled either way — the active init is a kernel-cmdline choice (`init=`), so a Dinit install remains OpenRC-bootable as a fallback.

We're looking for contributors, especially people interested in:
- Testing on real hardware

## Contributing

Open to contributors. Read [CONTRIBUTING.md](CONTRIBUTING.md) for further details.

## Authors

- skea999 (<sket999@disroot.org>)

## License

ISC License. See [LICENSE](LICENSE) for details.
