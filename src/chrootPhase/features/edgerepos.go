package features

import (
	"feralos/src/utils/config"
	"feralos/src/utils/shell"
	"fmt"
)

// SetupEdgeRepos installs the extraPackagesEdge packages from the edge
// repositories in ONE transaction-local apk add (step 17, the LAST install
// of chroot_phase.Run, immediately after the SetupDbusAudit REPORT pass —
// step 16):
//
//	apk add --repository <mirror>/<repo> ... <extraPackagesEdge verbatim>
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
// Why NOT the tagged `@edge` repository lines (the pre-2026-12-16 mechanism):
// apk add pkg@edge re-solves the WHOLE world, prefers the newer edge
// candidates for untagged world members (flatpak, sane-backends, clamav...)
// and then rejects them as "masked in: @edge" — unable to select, exit 99
// the moment the edge snapshot drifts past the stable branch (live-reproduced
// in the alpine:3.24 container with world = flatpak alone). The
// transaction-local --repository form installs the edge package (mesa
// 26.1.6-r0 from edge live-tested) and leaves every other world member on
// stable, which is exactly the feature contract.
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

	chroot := conf.Internal.ChrootDir

	fmt.Println("[INFO] Installing edge packages (extraPackagesEdge, transaction-local edge repos)...")
	args := []string{"add"}
	for _, repo := range conf.Internal.EdgeRepositories {
		args = append(args, "--repository", fmt.Sprintf("%s/%s", conf.User.Mirror, repo))
	}
	args = append(args, conf.User.ExtraPackagesEdge...)
	if _, err := shell.ExecuteCmdArgs(chroot, "apk", args...); err != nil {
		return fmt.Errorf("failed to install edge packages: %w", err)
	}

	return nil
}
