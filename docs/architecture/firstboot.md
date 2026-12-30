# FirstBoot Architecture

Source: `AGENTS.md#FirstBoot Architecture` (lean index) — this file is the canonical detail.

## Standalone Binaries

Activatable features use autonomous Go binaries in `src/firstBoot/`:

- `src/firstBoot/secureboot/main.go` — installs packages, generates EFI keys, enrolls `sbctl`, builds+signs UKI, writes hooks
- `src/firstBoot/tpm/main.go` — checks TPM `/dev/tpmrm0`, installs `clevis@edge` + `tpm2-tools`, binds each LUKS device to TPM2 (empty PCR `{}`), removes keyfile, rebuilds initramfs+UKI

Binaries are autonomous — installer does NOT run them.

## Firmware Tool (not firstBoot — always shipped)

`src/firmware/main.go` — standalone command `feralos-firmware`, shipped
ALWAYS at `/opt/feralos/bin/feralos-firmware` (owner directive 2026-12-30).
Not a firstBoot program: the installer both compiles it early AND runs it
during `chrootPhase`:

1. `chrootPhase.Run()` step 0b calls `firstboot.SetupFirmware(conf)` —
   `buildBinary(conf, "firmware", "./firmware/")` + chmod, unconditional (no
   flag). BUILD ONLY.
2. Step 0c (`internal.DetectFirmwarePackages(chroot)`, `firmware_tool.go`)
   runs `/opt/feralos/bin/feralos-firmware --list` INSIDE the chroot AFTER
   the chmod — a separate logged step (`shell.ExecuteCmdWithAllowFail`).
   Its stdout = one package per line; failure/empty → `linux-firmware-none`
   (same tolerant fallback as the old in-process detector). The list is
   passed into `internal.SetupPackages(conf, firmwarePkgs)`.
3. On the live system, when hardware is added later, the user runs
   `/opt/feralos/bin/feralos-firmware` (root): it re-detects the active
   modules' firmware (`/sys` + `modinfo` + `apk search linux-firmware-*`,
   package index built from `apk fetch|tar` file lists) and runs `apk add`
   only for the missing firmware packages. `--list` = machine-readable
   package list (stdout, logs on stderr); `--help` = usage.

## Installer Flow

Compiled and copied by `main` after `chrootPhase.Run()` completes:

1. `firstboot.WriteInstallConfig(conf)` reads `/etc/kernel/cmdline` → writes `/opt/feralos/config.yaml` — disk layout, LUKS UUIDs, user info
2. `firstboot.SetupSecureboot(conf)` → compiles `feralos-secureboot`, copies to `/opt/feralos/bin/feralos-secureboot`, chmod 755 (guarded `EnableSecureboot`)
3. `firstboot.SetupTpm(conf)` → compiles `feralos-tpm`, copies to `/opt/feralos/bin/feralos-tpm`, chmod 755 (guarded `EnableTPM`)

Output: `/opt/feralos/bin/feralos-{secureboot,tpm}`, `/opt/feralos/config.yaml` inside target.

FirstBoot binaries read `/opt/feralos/config.yaml` for LUKS UUIDs (fallback: kernel cmdline).

## 3-Boot Harness Flow

`tests/harness` — swtpm always passed to runner + target VMs even if `EnableTPM=false`.

1. **Runner (Debian)**: installer runs, compiles binaries, writes config. swtpm present.
2. **Target (Alpine) — first boot**: harness SSH runs `feralos-secureboot` + `feralos-tpm` (if enabled). Binaries install packages, configure features, bind LUKS to TPM2. swtpm present.
3. **Target (Alpine) — verification**: harness checks `sbctl status`, `clevis luks list`, LUKS auto-unlock, `podman ps` (when podman is enabled). swtpm present.

`BootTimeout` 10min for 3-boot with swtpm.

## Real Hardware

User runs manually after first boot:

```bash
/opt/feralos/bin/feralos-secureboot   # before enabling Secure Boot in BIOS
# reboot → BIOS: enable Secure Boot, Custom mode, save
/opt/feralos/bin/feralos-tpm          # binds LUKS; SKEA_LUKS_PASSWORD env avoids prompt
```

See `docs/guides/first_boot.md` for real-hardware steps, env `SKEA_LUKS_PASSWORD`, troubleshooting. (`docs/FIRST_BOOT.md` is deprecated.)

## swtpm Always Present

Simplifies harness — no conditional QEMU args. All runs include swtpm device.

## Known Limitation

- **Secure Boot enrollment cannot be confirmed in QEMU** — no real `efivarfs`. Harness skips sbctl verification in VM.
- **TPM auto-unlock CAN be confirmed** — `clevis luks list -d /dev/<disk>p3` shows `tpm2` binding, works reliably with swtpm.

## References

- `AGENTS.md#FirstBoot Architecture`
- `docs/guides/first_boot.md`
- `docs/INSTALLER.md#Phase 1.5: FirstBoot Setup`
- `src/firstBoot/secureboot/main.go:1`, `src/firstBoot/tpm/main.go:1`
- `src/utils/firstboot/secureboot.go`, `src/utils/firstboot/tpm.go`
