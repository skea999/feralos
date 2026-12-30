package internal

import (
	"strings"

	"feralos/src/utils/shell"
)

// DetectFirmwarePackages runs the shipped standalone binary
// /opt/feralos/bin/feralos-firmware --list inside the chroot and parses the
// package list (one per line). Called by chrootPhase.Run as its own step
// (0c) AFTER the build+chmod (step 0b, utils/firstboot.SetupFirmware) — the
// installer does NOT link the firmware logic anymore (owner directive
// 2026-12-30). Logged via ExecuteCmdWithAllowFail (the command shows up in
// the log) and tolerant like the old in-process detector: any failure or
// empty output falls back to linux-firmware-none (the empty Alpine meta
// package).
func DetectFirmwarePackages(chroot string) []string {
	out, _ := shell.ExecuteCmdWithAllowFail(chroot, "/opt/feralos/bin/feralos-firmware --list", true, false)
	pkgs := make([]string, 0, strings.Count(out, "\n")+1)
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		pkgs = append(pkgs, line)
	}
	if len(pkgs) == 0 {
		return []string{"linux-firmware-none"}
	}
	return pkgs
}
