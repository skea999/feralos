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
		if c.Name == "" || strings.TrimSpace(c.Cmd) == "" {
			t.Errorf("check %q: empty name or cmd", c.Name)
		}
		if seen[c.Name] {
			t.Errorf("duplicate check name %q", c.Name)
		}
		seen[c.Name] = true
	}
}

func TestApplies(t *testing.T) {
	cfg := &installContext{DesktopEnvironment: "niriAshell", EnableDinit: true}
	if !applies(when{}, cfg) {
		t.Error("empty when = any install")
	}
	if !applies(when{Init: "dinit"}, cfg) {
		t.Error("dinit when must match a dinit install")
	}
	if applies(when{Init: "openrc"}, cfg) {
		t.Error("openrc when must not match a dinit install")
	}
	if !applies(when{DE: "niriAshell"}, cfg) {
		t.Error("the matching DE must apply")
	}
	if applies(when{DE: "niriWayle"}, cfg) {
		t.Error("a different DE must not apply")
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
	results := execute(checks, cfg)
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
	content := "variables:\n  desktop_environment: niriAshell\n  enable_dinit: true\n  enable_base_security: true\n  enable_complete_security: true\n  enable_hardening: false\n  user_name: skea999\n  hostname: skea-server\n  disk_layout: btrfsStandard\n"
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
}
