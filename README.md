<div align="center">
<img src="branding/feralos-logo.svg" alt="FeralOS" width="128">

# FeralOS
</div>

**Experimental Linux distribution based on Alpine Linux.**

FeralOS is not another clone. It's a different approach: take Alpine's solid foundation (musl, apk) and rebuild the userland with memory-safe alternatives. The init system is Dinit instead of OpenRC, with the ability to choose between both. The goal is a secure, modern distribution that's actually good for desktop use — something Alpine has always struggled with.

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

Every distribution claims security. FeralOS enforces it by construction: memory-safe replacements for the most attack-exposed components, hardening by default, supervised services with deliberate restart semantics, a D-Bus policy where every activation starts a supervised unit, signed UKI + LUKS2 + Secure Boot tooling. Two things are still **open TODOs** and tracked as such (never claimed as done): formal **security-standards conformance** and **enterprise observability out of the box**.

### Fast You Can Feel

Not kernel tuning, not FPS chasing — micro-gains are pointless work for minimal benefit. In FeralOS the **software is fast and never hangs**, and that is what the user feels: **dinit** boots the system in parallel with correct dependencies, **TPM auto-unlock** removes the password step even on full-disk encryption, **greetd + niri** start a real desktop in seconds on Rust foundations.

### Minimal Core, Full System

Base = Alpine repositories (audited, stripped packages). **apk guarantees the system keeps working forever** — no package-manager rot over the life of an install. Full desktop environments are deliberately not shipped: they take away control over what gets installed and bundle worse-than-best-of-breed software. FeralOS ships a coherent custom desktop (below) **plus the complete software set working out of the box** — remove anything you don't need, and the configuration keeps working if you ever re-add it. **Flatpak** (proprietary software) and **Nix** (the widest repository) close the coverage gap: nothing available for Linux is out of reach, without sacrificing the memory-safe musl core.

### Memory Safety First

Traditional Linux distributions ship thousands of lines of C code in core utilities. C is the root cause of entire classes of vulnerabilities: buffer overflows, use-after-free, format string attacks. FeralOS replaces the most attack-exposed components with memory-safe alternatives written in Rust and Go.

| Traditional (C) | FeralOS Alternative | Language |
|-----------------|---------------------|----------|
| coreutils | uutils-coreutils | Rust |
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
| grub | signed UKI (sbctl) | — |

This isn't about rewriting everything. It's about replacing the components that matter most for security and reliability. As the ecosystem grows, more programs will be replaced.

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

### Runtime Efficiency Over Minimal Footprint

Alpine Linux is known for being lightweight. FeralOS doesn't chase the smallest image size. Instead, it focuses on **runtime efficiency** — doing more with less at execution time.

**Example: initramfs generation**

Alpine uses mkinitfs, which loads a broad set of modules "just in case." FeralOS uses **booster**, which analyzes your system and loads only the modules you actually need. The result: faster boot, less memory usage at runtime, smaller attack surface.

This philosophy applies across the stack: fewer things running, fewer things loaded, fewer things that can break or be exploited.

### musl + Modern Tooling

FeralOS inherits Alpine's musl libc — smaller, simpler, more auditable than glibc. Combined with memory-safe userland tools and modern components (booster for initramfs, signed UKI for Secure Boot, LUKS2 for encryption), the result is a system that's both lean and hardened.

FeralOS is not immutable — the system is fully modifiable. However, it's designed around a recommended approach: core system components are installed via apk to benefit from musl's security and Alpine's minimal design, while everything else is installed via Nix. This gives us the best of both worlds: a hardened, musl-based core with full glibc compatibility for user applications through Nix.

## Use Cases

### Desktop

FeralOS is designed to be a real desktop distribution. Alpine has always been server-focused, with poor support for desktop environments and daily use. FeralOS fixes this by:

- Replacing coreutils with uutils (Rust, no more `ls` segfaults)
- Using fish as default shell (Rust, modern, user-friendly)
- Using micro as editor (Go, intuitive, fast)
- Shipping **niriAshell** as the flagship desktop: niri compositor + Ashell bar, awww wallpaper, Veila lock screen, oo7 secrets — see below
- Also installable for convenience: **niri** (DMS shell), **KDE Plasma**, **COSMIC**
- Remote access via **wayvnc** (user dinit, loopback), firewall via firewalld

**niriAshell is the flagship FeralOS experience.** Choose `desktopEnvironment: niriAshell` for the complete desktop: niri with the Ashell bar, awww wallpaper, Veila lock screen, Raffi launcher and oo7 secrets with automatic keyring unlock at login. It is the reference desktop — the harness runs it as the flagship fixture on every round (the 2026-12-05 flagship switch from niriWayle). **niriWayle** stays available and maintained as the previous flagship (Wayle shell with matugen dynamic theming); niri (DMS), KDE Plasma and COSMIC ship for user convenience and will never be as ready-to-use for every need as the flagship is.

The `btrfsStandard` layout is ideal for desktop machines: single disk, Btrfs with subvolumes, LUKS2 encryption, swapfile on dedicated subvolume.

### Virtual Machines

For virtual machines, encryption is often unnecessary and adds overhead. The `btrfsStandardUnencrypted` layout provides the same Btrfs subvolume structure without LUKS2 encryption, making it ideal for VMs where the hypervisor handles security at the host level.

Layout: single virtual disk, Btrfs with subvolumes, no encryption, swapfile on dedicated subvolume.

### Virtualization Host

FeralOS works as a KVM/QEMU hypervisor. The `btrfsStandardServer` layout provides:

- RAID1 for OS disks (redundancy)
- Btrfs with subvolumes for snapshots
- Incus pre-installed for container/VM management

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

### btrfsStandardUnencrypted (Virtual Machines)
- 1 virtual disk, 8 GB minimum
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

**Refined, actively developed.** The installer works and is harness-verified (up to 147 checks per fixture via the QEMU harness — all four desktop environments green; the flagship niriAshell fixture is the reference). Remaining: real-hardware validation and the open goals in `docs/intent/goals.md` (security-standards conformance + enterprise observability OOTB, Smart TV desktop, memory-safe aports builder, apk→Go port).

### Installer Status

- **btrfsStandard**: Working
- **btrfsStandardServer**: Working
- **btrfsRaid0**: Working
- **btrfsStandardUnencrypted**: Working
- **Desktop environments**: **niriAshell** (flagship/recommended), niriWayle, niri, KDE Plasma, COSMIC — Working
- **Secure Boot**: Working (signed UKI)
- **TPM**: Working (automatic LUKS unlock via Clevis)
- **Nix**: Working (package manager for software not in Alpine repos)
- **Podman**: Working (containers)

### FeralOS Package Repository

[feralos-aports](https://github.com/skea999/feralos-aports) builds and publishes **signed APK packages** (abuild → GitHub Pages, CI-verified client installs).

Two distinct goals — don't confuse them:

1. **Today — delta repository (live)**: per rule 0 we use Alpine packages whenever they exist, so our repository hosts **only what Alpine is missing** or what needs FeralOS patches — today that is a large set: `dinit-chimera`, `turnstile`, the whole niri-family desktop stack (`niri-user-dinit`, `ashell`, `awww`, `wayle`, `veila`, `raffi`, `stasis`, `oo7`, `ursine`, `niri-base-config`…), the enterprise security ports (`tracee`, `aide`, `lynis`) and the config packages (ADR-013).
2. **Future — full repository** (requires maintainers): a complete FeralOS-built package set that would replace the Alpine repositories entirely. **Not started** — rule 0 exists precisely because we are not there yet.

### Dinit Init System — Available

Dinit replaces OpenRC when `enableDinit: true` (the configuration template default): the Chimera boot suite (`dinit-chimera`) and the full `-dinit` service suite are packaged, signed and published in our repository. OpenRC stays installed and enabled either way — the active init is a kernel-cmdline choice (`init=`), so a Dinit install remains OpenRC-bootable as a fallback.

We're looking for contributors, especially people interested in:
- Testing on real hardware
- Dinit boot testing

## Contributing

Open to contributors. Read [CONTRIBUTING.md](CONTRIBUTING.md) for further details.

## Authors

- skea999 (<sket999@disroot.org>)

## License

ISC License. See [LICENSE](LICENSE) for details.
