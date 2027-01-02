package chrootPhase

import (
	"feralos/src/chrootPhase/desktops"
	"feralos/src/chrootPhase/features"
	"feralos/src/chrootPhase/internal"
	"feralos/src/utils/config"
	"feralos/src/utils/firstboot"
	"feralos/src/utils/shell"
	"fmt"
)

// Run executes all final configuration steps inside Alpine chroot environment.
func Run(conf *config.Config) error {
	i := &conf.Internal
	chroot := i.ChrootDir

	fmt.Println("[INFO] Starting ChrootPhase.Run...")

	// 0. Write resolv.conf BEFORE first apk update (DNS needed for apk).
	// Nameservers from the rules (resolvNameservers; required by
	// LoadInternalRules).
	resolvConf := ""
	for _, ns := range i.ResolvNameservers {
		resolvConf += "nameserver " + ns + "\n"
	}
	if err := shell.WriteFile(chroot, "/etc/resolv.conf", []byte(resolvConf), 0644); err != nil {
		return fmt.Errorf("failed to write resolv.conf: %w", err)
	}

	// 0b. Firmware tool — BUILD ONLY: compile the standalone
	// /opt/feralos/bin/feralos-firmware into the target + chmod (owner
	// directive 2026-12-30: build and execution are SEPARATE steps, the
	// execution happens after the chmod). Always, no feature flag.
	if err := firstboot.SetupFirmware(conf); err != nil {
		return fmt.Errorf("firmware tool setup failed: %w", err)
	}

	// 0c. Firmware tool — EXECUTION: run the built binary inside the chroot
	// (--list) AFTER the chmod; the output = minimal firmware packages for
	// this hardware, consumed by SetupPackages (logged CMD, tolerant:
	// failure/empty → linux-firmware-none).
	firmwarePkgs := internal.DetectFirmwarePackages(chroot)

	// 1. Install packages (apk add)
	if err := internal.SetupPackages(conf, firmwarePkgs); err != nil {
		return fmt.Errorf("package installation failed: %w", err)
	}

	// 1b. Inject EFI sync hook (dual-disk only, runs after packages installed)
	// the EFI mirror commit hook ships as PACKAGE CONTENT (aports
	// efi-sync-hook: /etc/apk/commit_hooks.d/copy-efi.sh — self-guarding,
	// generic linux-* match, and it FIXES the installer-written dead-code
	// pipeline (grep -qE | grep -q could never match); user decision
	// 2026-11-28: no installer-written hooks).

	// 1a. List installed packages
	fmt.Println("[INFO] Installed packages:")
	pkgList, err := shell.ExecuteCmd(chroot, "apk info")
	if err != nil {
		fmt.Printf("[WARNING] Failed to list packages: %v\n", err)
	}

	// 2. Logging: package-shipped (vector-config + vector-dinit, ADR-013).

	// 2b. Security variables (ADR-014): apparmor (the enableApparmor baseline,
	// completeSecurity (enterprise stack) — the static configs are
	// package-shipped (ADR-013); packages + service enablement are
	// rules-driven
	if err := features.SetupApparmor(conf); err != nil {
		return fmt.Errorf("base security setup failed: %w", err)
	}
	if err := features.SetupCompleteSecurity(conf); err != nil {
		return fmt.Errorf("complete security setup failed: %w", err)
	}

	// 2c. Firewall (nftables — ADR-021): package-shipped ruleset + static
	// netfilter-dns-config when encrypted DNS (ADR-023); the installer
	// writes only the variable-dependent SSH exception.
	if err := features.SetupFirewall(conf); err != nil {
		return fmt.Errorf("firewall setup failed: %w", err)
	}

	// 3. Setup network
	if err := internal.SetupNetwork(conf); err != nil {
		return fmt.Errorf("network setup failed: %w", err)
	}

	// 4. Setup misc
	if err := internal.SetupMisc(conf); err != nil {
		return fmt.Errorf("misc setup failed: %w", err)
	}

	// 5. Setup users
	if err := internal.SetupUsers(conf); err != nil {
		return fmt.Errorf("user setup failed: %w", err)
	}

	// 6. Setup services (OpenRC runlevels)
	if err := internal.SetupServices(conf); err != nil {
		return fmt.Errorf("service setup failed: %w", err)
	}

	// 7. Setup nix (optional) — must run before desktop setup so nix-installed
	// binaries are available for configuration steps (DMS is a native apk
	// since feralos-aports dux-shell; nix is an explicit enableNix feature).
	if err := features.SetupNix(conf); err != nil {
		return fmt.Errorf("nix setup failed: %w", err)
	}

	// 8. Setup flatpak (optional) — installs flatpak apps from flathub
	if err := features.SetupFlatpak(conf); err != nil {
		return fmt.Errorf("flatpak setup failed: %w", err)
	}

	// 8a. D-Bus supervision audit — INSTALL pass. Runs BEFORE the desktop
	// setup because the desktop's user boot.d linking loop links units
	// shipped by audit-installed packages (R1b: zero supervision packages
	// in the rules — oo7-server-user-dinit, xdg-desktop-portal-user-dinit,
	// ... arrive here via the audit's apk fallback). Its "core session
	// infra" WARN lines reflect the not-yet-linked state — expected at
	// this point; the FINAL state is reported by the second audit
	// invocation at step 16 (chroot tail, immediately before the edge
	// install). Same binary, untouched; --no-fail on every invocation.
	if err := internal.SetupDbusAudit(conf); err != nil {
		fmt.Printf("[WARNING] D-Bus audit: %v\n", err)
	}

	// 9. Setup desktop environment (configurations — kde/gnome need none)
	if err := desktops.Setup(conf); err != nil {
		return fmt.Errorf("desktop setup failed: %w", err)
	}

	// 9b. DNS (ADR-023): final resolv.conf (encrypted → 127.0.0.1, plain →
	// dns.nameservers) + NetworkManager DNS-management drop-in when NM is
	// installed. After desktops.Setup (last writer of resolv.conf).
	if err := features.SetupDNS(conf); err != nil {
		return fmt.Errorf("DNS setup failed: %w", err)
	}

	// 10. Setup zswap (server always enabled; other layouts toggleable)
	if err := features.SetupZswapServer(conf); err != nil {
		return fmt.Errorf("zswap server setup failed: %w", err)
	}
	if err := features.SetupZswap(conf); err != nil {
		return fmt.Errorf("zswap setup failed: %w", err)
	}

	// 11. Setup storage
	if err := internal.SetupStorage(conf); err != nil {
		return fmt.Errorf("storage setup failed: %w", err)
	}

	// 12. Setup hardening
	if err := features.SetupHardening(conf); err != nil {
		return fmt.Errorf("hardening failed: %w", err)
	}

	// 12b. Setup antivirus (ClamAV — owner 2026-12-27 split from hardening)
	if err := features.SetupAntivirus(conf); err != nil {
		return fmt.Errorf("antivirus failed: %w", err)
	}

	// 13. Setup podman (rootless containers)
	if err := features.SetupPodman(conf); err != nil {
		return fmt.Errorf("podman setup failed: %w", err)
	}

	// 14. Setup boot (booster config, cmdline, hooks)
	if err := internal.SetupBoot(conf); err != nil {
		return fmt.Errorf("boot setup failed: %w", err)
	}

	// 15. Build unsigned UKI
	fmt.Println("[INFO] Building unsigned UKI...")
	if err := internal.BuildUKI(conf); err != nil {
		return fmt.Errorf("UKI build failed: %w", err)
	}

	// 16. D-Bus supervision audit — REPORT pass (final boot state). Second
	// invocation of the same untouched binary: after EVERYTHING else in the
	// chroot (package installs, flatpak/nix, desktop setup AND the boot.d
	// linking fed by the step-8a install pass), so the "core session infra"
	// section reports real OKs — any WARN here is a genuine regression.
	// MUST run immediately BEFORE SetupEdgeRepos: the audit's apk fallback
	// must resolve against stable-only repos — the edge add (transaction-local
	// repos) is the LAST apk operation of the install. Exit 1 (aports gap) is
	// a WARNING, never an install failure.
	if err := internal.SetupDbusAudit(conf); err != nil {
		fmt.Printf("[WARNING] D-Bus audit: %v\n", err)
	}

	// 17. extraPackagesEdge (transaction-local edge repos → install) —
	// LAST chroot step before unmounting: the base install completes from
	// stable repos first; placed immediately after the audit so the audit's
	// apk fallback always resolves against stable-only repos. Hard failure
	// by design.
	if err := features.SetupEdgeRepos(conf); err != nil {
		return fmt.Errorf("edge repositories setup failed: %w", err)
	}

	// 18. AIDE baseline database (completeSecurity, ADR-014) — AFTER the edge
	// install (the last step that can touch watched paths): the baseline must
	// capture the FINAL filesystem state or every install-time change would
	// surface as first-boot drift. Non-fatal (WARNING) — the harness check on
	// /var/lib/aide/aide.db is the strict signal.
	features.BaselineAide(conf, pkgList)

	fmt.Println("[INFO] ChrootPhase.Run completed successfully.")
	return nil
}
