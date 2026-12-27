package features

import (
	"feralos/src/utils/config"
	"fmt"
)

// Antivirus — the enableAntivirus variable (owner 2026-12-27: split from
// enableHardening): the ClamAV stack (clamd + freshclam + scanner + DB).
// ONE package: clamav-config pulls the whole family as apk dependencies
// AND ships the static configuration (clamd.conf, freshclam.conf, the CVD
// certs dir) — ADR-013 R2. The dinit units ride the installer's conversion
// loop (clamav-daemon-openrc/freshclam-openrc → clamav-daemon-dinit/
// freshclam-dinit); the OpenRC initd files ship in the Alpine packages.
//
// There is no Setup work in Go: every artifact is package-shipped and the
// service enablement (clamd/freshclam: default) rides the clamav-config
// packageLogic key in internal_rules.yaml — dep-installed packages have no
// reachable rules key of their own. This file remains the feature's single
// owner (feature confinement): the packages list and the INFO trail.
func AntivirusPackages(conf *config.Config) []string {
	if !conf.User.EnableAntivirus {
		return nil
	}
	return []string{"clamav-config"}
}

// SetupAntivirus applies the antivirus feature inside the chroot.
// Everything is packaged; the chroot work is only the INFO trail.
func SetupAntivirus(conf *config.Config) error {
	if !conf.User.EnableAntivirus {
		fmt.Println("[INFO] Antivirus disabled, skipping...")
		return nil
	}
	fmt.Println("[INFO] Antivirus: ClamAV stack is package-shipped (clamav-config).")
	return nil
}
