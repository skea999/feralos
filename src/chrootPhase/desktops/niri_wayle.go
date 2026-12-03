package desktops

import (
	"feralos/src/utils/config"
)

// SetupNiriWayle: niri compositor + Wayle shell + Veila lock + Raffi
// launcher + oo7 secrets. Shares greeter/turnstile/pipewire/portals with
// the niri DE; no DMS. The FULL install flow lives ONCE in
// setupNiriFamilySessionDE (niri_family.go) — this wrapper only carries
// the DE identity strings (the golangci-lint dupl gate enforces it).
func SetupNiriWayle(conf *config.Config) error {
	return setupNiriFamilySessionDE(conf, &niriFamilyDE{
		label:         "niriWayle",
		baseInclude:   "/usr/share/wayle/niri",
		configPkg:     "wayle-config",
		greetdPkg:     "greetd-wayle-config",
		greeterScript: "greeter-wayle.sh",
		sessionLog:    "wayle-session.log",
	})
}
