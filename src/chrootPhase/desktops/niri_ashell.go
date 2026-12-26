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
			// Ashell (niriAshell only): the same daemon-log gating as the
			// oo7/veila configs — WARN in non-debug, INFO under enableDebug.
			if err := ensureAshellLogLevel(chroot, conf.User.EnableDebug); err != nil {
				fmt.Printf("[WARNING] Failed to set RUST_LOG for the ashell bar: %v\n", err)
			}
			// ORDER MATTERS: the XDG defaults FIRST, the theming LAST. The
			// theming runs AS THE USER and any failure there must not mask
			// the default applications (run 00-11-32Z: the 0640 config
			// denied the theming read 3×, the early return skipped ALL
			// EIGHT defaults silently — the mimeapps.list was never written
			// and no check caught it). 0.69.0 moved the feature config to
			// $HOME/.config/desktop-settings/config.yaml (user-owned by
			// construction — the /etc 0640/0644 era is gone).
			for _, app := range []struct{ role, desktop string }{
				{"browser", "net.waterfox.waterfox.desktop"},
				{"mail", "org.mozilla.thunderbird.desktop"},
				{"files", "com.system76.CosmicFiles.desktop"},
				{"image", "io.github.woelper.Oculante.desktop"},
				{"video", "io.github.daniacosta_dev.AuroraMediaPlayer.desktop"},
				{"audio", "io.github.daniacosta_dev.AuroraMediaPlayer.desktop"},
				{"pdf", "org.kde.okular.desktop"},
				{"editor", "com.system76.CosmicEdit.desktop"},
			} {
				cmd := fmt.Sprintf("su -l %s -c 'dsctl apps set --role %s --desktop %s'", user, app.role, app.desktop)
				if _, err := shell.ExecuteCmd(chroot, cmd); err != nil {
					return fmt.Errorf("dsctl apps set %s (%s): %w", app.role, user, err)
				}
			}
			cmd := "su -l " + user + " -c 'dsctl theming apply --no-minimize'"
			if _, err := shell.ExecuteCmd(chroot, cmd); err != nil {
				return fmt.Errorf("dsctl theming apply (%s): %w", user, err)
			}
			return nil
		},
	})
}
