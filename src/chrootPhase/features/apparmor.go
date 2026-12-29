package features

import (
	"feralos/src/utils/config"
	"fmt"
)

// AppArmor — the enableApparmor variable (ADR-014; renamed from
// baseSecurity, ADR-022 2026-12-29 — the name says WHAT it is).
// ONE package: apparmor-config pulls the whole family as apk
// dependencies (the AppArmor stack + the LSM cmdline fragment with the UKI
// rebuild trigger). ADR-013 R2 — complete functionality in one package.
//
// There is no Setup work in Go: every artifact is package-shipped (the
// cmdline fragment + trigger in the aports package) and the service
// enablement (apparmor: boot) rides the apparmor-config packageLogic
// key in internal_rules.yaml — dep-installed packages have no reachable
// rules key of their own (the clamav/hardening pattern). This file exists
// as the feature's single owner (feature confinement): the packages list
// and the INFO trail.
func ApparmorPackages(conf *config.Config) []string {
	if !conf.User.EnableApparmor {
		return nil
	}
	return []string{"apparmor-config"}
}

// SetupApparmor applies the apparmor feature inside the chroot.
// Everything is packaged; the chroot work is only the INFO trail.
func SetupApparmor(conf *config.Config) error {
	if !conf.User.EnableApparmor {
		fmt.Println("[INFO] AppArmor disabled, skipping...")
		return nil
	}
	fmt.Println("[INFO] AppArmor baseline is package-shipped (apparmor-config).")
	return nil
}
