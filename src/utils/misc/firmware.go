package misc

import "fmt"

// MapFirmwareToPackages resolves firmware file names to owning apk packages
// via the fetched index; unmatched files only warn, matched packages are
// emitted deduplicated. Promoted from chrootPhase/internal (owner rule
// 2026-12-29: installer tests live in the harness — the pure helpers they
// exercise are exported here so the harness can import them).
func MapFirmwareToPackages(firmwareFiles []string, index map[string]string) []string {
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
		fmt.Printf("[WARNING] %d firmware files have no matching package\n", len(unmatched))
	}

	packages := make([]string, 0, len(packageMap))
	for pkg := range packageMap {
		packages = append(packages, pkg)
	}
	return packages
}

// Deduplicate collapses ADJACENT duplicates — the caller must pass a sorted
// slice (DetectFirmwarePackages sorts first). Promoted from
// chrootPhase/internal (see MapFirmwareToPackages).
func Deduplicate(slice []string) []string {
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
