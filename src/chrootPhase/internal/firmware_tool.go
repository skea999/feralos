package internal

import (
	"strings"

	"feralos/src/utils/shell"
)

// detectFirmwareViaTool runs the shipped standalone binary
// /opt/feralos/bin/feralos-firmware --list inside the chroot and parses the
// package list (one per line). The binary is built into the chroot at the
// start of chrootPhase (utils/firstboot.SetupFirmware) — the installer does
// NOT link the firmware logic anymore (owner directive 2026-12-30).
// Tolerant like the old in-process detector: any failure or empty output
// falls back to linux-firmware-none (the empty Alpine meta package).
func detectFirmwareViaTool(chroot string) []string {
	out, err := shell.ExecSilent(chroot, "/opt/feralos/bin/feralos-firmware --list")
	if err != nil {
		return []string{"linux-firmware-none"}
	}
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
