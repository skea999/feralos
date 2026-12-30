package createConfig

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"unicode/utf8"

	"feralos/src/utils/config"

	"golang.org/x/term"
)

// errInputClosed marks stdin EOF/close. It is the only error the wizard
// chain propagates: readLine produces it, every intermediate ask* function
// returns it unchanged, and the CLI mains (installer + createValues) turn
// it into the fatal-abort message + exit 1 AFTER PromptForConfig returns
// it — os.Exit belongs to the CLI layer only (in-library exits broke the
// exit chain; the printed message is byte-identical).
var errInputClosed = errors.New("input closed")

// PromptForConfig runs the interactive configuration wizard.
//
// Flow (confirmed spec):
//  1. Every user option is asked, with defaults from the YAML template.
//  2. Each answer is validated immediately — invalid input re-asks the field.
//  3. A summary is printed at the end: "yes" proceeds, "no" restarts the
//     whole loop with the previous answers as new defaults.
//
// Skips entirely when unattended is set in the YAML file.
// Stdin EOF/close surfaces as errInputClosed (the ONLY error the wizard
// chain can produce): BOTH mains print the fatal-abort message and exit 1
// on any non-nil return — no os.Exit inside the library, the ask* chain
// stays exit-free and scanner-testable.
func PromptForConfig(conf *config.Config) error {
	if conf.User.Unattended {
		fmt.Println("[INFO] Unattended mode active in YAML file. Skipping wizard.")
		return nil
	}

	reader := bufio.NewScanner(os.Stdin)
	reader.Buffer(make([]byte, 0, 64*1024), 1024*1024)

	fmt.Println("\n==============================================")
	fmt.Println("        FERALOS INSTALLER: CONFIGURATION      ")
	fmt.Println("==============================================")
	fmt.Println("Press Enter to keep the value shown in [ ].")

	// Enum option ORDER = the key order in internal_rules.yaml (user
	// decision): Go map iteration is nondeterministic, so the file is
	// re-walked as yaml.Node once, before the restart loop (order read
	// once, reused on every summary restart).
	order := parseRuleEnumOrder(readInternalRulesBytes())

	for {
		if err := askAll(reader, conf, order); err != nil {
			return err
		}
		printSummary(conf)
		proceed, err := askConfirm(reader)
		if err != nil {
			return err
		}
		if proceed {
			return nil
		}
		fmt.Println("\n[INFO] Restarting input — your previous answers are now the defaults.")
	}
}

// askAll asks every user-variable field in order. Layout comes first so the
// disk count can be validated against it immediately. Errors from the
// read chain (stdin EOF/close) abort the wizard via the top-level caller.
//
// The ~30 per-field blocks below (v, err := ask…; if err != nil { return
// err }; u.X = v) deliberately stay EXPLICIT — evaluated against a generic
// helper (store(&u.X, func() (T, error) { return ask… })): field targets
// differ (bool/string/[]string), every ask call carries a distinct label +
// validator/options pair, so the helper forces a closure per field for
// zero net line savings and hides the read→validate→assign sequence the
// explicit form states once per field.
func askAll(reader *bufio.Scanner, conf *config.Config, order ruleEnumOrder) error {
	u := &conf.User
	layoutOptions := enumKeysInOrder(conf.Internal.DiskLayouts, order.diskLayouts)
	deOptions := append(enumKeysInOrder(conf.Internal.DesktopEnvironments, order.desktopEnvironments), "none")
	videoOptions := append(enumKeysInOrder(conf.Internal.VideoDrivers, order.videoDrivers), "none")

	// The wizard asks every variable in the SAME ORDER as
	// src/variables/variables.yaml (owner directive: template order = wizard
	// order 1:1; template reordered 2026-12-30 — general flags at the top,
	// layout/user/identity/repo/desktop/dns/network, feature toggles incl.
	// edgeRepos, extras, modules, appendAllModaliases).

	fmt.Println("\n--- General ---")
	unattended, err := askBool(reader, "Unattended (no prompts at install: use these values as-is, skips this wizard)", u.Unattended)
	if err != nil {
		return err
	}
	u.Unattended = unattended
	// ignoreErrors = the ONLY error-decision flag (ADR-016): true =
	// best-effort install (failures logged and skipped), false =
	// fail-loud (an error aborts). unattended skips PROMPTS, this one
	// decides ERRORS — the wizard never asked it (user report: the
	// template carried it but the generated file lost it).
	ignoreErrors, err := askBool(reader, "Ignore Errors (best-effort install on failures, false = fail loud)", u.IgnoreErrors)
	if err != nil {
		return err
	}
	u.IgnoreErrors = ignoreErrors
	debug, err := askBool(reader, "Enable Debug (verbose logs + relaxed kernel sysctls + booster.debug serial output; dev/test only)", u.EnableDebug)
	if err != nil {
		return err
	}
	u.EnableDebug = debug
	serialConsole, err := askBool(reader, "Enable Serial Console (console=ttyS0,115200 — harness boot watch; real hardware keep false)", u.EnableSerialConsole)
	if err != nil {
		return err
	}
	u.EnableSerialConsole = serialConsole
	dinit, err := askBool(reader, "Enable Dinit (init system, false = OpenRC)", u.EnableDinit)
	if err != nil {
		return err
	}
	u.EnableDinit = dinit

	fmt.Println("\n--- Layout ---")
	fmt.Println("  btrfsStandard:       1 disk  — LUKS + Btrfs root + swapfile (desktop/VM)")
	fmt.Println("  btrfsStandardServer: 2 disks — RAID1 Btrfs + LUKS swap (server)")
	fmt.Println("  btrfsRaid0:          2 disks — RAID0 Btrfs + LUKS swap (performance)")
	fmt.Println("  btrfsUnencrypted:    1 disk  — Btrfs without LUKS (testing only)")
	diskLayout, err := askEnum(reader, "Disk Layout", u.DiskLayout, layoutOptions,
		func(s string) error { return config.ValidateEnum("diskLayout", s, layoutOptions) })
	if err != nil {
		return err
	}
	u.DiskLayout = diskLayout
	disks, err := askDisks(reader, u.DiskLayout, u.Disks)
	if err != nil {
		return err
	}
	u.Disks = disks

	fmt.Println("\n--- User and Security ---")
	userName, err := askValid(reader, "Username", u.UserName, nil, config.ValidateUserName)
	if err != nil {
		return err
	}
	u.UserName = userName
	fmt.Println("(password: minimum " + fmt.Sprint(config.MinPasswordLen) + " characters)")
	password, err := askSecret(reader, "User Password", false, config.ValidatePassword)
	if err != nil {
		return err
	}
	u.Password = password
	fmt.Println("(empty = reuse the user password)")
	luksPassword, err := askSecret(reader, "LUKS Passphrase", true, config.ValidateLuksPassword)
	if err != nil {
		return err
	}
	u.LuksPassword = luksPassword
	if u.LuksPassword == "" {
		u.LuksPassword = u.Password
	}

	fmt.Println("\n--- System Identity ---")
	hostname, err := askValid(reader, "Hostname", u.Hostname, nil, config.ValidateHostname)
	if err != nil {
		return err
	}
	u.Hostname = hostname
	timezone, err := askValid(reader, "Timezone (IANA name, e.g. Europe/Rome)", u.Timezone, nil, config.ValidateTimezone)
	if err != nil {
		return err
	}
	u.Timezone = timezone
	locale, err := askValid(reader, "Locale (e.g. it, en_US)", u.Locale, nil, config.ValidateLocale)
	if err != nil {
		return err
	}
	u.Locale = locale
	keymap, err := askValid(reader, "Keymap (console/xkb layout, e.g. it, us)", u.Keymap, nil, config.ValidateKeymap)
	if err != nil {
		return err
	}
	u.Keymap = keymap

	fmt.Println("\n--- Repository ---")
	mirror, err := askValid(reader, "Alpine Mirror URL (base for apk repositories)", u.Mirror, nil, config.ValidateMirror)
	if err != nil {
		return err
	}
	u.Mirror = mirror
	arch, err := askValid(reader, "Architecture (x86_64 only — FeralOS repo is x86_64)", u.Arch, nil, config.ValidateArch)
	if err != nil {
		return err
	}
	u.Arch = arch
	branch, err := askValid(reader, "Alpine Branch (v3.25 | latest-stable | edge | older branch)", u.Branch, nil, config.ValidateBranch)
	if err != nil {
		return err
	}
	u.Branch = branch

	fmt.Println("\n--- Desktop ---")
	fmt.Println("  niriAshell = flagship (niri + Ashell bar); niriWayle = previous flagship; niri = plain niri + NetworkManager;")
	fmt.Println("  kde / cosmic = full DEs; none = no desktop (server/minimal)")
	de, err := askEnum(reader, "Desktop Environment", u.DesktopEnvironment, deOptions,
		func(s string) error { return config.ValidateEnum("desktopEnvironment", s, deOptions) })
	if err != nil {
		return err
	}
	u.DesktopEnvironment = de
	fmt.Println("  virtio = QEMU/VM (adds virtio GPU modules); amdgpu/nvidia/intel = hardware (driver packages + modules);")
	fmt.Println("  none = no driver modules (headless/server)")
	videoDriver, err := askEnum(reader, "Video Driver", u.VideoDriver, videoOptions,
		func(s string) error { return config.ValidateEnum("videoDriver", s, videoOptions) })
	if err != nil {
		return err
	}
	u.VideoDriver = videoDriver

	fmt.Println("\n--- DNS ---")
	dnsEncrypted, err := askBool(reader, "Encrypted DNS (dnscrypt-proxy: DoH/DNSCrypt on 127.0.0.1:53)", u.DNS.Encrypted)
	if err != nil {
		return err
	}
	u.DNS.Encrypted = dnsEncrypted
	if !u.DNS.Encrypted {
		dnsNameservers, nsErr := askNameservers(reader, u.DNS.Nameservers)
		if nsErr != nil {
			return nsErr
		}
		u.DNS.Nameservers = dnsNameservers
	}

	fmt.Println("\n--- Network and SSH ---")
	iface, err := askValid(reader, "Default Network Interface (DHCP interface, e.g. eth0; NetworkManager manages it on desktop)", u.DefaultNetworkInterface, nil, config.ValidateInterface)
	if err != nil {
		return err
	}
	u.DefaultNetworkInterface = iface
	sshKey, err := askValid(reader, "SSH Authorized Key (empty = none)", u.SshAuthorizedKey, nil, config.ValidateSSHKey)
	if err != nil {
		return err
	}
	u.SshAuthorizedKey = sshKey

	fmt.Println("\n--- Feature Toggles ---")
	secureboot, err := askBool(reader, "Enable Secure Boot (first boot: feralos-secureboot enrolls sbctl keys, builds+signed UKI)", u.EnableSecureboot)
	if err != nil {
		return err
	}
	u.EnableSecureboot = secureboot
	tpm, err := askBool(reader, "Enable TPM (LUKS auto-unlock via clevis/TPM2 binding; first boot: feralos-tpm)", u.EnableTPM)
	if err != nil {
		return err
	}
	u.EnableTPM = tpm
	firewallEnable, err := askBool(reader, "Enable Firewall (nftables: standard Alpine /etc/nftables.nft inbound-deny ruleset)", u.Firewall.Enable)
	if err != nil {
		return err
	}
	u.Firewall.Enable = firewallEnable
	firewallAllowSsh, err := askBool(reader, "Allow SSH (nftables rule accepting TCP/22; off = SSH closed)", u.Firewall.AllowSsh)
	if err != nil {
		return err
	}
	u.Firewall.AllowSsh = firewallAllowSsh
	apparmor, err := askBool(reader, "Enable AppArmor (AppArmor LSM MAC baseline: stack + profiles + userns policy)", u.EnableApparmor)
	if err != nil {
		return err
	}
	u.EnableApparmor = apparmor
	completeSecurity, err := askBool(reader, "Enable Complete Security (opt-in enterprise stack: auditd, AIDE, fail2ban, Tracee ~500MB RAM, lynis)", u.EnableCompleteSecurity)
	if err != nil {
		return err
	}
	u.EnableCompleteSecurity = completeSecurity
	hardening, err := askBool(reader, "Enable Hardening (kernel sysctls 93-99, module blacklist, umask, set-permissions at boot)", u.EnableHardening)
	if err != nil {
		return err
	}
	u.EnableHardening = hardening
	antivirus, err := askBool(reader, "Enable Antivirus (ClamAV: clamd daemon + freshclam updater)", u.EnableAntivirus)
	if err != nil {
		return err
	}
	u.EnableAntivirus = antivirus
	nix, err := askBool(reader, "Enable Nix (Nix package manager for glibc apps: /nix subvolumes + daemon)", u.EnableNix)
	if err != nil {
		return err
	}
	u.EnableNix = nix
	flat, askErr := askBool(reader, "Enable Flatpak (Flatpak runtime + flathub remote; ready for app installs)", u.EnableFlatpak)
	if askErr != nil {
		return askErr
	}
	u.EnableFlatpak = flat
	edgeRepos, err := askBool(reader, "Enable Edge Repositories (Alpine edge repo used transaction-local: required by extraPackagesEdge)", u.EnableEdgeRepos)
	if err != nil {
		return err
	}
	u.EnableEdgeRepos = edgeRepos
	enableSwap, err := askBool(reader, "Enable Swap (swapfile or LUKS swap partition per layout)", u.EnableSwap)
	if err != nil {
		return err
	}
	u.EnableSwap = enableSwap
	zswap, err := askBool(reader, "Enable Zswap (compressed RAM swap cache; always on for server layouts)", u.EnableZswap)
	if err != nil {
		return err
	}
	u.EnableZswap = zswap
	swapSize, err := askValid(reader, "Swap Size (auto = 2x RAM, or e.g. 8G)", u.SwapSize, nil, config.ValidateSwapSize)
	if err != nil {
		return err
	}
	u.SwapSize = swapSize
	podman, err := askBool(reader, "Enable Podman (rootless containers with Netavark nftables networking)", u.EnablePodman)
	if err != nil {
		return err
	}
	u.EnablePodman = podman

	fmt.Println("\n--- Extra Packages ---")
	extraPackages, err := askExtraPackages(reader, u.ExtraPackages, "Extra Packages (space separated apk package names)")
	if err != nil {
		return err
	}
	u.ExtraPackages = extraPackages
	if u.EnableEdgeRepos {
		// The edge list requires enableEdgeRepos (auto-enabled by
		// applyImpliedFlags) — ask the edge list
		// only when the repos are enabled (user report: the wizard never
		// asked for extraPackagesEdge).
		extraPackagesEdge, edgeErr := askExtraPackages(reader, u.ExtraPackagesEdge, "Extra Packages EDGE (space separated, bare pkg names)")
		if edgeErr != nil {
			return edgeErr
		}
		u.ExtraPackagesEdge = extraPackagesEdge
	}
	// the flatpak/nix extras (the extraPackages* trio — owner 2026-12-12):
	// the lists imply their flags (applyImpliedFlags), so ask them
	// unconditionally and let the enable turn on by itself. The flat toggle
	// = asked in the Feature Toggles (the template order: nix → flatpak).
	fmt.Println("\n--- Flatpak / Nix Extras ---")
	extraFlatpak, askErr := askExtraPackages(reader, u.ExtraPackagesFlatpak, "Extra Packages FLATPAK (space separated, app-ID or remote:app-ID)")
	if askErr != nil {
		return askErr
	}
	u.ExtraPackagesFlatpak = extraFlatpak
	extraNix, askErr := askExtraPackages(reader, u.ExtraPackagesNix, "Extra Packages NIX (space separated, attr or nixpkgs#attr)")
	if askErr != nil {
		return askErr
	}
	u.ExtraPackagesNix = extraNix

	// modules (the template order: after extraPackagesNix) — the
	// force-loaded initramfs modules (the booster image carries them +
	// their deps). The rules baseModules + the selected videoDriver's
	// modules are merged in automatically (logic.go) — the user adds only
	// EXTRA modules here (empty = none).
	modules, askErr := askExtraPackages(reader, u.Modules, "Extra Initramfs Modules (space separated; empty = none — base + video-driver modules are added automatically)")
	if askErr != nil {
		return askErr
	}
	u.Modules = modules

	// appendAllModaliases (the template order: the LAST key) — the booster
	// alias table knob. The TRUE + debug combination = the KNOWN-broken
	// pair on QEMU/virtio (the alarm below): the alias table multiplies
	// the module loads (~81/boot) and the uevent flood overflows the udev
	// monitor — the LUKS prompt never appears and the boot hangs
	// (run 2026-11-29T18-42-12Z, the nodebug runs 03-16-21Z).
	appendAllDefault := u.AppendAllModaliases != nil && *u.AppendAllModaliases
	appendAllModaliases, err := askBool(reader, "Booster: append ALL host modaliases (append_all_modaliases)", appendAllDefault)
	if err != nil {
		return err
	}
	u.AppendAllModaliases = &appendAllModaliases
	if appendAllModaliases && debug {
		fmt.Println("\n[ALARM] append_all_modaliases=true TOGETHER WITH enableDebug=true:")
		fmt.Println("  the whole host alias->module table = loaded at the initramfs AND")
		fmt.Println("  the debug sysctl relaxations + booster.debug serial logging are on:")
		fmt.Println("  the uevent flood overflows the udev monitor, the clocksource")
		fmt.Println("  watchdog fires and the boot HANGS before the LUKS prompt")
		fmt.Println("  (QEMU/virtio: the nodebug fixture boot 3x/3, run 03-16-21Z).")
		fmt.Println("  This combination = the real-hardware posture only.")
	}
	return nil
}

// askValid prompts with a default; empty input keeps the default (if it
// validates). Invalid input prints the validation error and re-asks.
func askValid(reader *bufio.Scanner, label, current string, options []string, validate func(string) error) (string, error) {
	for {
		if len(options) > 0 {
			fmt.Printf("%s (options: %s) [%s]: ", label, strings.Join(options, ", "), current)
		} else {
			fmt.Printf("%s [%s]: ", label, current)
		}
		input, err := readLine(reader)
		if err != nil {
			return "", err
		}
		if input == "" {
			input = current
		}
		if validate == nil {
			return input, nil
		}
		if verr := validate(input); verr != nil {
			fmt.Printf("[ERROR] %v — try again.\n", verr)
			continue
		}
		return input, nil
	}
}

// askEnum wraps askValid with the option list shown on every prompt.
func askEnum(reader *bufio.Scanner, label, current string, options []string, validate func(string) error) (string, error) {
	return askValid(reader, label, current, options, validate)
}

// askDisks reads a comma-separated disk list and validates both paths and
// the count against the chosen layout. Re-asks until valid.
func askDisks(reader *bufio.Scanner, layout string, current []string) ([]string, error) {
	def := strings.Join(current, ",")
	for {
		input, err := askValid(reader, "Target Disks (comma separated)", def, nil, nil)
		if err != nil {
			return nil, err
		}
		disks := make([]string, 0, 2)
		for _, d := range strings.Split(input, ",") {
			if d = strings.TrimSpace(d); d != "" {
				disks = append(disks, d)
			}
		}
		if verr := config.ValidateDisks(disks); verr != nil {
			fmt.Printf("[ERROR] %v — try again.\n", verr)
			continue
		}
		if verr := config.ValidateDisksForLayout(layout, disks); verr != nil {
			fmt.Printf("[ERROR] %v — try again.\n", verr)
			continue
		}
		return disks, nil
	}
}

// askSecret reads a password TWICE (entry + confirmation) with masked
// terminal input; the two entries must match or BOTH are re-asked.
// Falls back to plain line reading when stdin is not a terminal (pipes,
// automation — confirmation still enforced). Empty input is only accepted
// when allowEmpty is set (LUKS fallback: empty = reuse the user password)
// and skips confirmation (nothing to mistype). Terminal read errors retry
// with the usual message; stdin EOF/close (errInputClosed) propagates so
// the top-level caller can abort.
func askSecret(reader *bufio.Scanner, label string, allowEmpty bool, validate func(string) error) (string, error) {
	readOnce := func() (string, error) {
		if term.IsTerminal(int(os.Stdin.Fd())) {
			pwd, err := term.ReadPassword(int(os.Stdin.Fd()))
			if err != nil {
				return "", err
			}
			// Newline only on SUCCESS — after a read error the retry loop
			// prints its [ERROR] line and the spacer would orphan it.
			fmt.Println()
			return string(pwd), nil
		}
		return readLine(reader)
	}
	for {
		fmt.Printf("%s: ", label)
		s, err := readOnce()
		if err != nil {
			if errors.Is(err, errInputClosed) {
				return "", err
			}
			fmt.Println("[ERROR] failed to read input — try again.")
			continue
		}
		if s == "" && allowEmpty {
			return "", nil
		}
		if verr := validate(s); verr != nil {
			fmt.Printf("[ERROR] %v — try again.\n", verr)
			continue
		}
		fmt.Printf("Confirm %s: ", label)
		c, err := readOnce()
		if err != nil {
			if errors.Is(err, errInputClosed) {
				return "", err
			}
			fmt.Println("[ERROR] failed to read input — try again.")
			continue
		}
		if c != s {
			fmt.Println("[ERROR] passwords do not match — try again.")
			continue
		}
		return s, nil
	}
}

// askBool prompts for true/false. Empty input keeps the default.
func askBool(reader *bufio.Scanner, label string, current bool) (bool, error) {
	def := "false"
	if current {
		def = "true"
	}
	for {
		fmt.Printf("%s [true/false] [%s]: ", label, def)
		input, err := readLine(reader)
		if err != nil {
			return false, err
		}
		if input == "" {
			return current, nil
		}
		switch strings.ToLower(input) {
		case "true", "yes", "y", "1":
			return true, nil
		case "false", "no", "n", "0":
			return false, nil
		default:
			fmt.Println("[ERROR] please answer true or false — try again.")
		}
	}
}

// askExtraPackages reads a space-separated package list and validates each
// name. Empty input keeps the default.
func askExtraPackages(reader *bufio.Scanner, current []string, label string) ([]string, error) {
	def := strings.Join(current, " ")
	for {
		input, err := askValid(reader, label, def, nil, nil)
		if err != nil {
			return nil, err
		}
		pkgs := strings.Fields(input)
		if verr := config.ValidateExtraPackages(pkgs); verr != nil {
			fmt.Printf("[ERROR] %v — try again.\n", verr)
			continue
		}
		return pkgs, nil
	}
}

// askNameservers reads a space-separated IPv4/IPv6 nameserver list (plain
// DNS mode — dns.encrypted false, ADR-023) and validates it. Empty input
// keeps the default.
func askNameservers(reader *bufio.Scanner, current []string) ([]string, error) {
	def := strings.Join(current, " ")
	for {
		input, err := askValid(reader, "DNS nameservers (space-separated IPv4/IPv6)", def, nil, nil)
		if err != nil {
			return nil, err
		}
		servers := strings.Fields(input)
		if verr := config.ValidateNameservers(servers); verr != nil {
			fmt.Printf("[ERROR] %v — try again.\n", verr)
			continue
		}
		return servers, nil
	}
}

// askConfirm waits for "yes" (proceed) or "no" (restart input).
func askConfirm(reader *bufio.Scanner) (bool, error) {
	for {
		fmt.Printf("\nProceed with this configuration? Type \"yes\" to proceed, \"no\" to re-enter: ")
		input, err := readLine(reader)
		if err != nil {
			return false, err
		}
		switch strings.ToLower(input) {
		case "yes", "y":
			return true, nil
		case "no", "n":
			return false, nil
		default:
			fmt.Println("[ERROR] please type \"yes\" or \"no\".")
		}
	}
}

// printSummary shows every value; passwords are masked.
func printSummary(conf *config.Config) {
	u := &conf.User
	fmt.Println("\n================ CONFIGURATION SUMMARY ================")
	fmt.Printf("  diskLayout:             %s\n", u.DiskLayout)
	fmt.Printf("  disks:                  %s\n", strings.Join(u.Disks, ", "))
	fmt.Printf("  ignoreErrors:           %v\n", u.IgnoreErrors)
	fmt.Printf("  userName:               %s\n", u.UserName)
	fmt.Printf("  password:               %s\n", maskDefault(u.Password))
	fmt.Printf("  luksPassword:           %s\n", maskDefault(u.LuksPassword))
	fmt.Printf("  hostname:               %s\n", u.Hostname)
	fmt.Printf("  timezone:               %s\n", u.Timezone)
	fmt.Printf("  locale:                 %s\n", u.Locale)
	fmt.Printf("  keymap:                 %s\n", u.Keymap)
	fmt.Printf("  mirror:                 %s\n", u.Mirror)
	fmt.Printf("  arch:                   %s\n", u.Arch)
	fmt.Printf("  branch:                 %s\n", u.Branch)
	fmt.Printf("  enableEdgeRepos:        %v\n", u.EnableEdgeRepos)
	fmt.Printf("  defaultNetworkIface:    %s\n", u.DefaultNetworkInterface)
	fmt.Printf("  sshAuthorizedKey:       %s\n", truncDefault(u.SshAuthorizedKey))
	fmt.Printf("  desktopEnvironment:     %s\n", u.DesktopEnvironment)
	fmt.Printf("  videoDriver:            %s\n", u.VideoDriver)
	fmt.Printf("  enableSecureboot:       %v\n", u.EnableSecureboot)
	fmt.Printf("  enableTPM:              %v\n", u.EnableTPM)
	fmt.Printf("  firewall.enable:        %v\n", u.Firewall.Enable)
	fmt.Printf("  firewall.allowSsh:      %v\n", u.Firewall.AllowSsh)
	fmt.Printf("  dns.encrypted:          %v\n", u.DNS.Encrypted)
	if !u.DNS.Encrypted {
		fmt.Printf("  dns.nameservers:        %s\n", strings.Join(u.DNS.Nameservers, " "))
	}
	fmt.Printf("  enableApparmor:         %v\n", u.EnableApparmor)
	fmt.Printf("  enableCompleteSecurity: %v\n", u.EnableCompleteSecurity)
	fmt.Printf("  enableHardening:        %v\n", u.EnableHardening)
	fmt.Printf("  enableAntivirus:        %v\n", u.EnableAntivirus)
	fmt.Printf("  enableZswap:            %v\n", u.EnableZswap)
	fmt.Printf("  enableNix:              %v\n", u.EnableNix)
	fmt.Printf("  enableFlatpak:          %v\n", u.EnableFlatpak)
	fmt.Printf("  enableSwap:             %v\n", u.EnableSwap)
	fmt.Printf("  swapSize:               %s\n", u.SwapSize)
	fmt.Printf("  enableDebug:            %v\n", u.EnableDebug)
	fmt.Printf("  enableSerialConsole:    %v\n", u.EnableSerialConsole)
	fmt.Printf("  enablePodman:           %v\n", u.EnablePodman)
	fmt.Printf("  enableDinit:            %v\n", u.EnableDinit)
	fmt.Printf("  extraPackages:          %s\n", strings.Join(u.ExtraPackages, " "))
	fmt.Printf("  extraPackagesEdge:      %s\n", strings.Join(u.ExtraPackagesEdge, " "))
	fmt.Printf("  extraPackagesFlatpak:   %s\n", strings.Join(u.ExtraPackagesFlatpak, " "))
	fmt.Printf("  extraPackagesNix:       %s\n", strings.Join(u.ExtraPackagesNix, " "))
	fmt.Println("=======================================================")
}

// enumOptions returns the map keys for enum prompts.
func enumOptions[T any](m map[string]T) []string {
	opts := make([]string, 0, len(m))
	for k := range m {
		opts = append(opts, k)
	}
	return opts
}

// enumKeysInOrder returns the enum map's keys in internal_rules.yaml file
// order (user decision: the wizard prompt order must match the file, not
// Go's random map iteration). Falls back to enumOptions when no file order
// is available (rules file missing/odd shape); keys absent from the map
// are skipped, map keys missing from the file order (impossible while the
// file is the map's source, kept as a safety net) append at the end.
func enumKeysInOrder[T any](m map[string]T, order []string) []string {
	if len(order) == 0 {
		return enumOptions(m)
	}
	opts := make([]string, 0, len(m))
	for _, k := range order {
		if _, ok := m[k]; ok {
			opts = append(opts, k)
		}
	}
	if len(opts) != len(m) {
		for k := range m {
			if !slices.Contains(opts, k) {
				opts = append(opts, k)
			}
		}
	}
	return opts
}

func maskDefault(s string) string {
	if s == "" {
		return "(empty)"
	}
	return strings.Repeat("*", utf8.RuneCountInString(s))
}

// truncDefault shortens long single-line values for the summary; rune-safe
// so a multibyte rune never splits into invalid UTF-8 (byte slicing used
// to break at 37 bytes mid-rune).
func truncDefault(s string) string {
	if utf8.RuneCountInString(s) > 40 {
		r := []rune(s)
		return string(r[:37]) + "..."
	}
	return s
}

// readLine reads one trimmed line; EOF/stdin close surfaces as
// errInputClosed instead of aborting, so the wizard chain stays testable
// with strings.Reader-backed scanners.
func readLine(reader *bufio.Scanner) (string, error) {
	if reader.Scan() {
		return strings.TrimSpace(reader.Text()), nil
	}
	return "", errInputClosed
}
