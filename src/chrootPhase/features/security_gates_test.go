package features

// security_gates_test.go — the ADR-014 security feature gates (issue #12:
// apparmor.go (ex basesecurity.go) and completesecurity.go had no test file). The gates are
// pure functions over conf.User.Enable*Security — a table over on/off pins
// the single-package lists and the skip path of the Setup INFO trails.

import (
	"testing"

	"feralos/src/utils/config"
)

func TestSecurityGatePackages(t *testing.T) {
	cases := []struct {
		name  string
		flag  func(*config.Config) []string
		onPkg string
	}{
		{"apparmor", ApparmorPackages, "apparmor-config"},
		{"complete", CompleteSecurityPackages, "complete-security-config"},
		{"hardening", HardeningPackages, "hardening-config"},
		{"antivirus", AntivirusPackages, "clamav-config"},
	}
	for _, c := range cases {
		// off (missing key = zero value): no packages, no install
		conf := &config.Config{}
		if got := c.flag(conf); got != nil {
			t.Errorf("%s: gate off = %v, want nil", c.name, got)
		}
		// on: exactly the ONE meta-package (the family rides its deps)
		conf2 := &config.Config{}
		switch c.name {
		case "apparmor":
			conf2.User.EnableApparmor = true
		case "complete":
			conf2.User.EnableCompleteSecurity = true
		case "hardening":
			conf2.User.EnableHardening = true
		case "antivirus":
			conf2.User.EnableAntivirus = true
		}
		got := c.flag(conf2)
		if len(got) != 1 || got[0] != c.onPkg {
			t.Errorf("%s: gate on = %v, want [%s]", c.name, got, c.onPkg)
		}
	}
}

func TestSecurityGateSetupSkips(t *testing.T) {
	// Setup* with the flag off = the skip INFO trail, no error, no chroot work
	conf := &config.Config{}
	if err := SetupApparmor(conf); err != nil {
		t.Errorf("SetupApparmor off: %v", err)
	}
	if err := SetupCompleteSecurity(conf); err != nil {
		t.Errorf("SetupCompleteSecurity off: %v", err)
	}
	if err := SetupHardening(conf); err != nil {
		t.Errorf("SetupHardening off: %v", err)
	}
	if err := SetupAntivirus(conf); err != nil {
		t.Errorf("SetupAntivirus off: %v", err)
	}
}
