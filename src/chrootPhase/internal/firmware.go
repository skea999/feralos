package internal

import (
	"feralos/src/utils/misc"
	"feralos/src/utils/shell"
	"fmt"
	"sort"
	"strings"
)

// DetectFirmwarePackages detects hardware and returns minimal firmware packages.
func DetectFirmwarePackages(chroot string) []string {
	modules := detectActiveModules(chroot)
	if len(modules) == 0 {
		return []string{"linux-firmware-none"}
	}

	firmwareFiles := extractNeededFirmware(chroot, modules)
	if len(firmwareFiles) == 0 {
		return []string{"linux-firmware-none"}
	}

	index := buildFirmwarePackageIndex(chroot)
	if len(index) == 0 {
		return []string{"linux-firmware-none"}
	}

	packages := misc.MapFirmwareToPackages(firmwareFiles, index)
	if len(packages) == 0 {
		return []string{"linux-firmware-none"}
	}

	sort.Strings(packages)
	packages = misc.Deduplicate(packages)

	fmt.Printf("[INFO] Firmware packages: %s\n", strings.Join(packages, ", "))
	return packages
}

func detectActiveModules(chroot string) []string {
	moduleMap := make(map[string]bool)

	driverLinksCmd := "ls /sys/bus/*/devices/*/driver 2>/dev/null || true"
	if out, err := shell.ExecSilent(chroot, driverLinksCmd); err == nil {
		for _, line := range strings.Split(out, "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			readlinkCmd := fmt.Sprintf("readlink %s 2>/dev/null || true", line)
			if target, err := shell.ExecSilent(chroot, readlinkCmd); err == nil {
				target = strings.TrimSpace(target)
				if target != "" {
					mod := target[strings.LastIndex(target, "/")+1:]
					if mod != "" {
						moduleMap[mod] = true
					}
				}
			}
		}
	}

	busDirsCmd := "ls -d /sys/bus/*/drivers/*/ 2>/dev/null || true"
	if out, err := shell.ExecSilent(chroot, busDirsCmd); err == nil {
		for _, busDir := range strings.Split(out, "\n") {
			busDir = strings.TrimSpace(busDir)
			if busDir == "" {
				continue
			}

			mod := busDir[strings.LastIndex(busDir[:len(busDir)-1], "/")+1 : len(busDir)-1]
			if mod == "" {
				continue
			}

			entriesCmd := fmt.Sprintf("ls %s 2>/dev/null || true", busDir)
			if entries, err := shell.ExecSilent(chroot, entriesCmd); err == nil {
				hasDevices := false
				for _, entry := range strings.Split(entries, "\n") {
					entry = strings.TrimSpace(entry)
					switch entry {
					case mod, "uevent", "module", "new_id", "bind", "unbind", "probe", "remove_id":
						continue
					default:
						if entry != "" {
							hasDevices = true
							break
						}
					}
				}
				if hasDevices {
					moduleMap[mod] = true
				}
			}
		}
	}

	modules := make([]string, 0, len(moduleMap))
	for mod := range moduleMap {
		modules = append(modules, mod)
	}
	sort.Strings(modules)
	return modules
}

func extractNeededFirmware(chroot string, modules []string) []string {
	firmwareMap := make(map[string]bool)

	for _, mod := range modules {
		cmd := fmt.Sprintf("modinfo -F firmware %s 2>/dev/null || true", mod)
		if out, err := shell.ExecSilent(chroot, cmd); err == nil {
			for _, fw := range strings.Split(out, "\n") {
				fw = strings.TrimSpace(fw)
				if fw != "" {
					firmwareMap[fw] = true
				}
			}
		}
	}

	firmwareFiles := make([]string, 0, len(firmwareMap))
	for fw := range firmwareMap {
		firmwareFiles = append(firmwareFiles, fw)
	}
	sort.Strings(firmwareFiles)
	return firmwareFiles
}

func buildFirmwarePackageIndex(chroot string) map[string]string {
	index := make(map[string]string)

	_, _ = shell.ExecSilent(chroot, "apk update >/dev/null 2>&1 || true")

	searchCmd := "apk search -q 'linux-firmware-*' 2>/dev/null || true"
	pkgList, err := shell.ExecSilent(chroot, searchCmd)
	if err != nil {
		return index
	}

	for _, pkg := range strings.Split(pkgList, "\n") {
		pkg = strings.TrimSpace(pkg)
		if pkg == "" || strings.Contains(pkg, " ") {
			continue
		}

		fetchCmd := fmt.Sprintf("apk fetch -q --stdout %s 2>/dev/null | tar -tz 2>/dev/null | grep '^lib/firmware/' || true", pkg)
		if out, err := shell.ExecSilent(chroot, fetchCmd); err == nil {
			for _, line := range strings.Split(out, "\n") {
				line = strings.TrimSpace(line)
				if strings.HasPrefix(line, "lib/firmware/") {
					fw := strings.TrimPrefix(line, "lib/firmware/")
					if fw != "" {
						index[fw] = pkg
					}
				}
			}
		}
	}

	return index
}
