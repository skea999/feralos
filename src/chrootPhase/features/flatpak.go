package features

import (
	"feralos/src/utils/config"
	"feralos/src/utils/shell"
	"fmt"
	"strings"
)

// FlatpakPackages returns the APK packages needed for Flatpak.
// Returns ["flatpak"] when any flatpak apps are requested OR enableFlatpak
// is set (the runtime-only case: no apps, the remote ready for manual
// installs — owner 2026-12-12, mirrors enableNix), enabling the flatpak
// runtime inside the chroot.
func FlatpakPackages(conf *config.Config) []string {
	if !conf.User.EnableFlatpak && len(conf.User.FlatpakPackages) == 0 {
		return nil
	}
	return []string{"flatpak"}
}

// SetupFlatpak configures Flathub remote and installs requested flatpak apps.
func SetupFlatpak(conf *config.Config) error {
	if !conf.User.EnableFlatpak && len(conf.User.FlatpakPackages) == 0 {
		fmt.Println("[INFO] Flatpak disabled (enableFlatpak false, no flatpakPackages), skipping...")
		return nil
	}

	chroot := conf.Internal.ChrootDir
	fmt.Println("[INFO] Configuring Flatpak...")

	// Add Flathub remote (idempotent). The descriptor carries the GPG key.
	if _, err := shell.ExecuteCmdArgs(chroot, "flatpak", "remote-add", "--if-not-exists", "--from", "flathub", "https://flathub.org/repo/flathub.flatpakrepo"); err != nil {
		fmt.Printf("[WARNING] Failed to add flathub remote: %v\n", err)
		// continue — remote may already exist or network transient
	}
	// The flatpak cache (owner 2026-12-12 — the apk-cache equivalent): when
	// the harness injected flathubMirrorUrl, repoint the remote at the
	// runner's caching mirror — the objects come from the persistent cache,
	// the GPG verification stays (the key came with the descriptor; the
	// mirror proxies the signed summary verbatim). Empty = live flathub.
	if conf.User.FlathubMirrorUrl != "" {
		fmt.Printf("[INFO] Flathub mirror set: %s\n", conf.User.FlathubMirrorUrl)
		if _, err := shell.ExecuteCmdArgs(chroot, "flatpak", "remote-modify", "--url="+conf.User.FlathubMirrorUrl, "flathub"); err != nil {
			fmt.Printf("[WARNING] Failed to repoint flathub at the mirror: %v\n", err)
			// continue — a live flathub install still works
		}
	}

	// Install each flatpak app: entries are "flathub:com.foo.Bar" or "com.foo.Bar"
	for _, entry := range conf.User.FlatpakPackages {
		if strings.TrimSpace(entry) == "" {
			continue
		}
		remote, appID, ok := strings.Cut(entry, ":")
		if !ok {
			remote = "flathub"
			appID = entry
		}
		if remote == "" {
			remote = "flathub"
		}
		if appID == "" {
			fmt.Printf("[WARNING] Skipping empty flatpak entry %q\n", entry)
			continue
		}
		fmt.Printf("[INFO] Installing flatpak %s from %s\n", appID, remote)
		// Use non-interactive install; allow failure per-package (network, etc.)
		if _, err := shell.ExecuteCmdArgs(chroot, "flatpak", "install", "-y", "--noninteractive", remote, appID); err != nil {
			fmt.Printf("[WARNING] Failed to install flatpak %s: %v\n", appID, err)
			continue
		}
	}

	fmt.Println("[INFO] Flatpak configured.")
	return nil
}
