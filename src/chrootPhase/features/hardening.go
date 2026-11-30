package features

import (
	"feralos/src/utils/config"
	"feralos/src/utils/shell"
	"fmt"
)

// HardeningPackages returns the APK packages needed for security hardening.
func HardeningPackages(conf *config.Config) []string {
	if !conf.User.EnableHardening {
		return nil
	}
	// ONE package: hardening-config pulls the whole family as apk
	// dependencies (the static kernel hardening, the clamav stack incl.
	// clamav-config, the set-permissions posture). ADR-013 R2. AppArmor is
	// NOT part of this family anymore (ADR-014): it rides base-security-config.
	return []string{"hardening-config"}
}

// SetupHardening applies kernel hardening configuration to the chroot.
func SetupHardening(conf *config.Config) error {
	chroot := conf.Internal.ChrootDir

	// The DEBUG relaxation is independent of hardening — it is its opposite
	// — and must land even when hardening is disabled. Gating it behind the
	// EnableHardening early-return silently dropped the debug cmdline
	// fragment on fixtures with enableHardening=false + enableDebug=true:
	// no loglevel=7 in the assembled UKI (run 2026-11-29T23-01-17Z).
	if err := writeDebugSysctlOverrides(chroot, conf.User.EnableDebug); err != nil {
		return err
	}

	if !conf.User.EnableHardening {
		fmt.Println("[INFO] Hardening disabled, skipping...")
		return nil
	}

	fmt.Println("[INFO] Applying kernel hardening...")

	// the kernel cmdline fragment ships in hardening-config
	// (/etc/kernel/cmdline.d/50-hardening.conf — assembled by SetupBoot)
	// static hardened sysctls + module blacklist + the whole family ship via
	// hardening-config (apk dependency)

	fmt.Println("[INFO] Hardening complete.")
	return nil
}

// writeDebugSysctlOverrides relaxes the four debug-sensitive sysctls when
// enableDebug is set. The file sorts AFTER the hardened drop-ins shipped by
// hardening-config (99-feralos-debug > 99-cmdline-hardening / 98 / 94) —
// sysctl applies the last value per key. Not written without enableDebug:
// the hardened files then stand alone.
func writeDebugSysctlOverrides(chroot string, enableDebug bool) error {
	if !enableDebug {
		return nil
	}
	fmt.Println("[INFO] Writing debug sysctl overrides (relaxed posture)...")
	debug := `kernel.printk=7 4 1 7
kernel.dmesg_restrict=0
kernel.io_uring_disabled=0
vm.memfd_noexec=1`
	if err := shell.WriteFile(chroot, "/etc/sysctl.d/99-feralos-debug.conf", []byte(debug+"\n"), 0644); err != nil {
		return fmt.Errorf("failed to write debug sysctl overrides: %w", err)
	}
	// cmdline.d debug fragment: sorts after 50-hardening.conf — per-key last
	// wins (loglevel=7, dmesg relaxed). booster debug does NOT live here:
	// it is written by internal/boot.go next to the booster.yaml it
	// configures (user directive 2026-11-29).
	cmdlineDebug := `loglevel=7
sysctl.kernel.dmesg_restrict=0`
	if err := shell.WriteFile(chroot, "/etc/kernel/cmdline.d/99-debug.conf", []byte(cmdlineDebug+"\n"), 0644); err != nil {
		return fmt.Errorf("failed to write debug cmdline fragment: %w", err)
	}
	return nil
}
