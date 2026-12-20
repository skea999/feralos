package features

import (
	"feralos/src/utils/config"
	"feralos/src/utils/shell"
	"fmt"
	"strings"
)

// SetupEdgeRepos installs the extraPackagesEdge packages from the edge
// repositories in ONE transaction-local apk add (step 17, the LAST install
// of chroot_phase.Run, immediately after the SetupDbusAudit REPORT pass —
// step 16):
//
//	apk add --repository <mirror>/<repo> ... <extraPackagesEdge verbatim> <protect pins>
//
// The extraPackagesEdge entries carry their OWN exact-version pin when the
// operator wants determinism (e.g. `mesa=26.3.2-r0`): edge is ROLLING (one
// version per package in the index), so an unpinned entry silently changes
// what it produces on every edge snapshot move. A pin makes the transaction
// deterministic and fails LOUD the day edge drops the pinned version; the
// bump = a deliberate variables.yaml edit. The validator accepts the
// `name=version` shape (pkgRe).
//
// The command-line --repository flags are visible to THIS transaction only;
// the guest /etc/apk/repositories stays stable-only forever.
//
// WHY THE PROTECT PINS (measured 2026-12-20, run 2026-12-20T17-42-06Z + a
// clean alpine:3.24 container repro): the apk add re-solves the WHOLE world
// with the edge repositories visible, and the solver prefers the newer edge
// candidate for untagged world members — the mesa transaction silently
// upgraded clamav-libs 1.4.7 → 1.5.5-r1 while leaving clamav-daemon at
// 1.4.7 (a split family: the 1.4.7 daemon died instantly on the 1.5.5
// libs, and freshclam 1.5.5 needs the 1.5 certs scheme). flatpak/libxml2/
// librsvg drifted too (harmless there, but nobody asked for it). The
// `edgeProtect` rules list = families that must stay at their INSTALLED
// (stable) versions through the edge transaction: each name = pinned
// `name=<installed>` in the same command line, which the solver treats as a
// hard constraint. clamav = the first member; extend the list the day a
// harness run exposes another split (it fails loud, never silently).
//
// Why NOT the tagged `@edge` repository lines (the pre-2026-12-16 mechanism):
// apk add pkg@edge re-solves the WHOLE world, prefers the newer edge
// candidates for untagged world members (flatpak, sane-backends, clamav...)
// and then rejects them as "masked in: @edge" — unable to select, exit 99
// the moment the edge snapshot drifts past the stable branch (live-reproduced
// in the alpine:3.24 container with world = flatpak alone). The
// transaction-local --repository form installs the edge package (mesa
// 26.1.6-r0 from edge live-tested); the drift it still allows = bounded by
// the protect pins.
//
// The package names stay bare in the variables (extraPackagesEdge: mesa,
// not mesa@edge — the suffix belonged to the tagged mechanism; the validator
// accepts both but bare names are the contract now).
// Requires enableEdgeRepos: true.
func SetupEdgeRepos(conf *config.Config) error {
	if !conf.User.EnableEdgeRepos {
		return nil
	}
	if len(conf.User.ExtraPackagesEdge) == 0 {
		return nil
	}
	// Feature-gated rules contract: the repo list comes from internal_rules
	// (edgeRepositories — passed as --repository <mirror>/<repo>); an empty
	// list would install nothing while claiming the repos were used.
	if len(conf.Internal.EdgeRepositories) == 0 {
		return fmt.Errorf("edgeRepositories missing from internal_rules (enableEdgeRepos requires edgeRepositories)")
	}
	// The protect pins = part of the mechanism's correctness (without them
	// the solver splits installed families across stable/edge — clamav,
	// run 2026-12-20T17-42-06Z): an empty list = the drift returns silently.
	if len(conf.Internal.EdgeProtect) == 0 {
		return fmt.Errorf("edgeProtect missing from internal_rules (enableEdgeRepos requires edgeProtect)")
	}

	chroot := conf.Internal.ChrootDir

	fmt.Println("[INFO] Installing edge packages (extraPackagesEdge, transaction-local edge repos)...")
	args := []string{"add"}
	for _, repo := range conf.Internal.EdgeRepositories {
		args = append(args, "--repository", fmt.Sprintf("%s/%s", conf.User.Mirror, repo))
	}
	args = append(args, conf.User.ExtraPackagesEdge...)
	// edgeProtect: pin the protected families to their INSTALLED version —
	// the apk3 solver prefers the newer edge candidate for untagged world
	// members and otherwise splits them from their exact-versioned siblings
	// (clamav-libs 1.5.5 vs clamav-daemon 1.4.7, run 2026-12-20T17-42-06Z).
	// A missing package or an empty version = a rules/variable bug = fail
	// loud (the pin must never silently vanish).
	for _, name := range conf.Internal.EdgeProtect {
		out, err := shell.ExecuteCmdArgs(chroot, "apk", "info", name)
		if err != nil {
			return fmt.Errorf("edgeProtect %s: apk info failed: %w", name, err)
		}
		ver := installedVersion(out, name)
		if ver == "" {
			return fmt.Errorf("edgeProtect %s: installed version not found in apk info output", name)
		}
		args = append(args, fmt.Sprintf("%s=%s", name, ver))
	}
	if _, err := shell.ExecuteCmdArgs(chroot, "apk", args...); err != nil {
		return fmt.Errorf("failed to install edge packages: %w", err)
	}

	return nil
}

// installedVersion extracts the version from the first line of the
// `apk info <name>` output ("clamav-libs-1.4.7-r0 description: ..."): the
// line = `<name>-<version> description:` — cut at the first space, require
// the exact `name-` prefix (a protect entry "clamav" must not match the
// "clamav-libs" line) and a digit-version remainder. Empty otherwise.
func installedVersion(out, name string) string {
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		space := strings.IndexByte(line, ' ')
		if space <= 0 {
			continue
		}
		pkg := line[:space]
		if !strings.HasPrefix(pkg, name+"-") {
			continue
		}
		ver := strings.TrimPrefix(pkg, name+"-")
		if ver == "" || ver[0] < '0' || ver[0] > '9' {
			continue
		}
		return ver
	}
	return ""
}
