package service

// security_switch_test.go — table tests over the 32 (base, complete,
// hardening, antivirus, firewall) combinations for dinitExpectedServices and
// openrcExpectedServices (issue #12: none of the security-switch branches
// were ever exercised by a test). The buildSecurityStackChecks tests =
// the checks.yaml membership (the builder retired 2026-12-13 — the checks
// = the selftest entries gated by the when: conditions).

import (
	"os"
	"testing"

	"gopkg.in/yaml.v3"
)

// securityCombo = one (base, complete, hardening, antivirus, firewall)
// combination.
type securityCombo struct {
	apparmor  bool
	complete  bool
	harden    bool
	antivirus bool
	firewall  bool
}

func (c securityCombo) name() string {
	return "apparmor=" + onOff(c.apparmor) + " complete=" + onOff(c.complete) + " hardening=" + onOff(c.harden) + " antivirus=" + onOff(c.antivirus) + " firewall=" + onOff(c.firewall)
}

func onOff(b bool) string {
	if b {
		return "on"
	}
	return "off"
}

// cfgFor returns a VerifyConfig with the combo flags + a niri-family DE.
func cfgFor(c securityCombo) *VerifyConfig {
	return &VerifyConfig{
		DesktopEnvironment:     "niriAshell",
		DiskLayout:             "btrfsStandard",
		EnableSwap:             true,
		EnableApparmor:         c.apparmor,
		EnableCompleteSecurity: c.complete,
		EnableHardening:        c.harden,
		EnableAntivirus:        c.antivirus,
		FirewallEnable:         c.firewall,
	}
}

// contains reports whether the slice contains the element.
func contains(list []string, elem string) bool {
	for _, e := range list {
		if e == elem {
			return true
		}
	}
	return false
}

var allCombos = func() []securityCombo {
	var out []securityCombo
	for _, base := range []bool{false, true} {
		for _, complete := range []bool{false, true} {
			for _, harden := range []bool{false, true} {
				for _, antivirus := range []bool{false, true} {
					for _, firewall := range []bool{false, true} {
						out = append(out, securityCombo{base, complete, harden, antivirus, firewall})
					}
				}
			}
		}
	}
	return out
}()

func TestDinitExpectedServicesSecuritySwitches(t *testing.T) {
	for _, combo := range allCombos {
		cfg := cfgFor(combo)
		got := dinitExpectedServices(cfg)

		// the enterprise stack rides enableCompleteSecurity (de_data.go)
		for _, svc := range []string{"auditd", "fail2ban", "tracee"} {
			found := contains(got, svc)
			if combo.complete && !found {
				t.Errorf("complete=on: %s missing from dinitExpectedServices", svc)
			}
			if !combo.complete && found {
				t.Errorf("complete=off: %s must not appear in dinitExpectedServices", svc)
			}
		}
		// set-permissions rides enableHardening
		found := contains(got, "set-permissions")
		if combo.harden && !found {
			t.Errorf("hardening=on: set-permissions missing from dinitExpectedServices")
		}
		if !combo.harden && found {
			t.Errorf("hardening=off: set-permissions must not appear in dinitExpectedServices")
		}
		// clamd/freshclam ride enableAntivirus (owner 2026-12-27 split)
		for _, svc := range []string{"clamd", "freshclam"} {
			found := contains(got, svc)
			if combo.antivirus && !found {
				t.Errorf("antivirus=on: %s missing from dinitExpectedServices", svc)
			}
			if !combo.antivirus && found {
				t.Errorf("antivirus=off: %s must not appear in dinitExpectedServices", svc)
			}
		}
		// nftables rides firewall.enable (ADR-021)
		firewallFound := contains(got, "nftables")
		if combo.firewall && !firewallFound {
			t.Errorf("firewall=on: nftables missing from dinitExpectedServices")
		}
		if !combo.firewall && firewallFound {
			t.Errorf("firewall=off: nftables must not appear in dinitExpectedServices")
		}
		// the base entries = always present regardless of the flags
		for _, svc := range dinitExpectedServicesBase {
			if !contains(got, svc) {
				t.Errorf("%s: base service %s missing", combo.name(), svc)
			}
		}
		// the niri-family services = always present (the DE = niriAshell)
		for _, svc := range dinitExpectedServicesNiriFamily {
			if !contains(got, svc) {
				t.Errorf("%s: niri-family service %s missing", combo.name(), svc)
			}
		}
	}
}

func TestOpenrcExpectedServicesSecuritySwitches(t *testing.T) {
	for _, combo := range allCombos {
		cfg := cfgFor(combo)
		got := openrcExpectedServices(cfg)

		// the enterprise stack rides enableCompleteSecurity
		for _, svc := range []string{"auditd", "fail2ban", "tracee"} {
			found := contains(got, svc)
			if combo.complete && !found {
				t.Errorf("complete=on: %s missing from openrcExpectedServices", svc)
			}
			if !combo.complete && found {
				t.Errorf("complete=off: %s must not appear in openrcExpectedServices", svc)
			}
		}
		// clamd/freshclam ride enableAntivirus (owner 2026-12-27 split)
		for _, svc := range []string{"clamd", "freshclam"} {
			found := contains(got, svc)
			if combo.antivirus && !found {
				t.Errorf("antivirus=on: %s missing from openrcExpectedServices", svc)
			}
			if !combo.antivirus && found {
				t.Errorf("antivirus=off: %s must not appear in openrcExpectedServices", svc)
			}
		}
		// nftables rides firewall.enable (ADR-021)
		firewallFound := contains(got, "nftables")
		if combo.firewall && !firewallFound {
			t.Errorf("firewall=on: nftables missing from openrcExpectedServices")
		}
		if !combo.firewall && firewallFound {
			t.Errorf("firewall=off: nftables must not appear in openrcExpectedServices")
		}
		// the base entries = always present
		for _, svc := range openrcExpectedServicesBase {
			if !contains(got, svc) {
				t.Errorf("%s: base service %s missing", combo.name(), svc)
			}
		}
		// swap: EnableSwap=true in the test cfg = always expected
		if !contains(got, "swap") {
			t.Errorf("%s: swap missing (EnableSwap=true)", combo.name())
		}
		// the niri-family services = always present (the DE = niriAshell)
		for _, svc := range openrcExpectedServicesNiriFamily {
			if !contains(got, svc) {
				t.Errorf("%s: niri-family service %s missing", combo.name(), svc)
			}
		}
	}
}

// selftestCheckNames = the names in tests/selftest/checks.yaml (the
// extracted live checks — the harness builders were retired 2026-12-13;
// the security-stack checks live there gated by the when: conditions).
func selftestCheckNames(t *testing.T) map[string]bool {
	data, err := os.ReadFile("../../../selftest/checks.yaml")
	if err != nil {
		t.Fatalf("read checks.yaml: %v", err)
	}
	var f struct {
		Checks []struct {
			Name string `yaml:"name"`
			Type string `yaml:"type"`
		} `yaml:"checks"`
	}
	if err := yaml.Unmarshal(data, &f); err != nil {
		t.Fatalf("parse checks.yaml: %v", err)
	}
	names := make(map[string]bool, len(f.Checks))
	for _, c := range f.Checks {
		names[c.Name] = true
	}
	return names
}

func TestSecurityStackChecksInSelftest(t *testing.T) {
	// the security-stack checks = the selftest's checks.yaml entries,
	// gated by the when: conditions (the runner evaluates
	// enableCompleteSecurity etc. per install — the gating = the selftest
	// applies() tests). Here = the NAMES must exist.
	names := selftestCheckNames(t)
	for _, key := range []string{
		"auditd_service", "auditd_rules", "auditd_immutable",
		"fail2ban_service", "fail2ban_sshd",
		"tracee_running", "tracee_log",
		"aide_baseline", "aide_cron", "lynis_present",
		"config_packages_complete_security", "security_log_posture",
		"config_packages_apparmor",
		"config_packages_hardening",
		"config_packages_antivirus",
		"clamd_service", "freshclam_service",
		"config_packages_firewall", "firewall_ssh_rule",
		"dns_encrypted_setup", "dns_plain_setup", "nm_dns_off",
	} {
		if !names[key] {
			t.Errorf("security check %s not in checks.yaml", key)
		}
	}
}

func TestMissingSecurityKeysDefault(t *testing.T) {
	// Owner 2026-12-30 template defaults: apparmor on, complete off (opt-in), hardening off.
	// A config file WITHOUT the keys must default to this.
	// (The owner decision: the struct zero values = false = the config
	// parser does NOT inject defaults for missing keys — the default is
	// the fixture's responsibility. This test pins the current behavior.)
	cfg := &VerifyConfig{
		DesktopEnvironment: "niriAshell",
		DiskLayout:         "btrfsStandard",
		EnableSwap:         true,
		// EnableApparmor, EnableCompleteSecurity, EnableHardening
		// = NOT SET = zero values (false)
	}
	got := dinitExpectedServices(cfg)
	for _, svc := range []string{"auditd", "fail2ban", "tracee", "set-permissions"} {
		if contains(got, svc) {
			t.Errorf("missing keys default: %s must not appear (all switches zero)", svc)
		}
	}
	checks := selftestCheckNames(t)
	// config_packages_static (pager/editor/smartd — ADR-013 apk-owned static
	// configs) and os_identity (feralos-branding-cli) verify packages shipped
	// on EVERY install: they were in buildSecurityStackChecks for code
	// organization, not under a security switch. Always-on, by design — now
	// unconditional entries in checks.yaml.
	for _, key := range []string{"config_packages_static", "os_identity"} {
		if !checks[key] {
			t.Errorf("missing keys default: check %s must always be in checks.yaml", key)
		}
	}
}

func TestMissingSecurityKeysConfigFile(t *testing.T) {
	// Issue #12: "a configuration test for a file that omits the keys —
	// it should pin whichever default the owner chooses in brief 8".
	// Pinned defaults (owner 2026-12-30 template defaults): a variables file
	// WITHOUT the keys parses to apparmor on, complete OFF (opt-in),
	// hardening off, antivirus off, firewall on, allowSsh OFF (SSH closed
	// unless opted in) — BOTH loaders (the installer's LoadConfig and this
	// harness's LoadVariablesFile) prefill the documented default BEFORE
	// Unmarshal; explicit values (including false) always win.
	dir := t.TempDir()
	path := dir + "/no_security_keys.yaml"
	yaml := `variables:
  unattended: true
  ignoreErrors: false
  disks:
  - /dev/sda
  userName: skea999
  password: Alpine.1
  hostname: skea-server
  diskLayout: btrfsStandard
  desktopEnvironment: none
  enableSwap: true
`
	if err := os.WriteFile(path, []byte(yaml), 0o644); err != nil {
		t.Fatalf("write fixture: %v", err)
	}
	cfg := &RunConfig{}
	if err := LoadVariablesFile(cfg, path); err != nil {
		t.Fatalf("LoadVariablesFile: %v", err)
	}
	if !cfg.EnableApparmor || cfg.EnableCompleteSecurity || cfg.EnableHardening || cfg.EnableAntivirus || !cfg.FirewallEnable || cfg.FirewallAllowSsh {
		t.Errorf("missing keys: apparmor=%v complete=%v hardening=%v antivirus=%v firewall=%v allowSsh=%v, want apparmor on, complete off, hardening off, antivirus off, firewall on, allowSsh off (owner 2026-12-30 defaults)",
			cfg.EnableApparmor, cfg.EnableCompleteSecurity, cfg.EnableHardening, cfg.EnableAntivirus, cfg.FirewallEnable, cfg.FirewallAllowSsh)
	}
	// the same file through the runtime VerifyConfig conversion (the
	// field set the verifier builds in cmd/skea_harness): the enterprise
	// stack is NOT expected (complete off — opt-in); set-permissions/clamd/
	// freshclam stay out (hardening/antivirus default off); nftables is
	// expected (firewall default on).
	vc := &VerifyConfig{
		DesktopEnvironment:     cfg.DesktopEnvironment,
		DiskLayout:             cfg.DiskLayout,
		EnableSwap:             cfg.EnableSwap,
		EnableApparmor:         cfg.EnableApparmor,
		EnableCompleteSecurity: cfg.EnableCompleteSecurity,
		EnableHardening:        cfg.EnableHardening,
		EnableAntivirus:        cfg.EnableAntivirus,
		FirewallEnable:         cfg.FirewallEnable,
		FirewallAllowSsh:       cfg.FirewallAllowSsh,
	}
	for _, svc := range []string{"auditd", "fail2ban", "tracee"} {
		if contains(dinitExpectedServices(vc), svc) {
			t.Errorf("missing keys: %s must NOT be expected on dinit (complete off — opt-in)", svc)
		}
		if contains(openrcExpectedServices(vc), svc) {
			t.Errorf("missing keys: %s must NOT be expected on openrc (complete off — opt-in)", svc)
		}
	}
	for _, svc := range []string{"set-permissions", "clamd", "freshclam"} {
		if contains(dinitExpectedServices(vc), svc) {
			t.Errorf("missing keys: %s must not be expected (hardening off)", svc)
		}
	}
	for _, svc := range []string{"nftables"} {
		if !contains(dinitExpectedServices(vc), svc) {
			t.Errorf("missing keys: %s must be expected on dinit (firewall default on)", svc)
		}
		if !contains(openrcExpectedServices(vc), svc) {
			t.Errorf("missing keys: %s must be expected on openrc (firewall default on)", svc)
		}
	}
	// the security-stack checks = the selftest entries gated by the when:
	// conditions (the builder retired) — here = the NAMES exist; the config
	// file gating = the dinitExpectedServices asserts above
	for _, key := range []string{"auditd_service", "fail2ban_service", "tracee_running", "aide_baseline", "config_packages_complete_security", "config_packages_apparmor", "security_log_posture"} {
		if !selftestCheckNames(t)[key] {
			t.Errorf("missing keys: check %s must be in checks.yaml", key)
		}
	}
	if !selftestCheckNames(t)["config_packages_static"] {
		t.Errorf("missing keys: config_packages_static must stay in checks.yaml (always-on)")
	}
}
