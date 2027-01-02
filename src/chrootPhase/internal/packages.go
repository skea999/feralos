package internal

import (
	"feralos/src/chrootPhase/features"
	"feralos/src/utils/config"
	"feralos/src/utils/logic"
	"feralos/src/utils/shell"
	"fmt"
	"path"
	"strings"
)

// InstallDummyPackages creates dummy packages for replaced C packages.
func InstallDummyPackages(conf *config.Config) error {
	chroot := conf.Internal.ChrootDir
	dummies := conf.Internal.DummyPackages
	provides := conf.Internal.ProvidePackages
	if len(dummies) == 0 && len(provides) == 0 {
		return nil
	}

	fmt.Println("[INFO] Installing dummy packages (memory-safe replacements)...")

	for replacement, rule := range dummies {
		replaced := rule.Replace
		binName := replacement
		if rule.Bin != "" {
			binName = rule.Bin
		}
		replacementBin := "/usr/bin/" + binName

		if err := createDummySymlinkPackage(chroot, replaced, replacementBin); err != nil {
			fmt.Printf("[WARNING] Failed to create dummy %s: %v\n", replaced, err)
			continue
		}
	}

	for _, pkgName := range provides {
		if err := createProvideDummy(chroot, pkgName); err != nil {
			fmt.Printf("[WARNING] Failed to create provide dummy %s: %v\n", pkgName, err)
			continue
		}
	}

	return nil
}

// appendUnique moved to utils/logic.AppendUnique (shared with logic.go —
// the bodies were byte-identical).

func createProvideDummy(chroot, pkgName string) error {
	fmt.Printf("[INFO] Creating provide dummy: %s v999 (empty)\n", pkgName)

	apkPath := fmt.Sprintf("/tmp/provide-%s.apk", pkgName)
	_, _ = shell.ExecuteCmdArgs(chroot, "rm", "-rf", apkPath)

	if _, err := shell.ExecuteCmdArgs(chroot, "apk", "mkpkg", "--info", "name:"+pkgName, "--info", "version:999", "--info", "description:Dummy "+pkgName+" for dependency satisfaction", "--info", "arch:noarch", "--output", apkPath); err != nil {
		return fmt.Errorf("apk mkpkg failed for %s: %w", pkgName, err)
	}

	if _, err := shell.ExecuteCmdArgs(chroot, "apk", "add", "--allow-untrusted", apkPath); err != nil {
		return fmt.Errorf("failed to install provide dummy %s: %w", pkgName, err)
	}

	verify, _ := shell.ExecuteCmd(chroot, "apk info -e "+pkgName+" 2>/dev/null && echo INSTALLED || echo NOT_INSTALLED")
	if strings.Contains(verify, "INSTALLED") {
		fmt.Printf("[INFO] Provide dummy %s v999 installed\n", pkgName)
	} else {
		fmt.Printf("[WARNING] Provide dummy %s may not be properly installed\n", pkgName)
	}

	_, _ = shell.ExecuteCmdArgs(chroot, "rm", "-rf", apkPath)
	return nil
}

// createDummySymlinkPackage creates a symlink from replaced to replacement binary inside an APK package.
func createDummySymlinkPackage(chroot, replacedPkg, replacementBin string) error {
	tmpDir := fmt.Sprintf("/tmp/dummy-%s", replacedPkg)
	apkPath := fmt.Sprintf("/tmp/dummy-%s.apk", replacedPkg)
	replacedBin := fmt.Sprintf("/usr/bin/%s", replacedPkg)

	_, _ = shell.ExecuteCmdArgs(chroot, "rm", "-rf", tmpDir, apkPath)

	if _, err := shell.ExecuteCmdArgs(chroot, "mkdir", "-p", tmpDir+"/usr/bin"); err != nil {
		return fmt.Errorf("failed to create dir: %w", err)
	}

	// Create symlink inside package content
	if _, err := shell.ExecuteCmdArgs(chroot, "ln", "-s", replacementBin, tmpDir+replacedBin); err != nil {
		return fmt.Errorf("failed to create symlink %s → %s: %w", replacedBin, replacementBin, err)
	}

	desc := fmt.Sprintf("Dummy %s replaced by %s", replacedPkg, replacementBin)

	infoName := fmt.Sprintf("name:%s", replacedPkg)
	if _, err := shell.ExecuteCmdArgs(chroot, "apk", "mkpkg", "--files", tmpDir, "--info", infoName, "--info", "version:999", "--info", "description:"+desc, "--info", "arch:noarch", "--output", apkPath); err != nil {
		return fmt.Errorf("apk mkpkg failed for %s: %w", replacedPkg, err)
	}

	if _, err := shell.ExecuteCmdArgs(chroot, "apk", "add", "--allow-untrusted", apkPath); err != nil {
		return fmt.Errorf("failed to install dummy %s: %w", replacedPkg, err)
	}

	verify, _ := shell.ExecuteCmd(chroot, "apk info -e "+replacedPkg+" 2>/dev/null && echo INSTALLED || echo NOT_INSTALLED")
	if strings.Contains(verify, "INSTALLED") {
		fmt.Printf("[INFO] Dummy %s v999 installed (symlink → %s)\n", replacedPkg, replacementBin)
	} else {
		fmt.Printf("[WARNING] Dummy %s may not be properly installed\n", replacedPkg)
	}

	_, _ = shell.ExecuteCmdArgs(chroot, "rm", "-rf", tmpDir, apkPath)
	return nil
}

// installed reports whether pkg is installed via a per-candidate
// `apk info -e` probe (yes/no). The former ONE full `apk info` dump for the
// whole list wrote ~1000 package names into installer.log per coupling pass
// (plus one more dump after every coupled install) — pure noise for the
// log_errors check; the features package carries its own pkgInstalled copy
// — importing internal from features would create an import cycle via
// internal/packages.go → features).
func installed(chroot, pkg string) bool {
	out, _ := shell.ExecuteCmd(chroot, "apk info -e "+pkg+" 2>/dev/null && echo yes || echo no")
	return strings.Contains(out, "yes")
}

// applyInstallCouplings applies the packageLogic install couplings at
// RUNTIME against the live pkg list: any INSTALLED package whose rules key
// carries `packages` pulls them (owner directive: clamav-daemon →
// freshclam). The config-load pass cannot see these keys — dep-installed
// packages are not in AllPackages. Loops to stability for chained keys.
// Only the `packages` field is applied here: services/groups/modules have
// their own mechanisms.
func applyInstallCouplings(chroot string, conf *config.Config) error {
	for {
		added := false
		for name := range conf.Internal.PackageLogic {
			rule := conf.Internal.PackageLogic[name]
			if len(rule.Packages) == 0 {
				continue
			}
			if !installed(chroot, name) {
				continue
			}
			for _, p := range rule.Packages {
				if installed(chroot, p) {
					continue
				}
				fmt.Printf("[INFO] Install coupling: %s → %s\n", name, p)
				if _, addErr := shell.ExecuteCmdArgs(chroot, "apk", "add", p); addErr != nil {
					return fmt.Errorf("coupled install %s (from %s): %w", p, name, addErr)
				}
				// Issue #7: a pass counts as progress only when the package
				// is REALLY installed now. A best-effort run (ignoreErrors)
				// swallows the apk add error (runWithRetry returns nil after
				// 3 failed attempts), so a failing repository would set
				// added=true on a package that never landed and retry the
				// same pass forever. A failed coupling = one WARNING, the
				// loop ends, the missing package surfaces in verification.
				if installed(chroot, p) {
					added = true
				} else {
					fmt.Printf("[WARNING] Install coupling failed: %s (from %s) not installed — continuing\n", p, name)
				}
			}
		}
		if !added {
			return nil
		}
	}
}

// SetupPackages installs all required packages inside the chroot.
// SetupPackages installs the package set. firmwarePkgs = the list returned
// by DetectFirmwarePackages (chrootPhase step 0c — the standalone firmware
// tool already ran, execution separated from its build).
func SetupPackages(conf *config.Config, firmwarePkgs []string) error {
	shell.SetCaller("packages")
	chroot := conf.Internal.ChrootDir
	u := conf.User

	fmt.Println("[INFO] Installing packages...")

	// Ensure /lib/modules exists before apk add (flatpak and others check it)
	if _, err := shell.ExecuteCmd(chroot, "mkdir -p /lib/modules"); err != nil {
		fmt.Printf("[WARNING] Failed to create /lib/modules: %v\n", err)
	}

	// /tmp + /var/tmp FHS modes (1777) are enforced at layout time
	// (misc.SetTempDirModes — fresh subvolume roots come up 0755).

	// FeralOS repo: bootstrap ALWAYS (not dinit-gated) — desktop packages
	// (dux-shell, quickshell, cli11) also come from feralos-aports. The
	// keyring adds the signing key + repositories.d entry; the following
	// `apk update` picks the new repo up (apk-tools 3 resolves from cache).
	// URL from the rules (feralosRepo.keyringUrl; LoadInternalRules requires
	// it non-empty).
	// feralosRepoUrl override (pages-race hardening): the harness serves
	// the repo from the last green aports CI artifact, so a live Pages
	// deploy can never swap the APKINDEX mid-install.
	repoBase := strings.TrimRight(conf.User.FeralosRepoURL, "/")
	if repoBase != "" {
		fmt.Printf("[INFO] FeralOS repo override active: %s\n", repoBase)
	}
	if err := bootstrapFeralosRepo(chroot, conf.Internal.FeralosRepo.KeyringURL, repoBase); err != nil {
		return fmt.Errorf("feralos repo bootstrap failed: %w", err)
	}

	if _, err := shell.ExecuteCmdArgs(chroot, "apk", "update"); err != nil {
		return fmt.Errorf("apk update failed: %w", err)
	}

	if err := InstallDummyPackages(conf); err != nil {
		fmt.Printf("[WARNING] Dummy package installation failed: %v\n", err)
	}

	var allPkgs []string
	allPkgs = append(allPkgs, u.AllPackages...)

	cpuInfo, _ := shell.ExecuteCmdArgs(chroot, "cat", "/proc/cpuinfo")
	// Microcode package per CPU vendor (the microcodeByCPU facts — the
	// internal_rules microcode map is GONE, the values were constants).
	if strings.Contains(cpuInfo, "AMD") {
		allPkgs = append(allPkgs, microcodeByCPU["amd"].Package)
	} else if strings.Contains(cpuInfo, "GenuineIntel") {
		allPkgs = append(allPkgs, microcodeByCPU["intel"].Package)
	}

	allPkgs = append(allPkgs, firmwarePkgs...)

	// Nix packages (owned by features/nix.go — auto-enables if rules request nixPackages)
	allPkgs = append(allPkgs, features.NixPackages(conf)...)

	// Security-variable packages (ADR-014, each owned by its features/ file):
	// apparmor (enableApparmor), completeSecurity (enterprise stack), hardening
	// (static kernel hardening + set-permissions), antivirus (ClamAV stack —
	// owner 2026-12-27 split)
	allPkgs = append(allPkgs, features.ApparmorPackages(conf)...)
	allPkgs = append(allPkgs, features.CompleteSecurityPackages(conf)...)

	// Hardening packages (owned by features/hardening.go)
	allPkgs = append(allPkgs, features.HardeningPackages(conf)...)

	// Antivirus packages (owned by features/antivirus.go)
	allPkgs = append(allPkgs, features.AntivirusPackages(conf)...)

	// Firewall packages (owned by features/firewall.go): Alpine nftables,
	// rules + service enablement via internal_rules packageLogic;
	// netfilter-dns-config added only when dns.encrypted.
	allPkgs = append(allPkgs, features.FirewallPackages(conf)...)

	// DNS packages (owned by features/dns.go, ADR-023): Alpine
	// dnscrypt-proxy when dns.encrypted; packageLogic key dnscrypt-proxy.
	allPkgs = append(allPkgs, features.DNSPackages(conf)...)

	// Feature-gated appends BYPASS logic.ApplyRules (it already iterated
	// AllPackages in main before these existed): re-apply the rules entries
	// for the late-added names so their services/groups/modules fire —
	// without this, the family enablement never happens (harness
	// 2026-11-15T16-07-11Z: zero boot.d links, jail-less daemons). ADR-014:
	// apparmor-config + complete-security-config follow the same
	// family-key pattern (dep-installed packages have no reachable key).
	for _, pkg := range features.ApparmorPackages(conf) {
		if rule, ok := conf.Internal.PackageLogic[pkg]; ok {
			logic.ApplyRule(&u, &rule)
		}
	}
	for _, pkg := range features.CompleteSecurityPackages(conf) {
		if rule, ok := conf.Internal.PackageLogic[pkg]; ok {
			logic.ApplyRule(&u, &rule)
		}
	}
	for _, pkg := range features.HardeningPackages(conf) {
		if rule, ok := conf.Internal.PackageLogic[pkg]; ok {
			logic.ApplyRule(&u, &rule)
		}
	}
	for _, pkg := range features.AntivirusPackages(conf) {
		if rule, ok := conf.Internal.PackageLogic[pkg]; ok {
			logic.ApplyRule(&u, &rule)
		}
	}
	for _, pkg := range features.FirewallPackages(conf) {
		if rule, ok := conf.Internal.PackageLogic[pkg]; ok {
			logic.ApplyRule(&u, &rule)
		}
	}
	for _, pkg := range features.DNSPackages(conf) {
		if rule, ok := conf.Internal.PackageLogic[pkg]; ok {
			logic.ApplyRule(&u, &rule)
		}
	}

	// Zswap modules (owned by features/zswap.go)
	u.Modules = logic.AppendUnique(u.Modules, features.ZswapModules(conf)...)

	// Podman packages (owned by features/podman.go). No iptables: Podman 6 /
	// Netavark 2.1 uses nftables natively (ADR-021).
	allPkgs = append(allPkgs, features.PodmanPackages(conf)...)

	// Flatpak packages (owned by features/flatpak.go)
	allPkgs = append(allPkgs, features.FlatpakPackages(conf)...)

	if len(allPkgs) > 0 {
		args := append([]string{"add"}, allPkgs...)
		if _, err := shell.ExecuteCmdArgs(chroot, "apk", args...); err != nil {
			return fmt.Errorf("failed to install packages: %w", err)
		}
	}

	// packageLogic install couplings (runtime, against the live pkg list)
	if err := applyInstallCouplings(chroot, conf); err != nil {
		return fmt.Errorf("install couplings failed: %w", err)
	}

	// Dinit: install dinit packages (after standard packages so we can
	// detect which -openrc subpackages were pulled as dependencies)
	if u.EnableDinit {
		if err := installDinitPackages(conf); err != nil {
			return fmt.Errorf("dinit package installation failed: %w", err)
		}
	}

	// NOTE: klogd-openrc lives in internal_rules.yaml standardPackages
	// (unconditional distro content — both inits); it flows in with the
	// standard batch above. The dinit-only core bundle below stays here:
	// init plumbing, gated by EnableDinit (architecture principle:
	// essential init packages hardcoded, distro content in YAML).

	// Final APK upgrade
	if err := FinalUpgrade(chroot); err != nil {
		fmt.Printf("[WARNING] Final upgrade failed: %v\n", err)
	}

	// extraPackagesEdge (owned by features/edgerepos.go) is NOT called here:
	// it lives at the chroot TAIL (chroot_phase.Run step 17) — immediately
	// after SetupDbusAudit (step 16) — so the audit's apk fallback resolves
	// while the repos are stable-only (SetupEdgeRepos uses transaction-local
	// edge repos and leaves the guest repositories file untouched).

	return nil
}

// bootstrapFeralosRepo downloads and installs feralos-keyring, which adds
// both the signing key and the repository definition to the chroot. The URL
// comes from the rules (feralosRepo.keyringUrl).
func bootstrapFeralosRepo(chroot, keyringURL, repoBase string) error {
	fmt.Println("[INFO] Bootstrapping FeralOS package repository...")
	// base URL: the override when set, else the dirname of the canonical
	// keyring URL (Pages). The keyring FILENAME always comes from the rules.
	base := strings.TrimRight(repoBase, "/")
	if base == "" {
		base = strings.TrimSuffix(keyringURL, path.Base(keyringURL))
		base = strings.TrimRight(base, "/")
	}
	url := base + "/" + path.Base(keyringURL)
	tmp := "/tmp/feralos-keyring.apk"
	if _, err := shell.ExecuteCmdArgs(chroot, "wget", "-q", url, "-O", tmp); err != nil {
		return fmt.Errorf("failed to download feralos-keyring: %w", err)
	}
	if _, err := shell.ExecuteCmdArgs(chroot, "apk", "add", "--allow-untrusted", tmp); err != nil {
		return fmt.Errorf("failed to install feralos-keyring: %w", err)
	}
	// Point the repo at the same base: the keyring package ships the
	// repositories.d entry with the canonical Pages URL; a mirror override
	// rewrites it so the whole install fetches from one consistent source.
	listFile := "/etc/apk/repositories.d/feralos.list"
	canonical := strings.TrimSuffix(keyringURL, path.Base(keyringURL))
	canonical = strings.TrimRight(canonical, "/")
	if _, err := shell.ExecuteCmdArgs(chroot, "sed", "-i",
		fmt.Sprintf("s|%s|%s|", canonical, base), listFile); err != nil {
		return fmt.Errorf("failed to rewrite feralos repo URL: %w", err)
	}
	fmt.Println("[INFO] FeralOS repository bootstrapped.")
	return nil
}

// installDinitPackages installs the dinit init system and converts all
// installed -openrc subpackages to their -dinit equivalents.
// Core packages (dinit, dinit-chimera, getty-dinit) are installed first.
// Bases listed in dinitReplacedByChimera are skipped: their service is
// already provided by the dinit-chimera suite (see internal_rules.yaml).
// Each remaining -openrc package is converted to its -dinit equivalent
// individually, so a missing -dinit package doesn't block the others.
// NOTE: SKEA_NONINTERACTIVE makes ExecuteCmdArgs swallow the exit error, so
// "no such package" is detected from the output text, not from err.
func installDinitPackages(conf *config.Config) error {
	fmt.Println("[INFO] Installing dinit packages...")
	chroot := conf.Internal.ChrootDir

	// core packages — always installed first
	// (networking-dinit: nothing else brings eth0 up under dinit — chimera's
	// network.target is only an ordering milestone; dinit-boot-log mirrors
	// the PID1 status trail to /var/log/dinit/boot.log; klogd-dinit forwards
	// the kernel ring to /dev/log (vector kern.log) — dinit-only, the Alpine
	// OpenRC klogd needs the `logger` service vector replaced; dinit-shutdown
	// ships dinit-poweroff/reboot/halt and the finalizer the daemon execs to
	// complete any shutdown — without it dinit can never power the machine off;
	// busybox-loadkmap-dinit: console keymap at boot — the chimera
	// early-console hook reads /etc/conf.d/keymaps (paths that don't exist
	// with kbd-bkeymaps), this service consumes /etc/conf.d/loadkmap)
	// dinit-config: the reboot/soft-reboot wrappers + the elogind shutdown
	// bridge (was setupDinitShutdownCommands in services.go) — now shipped
	// by the feralos-aports dinit-config package.
	corePkgs := []string{"dinit", "dinit-chimera", "getty-dinit", "networking-dinit", "dinit-boot-log", "klogd-dinit", "dinit-shutdown", "dinit-config", "busybox-loadkmap-dinit"}
	if _, err := shell.ExecuteCmdArgs(chroot, "apk", append([]string{"add"}, corePkgs...)...); err != nil {
		return fmt.Errorf("failed to install core dinit packages %v: %w", corePkgs, err)
	}
	// SKEA_NONINTERACTIVE swallows the apk exit error — verify the core
	// actually landed, otherwise the target cannot boot (hard failure)
	for _, pkg := range corePkgs {
		out, _ := shell.ExecuteCmd(chroot, "apk info -e "+pkg)
		if strings.TrimSpace(out) == "" {
			return fmt.Errorf("core dinit package %s is not installed (apk add failed — check for dependency conflicts above)", pkg)
		}
	}

	// detect installed -openrc subpackages
	out, _ := shell.ExecuteCmd(chroot, "apk info 2>/dev/null | grep -- '-openrc'")

	replaced := make(map[string]bool, len(conf.Internal.DinitReplacedByChimera))
	for _, base := range conf.Internal.DinitReplacedByChimera {
		replaced[base] = true
	}

	// Daemons managed ELSEWHERE — never converted: the rules list
	// dinitSkipSessionManaged (internal_rules.yaml carries the per-package
	// rationale: pipewire stack = user dinit, NM-spawned wpa_supplicant,
	// VPN clients, turnstile ships its unit in the main package, oo7 user
	// secrets daemons, ...).
	sessionSkip := make(map[string]bool, len(conf.Internal.DinitSkipSessionManaged))
	for _, base := range conf.Internal.DinitSkipSessionManaged {
		sessionSkip[base] = true
	}

	installed, skipped, managedSkipped := 0, 0, 0
	var missing, failed []string
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || !strings.HasSuffix(line, "-openrc") {
			continue
		}
		base := strings.TrimSuffix(line, "-openrc")

		if replaced[base] {
			skipped++
			continue
		}
		if sessionSkip[base] {
			managedSkipped++
			continue
		}

		dinitPkg := base + "-dinit"
		// Availability probe first: without it a repo package that has no
		// -dinit counterpart (alsa-utils on KDE, run 2026-11-21T15-46-04Z)
		// burns three retries and leaves a [RESULT] FAIL in the log for a
		// condition the "missing" list already reports.
		// "apk search -x" exits 1 (with no output) when the package is
		// absent — normalize to exit 0 so a missing counterpart does not
		// trip the retry machinery for a condition the missing list reports.
		if searchOut, _ := shell.ExecuteCmd(chroot, "apk search -x "+dinitPkg+" || true"); strings.TrimSpace(searchOut) == "" {
			missing = append(missing, dinitPkg)
			continue
		}
		outAdd, _ := shell.ExecuteCmdArgs(chroot, "apk", "add", dinitPkg)
		if strings.Contains(outAdd, "no such package") {
			missing = append(missing, dinitPkg)
			continue
		}
		if outAdd == "" {
			// empty output with a swallowed error = unexpected failure
			failed = append(failed, dinitPkg)
			continue
		}
		installed++
	}

	if skipped > 0 {
		fmt.Printf("[INFO] Dinit conversion: %d -openrc packages covered by dinit-chimera (not converted)\n", skipped)
	}
	if managedSkipped > 0 {
		fmt.Printf("[INFO] Dinit conversion: %d session/NM-managed services skipped (pipewire stack, wpa_supplicant, wireguard-tools, alsa-utils, pulseaudio, gnome-keyring, openconnect, vpnc, turnstile, oo7)\n", managedSkipped)
	}
	if len(missing) > 0 {
		fmt.Printf("[WARNING] %d -dinit packages missing from repo (create them):\n", len(missing))
		for _, m := range missing {
			fmt.Printf("  - %s\n", m)
		}
	}
	if len(failed) > 0 {
		fmt.Printf("[WARNING] %d -dinit packages failed to install:\n", len(failed))
		for _, f := range failed {
			fmt.Printf("  - %s\n", f)
		}
	}
	fmt.Printf("[INFO] Dinit conversion: %d installed, %d replaced-by-chimera, %d missing, %d failed\n",
		installed, skipped, len(missing), len(failed))
	return nil
}

// FinalUpgrade runs apk update && apk upgrade as the last step.
func FinalUpgrade(chroot string) error {
	fmt.Println("[INFO] Final APK upgrade...")
	if _, err := shell.ExecuteCmd(chroot, "apk update && apk upgrade"); err != nil {
		fmt.Printf("[WARNING] Final apk upgrade failed: %v\n", err)
	}

	return nil
}
