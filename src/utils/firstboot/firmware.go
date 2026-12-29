package firstboot

import "feralos/src/utils/config"

// SetupFirmware compiles the standalone firmware tool host-side and builds
// it into the target at /opt/feralos/bin/feralos-firmware — ALWAYS, no
// feature flag (owner directive 2026-12-30). Not a firstBoot program: the
// installer compiles it at the START of chrootPhase and runs it there
// (--list) to pick the minimal firmware packages; a user who adds hardware
// later runs it manually on the live system to install the firmware needed.
func SetupFirmware(conf *config.Config) error {
	return buildBinary(conf, "firmware", "./firmware/")
}
