package internal

import (
	"errors"
	"fmt"
	"strings"

	"feralos/src/utils/config"
	"feralos/src/utils/shell"
)

// SetupServices configures service enablement.
// OpenRC: rc-update runlevels. Dinit: rules-driven boot.d symlinks
// (packages ship service files, this only enables) + shutdown commands.
func SetupServices(conf *config.Config) error {
	shell.SetCaller("services")
	chroot := conf.Internal.ChrootDir

	// NOTE: the /var/log/ursine belt-and-braces mkdir moved to misc.go
	// (setupUrsineLogDir, with the other daemon-dir setups).

	// OpenRC runlevels — ALWAYS configured, NEVER conditional: a dinit
	// install must remain bootable under OpenRC (fallback), so the rc-update
	// links are created regardless of the active init. They are inert under
	// dinit (PID1 never reads /etc/runlevels) and required for the fallback.
	// EXCEPT: dinit-only units (no OpenRC initd exists — e.g. the bus-named
	// org.freedesktop.UPower from upower-dinit) CANNOT be rc-update'd; skip
	// them with a warning instead of failing the whole services step. The
	// OpenRC fallback boot simply runs without them (their boot.d link still
	// covers the dinit boot below).
	fmt.Println("[INFO] Configuring OpenRC services...")
	for level, services := range conf.User.Runlevels {
		for _, svc := range services {
			initdPath := fmt.Sprintf("/etc/init.d/%s", svc)
			exists, err := shell.ExecuteCmd(chroot, fmt.Sprintf("test -f %s && echo YES || echo NO", initdPath))
			if err != nil {
				return fmt.Errorf("failed to probe initd for %s: %w", svc, err)
			}
			if !strings.Contains(exists, "YES") {
				fmt.Printf("[WARNING] OpenRC initd missing for %s — skipped on the OpenRC side (dinit-only unit)\n", svc)
				continue
			}
			if _, err := shell.ExecuteCmd(chroot, fmt.Sprintf("rc-update add %s %s", svc, level)); err != nil {
				return fmt.Errorf("failed to enable %s: %w", svc, err)
			}
		}
	}

	// swap service: 'before localmount' → 'need localmount'
	// before = wrong stop order (localmount unmounts /swap while swapfile still active)
	// need = hard dependency → swapoff runs BEFORE localmount unmounts /swap
	// NOTE: apk upgrade of openrc overwrites /etc/init.d/swap (sed is lost)
	if _, err := shell.ExecuteCmd(chroot, "sed -i 's/before localmount/need localmount/' /etc/init.d/swap"); err != nil {
		return err
	}

	// polkit power rule: package-shipped (polkit-power-config, ADR-013).

	// Dinit: enablement is data-driven (Alpine model: packages ship service
	// files, rules decide what runs), mirroring the OpenRC flow:
	//   - defaultRunlevelsDinit = base services chimera doesn't cover
	//     (system: processes boot.d; getty: console login)
	//   - packageLogic.services (merged into Runlevels) = per-package services
	// Uses direct symlinks (Alpine dinitctl 0.21 --offline crashes on
	// every service — upstream cpbuffer assert bug):
	//   ln -sf /lib/dinit.d/<svc> /etc/dinit.d/boot.d/<svc>
	// The 'system' service is critical: boot depends on system, and system
	// processes /usr/lib/dinit.d/boot.d/ — without it, no boot.d services
	// (networking, sshd, etc.) ever start.
	// Services in dinitSkipServices are provided by the dinit-chimera
	// early chain (or replaced by tmpfiles, e.g. vector-setup) and are
	// never enabled.
	if conf.User.EnableDinit {
		fmt.Println("[INFO] Enabling Dinit services (rules-driven boot.d symlinks)...")
		// defensive: boot.d dirs are shipped by dinit-chimera, but the
		// enablement must not fail if the packaging changes
		if _, err := shell.ExecuteCmd(chroot, "mkdir -p /etc/dinit.d/boot.d /lib/dinit.d/boot.d"); err != nil {
			return err
		}
		skip := make(map[string]bool, len(conf.Internal.DinitSkipServices))
		for _, s := range conf.Internal.DinitSkipServices {
			skip[s] = true
		}

		enabled, skipped := 0, 0
		// P2-3: enablement errors are collected and returned as one joined
		// error after the loops (a failed symlink must not be invisible to
		// the exit code). Under SKEA_IGNORE_ERRORS=1 shell.ExecuteCmd returns
		// nil on failure — best-effort behavior unchanged. The
		// "could not enable" WARNING stays informational (pre-existing
		// semantics: service file genuinely absent is a packaging fact).
		var enableErrs []error
		// dinitctl enable (from-service defaults to boot) creates the symlink
		// in boot's waits-for.d = /etc/dinit.d/boot.d (the ADMIN dir) — kept
		// separate from /lib/dinit.d/boot.d where packages drop their links;
		// both are waited for at boot.
		linkExists := func(svc string) bool {
			out, _ := shell.ExecuteCmd(chroot, fmt.Sprintf(
				"test -e /etc/dinit.d/boot.d/%s -o -e /lib/dinit.d/boot.d/%s && echo YES || echo NO", svc, svc))
			return strings.Contains(out, "YES")
		}
		enableDinitSvc := func(svc string) {
			// Alpine dinitctl 0.21.0: `--offline enable` CRASHES on every
			// service (unique_ptr assert in cpbuffer — upstream bug), so the
			// symlink is created directly. This is byte-for-byte what a
			// working `dinitctl --offline -d /lib/dinit.d enable <svc>`
			// would do: a link named <svc> in boot's waits-for.d
			// (/etc/dinit.d/boot.d, the admin dir) targeting the description
			// in /lib/dinit.d. Template instances carry the argument in the
			// name (getty@tty1 -> $1 = tty1), target = template body.
			// TARGET RESOLUTION: most -dinit packages install to
			// /lib/dinit.d/<unit>, but some units live in /etc/dinit.d/
			// (e.g. turnstiled ships in the main turnstile package at
			// /etc/dinit.d/turnstiled) — without the /etc fallback the
			// boot.d link dangles and the installer logs
			// "[WARNING] dinit: could not enable <svc>" for a service that
			// dinit would actually resolve by name.
			base := svc
			if idx := strings.Index(svc, "@"); idx > 0 {
				base = svc[:idx]
			}
			if _, err := shell.ExecuteCmd(chroot, fmt.Sprintf("t=/lib/dinit.d/%s; [ -e \"$t\" ] || t=/etc/dinit.d/%s; ln -sf \"$t\" /etc/dinit.d/boot.d/%s", base, base, svc)); err != nil {
				enableErrs = append(enableErrs, fmt.Errorf("failed to enable %s: %w", svc, err))
				return
			}
			if linkExists(svc) {
				enabled++
			} else {
				fmt.Printf("[WARNING] dinit: could not enable %s (service file not installed?)\n", svc)
			}
		}

		for _, services := range conf.User.RunlevelsDinit {
			for _, svc := range services {
				enableDinitSvc(svc)
			}
		}
		for level, services := range conf.User.Runlevels {
			if level == "sysinit" || level == "shutdown" {
				continue // dinit-chimera handles these phases entirely
			}
			for _, svc := range services {
				if skip[svc] {
					skipped++
					continue
				}
				enableDinitSvc(svc)
			}
		}
		if len(enableErrs) > 0 {
			return fmt.Errorf("dinit service enablement failed: %w", errors.Join(enableErrs...))
		}
		fmt.Printf("[INFO] Dinit: %d services enabled, %d chimera-covered skipped\n", enabled, skipped)
	}

	return nil
}
