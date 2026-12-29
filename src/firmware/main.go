package main

import (
	"fmt"
	"os"
	"sort"
	"strings"

	"feralos/src/utils/shell"
)

// feralos-firmware — standalone firmware tool, built as its own binary and
// shipped ALWAYS at /opt/feralos/bin/feralos-firmware (owner directive
// 2026-12-30). NOT a firstBoot program: the installer compiles it at the
// start of chrootPhase and runs it there (--list) to pick the minimal
// firmware packages; a user who adds hardware later runs it manually on the
// live system (default mode) to install the firmware the new hardware needs.
//
// Moved out of chrootPhase/internal (single implementation; the installer
// executes this binary instead of linking the logic).
//
// Usage:
//
//	feralos-firmware --list   print needed firmware packages, one per line
//	                          (machine-readable: logs go to stderr)
//	feralos-firmware          detect and apk add the missing firmware
//	                          packages (root required)
//	feralos-firmware --help   this text

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "--help", "-h":
			usage()
			return
		case "--list":
			// machine mode: ONLY package names on stdout (the installer
			// parses stdout); logs/warnings go to stderr.
			for _, p := range detectFirmwarePackages(true) {
				fmt.Println(p)
			}
			return
		}
	}

	if os.Geteuid() != 0 {
		fmt.Fprintln(os.Stderr, "feralos-firmware: root required (apk add firmware packages)")
		os.Exit(1)
	}

	if err := installMissingFirmware(); err != nil {
		fmt.Fprintf(os.Stderr, "feralos-firmware: %v\n", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Println(`feralos-firmware — detect the hardware and manage linux-firmware packages

  feralos-firmware           detect the current hardware and apk add the
                             missing firmware packages (run as root after
                             adding hardware)
  feralos-firmware --list    print the needed firmware packages, one per
                             line (used by the installer)
  feralos-firmware --help    show this help`)
}

// installMissingFirmware detects the required packages and installs only the
// ones not already present (apk add).
func installMissingFirmware() error {
	needed := detectFirmwarePackages(false)
	var missing []string
	for _, p := range needed {
		if p == "linux-firmware-none" {
			continue
		}
		if _, err := shell.ExecSilent("", fmt.Sprintf("apk info -e %s >/dev/null 2>&1", p)); err != nil {
			missing = append(missing, p)
		}
	}
	if len(missing) == 0 {
		fmt.Println("firmware: all needed firmware packages are already installed")
		return nil
	}
	fmt.Printf("firmware: installing %s\n", strings.Join(missing, " "))
	if _, err := shell.ExecuteCmd("", "apk add "+strings.Join(missing, " ")); err != nil {
		return fmt.Errorf("apk add firmware packages: %w", err)
	}
	return nil
}

// detectFirmwarePackages detects hardware and returns minimal firmware
// packages. With machine set, progress/warning lines go to stderr so stdout
// carries only the package list (the installer parses it).
func detectFirmwarePackages(machine bool) []string {
	logOut := os.Stdout
	if machine {
		logOut = os.Stderr
	}

	modules := detectActiveModules()
	if len(modules) == 0 {
		return []string{"linux-firmware-none"}
	}

	firmwareFiles := extractNeededFirmware(modules)
	if len(firmwareFiles) == 0 {
		return []string{"linux-firmware-none"}
	}

	index := buildFirmwarePackageIndex()
	if len(index) == 0 {
		return []string{"linux-firmware-none"}
	}

	packages := mapFirmwareToPackages(firmwareFiles, index, logOut)
	if len(packages) == 0 {
		return []string{"linux-firmware-none"}
	}

	sort.Strings(packages)
	packages = deduplicate(packages)

	fmt.Fprintf(logOut, "[INFO] Firmware packages: %s\n", strings.Join(packages, ", "))
	return packages
}

func detectActiveModules() []string {
	moduleMap := make(map[string]bool)

	driverLinksCmd := "ls /sys/bus/*/devices/*/driver 2>/dev/null || true"
	if out, err := shell.ExecSilent("", driverLinksCmd); err == nil {
		for _, line := range strings.Split(out, "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			readlinkCmd := fmt.Sprintf("readlink %s 2>/dev/null || true", line)
			if target, err := shell.ExecSilent("", readlinkCmd); err == nil {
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
	if out, err := shell.ExecSilent("", busDirsCmd); err == nil {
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
			if entries, err := shell.ExecSilent("", entriesCmd); err == nil {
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

func extractNeededFirmware(modules []string) []string {
	firmwareMap := make(map[string]bool)

	for _, mod := range modules {
		cmd := fmt.Sprintf("modinfo -F firmware %s 2>/dev/null || true", mod)
		if out, err := shell.ExecSilent("", cmd); err == nil {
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

func buildFirmwarePackageIndex() map[string]string {
	index := make(map[string]string)

	_, _ = shell.ExecSilent("", "apk update >/dev/null 2>&1 || true")

	searchCmd := "apk search -q 'linux-firmware-*' 2>/dev/null || true"
	pkgList, err := shell.ExecSilent("", searchCmd)
	if err != nil {
		return index
	}

	for _, pkg := range strings.Split(pkgList, "\n") {
		pkg = strings.TrimSpace(pkg)
		if pkg == "" || strings.Contains(pkg, " ") {
			continue
		}

		fetchCmd := fmt.Sprintf("apk fetch -q --stdout %s 2>/dev/null | tar -tz 2>/dev/null | grep '^lib/firmware/' || true", pkg)
		if out, err := shell.ExecSilent("", fetchCmd); err == nil {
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

func mapFirmwareToPackages(firmwareFiles []string, index map[string]string, logOut *os.File) []string {
	packageMap := make(map[string]bool)
	var unmatched []string

	for _, fw := range firmwareFiles {
		if pkg, ok := index[fw]; ok {
			packageMap[pkg] = true
		} else {
			unmatched = append(unmatched, fw)
		}
	}

	if len(unmatched) > 0 {
		fmt.Fprintf(logOut, "[WARNING] %d firmware files have no matching package\n", len(unmatched))
	}

	packages := make([]string, 0, len(packageMap))
	for pkg := range packageMap {
		packages = append(packages, pkg)
	}
	return packages
}

func deduplicate(slice []string) []string {
	if len(slice) == 0 {
		return slice
	}
	result := []string{slice[0]}
	for i := 1; i < len(slice); i++ {
		if slice[i] != slice[i-1] {
			result = append(result, slice[i])
		}
	}
	return result
}
