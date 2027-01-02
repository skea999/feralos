// feralos-selftest — the live self-check runner. Runs ON THE TARGET.
//
// The design (owner 2026-12-13): the test phase = ONE process instead of
// ~150 SSH calls. The CHECKS are shell commands using the real linux tools
// (grep, apk, dinitctl, test…) — defined in the EMBEDDED readable
// checks.yaml (the conditions + the command per check, never silent
// chains in Go source). The runner = only the scaffolding: evaluate the
// `when` conditions against the HARNESS-DELIVERED context (owner
// correction 2026-12-13: the installer is NOT touched — the harness knows
// the fixture values and delivers the context JSON; the harness-free flow
// = --variables with the run's variables.yaml), execute, collect, write
// verify_run.md (human) + verify_run.json (machine) ON THE TARGET.
//
// The dbus-probe = a SPECIAL check type (type: dbus-probe — the merged
// dbusprobe, see dbusprobe.go): the inventory = the local
// feralos-dbus-audit --list, the exemptions = the checks.yaml `dbusprobe:`
// key (readable, embedded — the kcookiejar5 precedent: a reason printed,
// never silent).
//
// internal_rules.yaml stays EXTERNAL (owner directive): the harness
// delivers it next to the binary; --rules points at it (the rules-driven
// check types read it from there). Harness-free = --variables with the
// run's variables.yaml instead of --context.
//
// On a RUNNING target: `feralos-selftest --context=…` →
// /var/log/feralos/verify_run.md = the whole install status, anytime,
// without the harness. Exit code = the number of failed checks.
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

// installContext = the HARNESS-delivered context (or the --variables
// derivation): the fields the runner needs to evaluate the `when`
// conditions and substitute the placeholders. Dual tags = the JSON
// (harness) and the YAML (variables.yaml) parse the same shape.
type installContext struct {
	DesktopEnvironment     string   `json:"desktopEnvironment" yaml:"desktopEnvironment"`
	EnableDinit            bool     `json:"enableDinit" yaml:"enableDinit"`
	EnableSerialConsole    bool     `json:"enableSerialConsole" yaml:"enableSerialConsole"`
	EnableApparmor         bool     `json:"enableApparmor" yaml:"enableApparmor"`
	EnableCompleteSecurity bool     `json:"enableCompleteSecurity" yaml:"enableCompleteSecurity"`
	EnableHardening        bool     `json:"enableHardening" yaml:"enableHardening"`
	FirewallEnable         bool     `json:"firewallEnable" yaml:"firewallEnable"`
	FirewallAllowSsh       bool     `json:"firewallAllowSsh" yaml:"firewallAllowSsh"`
	DNSEncrypted           bool     `json:"dnsEncrypted" yaml:"dnsEncrypted"`
	DNSNameservers         []string `json:"dnsNameservers" yaml:"dnsNameservers"`
	EnableAntivirus        bool     `json:"enableAntivirus" yaml:"enableAntivirus"`
	EnableFlatpak          bool     `json:"enableFlatpak" yaml:"enableFlatpak"`
	EnableNix              bool     `json:"enableNix" yaml:"enableNix"`
	EnablePodman           bool     `json:"enablePodman" yaml:"enablePodman"`
	EnableSwap             bool     `json:"enableSwap" yaml:"enableSwap"`
	Unattended             bool     `json:"unattended" yaml:"unattended"`
	UserName               string   `json:"userName" yaml:"userName"`
	Hostname               string   `json:"hostname" yaml:"hostname"`
	DiskLayout             string   `json:"diskLayout" yaml:"diskLayout"`
	KernelFlavor           string   `json:"kernelFlavor" yaml:"kernelFlavor"`
}

// UnmarshalYAML accepts BOTH context shapes: the flat harness JSON keys
// (`firewallEnable` / `firewallAllowSsh`) and the variables.yaml nested
// block (`firewall.enable` / `firewall.allowSsh`). ADR-021 defaults are
// true; explicit false wins.
func (c *installContext) UnmarshalYAML(node *yaml.Node) error {
	c.FirewallEnable = true
	c.FirewallAllowSsh = false // owner 2026-12-30: SSH closed unless opted in
	c.DNSEncrypted = true
	type plain installContext
	if err := node.Decode((*plain)(c)); err != nil {
		return err
	}
	var nested struct {
		Firewall struct {
			Enable   bool `yaml:"enable"`
			AllowSsh bool `yaml:"allowSsh"`
		} `yaml:"firewall"`
		DNS struct {
			Encrypted   bool     `yaml:"encrypted"`
			Nameservers []string `yaml:"nameservers"`
		} `yaml:"dns"`
	}
	if err := node.Decode(&nested); err != nil {
		return err
	}
	c.FirewallEnable = nested.Firewall.Enable
	c.FirewallAllowSsh = nested.Firewall.AllowSsh
	// dns nested block (ADR-023): only override when the block exists, so a
	// missing block keeps the default (true) / the flat dnsEncrypted key.
	if node.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(node.Content); i += 2 {
			if node.Content[i].Value == "dns" {
				c.DNSEncrypted = nested.DNS.Encrypted
				c.DNSNameservers = nested.DNS.Nameservers
				break
			}
		}
	}
	return nil
}

// when = the check's applicability: a map of variables.yaml VARIABLE NAMES
// to their expected values (owner 2026-12-13 — the same names, the same
// semantics: `when: {enableDinit: true}`). Empty = any install. Evaluated
// against the context map (the install context = the variables snapshot).
type when map[string]any

// applies evaluates the when map: every key must exist in the context and
// match. The values = a scalar (the exact match) OR a LIST (any-of — the
// DE families: desktopEnvironment: [niri, niriAshell, niriWayle]). Compared
// as strings (the yaml bools and the json bools both stringify to
// true/false).
func applies(w when, cfg *installContext) bool {
	if len(w) == 0 {
		return true
	}
	ctx, err := json.Marshal(cfg)
	if err != nil {
		return false
	}
	var ctxMap map[string]any
	if err := json.Unmarshal(ctx, &ctxMap); err != nil {
		return false
	}
	for k, want := range w {
		got, ok := ctxMap[k]
		if !ok {
			return false
		}
		switch expected := want.(type) {
		case []any:
			found := false
			for _, v := range expected {
				if fmt.Sprint(got) == fmt.Sprint(v) {
					found = true
					break
				}
			}
			if !found {
				return false
			}
		default:
			if fmt.Sprint(got) != fmt.Sprint(expected) {
				return false
			}
		}
	}
	return true
}

type checkDef struct {
	Name  string `yaml:"name"`
	Type  string `yaml:"type"`  // "" = shell (default); "dbus-probe" = the merged probes
	Scope string `yaml:"scope"` // the dbus-probe scope: system | session
	// RunAs = WHO runs the check: "root" (direct) or "user" (su -l wrap —
	// the session probes need it: the user session bus drops root's
	// replies). Empty = auto (root→direct, session-as-root→su).
	RunAs      string   `yaml:"run_as"`
	Exemptions []string `yaml:"exemptions"` // the dbus-probe skip list (the reason = the comment above)
	When       when     `yaml:"when"`
	Cmd        string   `yaml:"cmd"`
}

type exemption struct {
	Name   string `yaml:"name"`
	Reason string `yaml:"reason"`
	Date   string `yaml:"date"`
}

// dbusProbeConfig = the merged dbusprobe's section in checks.yaml: the
// exemptions (readable — the kcookiejar5 precedent: a reason printed,
// never silent) + the audit binary path + the activation poll window.
type dbusProbeConfig struct {
	AuditPath  string      `yaml:"audit_path"`
	Timeout    int         `yaml:"timeout"`
	Exemptions []exemption `yaml:"exemptions"`
}

type checksFile struct {
	Checks    []checkDef      `yaml:"checks"`
	DbusProbe dbusProbeConfig `yaml:"dbusprobe"`
}

type result struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Detail string `json:"detail"`
}

// the check statuses (goconst: 5 occurrences of the raw strings)
const (
	statusOK   = "OK"
	statusFAIL = "FAIL"
	statusSKIP = "SKIP"
)

// probeOptions = what the merged dbus-probe logic needs per run.
type probeOptions struct {
	auditPath string
	user      string
	uid       string
	timeout   time.Duration
	asRoot    bool // the session probes from root = su -l (the bus drops root's replies)
}

func main() {
	contextPath := flag.String("context", "", "the harness-delivered context JSON (the when-conditions + the placeholders)")
	variablesPath := flag.String("variables", "", "ALTERNATIVE context source: the run's variables.yaml (the harness-free flow — the same fields live in the `variables:` block)")
	rulesPath := flag.String("rules", "", "internal_rules.yaml (external — delivered by the harness; required only by the rules-driven check types)")
	outDir := flag.String("out", "/var/log/feralos", "the verify_run.md/json output dir")
	asJSON := flag.Bool("json", false, "stdout = ONLY the results JSON (the harness parses it; the human table = verify_run.md)")
	flag.Parse()

	var cfg *installContext
	switch {
	case *contextPath != "":
		c, err := loadContext(*contextPath)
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
	_ = *rulesPath // consumed by the rules-driven check types (future)

	results := execute(fileChecks(), cfg)
	failed, skipped := 0, 0
	for _, r := range results {
		if r.Status == statusFAIL {
			failed++
		}
		if r.Status == statusSKIP {
			skipped++
		}
	}

	md := renderMD(cfg, results, failed, skipped)
	if err := os.MkdirAll(*outDir, 0o755); err == nil {
		// #nosec G306 — verify_run.md carries NO secrets: the check results and
		// the install metadata (the same content the harness verify.md holds;
		// the file exists to be read on a running target)
		_ = os.WriteFile(filepath.Join(*outDir, "verify_run.md"), []byte(md), 0o644)
		j, _ := json.MarshalIndent(results, "", "  ")
		// #nosec G306 — the machine twin of verify_run.md, the same
		// no-secrets rule (the check results + the install metadata)
		_ = os.WriteFile(filepath.Join(*outDir, "verify_run.json"), append(j, '\n'), 0o644)
	}

	if *asJSON {
		// --json = MACHINE STDOUT ONLY (the harness parses it — a mixed
		// md+JSON stream once broke the parse on a "[[" inside a check
		// detail; run 23-36-02Z): the human table lives in verify_run.md
		j, _ := json.MarshalIndent(results, "", "  ")
		fmt.Println(string(j))
		return
	}
	fmt.Print(md)
	os.Exit(failed)
}

// fileChecks = the embedded checks.yaml (a function so the tests can reuse
// the parse).
func fileChecks() checksFile {
	var f checksFile
	if err := yaml.Unmarshal(checksYAML, &f); err != nil {
		// the embedded file = compiled-in; a parse failure = the binary is
		// broken — loud
		fmt.Fprintf(os.Stderr, "feralos-selftest: checks.yaml: %v\n", err)
		os.Exit(1)
	}
	return f
}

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
		Variables yaml.Node `yaml:"variables"`
	}
	if err := yaml.Unmarshal(b, &file); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	var cfg installContext
	if err := file.Variables.Decode(&cfg); err != nil {
		return nil, fmt.Errorf("decode the variables block: %w", err)
	}
	return &cfg, nil
}

// substitute = the per-install placeholders in the check commands.
func substitute(cmd string, cfg *installContext) string {
	cmd = strings.ReplaceAll(cmd, "{{user}}", cfg.UserName)
	cmd = strings.ReplaceAll(cmd, "{{hostname}}", cfg.Hostname)
	cmd = strings.ReplaceAll(cmd, "{{de}}", cfg.DesktopEnvironment)
	cmd = strings.ReplaceAll(cmd, "{{kernel_flavor}}", cfg.KernelFlavor)
	cmd = strings.ReplaceAll(cmd, "{{disk_layout}}", cfg.DiskLayout)
	cmd = strings.ReplaceAll(cmd, "{{dns_nameservers}}", strings.Join(cfg.DNSNameservers, " "))
	return cmd
}

func execute(f checksFile, cfg *installContext) []result {
	results := make([]result, 0, len(f.Checks))
	for _, c := range f.Checks {
		if !applies(c.When, cfg) {
			results = append(results, result{Name: c.Name, Status: statusSKIP, Detail: "when: not applicable on this install"})
			continue
		}
		switch c.Type {
		case "dbus-probe":
			results = append(results, runDBusProbe(&c, cfg))
		default:
			cmd := substitute(c.Cmd, cfg)
			out, err := exec.Command("/bin/sh", "-c", cmd).CombinedOutput()
			detail := strings.TrimSpace(string(out))
			// 8000 (was 2000): `dinitctl list` alone exceeds 2000 chars and
			// the harness services_status eval needs the FULL list — a cut
			// tail read as "not-started" services (run 2026-12-13T02-50-01Z).
			// 24000 (was 8000): the varlog sweep report (~183 clean lines
			// after the ANSI strip) must reach the run dir COMPLETE — the
			// harness writes this detail verbatim into varlog-sweep.txt
			// (owner 2026-12-19: the consultation file carries ALL hits).
			// 32000 (was 24000): run 2026-12-19T22-32-25Z cut vector.log —
			// the full install now reaches ~27 files (rtkit/fwupd/avahi/
			// incusd system-daemon lines) and must not truncate.
			// 40000 (was 32000): run 2026-12-19T23-16-50Z (30 files,
			// 154 hits) still clipped /var/log/vector.log — the report
			// must end on its own "end of report" marker, never on "…".
			if len(detail) > 40000 {
				detail = detail[:40000] + "…"
			}
			st := statusOK
			if err != nil {
				st = statusFAIL
				if detail == "" {
					detail = err.Error()
				} else {
					detail = fmt.Sprintf("%s (rc: %v)", detail, err)
				}
			}
			results = append(results, result{Name: c.Name, Status: st, Detail: detail})
		}
	}
	return results
}

// runDBusProbe = the merged dbusprobe as ONE aggregate check row (owner
// choice a): the exempted targets (c.Exemptions â the REASON lives in the
// comment above the entry, owner 2026-12-13) = SKIP lines in the Detail
// (never silent), the probes run for the rest, the row = PASS only when
// every probed service goes green. RunAs (owner 2026-12-13): "user" = the
// session execs via su -l (REQUIRED as root â the user session bus drops
// root's replies); "root" = direct; empty = auto (root -> user for the
// session scope).
func runDBusProbe(c *checkDef, cfg *installContext) result {
	r := result{Name: c.Name, Status: statusOK, Detail: ""}
	opts := &probeOptions{
		auditPath: "/usr/libexec/dinit/feralos-dbus-audit",
		user:      cfg.UserName,
		timeout:   15 * time.Second,
	}
	// #nosec G204 â the uid probe of OUR OWN context user (no shell,
	// argv-form); the probe contract = running things as/for this user.
	if out, err := exec.Command("id", "-u", cfg.UserName).Output(); err == nil {
		opts.uid = strings.TrimSpace(string(out))
	}
	opts.asRoot = os.Geteuid() == 0
	switch c.RunAs {
	case "user":
		opts.asRoot = true // the session execs = the su wrap
	case "root":
		opts.asRoot = false // direct, no su
	}

	targets, err := inventory(opts.auditPath)
	if err != nil {
		return result{Name: c.Name, Status: statusFAIL, Detail: err.Error()}
	}
	exempt := make(map[string]bool, len(c.Exemptions))
	for _, e := range c.Exemptions {
		exempt[e] = true
	}
	probed := make([]probeTarget, 0, len(targets))
	skipped := 0
	for _, t := range targets {
		if t.Scope != c.Scope {
			continue
		}
		if exempt[t.Name] {
			r.Detail = joinWarn(r.Detail, "SKIP "+t.Name+" (exempt)")
			skipped++
			continue
		}
		probed = append(probed, t)
	}
	results := make([]probeResult, 0, len(probed))
	for _, t := range probed {
		results = append(results, probeOne(t, opts))
	}
	green, failed := 0, 0
	details := make([]string, 0, len(results))
	for _, pr := range results {
		if pr.ok() {
			green++
			continue
		}
		failed++
		detail := joinWarn(pr.Warnings, pr.Detail)
		if detail == "" {
			detail = "no diagnostics"
		}
		details = append(details, pr.Name+": "+detail)
	}
	r.Detail = fmt.Sprintf("%d/%d green (%d exempt skipped)", green, len(results), skipped)
	if failed > 0 {
		r.Status = statusFAIL
		r.Detail = joinWarn(r.Detail, strings.Join(details, "; "))
	}
	return r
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
	case statusOK:
		return "🟢 PASS"
	case statusFAIL:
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
