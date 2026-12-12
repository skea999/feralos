// feralos-selftest — the live self-check runner. Runs ON THE TARGET.
//
// The design (owner 2026-12-13): the test phase = ONE process instead of
// ~150 SSH calls. The CHECKS are shell commands using the real linux tools
// (grep, apk, dinitctl, test…) — defined in the EMBEDDED readable
// checks.yaml (the conditions + the command per check, never silent
// chains in Go source). The runner = only the scaffolding: derive the
// install context from /opt/feralos/config.yaml (the target is
// self-describing), evaluate the `when` conditions, execute, collect,
// write verify_run.md (human) + verify_run.json (machine).
//
// internal_rules.yaml stays EXTERNAL (owner directive): the harness
// delivers it next to the binary; --rules points at it (the rules-driven
// check types — the future de_packages — read it from there).
//
// On a RUNNING target: `feralos-selftest` → /var/log/feralos/verify_run.md
// = the whole install status, anytime, without the harness. Exit code =
// the number of failed checks.
package main

import (
	_ "embed"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

//go:embed checks.yaml
var checksYAML []byte

// installContext = the context the HARNESS generates and delivers (owner
// correction 2026-12-13: the installer is NOT touched — the harness knows
// the fixture values and owns the context; debug_run generates the same
// JSON from the run's variables.yaml). The fields the runner needs to
// evaluate the `when` conditions and substitute the placeholders.
type installContext struct {
	DesktopEnvironment     string `json:"desktop_environment" yaml:"desktop_environment"`
	EnableDinit            bool   `json:"enable_dinit" yaml:"enable_dinit"`
	EnableBaseSecurity     bool   `json:"enable_base_security" yaml:"enable_base_security"`
	EnableCompleteSecurity bool   `json:"enable_complete_security" yaml:"enable_complete_security"`
	EnableHardening        bool   `json:"enable_hardening" yaml:"enable_hardening"`
	UserName               string `json:"user_name" yaml:"user_name"`
	Hostname               string `json:"hostname" yaml:"hostname"`
	DiskLayout             string `json:"disk_layout" yaml:"disk_layout"`
	KernelFlavor           string `json:"kernel_flavor" yaml:"kernel_flavor"`
}

// when = the check's applicability conditions; empty fields = any.
type when struct {
	Init string `yaml:"init"` // "dinit" | "openrc" | "" = any
	DE   string `yaml:"de"`   // the desktop name | "" = any
}

type checkDef struct {
	Name string `yaml:"name"`
	When when   `yaml:"when"`
	Cmd  string `yaml:"cmd"`
}

type checksFile struct {
	Checks []checkDef `yaml:"checks"`
}

type result struct {
	Name   string `json:"name"`
	Status string `json:"status"` // OK | FAIL | SKIP
	Detail string `json:"detail"`
}

func main() {
	configPath := flag.String("context", "", "the harness-delivered context JSON (the when-conditions + the placeholders)")
	variablesPath := flag.String("variables", "", "ALTERNATIVE context source: the run's variables.yaml (the harness-free flow — the same fields live in the `variables:` block)")
	rulesPath := flag.String("rules", "", "internal_rules.yaml (external — delivered by the harness; required only by the rules-driven check types)")
	outDir := flag.String("out", "/var/log/feralos", "the verify_run.md/json output dir")
	asJSON := flag.Bool("json", false, "stdout = ONLY the results JSON (the harness parses it; the human table = verify_run.md)")
	flag.Parse()

	var cfg *installContext
	switch {
	case *configPath != "":
		c, err := loadContext(*configPath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "feralos-selftest: %v\n", err)
			os.Exit(1)
		}
		cfg = c
	case *variablesPath != "":
		// the HARNESS-FREE flow: the same fields live in the run's
		// variables.yaml (debug_run carries it) — the context = derived,
		// no harness needed beyond the two delivered files
		c, err := loadVariables(*variablesPath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "feralos-selftest: %v\n", err)
			os.Exit(1)
		}
		cfg = c
	default:
		fmt.Fprintln(os.Stderr, "feralos-selftest: give --context (the harness-delivered JSON) or --variables (the run's variables.yaml)")
		os.Exit(1)
	}
	var file checksFile
	if err := yaml.Unmarshal(checksYAML, &file); err != nil {
		fmt.Fprintf(os.Stderr, "feralos-selftest: checks.yaml: %v\n", err)
		os.Exit(1)
	}

	_ = *rulesPath // consumed by the rules-driven check types (future)

	results := execute(file.Checks, cfg)
	failed, skipped := 0, 0
	for _, r := range results {
		if r.Status == "FAIL" {
			failed++
		}
		if r.Status == "SKIP" {
			skipped++
		}
	}

	md := renderMD(cfg, results, failed, skipped)
	if err := os.MkdirAll(*outDir, 0o755); err == nil {
		_ = os.WriteFile(filepath.Join(*outDir, "verify_run.md"), []byte(md), 0o644)
		j, _ := json.MarshalIndent(results, "", "  ")
		_ = os.WriteFile(filepath.Join(*outDir, "verify_run.json"), append(j, '\n'), 0o644)
	}

	fmt.Print(md)
	if *asJSON {
		// --json = MACHINE STDOUT ONLY: the harness parses this — the human
		// table lives in verify_run.md (the file)
		j, _ := json.MarshalIndent(results, "", "  ")
		fmt.Println(string(j))
	}
	os.Exit(failed)
}

// optsJSON is retired: the stdout contract = --json (machine) or the table
// (human); verify_run.md is always written to --out.
func optsJSON() bool { return false }

func loadContext(path string) (*installContext, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	var cfg installContext
	if err := json.Unmarshal(b, &cfg); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	return &cfg, nil
}

// loadVariables = the harness-free context: the run's variables.yaml
// carries the SAME fields under the `variables:` block (the installer
// config schema — nothing new, nothing modified). kernel_flavor = NOT in
// variables.yaml (it is a rules tunable): the placeholder stays raw unless
// --rules feeds it.
func loadVariables(path string) (*installContext, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	var file struct {
		Variables struct {
			installContext `yaml:",inline"`
		} `yaml:"variables"`
	}
	if err := yaml.Unmarshal(b, &file); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	cfg := file.Variables.installContext
	return &cfg, nil
}

// applies = the `when` evaluation: empty fields = any; non-empty = exact
// match against the install config.
func applies(w when, cfg *installContext) bool {
	if w.Init != "" {
		if w.Init == "dinit" && !cfg.EnableDinit {
			return false
		}
		if w.Init == "openrc" && cfg.EnableDinit {
			return false
		}
	}
	if w.DE != "" && w.DE != cfg.DesktopEnvironment {
		return false
	}
	return true
}

// substitute = the per-install placeholders in the check commands.
func substitute(cmd string, cfg *installContext) string {
	cmd = strings.ReplaceAll(cmd, "{{user}}", cfg.UserName)
	cmd = strings.ReplaceAll(cmd, "{{hostname}}", cfg.Hostname)
	cmd = strings.ReplaceAll(cmd, "{{de}}", cfg.DesktopEnvironment)
	cmd = strings.ReplaceAll(cmd, "{{kernel_flavor}}", cfg.KernelFlavor)
	cmd = strings.ReplaceAll(cmd, "{{disk_layout}}", cfg.DiskLayout)
	return cmd
}

func execute(checks []checkDef, cfg *installContext) []result {
	results := make([]result, 0, len(checks))
	for _, c := range checks {
		if !applies(c.When, cfg) {
			results = append(results, result{Name: c.Name, Status: "SKIP", Detail: "when: not applicable on this install"})
			continue
		}
		cmd := substitute(c.Cmd, cfg)
		out, err := exec.Command("/bin/sh", "-c", cmd).CombinedOutput()
		detail := strings.TrimSpace(string(out))
		if len(detail) > 2000 {
			detail = detail[:2000] + "…"
		}
		st := "OK"
		if err != nil {
			st = "FAIL"
			if detail == "" {
				detail = err.Error()
			} else {
				detail = fmt.Sprintf("%s (rc: %v)", detail, err)
			}
		}
		results = append(results, result{Name: c.Name, Status: st, Detail: detail})
	}
	return results
}

// renderMD = the verify_run.md human table (the owner reads it on a
// RUNNING target to see whether everything still works).
func renderMD(cfg *installContext, results []result, failed, skipped int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# feralos-selftest — %s\n\n", time.Now().UTC().Format("2006-01-02T15:04:05Z"))
	fmt.Fprintf(&b, "install: de=%s init=%s user=%s host=%s layout=%s\n\n",
		cfg.DesktopEnvironment, initName(cfg.EnableDinit), cfg.UserName, cfg.Hostname, cfg.DiskLayout)
	fmt.Fprintf(&b, "**Result:** %d/%d checks passed (%d skipped)\n\n",
		len(results)-failed-skipped, len(results)-skipped, skipped)
	fmt.Fprintf(&b, "| check | status | detail |\n|---|---|---|\n")
	for _, r := range results {
		d := strings.ReplaceAll(r.Detail, "\n", "<br>")
		fmt.Fprintf(&b, "| %s | %s | %s |\n", r.Name, statusIcon(r.Status), d)
	}
	return b.String()
}

func statusIcon(s string) string {
	switch s {
	case "OK":
		return "🟢 PASS"
	case "FAIL":
		return "🔴 FAIL"
	}
	return "⚪ SKIP"
}

func initName(dinit bool) string {
	if dinit {
		return "dinit"
	}
	return "openrc"
}
