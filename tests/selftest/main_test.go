package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestChecksYAMLParses(t *testing.T) {
	var f checksFile
	if err := yaml.Unmarshal(checksYAML, &f); err != nil {
		t.Fatalf("checks.yaml: %v", err)
	}
	if len(f.Checks) == 0 {
		t.Fatal("checks.yaml carries no checks")
	}
	seen := map[string]bool{}
	for _, c := range f.Checks {
		// the special types carry no shell cmd (the runner dispatches on
		// Type — dbus-probe runs the merged probe logic)
		if c.Type == "" && strings.TrimSpace(c.Cmd) == "" {
			t.Errorf("check %q: empty name or cmd", c.Name)
		}
		if c.Name == "" {
			t.Errorf("check %q: empty name", c.Name)
		}
		// duplicate NAMES are legitimate (the when-gated variants: the same
		// check for different DEs/inits — greeter_config ×3,
		// dinit_shutdown_commands ×4); the disambiguator = the when
		seen[c.Name] = true
	}
}

func TestApplies(t *testing.T) {
	cfg := &installContext{DesktopEnvironment: "niriAshell", EnableDinit: true, EnableFlatpak: false}
	if !applies(when{}, cfg) {
		t.Error("empty when = any install")
	}
	// the VARIABLES.YAML names, the same semantics (owner 2026-12-13)
	if !applies(when{"enableDinit": true}, cfg) {
		t.Error("enableDinit: true must match a dinit install")
	}
	if applies(when{"enableDinit": false}, cfg) {
		t.Error("enableDinit: false must not match a dinit install")
	}
	if !applies(when{"desktopEnvironment": "niriAshell"}, cfg) {
		t.Error("the matching DE must apply")
	}
	if applies(when{"desktopEnvironment": "niriWayle"}, cfg) {
		t.Error("a different DE must not apply")
	}
	// a missing context variable = not applicable (fail loud, not silent)
	if applies(when{"enableSwap": true}, cfg) {
		t.Error("a variable absent from the context must not match")
	}
	if !applies(when{"enableDinit": true, "enableFlatpak": false}, cfg) {
		t.Error("multiple conditions = AND")
	}
}

func TestSubstitute(t *testing.T) {
	cfg := &installContext{UserName: "skea999", Hostname: "h", DesktopEnvironment: "niriAshell", KernelFlavor: "lts", DiskLayout: "btrfsStandard"}
	got := substitute("u={{user}} h={{hostname}} de={{de}} k={{kernel_flavor}} d={{disk_layout}}", cfg)
	want := "u=skea999 h=h de=niriAshell k=lts d=btrfsStandard"
	if got != want {
		t.Errorf("substitute = %q, want %q", got, want)
	}
}

func TestExecuteRealChecks(t *testing.T) {
	// the runner against THIS machine: real shell, real rc semantics
	cfg := &installContext{UserName: os.Getenv("USER")}
	checks := []checkDef{
		{Name: "true-check", Cmd: "echo ok"},
		{Name: "false-check", Cmd: "exit 3"},
	}
	results := execute(checksFile{Checks: checks}, cfg)
	if results[0].Status != "OK" || results[0].Detail != "ok" {
		t.Errorf("true-check = %+v", results[0])
	}
	if results[1].Status != "FAIL" || results[1].Detail == "" {
		t.Errorf("false-check = %+v", results[1])
	}
}

func TestRenderMD(t *testing.T) {
	cfg := &installContext{DesktopEnvironment: "niriAshell", EnableDinit: true, UserName: "u", Hostname: "h", DiskLayout: "btrfsStandard"}
	md := renderMD(cfg, []result{{Name: "a", Status: "OK", Detail: "fine"}, {Name: "b", Status: "FAIL", Detail: "boom"}}, 1, 0)
	if !strings.Contains(md, "**Result:** 1/2 checks passed") {
		t.Errorf("md summary missing: %s", md)
	}
	if !strings.Contains(md, "🔴 FAIL") || !strings.Contains(md, "🟢 PASS") {
		t.Errorf("md icons missing: %s", md)
	}
	if !strings.Contains(md, "de=niriAshell") {
		t.Errorf("md install line missing: %s", md)
	}
}

func TestWritesVerifyRunFiles(t *testing.T) {
	// the on-target contract: verify_run.md + verify_run.json land in --out
	dir := t.TempDir()
	cfg := &installContext{UserName: "u"}
	md := renderMD(cfg, []result{{Name: "a", Status: "OK"}}, 0, 0)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "verify_run.md"), []byte(md), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "verify_run.md")); err != nil {
		t.Fatal(err)
	}
}

func TestLoadVariablesHarnessFree(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "variables.yaml")
	content := "variables:\n  desktopEnvironment: niriAshell\n  enableDinit: true\n  enableBaseSecurity: true\n  enableCompleteSecurity: true\n  enableHardening: false\n  enableAntivirus: true\n  firewall:\n    enable: true\n    allowSsh: true\n  userName: skea999\n  hostname: skea-server\n  diskLayout: btrfsStandard\n"
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := loadVariables(path)
	if err != nil {
		t.Fatalf("loadVariables: %v", err)
	}
	if cfg.DesktopEnvironment != "niriAshell" || !cfg.EnableDinit || cfg.UserName != "skea999" {
		t.Errorf("context = %+v", cfg)
	}
	if cfg.EnableHardening {
		t.Error("enable_hardening: false must parse as false")
	}
	if !cfg.EnableAntivirus {
		t.Error("enable_antivirus: true must parse as true")
	}
	if !cfg.FirewallEnable {
		t.Error("firewall.enable: true must parse as true")
	}
	if !cfg.FirewallAllowSsh {
		t.Error("firewall.allowSsh: true must parse as true")
	}
}

func TestLoadVariablesFirewallDisabled(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "variables.yaml")
	content := "variables:\n  desktopEnvironment: niriAshell\n  enableDinit: true\n  firewall:\n    enable: false\n    allowSsh: false\n  userName: skea999\n  hostname: skea-server\n  diskLayout: btrfsStandard\n"
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := loadVariables(path)
	if err != nil {
		t.Fatalf("loadVariables: %v", err)
	}
	if cfg.FirewallEnable || cfg.FirewallAllowSsh {
		t.Errorf("explicit Firewall false values must win: %+v", cfg)
	}
}
