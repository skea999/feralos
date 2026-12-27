package features

import (
	"feralos/src/utils/config"
	"fmt"
)

// HardeningPackages returns the APK packages needed for security hardening.
func HardeningPackages(conf *config.Config) []string {
	if !conf.User.EnableHardening {
		return nil
	}
	// ONE package: hardening-config pulls the family as apk dependencies
	// (the static kernel hardening + the set-permissions posture). ADR-013
	// R2. AppArmor is NOT part of this family (ADR-014): it rides
	// base-security-config. ClamAV is NOT part of this family (owner
	// 2026-12-27): it rides clamav-config via enableAntivirus.
	return []string{"hardening-config"}
}

// SetupHardening applies kernel hardening configuration to the chroot.
func SetupHardening(conf *config.Config) error {
	if !conf.User.EnableHardening {
		fmt.Println("[INFO] Hardening disabled, skipping...")
		return nil
	}

	fmt.Println("[INFO] Applying kernel hardening...")
	// EVERYTHING ships via the hardening-config package (the kernel cmdline
	// fragment /etc/kernel/cmdline.d/50-hardening.conf — assembled by
	// SetupBoot — the hardened sysctls, the module blacklist). The step has
	// nothing installer-written left: the debug relaxation lives in
	// internal/boot.go (enableDebug). ClamAV is owned by features/antivirus.go
	// (enableAntivirus, owner 2026-12-27 split).
	fmt.Println("[INFO] Hardening complete.")
	return nil
}
