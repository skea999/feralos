package desktops

import (
	"fmt"

	"feralos/src/utils/config"
	"feralos/src/utils/shell"
)

// SetupNiriAshell: niri compositor + Ashell bar + Veila lock + Raffi
// launcher + oo7 secrets. Shares greeter/turnstile/pipewire/portals with
// the niri DE; no DMS. The FULL install flow lives ONCE in
// setupNiriFamilySessionDE (niri_family.go) — this wrapper only carries
// the DE identity strings (the golangci-lint dupl gate enforces it).
func SetupNiriAshell(conf *config.Config) error {
	return setupNiriFamilySessionDE(conf, &niriFamilyDE{
		label:         "niriAshell",
		baseInclude:   "/usr/share/niri",
		configPkg:     "ashell-config",
		greetdPkg:     "greetd-ashell-config",
		greeterScript: "greeter-ashell.sh",
		sessionLog:    "ashell-session.log",
		// the GLOBAL THEME: desktop-settings reads the Ashell palette
		// (the config = ashell-config, seeded before the user) and applies
		// it to every desktop target — NOT ursine (the assistant applies
		// only what it is asked at runtime; the baseline theme = ours,
		// deterministic, at install). --no-minimize = the decoration
		// layout drops the minimize button (owner 2026-12-21). Runs as
		// the USER: the targets = the user's home configs.
		postUserSetup: func(chroot string, user string) error {
			cmd := "su -l " + user + " -c 'dsctl theming apply --no-minimize'"
			if _, err := shell.ExecuteCmd(chroot, cmd); err != nil {
				return fmt.Errorf("dsctl theming apply (%s): %w", user, err)
			}
			return nil
		},
	})
}
