package desktops

import (
	"feralos/src/utils/config"
)

// SetupNiriAshell: niri compositor + Ashell bar + Veila lock + Raffi
// launcher + oo7 secrets. Shares greeter/turnstile/pipewire/portals with
// the niri DE; no DMS. The FULL install flow lives ONCE in
// setupNiriFamilySessionDE (niri_family.go) — this wrapper only carries
// the DE identity strings (the golangci-lint dupl gate enforces it).
func SetupNiriAshell(conf *config.Config) error {
	return setupNiriFamilySessionDE(conf, &niriFamilyDE{
		label:         "niriAshell",
		baseInclude:   "/usr/share/ashell/niri",
		configPkg:     "ashell-config",
		greetdPkg:     "greetd-ashell-config",
		greeterScript: "greeter-ashell.sh",
		sessionLog:    "ashell-session.log",
	})
}
