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
			// the XDG default applications (owner directive: every installed
			// app gets its default role — dsctl expands a role into the
			// standard MIME set and writes ~/.config/mimeapps.list with an
			// automatic backup). Only the roles with an installed app are
			// set: files = COSMIC Files, editor = COSMIC Text Editor. No
			// browser/mail/image/video/audio/pdf app exists in the DE yet —
			// add a pair here when one lands.
			for _, app := range []struct{ role, desktop string }{
				{"files", "com.system76.CosmicFiles.desktop"},
				{"editor", "com.system76.CosmicEdit.desktop"},
			} {
				cmd := fmt.Sprintf("su -l %s -c 'dsctl apps set --role %s --desktop %s'", user, app.role, app.desktop)
				if _, err := shell.ExecuteCmd(chroot, cmd); err != nil {
					return fmt.Errorf("dsctl apps set %s (%s): %w", app.role, user, err)
				}
			}
			return nil
		},
	})
}
