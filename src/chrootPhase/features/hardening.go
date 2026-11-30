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
	// ONE package: hardening-config pulls the whole family as apk
	// dependencies (the static kernel hardening, the clamav stack incl.
	// clamav-config, the set-permissions posture). ADR-013 R2. AppArmor is
	// NOT part of this family anymore (ADR-014): it rides base-security-config.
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
	// SetupBoot — the hardened sysctls, the module blacklist, the clamav
	// family). The step has nothing installer-written left: the debug
	// relaxation lives in internal/boot.go (enableDebug).
	fmt.Println("[INFO] Hardening complete.")
	return nil
}
