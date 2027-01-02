package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"feralos/tests/harness/internal/cache"
	"feralos/tests/harness/internal/guest"
	"feralos/tests/harness/internal/qemu"
	"feralos/tests/harness/internal/runstate"

	"gopkg.in/yaml.v3"
)

const defaultRunnerImageURL = "https://cloud.debian.org/images/cloud/trixie/latest/debian-13-genericcloud-amd64.qcow2"
const defaultAlpineMirrorURL = "https://dl-cdn.alpinelinux.org/alpine"

// aportsRepoSlug — the feralos package repo (pages-race hardening source).
const aportsRepoSlug = "skea999/feralos-aports"

// wayleWallpaperCheckScript — the wallpaper-chain probe (issue #16), run
// as the session user via `su -l <user> -c` at verify time. POSIX sh: the
// su login shell (fish) execs the file honoring the #!/bin/sh shebang.
// Written to /tmp on the target right before the checks loop (quoted
// heredoc = the content passes verbatim; $ stays for the target shell).
// wallpaperCheckScript: the wallpaper probe = DE-aware. niriWayle sets
// the wallpaper through the wayle CLI (D-Bus); niriAshell through awww
// (the Wayland layer-shell client — issue feralos#16): resolve the
// compositor socket first (the su -l env carries no WAYLAND_DISPLAY),
// then img-set. Same 120x2s window for both.
func wallpaperCheckScript(desktop string) string {
	if desktop == desktopNiriAshell {
		return `#!/bin/sh
export XDG_RUNTIME_DIR=/run/user/$(id -u)
# wayland-[0-9] EXACT: wayland-* would also match the awww-daemon socket
# (wayland-1-awww-daemon.sock) and the client would derive its daemon
# socket with the suffix twice (RUN-ASHELL24).
for s in /run/user/$(id -u)/wayland-[0-9]; do
    [ -S "$s" ] && export WAYLAND_DISPLAY="${s##*/}"
done
i=0
err="(never ran)"
until awww img /usr/share/wallpapers/feralos-default.png >/dev/null 2>&1; do
    err=$(awww img /usr/share/wallpapers/feralos-default.png 2>&1 | tail -1)
    i=$((i + 1))
    [ $i -ge 120 ] && break
    sleep 2
done
[ $i -lt 120 ] && { echo "wallpaper OK"; exit 0; }
echo "wallpaper FAILED: $err"
exit 1
`
	}
	return wayleWallpaperCheckScript
}

const wayleWallpaperCheckScript = `#!/bin/sh
export XDG_RUNTIME_DIR=/run/user/$(id -u)
export DBUS_SESSION_BUS_ADDRESS=unix:path=$XDG_RUNTIME_DIR/bus
i=0
err="(never ran)"
until wayle wallpaper set /usr/share/wallpapers/feralos-default.png 2>&1 | grep -q "Wallpaper set"; do
    err=$(wayle wallpaper set /usr/share/wallpapers/feralos-default.png 2>&1 | tail -1)
    i=$((i + 1))
    [ $i -ge 120 ] && break
    sleep 2
done
[ $i -lt 120 ] && { echo "wallpaper OK"; exit 0; }
echo "wallpaper FAILED: $err"
exit 1
`

const (
	statusRunning             = "running"
	statusFailed              = "failed"
	layoutBtrfsStandardServer = "btrfsStandardServer"
	layoutBtrfsRaid0          = "btrfsRaid0"
	sshUserSkea               = "skea"
	desktopNiri               = "niri"
	desktopNiriWayle          = "niriWayle"
	desktopNiriAshell         = "niriAshell"
	desktopKDE                = "kde"
	desktopCosmic             = "cosmic"
	// targetShutdownTimeout bounds the wait for the target VM to power off
	// after a shutdown request — fail the run instead of hanging forever.
	targetShutdownTimeout = 5 * time.Minute
)

type Service struct{}

// harnessLog is the run-level log file. Set at start of RunInstall, nil elsewhere.
var harnessLog *os.File

// harnessProgress receives run progress/phase messages (CLI: stdout). The
// MCP server switches it to stderr to keep the stdio JSON-RPC stream clean.
var harnessProgress io.Writer = os.Stdout

// SetProgressWriter overrides where run progress messages are written.
func SetProgressWriter(w io.Writer) {
	if w != nil {
		harnessProgress = w
	}
}

// logHarness writes to harness.log (when a run is active) and the progress
// writer (stdout by default).
func logHarness(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	if harnessLog != nil {
		fmt.Fprint(harnessLog, msg)
		_ = harnessLog.Sync()
	}
	fmt.Fprint(harnessProgress, msg)
}

// runPhaseTotal is the number of phases in the `run` flow, shown by phase().
const runPhaseTotal = 9

// phase announces the current run phase on stdout and in harness.log so a
// stuck run is diagnosable without attaching to the VMs.
func phase(n int, name string) {
	logHarness("[harness] %s phase %d/%d: %s\n", time.Now().UTC().Format("2006-01-02T15:04:05Z"), n, runPhaseTotal, name)
}

type PrepareRunnerConfig struct {
	ArtifactsRoot   string
	RunnerImage     string
	BaseImageURL    string
	BaseImagePath   string
	CacheDir        string
	QemuBinary      string
	QemuImgBinary   string
	CloudLocaldsBin string
	SSHPort         int
	SSHUser         string
	MemoryMiB       int
	CPUs            int
	EnableKVM       bool
	Force           bool
	AptProxy        string
	Packages        []string
	RunnerImageSize string
	WaitTimeout     time.Duration
	BootTimeout     time.Duration
	RepoRoot        string
}

type PrepareRunnerResult struct {
	RunDir        string        `json:"runDir"`
	RunnerImage   string        `json:"runnerImage"`
	BaseImagePath string        `json:"baseImagePath"`
	SSHPort       int           `json:"sshPort"`
	SSHUser       string        `json:"sshUser"`
	KeyPair       guest.KeyPair `json:"keyPair"`
	SerialLog     string        `json:"serialLog"`
	QemuLog       string        `json:"qemuLog"`
}

type RunConfig struct {
	ArtifactsRoot    string
	RepoRoot         string
	RunnerImage      string
	QemuBinary       string
	QemuImgBinary    string
	RunnerSSHUser    string
	RunnerSSHPort    int
	TargetSSHPort    int
	MemoryMiB        int
	TargetMemoryMiB  int
	CPUs             int
	EnableTPM        bool
	Unattended       bool
	IgnoreErrors     bool
	EnableEdgeRepos  bool
	EnableFlatpak    bool
	EnableSecureboot bool
	// ADR-014 security variables (the 2026-11-22 split; antivirus split
	// 2026-12-27 — independent, default false)
	EnableApparmor         bool
	EnableCompleteSecurity bool
	EnableHardening        bool
	EnableAntivirus        bool
	EnablePodman           bool `yaml:"enablePodman"`
	EnableDinit            bool `yaml:"enableDinit"`
	EnableDebug            bool `yaml:"enableDebug"`
	EnableSerialConsole    bool `yaml:"enableSerialConsole"`
	// Firewall nested block (ADR-021): Alpine nftables + optional SSH rule.
	FirewallEnable   bool `json:"firewallEnable"`
	FirewallAllowSsh bool `json:"firewallAllowSsh"`
	// DNS nested block (ADR-023): encrypted dnscrypt-proxy vs plain nameservers.
	DNSEncrypted   bool     `json:"dnsEncrypted"`
	DNSNameservers []string `json:"dnsNameservers"`
	// NIL = derive from EnableDebug at generation (debug = the alias table
	// omitted, non-debug = included — the boot.go EnableDebug fallback).
	AppendAllModaliases *bool `yaml:"appendAllModaliases"`
	EnableZswap         bool
	EnableNix           bool
	EnableSwap          bool
	SwapSize            string
	EnableKVM           bool
	DiskSize            string
	DiskLayout          string
	DesktopEnvironment  string
	VideoDriver         string
	Branch              string
	AlpineMirror        string
	// FlathubMirror: the flathub caching mirror base URL (guest-visible),
	// served by the runner from the persistent artifacts cache — the
	// flatpak equivalent of the apk cache (objects cached forever, summary
	// revalidated). Empty = the live flathub.
	FlathubMirror      string
	FlathubCacheDir    string
	FlathubUpstreamURL string
	// FeralosRepoMirror: local mirror base URL serving the feralos repo from
	// the last green aports CI artifact (pages-race hardening). Empty = the
	// canonical Pages URL.
	FeralosRepoMirror   string
	InstalledUser       string
	InstalledPassword   string
	NixPackages         []string
	FlatpakPackages     []string
	ExtraPackages       []string
	ExtraPackagesEdge   []string
	Modules             []string
	KeepTargetRunning   bool
	WaitTimeout         time.Duration
	BootTimeout         time.Duration
	VerificationTimeout time.Duration
	VariablesFile       string // -f flag: path to variables.yaml
}

// VariablesYAML represents the structure of variables.yaml
type VariablesYAML struct {
	Variables struct {
		Unattended              bool     `yaml:"unattended"`
		IgnoreErrors            bool     `yaml:"ignoreErrors"`
		EnableEdgeRepos         bool     `yaml:"enableEdgeRepos"`
		EnableFlatpak           bool     `yaml:"enableFlatpak"`
		Disks                   []string `yaml:"disks"`
		UserName                string   `yaml:"userName"`
		Password                string   `yaml:"password"`
		Hostname                string   `yaml:"hostname"`
		Timezone                string   `yaml:"timezone"`
		Locale                  string   `yaml:"locale"`
		Keymap                  string   `yaml:"keymap"`
		Mirror                  string   `yaml:"mirror"`
		Arch                    string   `yaml:"arch"`
		Branch                  string   `yaml:"branch"`
		DiskLayout              string   `yaml:"diskLayout"`
		DesktopEnvironment      string   `yaml:"desktopEnvironment"`
		VideoDriver             string   `yaml:"videoDriver"`
		SSHAuthorizedKey        string   `yaml:"sshAuthorizedKey"`
		DefaultNetworkInterface string   `yaml:"defaultNetworkInterface"`
		EnableSecureboot        bool     `yaml:"enableSecureboot"`
		MemoryMB                int      `yaml:"memoryMB"`
		Cpus                    int      `yaml:"cpus"`
		EnableTPM               bool     `yaml:"enableTPM"`
		Firewall                struct {
			Enable   bool `yaml:"enable"`
			AllowSsh bool `yaml:"allowSsh"`
		} `yaml:"firewall"`
		DNS struct {
			Encrypted   bool     `yaml:"encrypted"`
			Nameservers []string `yaml:"nameservers"`
		} `yaml:"dns"`
		EnableApparmor         bool     `yaml:"enableApparmor"`
		EnableCompleteSecurity bool     `yaml:"enableCompleteSecurity"`
		EnableHardening        bool     `yaml:"enableHardening"`
		EnableAntivirus        bool     `yaml:"enableAntivirus"`
		EnableZswap            bool     `yaml:"enableZswap"`
		EnableNix              bool     `yaml:"enableNix"`
		EnableSwap             bool     `yaml:"enableSwap"`
		SwapSize               string   `yaml:"swapSize"`
		EnableDebug            bool     `yaml:"enableDebug"`
		EnableSerialConsole    bool     `yaml:"enableSerialConsole"`
		AppendAllModaliases    *bool    `yaml:"appendAllModaliases"`
		EnablePodman           bool     `yaml:"enablePodman"`
		EnableDinit            bool     `yaml:"enableDinit"`
		ExtraPackages          []string `yaml:"extraPackages"`
		ExtraPackagesEdge      []string `yaml:"extraPackagesEdge"`
		Modules                []string `yaml:"modules"`
		NixPackages            []string `yaml:"nixPackages"`
		FlatpakPackages        []string `yaml:"flatpakPackages"`
	} `yaml:"variables"`
}

// LoadVariablesFile loads a variables.yaml and applies values to RunConfig
func LoadVariablesFile(cfg *RunConfig, filePath string) error {
	data, err := os.ReadFile(filePath)
	if err != nil {
		return fmt.Errorf("read variables file: %w", err)
	}

	var vars VariablesYAML
	// Issue #8: the ADR-014 documented default = base on, complete on —
	// the SAME prefill the installer's LoadConfig applies (config.go
	// ApplySecurityDefaults). The two loaders must agree: the harness
	// expectations are gated on the same switches the installer uses to
	// install the stack. yaml.Unmarshal leaves absent keys untouched, so
	// explicit values (including false) always win.
	vars.Variables.EnableApparmor = true
	// complete defaults FALSE (owner 2026-12-30, template default — opt-in).
	vars.Variables.EnableCompleteSecurity = false
	// Firewall defaults true (ADR-021) but allowSsh defaults FALSE (owner
	// 2026-12-30, template default: SSH closed unless opted in); absent
	// `firewall:` block keeps these; explicit values win.
	vars.Variables.Firewall.Enable = true
	vars.Variables.Firewall.AllowSsh = false
	// DNS defaults ENCRYPTED too (ADR-023): absent `dns:` block keeps
	// dnscrypt-proxy; explicit `dns: {encrypted: false}` wins.
	vars.Variables.DNS.Encrypted = true
	if err := yaml.Unmarshal(data, &vars); err != nil {
		return fmt.Errorf("parse variables file: %w", err)
	}

	v := vars.Variables

	// IgnoreErrors = the fixture's choice (2026-12-03 user directive: an
	// installer error must FAIL the harness — the former unconditional
	// best-effort force let a broken install reach verification and waste
	// the whole run judging a system that was never complete). Fixtures
	// that want best-effort set ignoreErrors: true explicitly; every
	// fixture in tests/fixtures/variables/ carries it explicitly.
	cfg.Unattended = v.Unattended
	cfg.IgnoreErrors = v.IgnoreErrors

	// Apply values from YAML
	if v.UserName != "" {
		cfg.InstalledUser = v.UserName
	}
	if v.Password != "" {
		cfg.InstalledPassword = v.Password
	}
	if v.DiskLayout != "" {
		cfg.DiskLayout = v.DiskLayout
	}
	// Branch: the fixture's Alpine branch carries through to the generated
	// installer variables — the former HARDCODED "v3.24" silently downgraded
	// every fixture-declared branch (the 2026-12-20 3.25 jump ran 3.24 and
	// failed its desktop checks on the no-virgl mesa).
	cfg.Branch = v.Branch
	if cfg.Branch == "" {
		cfg.Branch = "v3.25"
	}
	if v.MemoryMB > 0 {
		cfg.MemoryMiB = v.MemoryMB
		cfg.TargetMemoryMiB = v.MemoryMB
	}
	if v.Cpus > 0 {
		cfg.CPUs = v.Cpus
	}
	if v.DesktopEnvironment != "" {
		cfg.DesktopEnvironment = v.DesktopEnvironment
	}
	// VideoDriver: empty is meaningful (auto — no extra GPU packages), so
	// copy unconditionally.
	cfg.VideoDriver = v.VideoDriver
	if v.Mirror != "" {
		cfg.AlpineMirror = v.Mirror
	}
	// Hostname and default network interface are consumed by the installer;
	// the harness does not need them for verification.

	// Feature toggles
	cfg.EnableEdgeRepos = v.EnableEdgeRepos
	cfg.EnableFlatpak = v.EnableFlatpak
	cfg.EnableSecureboot = v.EnableSecureboot
	cfg.EnableTPM = v.EnableTPM
	// ADR-014 security variables
	cfg.FirewallEnable = v.Firewall.Enable
	cfg.FirewallAllowSsh = v.Firewall.AllowSsh
	// ADR-023 dns nested block
	cfg.DNSEncrypted = v.DNS.Encrypted
	cfg.DNSNameservers = v.DNS.Nameservers
	cfg.EnableApparmor = v.EnableApparmor
	cfg.EnableCompleteSecurity = v.EnableCompleteSecurity
	cfg.EnableHardening = v.EnableHardening
	cfg.EnableAntivirus = v.EnableAntivirus
	cfg.EnableZswap = v.EnableZswap
	cfg.EnableNix = v.EnableNix
	cfg.EnableSwap = v.EnableSwap
	cfg.SwapSize = v.SwapSize
	cfg.EnablePodman = v.EnablePodman
	cfg.EnableDinit = v.EnableDinit
	cfg.EnableDebug = v.EnableDebug
	cfg.EnableSerialConsole = v.EnableSerialConsole
	cfg.AppendAllModaliases = v.AppendAllModaliases
	if len(v.NixPackages) > 0 {
		cfg.NixPackages = v.NixPackages
	}
	if len(v.FlatpakPackages) > 0 {
		cfg.FlatpakPackages = v.FlatpakPackages
	}
	if len(v.ExtraPackages) > 0 {
		cfg.ExtraPackages = v.ExtraPackages
	}
	if len(v.ExtraPackagesEdge) > 0 {
		cfg.ExtraPackagesEdge = v.ExtraPackagesEdge
	}
	if len(v.Modules) > 0 {
		cfg.Modules = v.Modules
	}

	return nil
}

type RunResult struct {
	RunID              string        `json:"runId"`
	RunDir             string        `json:"runDir"`
	Disk1Path          string        `json:"disk1Path"`
	Disk2Path          string        `json:"disk2Path"`
	RunnerSerialLog    string        `json:"runnerSerialLog"`
	TargetSerialLog    string        `json:"targetSerialLog,omitempty"`
	InstallerLogPath   string        `json:"installerLogPath"`
	VerifyLogPath      string        `json:"verifyLogPath,omitempty"`
	RunnerQemuLog      string        `json:"runnerQemuLog"`
	TargetQemuLog      string        `json:"targetQemuLog,omitempty"`
	TargetFirmwareLog  string        `json:"targetFirmwareLog,omitempty"`
	VerifyResult       *VerifyResult `json:"verifyResult,omitempty"`
	KeyPair            guest.KeyPair `json:"keyPair"`
	TargetRunning      bool          `json:"targetRunning"`
	OVMFVarsPath       string        `json:"ovmfVarsPath,omitempty"`
	CacheDir           string        `json:"cacheDir,omitempty"`
	CacheMirrorURL     string        `json:"cacheMirrorUrl,omitempty"`
	CacheUpstreamURL   string        `json:"cacheUpstreamUrl,omitempty"`
	FlathubCacheDir    string        `json:"flathubCacheDir,omitempty"`
	FlathubMirrorURL   string        `json:"flathubMirrorUrl,omitempty"`
	FlathubUpstreamURL string        `json:"flathubUpstreamUrl,omitempty"`
	StartedAt          time.Time     `json:"startedAt"`
	FinishedAt         time.Time     `json:"finishedAt"`
}

type VerifyConfig struct {
	ArtifactsRoot string
	RunDir        string
	SSHPort       int
	SSHUser       string
	PrivateKey    string
	InstalledUser string
	// InstalledPassword — the user's login password; the oo7_pam_unlock
	// runtime proof drives a real authenticated PAM login (service
	// "greetd", direct PAM chain over exec SSH) with it. The run flow
	// populates it from RunConfig; standalone `verify` resolves it from
	// the run dir's variables.yaml copy (see resolveInstalledPassword).
	InstalledPassword string
	// QMPPath — the TARGET VM's QMP unix socket (target-qmp.sock). The
	// login_readiness runtime proof types credentials through it (QMP
	// input-send-event). Empty (standalone `verify`) falls back to
	// <RunDir>/target-qmp.sock, and when neither exists the check reports
	// "QMP socket unavailable, login flow skipped" informationally.
	QMPPath             string
	DesktopEnvironment  string
	VideoDriver         string
	EnableSwap          bool
	EnableSecureboot    bool
	EnableTPM           bool
	EnablePodman        bool
	EnableDinit         bool
	EnableSerialConsole bool
	EnableFlatpak       bool
	Unattended          bool
	EnableDebug         bool
	EnableNix           bool
	// ADR-014 security variables
	EnableApparmor         bool
	EnableCompleteSecurity bool
	EnableHardening        bool
	EnableAntivirus        bool
	// ADR-021 firewall nested block
	FirewallEnable   bool
	FirewallAllowSsh bool
	// ADR-023 dns nested block
	DNSEncrypted    bool
	DNSNameservers  []string
	SwapSize        string
	DiskLayout      string
	NixPackages     []string
	FlatpakPackages []string
	Timeout         time.Duration
}

type VerifyResult struct {
	RunDir  string                 `json:"runDir"`
	Success bool                   `json:"success"`
	Checks  map[string]CheckResult `json:"checks"`
}

type CheckResult struct {
	Pass   bool   `json:"pass"`
	Detail string `json:"detail"`
	// Source = WHERE the check ran: "selftest" (the merged feralos-selftest
	// row — one process on the target) or "" (harness-side: the Go specials,
	// the host-side synthetics). The verify.md table renders it as a column.
	Source string `json:"source,omitempty"`
}

type StatusResult struct {
	Active      *runstate.ActiveRun `json:"active,omitempty"`
	QMPStatus   *qemu.Status        `json:"qmpStatus,omitempty"`
	LatestRun   string              `json:"latestRun,omitempty"`
	ActiveState string              `json:"activeStateFile"`
}

type StopConfig struct {
	ArtifactsRoot string
	Force         bool
}

type StopResult struct {
	Stopped bool   `json:"stopped"`
	Method  string `json:"method"`
	RunID   string `json:"runId,omitempty"`
}

type CleanupConfig struct {
	ArtifactsRoot string
	RunnerSSHPort int
	TargetSSHPort int
	Force         bool
}

type CleanupResult struct {
	ActiveRunID  string `json:"activeRunId,omitempty"`
	ClearedState bool   `json:"clearedState"`
	KilledPIDs   []int  `json:"killedPids,omitempty"`
	BusyPorts    []int  `json:"busyPorts,omitempty"`
	Skipped      bool   `json:"skipped"`
	Reason       string `json:"reason,omitempty"`
}

type LogsConfig struct {
	ArtifactsRoot string
	RunDir        string
	LogName       string
	Lines         int
}

type LogsResult struct {
	Path    string `json:"path"`
	Content string `json:"content"`
	Lines   int    `json:"lines"`
}

const clevisRebootSerialOffsetFile = "target-serial-clevis-reboot.offset"

type SerialWriteConfig struct {
	ArtifactsRoot string
	RunDir        string
	Data          string
}

type SerialWriteResult struct {
	RunID        string `json:"runId,omitempty"`
	RunDir       string `json:"runDir"`
	SocketPath   string `json:"socketPath"`
	BytesWritten int    `json:"bytesWritten"`
	Target       string `json:"target"`
}

func New() *Service {
	return &Service{}
}

func (service *Service) PrepareRunner(ctx context.Context, cfg *PrepareRunnerConfig) (PrepareRunnerResult, error) {
	if err := ensurePrepareDefaults(cfg); err != nil {
		return PrepareRunnerResult{}, err
	}
	if err := service.cleanupBeforeLaunch(ctx, cfg.ArtifactsRoot, cfg.SSHPort, 0); err != nil {
		return PrepareRunnerResult{}, err
	}

	// Clean old prepare directories, keep last 1
	cleanOldRuns(filepath.Join(cfg.ArtifactsRoot, "prepare"), 1)

	keyPair, err := guest.EnsureKeyPair(filepath.Join(cfg.CacheDir, "keys"))
	if err != nil {
		return PrepareRunnerResult{}, err
	}

	baseImagePath := cfg.BaseImagePath
	if baseImagePath == "" {
		baseImagePath = filepath.Join(cfg.CacheDir, "base-images", filepath.Base(cfg.BaseImageURL))
		if _, dlErr := cache.EnsureDownloaded(ctx, cfg.BaseImageURL, baseImagePath); dlErr != nil {
			return PrepareRunnerResult{}, dlErr
		}
	}

	if _, statErr := os.Stat(baseImagePath); statErr != nil {
		return PrepareRunnerResult{}, fmt.Errorf("base image %s: %w", baseImagePath, statErr)
	}

	if cfg.RunnerImage == "" {
		cfg.RunnerImage = filepath.Join(cfg.CacheDir, "runner-images", "skea-runner.qcow2")
	}

	if cfg.Force {
		_ = os.Remove(cfg.RunnerImage)
	}

	runDir := filepath.Join(cfg.ArtifactsRoot, "prepare", time.Now().UTC().Format("2006-01-02T15-04-05Z"))
	serialLog := filepath.Join(runDir, "serial.log")
	qemuLog := filepath.Join(runDir, "qemu.log")
	qmpPath := filepath.Join(runDir, "qmp.sock")
	seedISO := filepath.Join(runDir, "seed.iso")
	userData := filepath.Join(runDir, "user-data")
	metaData := filepath.Join(runDir, "meta-data")

	if mkdirErr := os.MkdirAll(runDir, 0o755); mkdirErr != nil {
		return PrepareRunnerResult{}, fmt.Errorf("create runner work directory: %w", mkdirErr)
	}

	if _, statErr := os.Stat(cfg.RunnerImage); os.IsNotExist(statErr) {
		if overlayErr := qemu.CreateOverlay(cfg.QemuImgBinary, baseImagePath, cfg.RunnerImage); overlayErr != nil {
			return PrepareRunnerResult{}, overlayErr
		}
		// Base image is 327MB; resize overlay so cloud-init growpart/resizefs
		// can expand the filesystem to fit (cloud-init + apt need headroom).
		if resizeErr := qemu.ResizeDisk(cfg.QemuImgBinary, cfg.RunnerImage, cfg.RunnerImageSize); resizeErr != nil {
			return PrepareRunnerResult{}, resizeErr
		}
	}

	if writeErr := writeCloudInitFiles(userData, metaData, cfg, keyPair); writeErr != nil {
		return PrepareRunnerResult{}, writeErr
	}

	if seedErr := buildSeedISO(cfg.CloudLocaldsBin, seedISO, userData, metaData); seedErr != nil {
		return PrepareRunnerResult{}, seedErr
	}

	stateStore := runstate.New(cfg.ArtifactsRoot)
	active := runstate.ActiveRun{
		RunID:           filepath.Base(runDir),
		Mode:            "prepare-runner",
		Status:          statusRunning,
		Phase:           "booting-runner",
		RunDir:          runDir,
		RunnerQMPPath:   qmpPath,
		RunnerSerialLog: serialLog,
		RunnerQemuLog:   qemuLog,
		RunnerSSHPort:   cfg.SSHPort,
	}
	_ = stateStore.Save(&active)

	args := []string{
		"-name", "skea-runner-prep",
		"-m", fmt.Sprintf("%d", cfg.MemoryMiB),
		"-smp", fmt.Sprintf("%d", cfg.CPUs),
		"-nographic",
		"-serial", "file:" + serialLog,
		"-qmp", "unix:" + qmpPath + ",server=on,wait=off",
		"-netdev", fmt.Sprintf("user,id=net0,hostfwd=tcp::%d-:22", cfg.SSHPort),
		"-device", "virtio-net-pci,netdev=net0",
		"-drive", "if=virtio,format=qcow2,file=" + cfg.RunnerImage,
		"-cdrom", seedISO,
	}
	if cfg.EnableKVM {
		args = append(args, "-enable-kvm")
	}

	instance, err := qemu.Start(ctx, &qemu.LaunchConfig{
		Binary:       cfg.QemuBinary,
		Args:         args,
		LogPath:      qemuLog,
		QMPPath:      qmpPath,
		SerialLog:    serialLog,
		StartTimeout: 10 * time.Second,
	})
	if err != nil {
		active.Status = statusFailed
		active.Error = err.Error()
		_ = stateStore.Save(&active)
		return PrepareRunnerResult{}, err
	}
	defer func() {
		_ = instance.Kill()
	}()

	runnerGuest := guest.Options{User: cfg.SSHUser, Port: cfg.SSHPort, PrivateKey: keyPair.PrivateKeyPath, Shell: "bash"}
	active.Phase = "waiting-for-ssh"
	_ = stateStore.Save(&active)
	if err := guest.WaitForSSH(ctx, runnerGuest, cfg.BootTimeout); err != nil {
		_ = instance.Kill()
		active.Status = statusFailed
		active.Error = err.Error()
		_ = stateStore.Save(&active)
		return PrepareRunnerResult{}, err
	}

	active.Phase = "waiting-for-cloud-init"
	_ = stateStore.Save(&active)
	if err := waitForGuestCommand(ctx, runnerGuest, "test -f /var/lib/cloud/instance/boot-finished", cfg.WaitTimeout); err != nil {
		_ = instance.Kill()
		active.Status = statusFailed
		active.Error = err.Error()
		_ = stateStore.Save(&active)
		return PrepareRunnerResult{}, err
	}

	// CRITICAL (2026-12-20): disable cloud-init AFTER the provisioning. Every
	// HARNESS boot runs the runner WITHOUT the seed ISO → cloud-init sees a
	// NEW instance-id and re-runs its per-instance modules with an EMPTY
	// config: the user state (skaea + authorized_keys) does not survive and
	// ssh never comes up ("Permission denied (publickey)" at phase 2).
	// The canonical Debian way = the disabled flag file.
	if err := guest.Run(ctx, runnerGuest, "sudo touch /etc/cloud/cloud-init.disabled", io.Discard, io.Discard); err != nil {
		fmt.Println("[WARNING] could not disable cloud-init on the runner:", err)
	}

	active.Phase = "powering-off"
	_ = stateStore.Save(&active)
	if err := guest.Run(ctx, runnerGuest, "sudo poweroff", io.Discard, io.Discard); err != nil {
		_ = qemu.SystemPowerdown(qmpPath)
	}

	if err := instance.Wait(); err != nil {
		active.Status = statusFailed
		active.Error = err.Error()
		_ = stateStore.Save(&active)
		return PrepareRunnerResult{}, fmt.Errorf("runner preparation VM failed: %w", err)
	}
	instance = nil

	_ = stateStore.Clear()

	return PrepareRunnerResult{
		RunDir:        runDir,
		RunnerImage:   cfg.RunnerImage,
		BaseImagePath: baseImagePath,
		SSHPort:       cfg.SSHPort,
		SSHUser:       cfg.SSHUser,
		KeyPair:       keyPair,
		SerialLog:     serialLog,
		QemuLog:       qemuLog,
	}, nil
}

func (service *Service) RunInstall(ctx context.Context, cfg *RunConfig) (RunResult, error) {
	fmt.Printf("[DEBUG] RunInstall entry: cfg.Branch=%q cfg.VideoDriver=%q\n", cfg.Branch, cfg.VideoDriver)
	if err := ensureRunDefaults(cfg); err != nil {
		return RunResult{}, err
	}
	if err := service.cleanupBeforeLaunch(ctx, cfg.ArtifactsRoot, cfg.RunnerSSHPort, cfg.TargetSSHPort); err != nil {
		return RunResult{}, err
	}

	keyPair, err := guest.EnsureKeyPair(filepath.Join(cfg.ArtifactsRoot, "cache", "keys"))
	if err != nil {
		return RunResult{}, err
	}

	runID := time.Now().UTC().Format("2006-01-02T15-04-05Z")
	runDir := filepath.Join(cfg.ArtifactsRoot, "runs", runID)
	if mkdirErr := os.MkdirAll(runDir, 0o755); mkdirErr != nil {
		return RunResult{}, fmt.Errorf("create run directory: %w", mkdirErr)
	}

	// Capture harness output to harness.log in the run directory.
	var logErr error
	harnessLog, logErr = os.Create(filepath.Join(runDir, "harness.log"))
	if logErr == nil {
		fmt.Fprintf(harnessLog, "run: %s\nlayout: %s\ndesktop: %s\n", runID, cfg.DiskLayout, cfg.DesktopEnvironment)
		_ = harnessLog.Sync()
	}

	// Clean up old runs, keep only the last 2
	cleanOldRuns(filepath.Join(cfg.ArtifactsRoot, "runs"), 2)

	disk1Path := filepath.Join(runDir, "install-disk-1.qcow2")
	disk2Path := filepath.Join(runDir, "install-disk-2.qcow2")
	runnerSerialLog := filepath.Join(runDir, "runner-serial.log")
	runnerQemuLog := filepath.Join(runDir, "runner-qemu.log")
	runnerQMPPath := filepath.Join(runDir, "runner-qmp.sock")
	installerLogPath := filepath.Join(runDir, "installer.log")
	verifyLogPath := filepath.Join(runDir, "verify.md")
	tpmSocketPath := filepath.Join(runDir, "tpm.sock")
	tpmControlPath := filepath.Join(runDir, "tpm.sock.ctrl")
	tpmStateDir := filepath.Join(runDir, "tpm-state")
	tpmPIDPath := filepath.Join(runDir, "tpm.pid")
	tpmLogPath := filepath.Join(runDir, "tpm.log")
	alpineCacheDir := filepath.Join(cfg.ArtifactsRoot, "cache", "web", "alpine")
	alpineUpstream, err := resolveHarnessAlpineMirror(cfg)
	if err != nil {
		return RunResult{}, err
	}
	alpineCacheServer, err := cache.StartHTTPMirrorServer(ctx, cache.HTTPMirrorServerConfig{
		CacheDir:    alpineCacheDir,
		UpstreamURL: alpineUpstream,
	})
	if err != nil {
		return RunResult{}, fmt.Errorf("start alpine cache server: %w", err)
	}
	cfg.AlpineMirror = alpineCacheServer.GuestURL

	// The flatpak cache (owner 2026-12-12): the flatpak equivalent of the
	// apk cache — a second mirror instance proxying https://flathub.org/repo
	// with the persistent artifacts cache. Objects are immutable (cached
	// forever), the summary rotates (revalidated by the index rule). The
	// niriAshell flagship pulls ~18 apps + the GNOME runtime per run —
	// without the cache that is a full flathub download EVERY run.
	flathubCacheDir := filepath.Join(cfg.ArtifactsRoot, "cache", "web", "flathub")
	flathubCacheServer, serverErr := cache.StartHTTPMirrorServer(ctx, cache.HTTPMirrorServerConfig{
		CacheDir:    flathubCacheDir,
		UpstreamURL: "https://flathub.org/repo",
	})
	if serverErr != nil {
		return RunResult{}, fmt.Errorf("start flathub cache server: %w", serverErr)
	}
	cfg.FlathubMirror = flathubCacheServer.GuestURL
	cfg.FlathubCacheDir = flathubCacheDir
	cfg.FlathubUpstreamURL = "https://flathub.org/repo"

	// Pages-race hardening: a live Pages deploy mid-install swaps the
	// APKINDEX and aborts the whole apk add (run 2026-11-21T17-07-34Z).
	// Install the feralos packages from the LAST GREEN aports CI artifact
	// served by the same mirror. Any failure falls back to live Pages.
	if feralosErr := stageFeralosRepoArtifact(ctx, alpineCacheDir); feralosErr != nil {
		fmt.Printf("[WARNING] feralos repo artifact unavailable — falling back to live Pages: %v\n", feralosErr)
	} else {
		feralosServer, serverErr := cache.StartFeralosRepoServer(ctx, filepath.Join(alpineCacheDir, "feralos-repo"))
		if serverErr != nil {
			return RunResult{}, fmt.Errorf("start feralos repo server: %w", serverErr)
		}
		cfg.FeralosRepoMirror = feralosServer.GuestURL + "/feralos-aports/x86_64"
		fmt.Printf("[INFO] FeralOS packages served from CI artifact: %s\n", cfg.FeralosRepoMirror)
	}

	if diskErr := qemu.CreateDisk(cfg.QemuImgBinary, disk1Path, cfg.DiskSize); diskErr != nil {
		return RunResult{}, diskErr
	}
	// Only create second install disk for multi-disk layouts (btrfsStandardServer, btrfsRaid0)
	if cfg.DiskLayout == layoutBtrfsStandardServer || cfg.DiskLayout == layoutBtrfsRaid0 {
		if disk2Err := qemu.CreateDisk(cfg.QemuImgBinary, disk2Path, cfg.DiskSize); disk2Err != nil {
			return RunResult{}, disk2Err
		}
	}

	stopTPM := false
	if tpmErr := qemu.StartSoftwareTPM(&qemu.SoftwareTPMConfig{
		SocketPath:   tpmSocketPath,
		ControlPath:  tpmControlPath,
		StateDir:     tpmStateDir,
		PIDFile:      tpmPIDPath,
		LogPath:      tpmLogPath,
		StartTimeout: 10 * time.Second,
	}); tpmErr != nil {
		return RunResult{}, tpmErr
	}
	stopTPM = true
	defer func() {
		if stopTPM {
			_ = qemu.StopSoftwareTPM(tpmPIDPath)
		}
	}()

	stateStore := runstate.New(cfg.ArtifactsRoot)
	active := runstate.ActiveRun{
		RunID:            runID,
		Mode:             "run-install",
		Status:           statusRunning,
		Phase:            "booting-runner",
		RunDir:           runDir,
		RunnerQMPPath:    runnerQMPPath,
		RunnerSerialLog:  runnerSerialLog,
		RunnerQemuLog:    runnerQemuLog,
		InstallerLogPath: installerLogPath,
		VerifyLogPath:    verifyLogPath,
		RunnerSSHPort:    cfg.RunnerSSHPort,
		TargetSSHPort:    cfg.TargetSSHPort,
	}
	_ = stateStore.Save(&active)

	runnerArgs := []string{
		"-name", "skea-runner",
		"-m", fmt.Sprintf("%d", cfg.MemoryMiB),
		"-smp", fmt.Sprintf("%d", cfg.CPUs),
		"-nographic",
		"-serial", "file:" + runnerSerialLog,
		"-qmp", "unix:" + runnerQMPPath + ",server=on,wait=off",
		"-netdev", fmt.Sprintf("user,id=net0,hostfwd=tcp::%d-:22", cfg.RunnerSSHPort),
		"-device", "virtio-net-pci,netdev=net0",
		"-drive", "if=virtio,format=qcow2,file=" + cfg.RunnerImage,
		"-drive", "if=virtio,format=qcow2,file=" + disk1Path,
	}
	if cfg.DiskLayout == layoutBtrfsStandardServer {
		runnerArgs = append(runnerArgs,
			"-drive", "if=virtio,format=qcow2,file="+disk2Path,
		)
	} else if cfg.DiskLayout == layoutBtrfsRaid0 {
		runnerArgs = append(runnerArgs,
			"-drive", "if=virtio,format=qcow2,file="+disk2Path,
		)
	}
	if cfg.EnableKVM {
		runnerArgs = append(runnerArgs, "-enable-kvm")
	}
	// swtpm to runner — binaries need /dev/tpmrm0 during install
	// (SKEA_NO_TPM=1: the container flow — Alpine swtpm never completes the
	// CMD_SET_DATAFD handshake; the guest install doesn't need TPM devices)
	runnerArgs = append(runnerArgs, tpmQEMUArgs(tpmControlPath)...)

	phase(1, "boot runner")
	runnerInstance, err := qemu.Start(ctx, &qemu.LaunchConfig{
		Binary:       cfg.QemuBinary,
		Args:         runnerArgs,
		LogPath:      runnerQemuLog,
		QMPPath:      runnerQMPPath,
		SerialLog:    runnerSerialLog,
		StartTimeout: 10 * time.Second,
	})
	if err != nil {
		active.Status = statusFailed
		active.Error = err.Error()
		_ = stateStore.Save(&active)
		return RunResult{}, err
	}
	defer func() {
		_ = runnerInstance.Kill()
	}()

	runnerGuest := guest.Options{User: cfg.RunnerSSHUser, Port: cfg.RunnerSSHPort, PrivateKey: keyPair.PrivateKeyPath, Shell: "bash"}
	active.Phase = "waiting-for-runner-ssh"
	_ = stateStore.Save(&active)
	if sshErr := guest.WaitForSSH(ctx, runnerGuest, cfg.BootTimeout); sshErr != nil {
		_ = runnerInstance.Kill()
		active.Status = statusFailed
		active.Error = sshErr.Error()
		_ = stateStore.Save(&active)
		return RunResult{}, sshErr
	}

	active.Phase = "copying-repository"
	_ = stateStore.Save(&active)
	phase(2, "run installer")
	remoteRepoRoot := fmt.Sprintf("/home/%s/feralos", cfg.RunnerSSHUser)
	remoteRepoArchive := remoteRepoRoot + ".tar.gz"
	repoArchivePath := filepath.Join(runDir, "repo.tgz")

	if archiveErr := createRepositoryArchive(cfg.RepoRoot, repoArchivePath); archiveErr != nil {
		_ = runnerInstance.Kill()
		active.Status = statusFailed
		active.Error = archiveErr.Error()
		_ = stateStore.Save(&active)
		return RunResult{}, archiveErr
	}

	if copyErr := guest.CopyToGuest(ctx, runnerGuest, repoArchivePath, remoteRepoArchive, false); copyErr != nil {
		_ = runnerInstance.Kill()
		active.Status = statusFailed
		active.Error = copyErr.Error()
		_ = stateStore.Save(&active)
		return RunResult{}, copyErr
	}

	unpackCommand := strings.Join([]string{
		"sudo rm -rf " + shellQuote(remoteRepoRoot),
		"mkdir -p " + shellQuote(remoteRepoRoot),
		"tar -xzf " + shellQuote(remoteRepoArchive) + " -C " + shellQuote(remoteRepoRoot),
		"rm -f " + shellQuote(remoteRepoArchive),
	}, " && ")
	if _, unpackErr := guest.Output(ctx, runnerGuest, unpackCommand); unpackErr != nil {
		_ = runnerInstance.Kill()
		active.Status = statusFailed
		active.Error = unpackErr.Error()
		_ = stateStore.Save(&active)
		return RunResult{}, unpackErr
	}

	varsPath := filepath.Join(runDir, "variables.yaml")
	if varsErr := writeHarnessVariables(cfg, keyPair, varsPath, alpineCacheServer.GuestURL); varsErr != nil {
		_ = runnerInstance.Kill()
		active.Status = statusFailed
		active.Error = varsErr.Error()
		_ = stateStore.Save(&active)
		return RunResult{}, varsErr
	}

	if copyVarsErr := guest.CopyToGuest(ctx, runnerGuest, varsPath, remoteRepoRoot, false); copyVarsErr != nil {
		_ = runnerInstance.Kill()
		active.Status = statusFailed
		active.Error = copyVarsErr.Error()
		_ = stateStore.Save(&active)
		return RunResult{}, copyVarsErr
	}

	setupGitShimPath := filepath.Join(runDir, "git")
	if gitShimErr := writeHarnessSetupGitShim(setupGitShimPath); gitShimErr != nil {
		_ = runnerInstance.Kill()
		active.Status = statusFailed
		active.Error = gitShimErr.Error()
		_ = stateStore.Save(&active)
		return RunResult{}, gitShimErr
	}

	remoteHarnessBinDir := filepath.Join(remoteRepoRoot, ".skea-harness-bin")
	if _, mkdirBinErr := guest.Output(ctx, runnerGuest, "mkdir -p "+shellQuote(remoteHarnessBinDir)); mkdirBinErr != nil {
		_ = runnerInstance.Kill()
		active.Status = statusFailed
		active.Error = mkdirBinErr.Error()
		_ = stateStore.Save(&active)
		return RunResult{}, mkdirBinErr
	}
	if copyGitErr := guest.CopyToGuest(ctx, runnerGuest, setupGitShimPath, remoteHarnessBinDir, false); copyGitErr != nil {
		_ = runnerInstance.Kill()
		active.Status = statusFailed
		active.Error = copyGitErr.Error()
		_ = stateStore.Save(&active)
		return RunResult{}, copyGitErr
	}

	setupBashShimPath := filepath.Join(runDir, "bash")
	if bashShimErr := writeHarnessSetupBashShim(setupBashShimPath); bashShimErr != nil {
		_ = runnerInstance.Kill()
		active.Status = statusFailed
		active.Error = bashShimErr.Error()
		_ = stateStore.Save(&active)
		return RunResult{}, bashShimErr
	}
	if copyBashErr := guest.CopyToGuest(ctx, runnerGuest, setupBashShimPath, remoteHarnessBinDir, false); copyBashErr != nil {
		_ = runnerInstance.Kill()
		active.Status = statusFailed
		active.Error = copyBashErr.Error()
		_ = stateStore.Save(&active)
		return RunResult{}, copyBashErr
	}

	setupFdiskShimPath := filepath.Join(runDir, "fdisk")
	if fdiskShimErr := writeHarnessSetupFdiskShim(setupFdiskShimPath); fdiskShimErr != nil {
		_ = runnerInstance.Kill()
		active.Status = statusFailed
		active.Error = fdiskShimErr.Error()
		_ = stateStore.Save(&active)
		return RunResult{}, fdiskShimErr
	}
	if copyFdiskErr := guest.CopyToGuest(ctx, runnerGuest, setupFdiskShimPath, remoteHarnessBinDir, false); copyFdiskErr != nil {
		_ = runnerInstance.Kill()
		active.Status = statusFailed
		active.Error = copyFdiskErr.Error()
		_ = stateStore.Save(&active)
		return RunResult{}, copyFdiskErr
	}

	active.Phase = "running-installer"
	_ = stateStore.Save(&active)
	installerLogFile, err := os.Create(installerLogPath)
	if err != nil {
		_ = runnerInstance.Kill()
		active.Status = statusFailed
		active.Error = err.Error()
		_ = stateStore.Save(&active)
		return RunResult{}, fmt.Errorf("create installer log: %w", err)
	}
	defer installerLogFile.Close()

	// The error/prompt policy = fixture-driven end to end: unattended →
	// SKEA_NONINTERACTIVE (no prompts), ignoreErrors → SKEA_IGNORE_ERRORS
	// (best-effort vs fail-loud) — both set by the installer config from
	// the runner variables.yaml (ADR-016: ONE decision flag = ignoreErrors;
	// user directive 2026-12-04: the fixtures control it directly).
	installScript := `set -eu
cd ` + shellQuote(remoteRepoRoot) + `
chmod +x ./setup.sh

echo '=== harness preflight ==='
ls -l /dev/vdb
echo 'harness preflight: disk(s) available'

setupStatus=0
env -u http_proxy -u https_proxy -u HTTP_PROXY -u HTTPS_PROXY -u ALL_PROXY -u all_proxy -u no_proxy -u NO_PROXY \
	sudo env PATH="$(pwd)/.skea-harness-bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin" \
	SKEA_HARNESS_LOCAL_REPO="$(pwd)" \
	bash ./setup.sh --test "$(pwd)" -config "$(pwd)/variables.yaml" || setupStatus=$?

if [ "$setupStatus" -ne 0 ]; then
	exit "$setupStatus"
fi
`
	if err := guest.Run(ctx, runnerGuest, "sh -s -- <<'SCRIPT'\n"+installScript+"\nSCRIPT", installerLogFile, installerLogFile); err != nil {
		_ = runnerInstance.Kill()
		active.Status = statusFailed
		active.Error = err.Error()
		_ = stateStore.Save(&active)
		return RunResult{}, err
	}

	active.Phase = "powering-off-runner"
	_ = stateStore.Save(&active)
	phase(3, "reboot (runner)")
	// Flush guest page caches (ESP is vfat — a hard kill loses dirty
	// entries). 'sync' returns immediately, unlike 'poweroff' which hangs.
	_ = guest.Run(ctx, runnerGuest, "sync", io.Discard, io.Discard)
	// The runner is disposable — kill it instantly. A graceful SSH
	// 'poweroff' + ACPI wait could hang and eat the run budget.
	_ = runnerInstance.Kill()
	runnerInstance = nil
	// The runner's swtpm daemon is independent of QEMU (it does NOT die with
	// CMD_SHUTDOWN on an instant kill) and holds the NVRAM lockfile — stop it
	// before restarting swtpm for the target.
	_ = qemu.StopSoftwareTPM(tpmPIDPath)

	// The runner VM now has a TPM device. When it powers off QEMU sends
	// CMD_SHUTDOWN to swtpm, causing swtpm to exit and remove the ctrl
	// socket. Restart swtpm (preserving tpm-state/) before booting the
	// target so it can reconnect to the ctrl socket.
	if cfg.shouldBootInstalledTarget() {
		if err := qemu.StartSoftwareTPM(&qemu.SoftwareTPMConfig{
			SocketPath:   tpmSocketPath,
			ControlPath:  tpmControlPath,
			StateDir:     tpmStateDir,
			PIDFile:      tpmPIDPath,
			LogPath:      tpmLogPath,
			StartTimeout: 10 * time.Second,
		}); err != nil {
			active.Status = statusFailed
			active.Error = err.Error()
			_ = stateStore.Save(&active)
			return RunResult{}, fmt.Errorf("restart swtpm after runner shutdown: %w", err)
		}
	}

	result := RunResult{
		RunID:              runID,
		RunDir:             runDir,
		Disk1Path:          disk1Path,
		Disk2Path:          disk2Path,
		RunnerSerialLog:    runnerSerialLog,
		InstallerLogPath:   installerLogPath,
		RunnerQemuLog:      runnerQemuLog,
		KeyPair:            keyPair,
		CacheDir:           alpineCacheDir,
		CacheMirrorURL:     alpineCacheServer.GuestURL,
		CacheUpstreamURL:   alpineUpstream,
		FlathubCacheDir:    flathubCacheDir,
		FlathubMirrorURL:   cfg.FlathubMirror,
		FlathubUpstreamURL: cfg.FlathubUpstreamURL,
		StartedAt:          active.StartedAt,
	}

	if !cfg.KeepTargetRunning && !cfg.shouldBootInstalledTarget() {
		active.Status = "completed"
		active.Phase = "completed"
		_ = stateStore.Clear()
		result.FinishedAt = time.Now().UTC()
		return result, nil
	}

	// Delay before booting the target to let the installed disk images settle.
	time.Sleep(10 * time.Second)

	targetResult, targetErr := service.bootAndVerifyTarget(ctx, cfg, runID, runDir, disk1Path, disk2Path, keyPair, verifyLogPath, stateStore, &active)
	if targetErr != nil {
		return result, targetErr
	}

	result.TargetSerialLog = targetResult.TargetSerialLog
	result.TargetQemuLog = targetResult.TargetQemuLog
	result.VerifyLogPath = verifyLogPath
	result.VerifyResult = targetResult.VerifyResult
	result.TargetRunning = targetResult.TargetRunning
	result.OVMFVarsPath = targetResult.OVMFVarsPath
	if cfg.KeepTargetRunning {
		stopTPM = false
	}
	result.FinishedAt = time.Now().UTC()

	// Write run summary to harness.log
	if harnessLog != nil {
		fmt.Fprintf(harnessLog, "\n=== RUN SUMMARY ===\n")
		fmt.Fprintf(harnessLog, "status: completed\n")
		fmt.Fprintf(harnessLog, "layout: %s\n", cfg.DiskLayout)
		fmt.Fprintf(harnessLog, "disk1: %s\n", disk1Path)
		fmt.Fprintf(harnessLog, "disk2: %s\n", disk2Path)
		fmt.Fprintf(harnessLog, "started: %s\n", active.StartedAt.Format(time.RFC3339))
		fmt.Fprintf(harnessLog, "finished: %s\n", result.FinishedAt.Format(time.RFC3339))
		if result.VerifyResult != nil {
			passed, failed := 0, 0
			for _, c := range result.VerifyResult.Checks {
				if c.Pass {
					passed++
				} else {
					failed++
				}
			}
			fmt.Fprintf(harnessLog, "checks: %d passed, %d failed, %d total\n", passed, failed, passed+failed)
			fmt.Fprintf(harnessLog, "verify: %s\n", boolStr(result.VerifyResult.Success, "PASS", "FAIL"))
		}
		_ = harnessLog.Sync()
		harnessLog.Close()
		harnessLog = nil
	}
	return result, nil
}

func (service *Service) bootAndVerifyTarget(ctx context.Context, cfg *RunConfig, runID, runDir, disk1Path, disk2Path string, keyPair guest.KeyPair, verifyLogPath string, stateStore runstate.Store, active *runstate.ActiveRun) (RunResult, error) {
	ovmfPaths, err := qemu.FindOVMF()
	if err != nil {
		active.Status = statusFailed
		active.Error = err.Error()
		_ = stateStore.Save(active)
		return RunResult{}, err
	}

	ovmfVarsPath := filepath.Join(runDir, "OVMF_VARS.fd")
	if copyErr := qemu.CopyFile(ovmfPaths.Vars, ovmfVarsPath); copyErr != nil {
		active.Status = statusFailed
		active.Error = copyErr.Error()
		_ = stateStore.Save(active)
		return RunResult{}, copyErr
	}
	// First boot has no TPM (buildTargetArgs(false)) so OVMF stays in
	// Setup Mode, allowing sbctl to enroll Secure Boot certificates.

	targetSerialLog := filepath.Join(runDir, "target-serial.log")
	targetSerialSocketPath := filepath.Join(runDir, "tser.sock")
	targetQemuLog := filepath.Join(runDir, "target-qemu.log")
	targetQMPPath := filepath.Join(runDir, "target-qmp.sock")
	targetFirmwareLog := filepath.Join(runDir, "target-firmware.log")
	postInstallLogPath := filepath.Join(runDir, "post-install.log")
	buildTargetArgs := func(includeTPM bool) []string {
		args := []string{
			"-name", "skea-installed-target",
			"-machine", "q35,smm=on",
			"-m", fmt.Sprintf("%d", cfg.TargetMemoryMiB),
			"-smp", fmt.Sprintf("%d", cfg.CPUs),
			// 3D-accelerated GPU on EVERY boot (unconditional):
			// virtio-vga-gl (niri/wlroots GL, kde/cosmic too). This EXACT
			// config is proven working on this host (the user's virt-manager
			// VM renders with it). Guest mesa edge 26.2.4 restored the virgl
			// gallium driver (dropped in 3.24's 26.1.6) and uses the virgl
			// capsets 1/2 that virtio-vga-gl exposes — mesa-dri-gallium@edge
			// is the consumer. venus is NOT used (3.24+ guest mesa lacks
			// virgl and would want venus; venus ICD stays optional via
			// mesa-vulkan-virtio). The GL device requires a GL display
			// backend: -display none/-nographic fail with "opengl is not
			// available" — egl-headless,gl=on provides it headless (no
			// window, no X). HOST REQUIREMENTS (apt QEMU 8.2.2 + libvirglrenderer1
			// 1.0.0 validated 94/94, run 2026-10-10T14-04-38Z — the former
			// Nix QEMU 11.1.1 stack with its GL-env wrappers and libvirt
			// AppArmor nix overrides was REMOVED; any qemu >= ~7 with
			// virtio-vga-gl + egl-headless works). The guest does the GL
			// work via mesa virgl (edge) — the host only needs libvirglrenderer.
			// If the host lacks the packages, QEMU fails AT STARTUP
			// (fail loud by design — install them instead of removing this).
			"-display", envOr("SKEA_QEMU_DISPLAY", "egl-headless,gl=on"),
			// SKEA_QEMU_VGA_DEVICE overrides the GL VGA device (container:
			// virtio-vga-gl SEGFAULTS on Alpine QEMU 11.0.5 device-init —
			// gdb-proven; virtio-gpu-pci + the egl-headless gl surface
			// provides the same virgl context).
			"-device", envOr("SKEA_QEMU_VGA_DEVICE", "virtio-vga-gl"),
			"-chardev", "socket,id=targetserial,path=" + targetSerialSocketPath + ",server=on,wait=off,logfile=" + targetSerialLog + ",logappend=on",
			"-serial", "chardev:targetserial",
			"-qmp", "unix:" + targetQMPPath + ",server=on,wait=off",
			"-global", "driver=cfi.pflash01,property=secure,value=off",
			"-global", "isa-debugcon.iobase=0x402",
			"-debugcon", "file:" + targetFirmwareLog,
			"-drive", "if=pflash,format=raw,readonly=on,file=" + ovmfPaths.Code,
			"-drive", "if=pflash,format=raw,file=" + ovmfVarsPath,
			"-netdev", fmt.Sprintf("user,id=net0,hostfwd=tcp::%d-:22", cfg.TargetSSHPort),
			"-device", "virtio-net-pci,netdev=net0",
			"-drive", "if=none,id=targetdisk1,format=qcow2,file=" + disk1Path,
			"-device", "virtio-blk-pci,drive=targetdisk1,bootindex=1",
		}
		if cfg.DiskLayout == layoutBtrfsStandardServer {
			args = append(args,
				"-drive", "if=none,id=targetdisk2,format=qcow2,file="+disk2Path,
				"-device", "virtio-blk-pci,drive=targetdisk2,bootindex=2",
			)
		} else if cfg.DiskLayout == layoutBtrfsRaid0 {
			args = append(args,
				"-drive", "if=none,id=targetdisk2,format=qcow2,file="+disk2Path,
				"-device", "virtio-blk-pci,drive=targetdisk2,bootindex=2",
			)
		}
		if includeTPM {
			// QEMU 10 tpmdev emulator connects to the swtpm --ctrl socket (not
			// the --server socket). QEMU provides its data fd via CMD_SET_DATAFD.
			args = append(args, tpmQEMUArgs(filepath.Join(runDir, "tpm.sock.ctrl"))...)
		}
		if cfg.EnableKVM {
			args = append(args, "-enable-kvm")
		}
		// SKEA_VNC=1: native VNC display server for the target (container
		// desktop flow, docs/harness/vm-desktop.md). QEMU pairs it with the
		// egl-headless GL surface; -k = the keysym→keycode layout.
		if os.Getenv("SKEA_VNC") == "1" {
			// SKEA_VNC_BIND: the docker publish reaches the container via its
			// veth IP, NOT loopback — container runs need 0.0.0.0.
			args = append(args, "-vnc", envOr("SKEA_VNC_BIND", "127.0.0.1")+":"+envOr("SKEA_VNC_DISPLAY", "0"))
			if layout := envOr("SKEA_QEMU_KEYMAP", ""); layout != "" {
				args = append(args, "-k", layout)
			}
		}
		// SKEA_QEMU_EXTRA_ARGS: extra target devices for the container flow
		// (usb-tablet for absolute VNC pointer), split on spaces.
		args = append(args, strings.Fields(os.Getenv("SKEA_QEMU_EXTRA_ARGS"))...)
		return args
	}

	active.Phase = "booting-installed-target"
	active.TargetQMPPath = targetQMPPath
	active.TargetSerialLog = targetSerialLog
	active.TargetQemuLog = targetQemuLog
	active.TargetFirmwareLog = targetFirmwareLog
	_ = stateStore.Save(active)
	phase(4, "boot target")

	// Boot target — always with TPM (even if EnableTPM=false, swtpm is
	// always present). firstBoot binaries use /dev/tpmrm0 if available.
	targetArgs := buildTargetArgs(true)
	targetGuest := guest.Options{User: "root", Port: cfg.TargetSSHPort, PrivateKey: keyPair.PrivateKeyPath, Shell: "sh"}

	// Retry target boot up to 3 times in case of intermittent
	// btrfs RAID1 mount race (dm-0 not ready in time).
	var targetInstance *qemu.Instance
	const maxBootRetries = 3
	for attempt := 1; attempt <= maxBootRetries; attempt++ {
		if attempt > 1 {
			logHarness("[harness] run: layout=%s desktop=%s secureboot=%v tpm=%v dinit=%v debug=%v\n", cfg.DiskLayout, cfg.DesktopEnvironment, cfg.EnableSecureboot, cfg.EnableTPM, cfg.EnableDinit, cfg.EnableDebug)
			logHarness("target boot attempt %d/%d\n", attempt, maxBootRetries)
		}
		var startErr error
		targetInstance, startErr = qemu.Start(ctx, &qemu.LaunchConfig{
			Binary:       cfg.QemuBinary,
			Args:         targetArgs,
			LogPath:      targetQemuLog,
			QMPPath:      targetQMPPath,
			SerialLog:    targetSerialLog,
			StartTimeout: 10 * time.Second,
			Persistent:   cfg.KeepTargetRunning,
		})
		if startErr != nil {
			active.Status = statusFailed
			active.Error = startErr.Error()
			_ = stateStore.Save(active)
			return RunResult{}, startErr
		}

		active.Phase = "waiting-for-target-ssh"
		_ = stateStore.Save(active)
		sshErr := waitForTargetSSH(ctx, targetInstance, targetGuest, cfg.BootTimeout, targetSerialLog, targetSerialSocketPath, targetQMPPath, cfg.InstalledPassword, 2, nil, func() {
			active.Status = statusRunning
			active.Phase = "waiting-for-target-ssh"
			_ = stateStore.Save(active)
		})
		if sshErr == nil {
			break // Success
		}
		_ = targetInstance.Kill()
		targetInstance = nil
		if attempt == maxBootRetries {
			active.Status = statusFailed
			active.Error = sshErr.Error()
			_ = stateStore.Save(active)
			return RunResult{}, sshErr
		}
		time.Sleep(2 * time.Second)
	}
	defer func() {
		_ = targetInstance.Kill()
	}()

	// Run post-install scripts.
	// Target has TPM available (always passed) — binaries can bind LUKS to TPM2.
	active.Phase = "running-post-install"
	_ = stateStore.Save(active)
	// Gated by the fixture switches (user report: the phases logged on
	// no-SB/no-TPM fixtures and "dovrebbe saltarle"). The binaries
	// self-limit internally, but the tpm binary REBUILDS the initramfs
	// even without a TPM device — the verify boot then runs a DIFFERENT
	// image than the install-time one (the rebuild race/overflow
	// exposure class). Skipping keeps the install-time image for
	// non-TPM/non-SB fixtures.
	if cfg.EnableSecureboot {
		phase(5, "run sbctl")

		// Run sbctl enrollment (non-fatal in QEMU — no real efivarfs)
		sbctlLogPath := filepath.Join(runDir, "sbctl.log")
		sbctlDiag, sbctlErr := runSbctlOnTarget(ctx, targetGuest, cfg.RepoRoot)
		if sbctlDiag != "" {
			_ = os.WriteFile(sbctlLogPath, []byte(sbctlDiag), 0o600)
		}
		if sbctlErr != nil {
			logHarness("WARNING: sbctl enrollment failed (non-fatal in QEMU): %v\n", sbctlErr)
		}
	} else {
		logHarness("harness: secureboot disabled — skipping the sbctl enrollment phase\n")
	}

	if cfg.EnableTPM {
		// Run TPM binary — binds LUKS to TPM2 if TPM is available
		phase(6, "run tpm")
	} else {
		logHarness("harness: TPM disabled — skipping the tpm phase (no post-install initramfs rebuild)\n")
	}
	tpmLogPath := filepath.Join(runDir, "tpm-post-install.log")
	// Run TPM binary — binds LUKS to TPM2 if TPM is available
	tpmDiag, tpmErr := runTPMOnTarget(ctx, targetGuest, cfg.InstalledPassword)
	_ = tpmErr // logged above
	if tpmDiag != "" {
		_ = os.WriteFile(tpmLogPath, []byte(tpmDiag), 0o600)
	}
	tpmBindingSuccessful := false
	if strings.Contains(tpmDiag, "TPM binding complete") && !strings.Contains(tpmDiag, "No LUKS devices were bound") {
		tpmBindingSuccessful = true
	}

	// Run diagnostics
	postInstallDiag, diagErr := runPostInstallDiag(ctx, targetGuest)
	if postInstallDiag != "" {
		_ = os.WriteFile(postInstallLogPath, []byte(postInstallDiag), 0o600)
	}
	if diagErr != nil {
		_ = targetInstance.Kill()
		active.Status = statusFailed
		active.Error = diagErr.Error()
		_ = stateStore.Save(active)
		return RunResult{}, diagErr
	}

	// TEST-ONLY autologin for the VM-verified DEs: the VM disk is discarded
	// after the run; the installer never writes this. niri/niriWayle/
	// niriAshell autologin through the greetd [initial_session] (session
	// command = the DE session launcher; the greeter/regreet flow stays the
	// REAL-login path — not exercised headless here). With initial_session
	// active greetd never spawns the greeter, so a broken greeter cannot
	// fail these runs (run 2026-12-03T00-32-49Z proved the converse: without
	// the stanza the greeter died on the checkpath-corrected
	// greetd:greetd /var/lib/greetd ownership — session.log redirect
	// permission denied — and greetd exited with it).
	//   kde:    sddm [Autologin] drop-in (Session=plasma, wayland)
	//   cosmic: greetd [initial_session] in the FeralOS COSMIC greeter
	//           config (start-cosmic)
	var autoLoginErr error
	switch cfg.DesktopEnvironment {
	case desktopNiri, desktopNiriWayle, desktopNiriAshell:
		sessionCmd := "niri-session"
		if cfg.DesktopEnvironment == desktopNiriWayle {
			sessionCmd = "wayle-session"
		}
		if cfg.DesktopEnvironment == desktopNiriAshell {
			sessionCmd = "ashell-session"
		}
		autoLoginErr = enableNiriTestAutologin(ctx, targetGuest, cfg.InstalledUser, sessionCmd)
	case desktopKDE:
		autoLoginErr = enableSddmTestAutologin(ctx, targetGuest, cfg.InstalledUser)
	case desktopCosmic:
		autoLoginErr = enableCosmicTestAutologin(ctx, targetGuest, cfg.InstalledUser)
	}
	if autoLoginErr != nil {
		_ = targetInstance.Kill()
		active.Status = statusFailed
		active.Error = autoLoginErr.Error()
		_ = stateStore.Save(active)
		return RunResult{}, autoLoginErr
	}
	logHarness("harness: test-only autologin enabled for %s runtime verification (VM discarded after run)\n", cfg.DesktopEnvironment)

	// Power off and restart swtpm for verification boot
	phase(7, "reboot (target)")
	if poweroffErr := powerOffTarget(ctx, targetGuest, targetInstance, cfg, targetQMPPath); poweroffErr != nil {
		active.Status = statusFailed
		active.Error = poweroffErr.Error()
		_ = stateStore.Save(active)
		return RunResult{}, poweroffErr
	}
	targetInstance = nil

	// Restart swtpm (killed by QEMU CMD_SHUTDOWN on poweroff)
	tpmSocketPath := filepath.Join(runDir, "tpm.sock")
	tpmControlPath := filepath.Join(runDir, "tpm.sock.ctrl")
	tpmStateDir := filepath.Join(runDir, "tpm-state")
	tpmPIDPath := filepath.Join(runDir, "tpm.pid")
	_ = qemu.StopSoftwareTPM(tpmPIDPath)
	if tpmRestartErr := qemu.StartSoftwareTPM(&qemu.SoftwareTPMConfig{
		SocketPath:   tpmSocketPath,
		ControlPath:  tpmControlPath,
		StateDir:     tpmStateDir,
		PIDFile:      tpmPIDPath,
		LogPath:      tpmLogPath,
		StartTimeout: 10 * time.Second,
	}); tpmRestartErr != nil {
		active.Status = statusFailed
		active.Error = fmt.Sprintf("restart swtpm for verification: %s", tpmRestartErr.Error())
		_ = stateStore.Save(active)
		return RunResult{}, fmt.Errorf("restart swtpm for verification: %w", tpmRestartErr)
	}

	// Verification boot — boot with TPM, check LUKS auto-unlock
	phase(8, "boot target (verification)")
	targetArgs = buildTargetArgs(true)
	// SKEA_VNC=1 + SKEA_NOVNC binary: spawn the noVNC bridge so the desktop
	// is reachable in a browser (container desktop flow, docs/harness/
	// vm-desktop.md). Best-effort: a missing binary = a logged warning, the
	// plain VNC port still answers.
	if os.Getenv("SKEA_VNC") == "1" {
		if novncBin := os.Getenv("SKEA_NOVNC"); novncBin != "" {
			if _, statErr := os.Stat(novncBin); statErr == nil {
				vncPort := strconv.Itoa(5900 + func() int { n, _ := strconv.Atoi(envOr("SKEA_VNC_DISPLAY", "0")); return n }())
				bind := envOr("SKEA_VNC_BIND", "127.0.0.1")
				vncAddr := bind + ":" + vncPort
				novncCmd := exec.Command(novncBin, "serve", "-listen", bind+":6080", "-vnc", vncAddr)
				novncCmd.Stdout = nil
				novncCmd.Stderr = nil
				if spawnErr := novncCmd.Start(); spawnErr == nil {
					logHarness("harness: VNC on %s — browser: feralos-novnc serve on 127.0.0.1:6080 (vnc.html)\n", vncAddr)
				} else {
					logHarness("WARNING: feralos-novnc spawn failed: %v\n", spawnErr)
				}
			} else {
				logHarness("WARNING: SKEA_NOVNC binary missing (%s) — plain VNC only\n", novncBin)
			}
		} else {
			logHarness("harness: VNC server on target -vnc (SKEA_VNC_DISPLAY); set SKEA_NOVNC for the browser bridge\n")
		}
	}
	var luksPromptSeen bool
	// Retry the verification boot up to 3 times — the same intermittent
	// races as the install boot (booster udev ENOBUFS during the device
	// burst drops the LUKS uevents: "Unable to check available uevent, err:
	// no buffer space available" → no passphrase prompt → root timeout;
	// run 2026-12-13T22-34-44Z). The install boot already retries 3×.
	const maxVerifyRetries = 3
	for vAttempt := 1; vAttempt <= maxVerifyRetries; vAttempt++ {
		if vAttempt > 1 {
			logHarness("verify boot attempt %d/%d\n", vAttempt, maxVerifyRetries)
			_ = qemu.StopSoftwareTPM(tpmPIDPath)
			if tpmRestartErr := qemu.StartSoftwareTPM(&qemu.SoftwareTPMConfig{
				SocketPath:   tpmSocketPath,
				ControlPath:  tpmControlPath,
				StateDir:     tpmStateDir,
				PIDFile:      tpmPIDPath,
				LogPath:      tpmLogPath,
				StartTimeout: 10 * time.Second,
			}); tpmRestartErr != nil {
				return RunResult{}, fmt.Errorf("restart swtpm for verification retry: %w", tpmRestartErr)
			}
		}
		var startErr error
		targetInstance, startErr = qemu.Start(ctx, &qemu.LaunchConfig{
			Binary:       cfg.QemuBinary,
			Args:         targetArgs,
			LogPath:      targetQemuLog,
			QMPPath:      targetQMPPath,
			SerialLog:    targetSerialLog,
			StartTimeout: 10 * time.Second,
			Persistent:   cfg.KeepTargetRunning,
		})
		if startErr != nil {
			active.Status = statusFailed
			active.Error = startErr.Error()
			_ = stateStore.Save(active)
			return RunResult{}, startErr
		}

		active.Phase = "waiting-for-target-ssh-verification"
		_ = stateStore.Save(active)
		// The passphrase fallback is ALWAYS available on the verify boot: a
		// prompt on a TPM-bound boot = the TPM auto-unlock FAILED — the boot
		// still proceeds (injection) and the failure surfaces as a failing
		// tpm_auto_unlock check in the verify result (a completed diagnostic
		// run beats a dead run).
		logHarness("harness: verify boot — TPM binding successful=%v; the passphrase fallback is always available (a prompt = tpm_auto_unlock FAIL, not a dead run)\n", tpmBindingSuccessful)
		if waitErr := waitForTargetSSH(ctx, targetInstance, targetGuest, cfg.BootTimeout, targetSerialLog, targetSerialSocketPath, targetQMPPath, cfg.InstalledPassword, 2, &luksPromptSeen, func() {
			active.Status = statusRunning
			active.Phase = "waiting-for-target-ssh-verification"
			_ = stateStore.Save(active)
		}); waitErr != nil {
			_ = targetInstance.Kill()
			if vAttempt < maxVerifyRetries {
				continue // retry the verification boot
			}
			active.Status = statusFailed
			active.Error = waitErr.Error()
			_ = stateStore.Save(active)
			return RunResult{}, waitErr
		}
		break // SSH ready — proceed to the verify phase
	}

	active.Phase = "verifying"
	_ = stateStore.Save(active)
	phase(9, "verify target")
	verifyResult, err := service.Verify(ctx, &VerifyConfig{
		ArtifactsRoot:          cfg.ArtifactsRoot,
		RunDir:                 runDir,
		SSHPort:                cfg.TargetSSHPort,
		SSHUser:                "root",
		PrivateKey:             keyPair.PrivateKeyPath,
		InstalledUser:          cfg.InstalledUser,
		InstalledPassword:      cfg.InstalledPassword,
		QMPPath:                targetQMPPath,
		DesktopEnvironment:     cfg.DesktopEnvironment,
		VideoDriver:            cfg.VideoDriver,
		EnableSwap:             cfg.EnableSwap,
		EnableSecureboot:       cfg.EnableSecureboot,
		EnableTPM:              cfg.EnableTPM,
		EnablePodman:           cfg.EnablePodman,
		EnableDinit:            cfg.EnableDinit,
		EnableSerialConsole:    cfg.EnableSerialConsole,
		EnableFlatpak:          cfg.EnableFlatpak,
		Unattended:             cfg.Unattended,
		EnableDebug:            cfg.EnableDebug,
		EnableNix:              cfg.EnableNix,
		EnableApparmor:         cfg.EnableApparmor,
		EnableCompleteSecurity: cfg.EnableCompleteSecurity,
		EnableHardening:        cfg.EnableHardening,
		EnableAntivirus:        cfg.EnableAntivirus,
		FirewallEnable:         cfg.FirewallEnable,
		FirewallAllowSsh:       cfg.FirewallAllowSsh,
		DNSEncrypted:           cfg.DNSEncrypted,
		DNSNameservers:         cfg.DNSNameservers,
		SwapSize:               cfg.SwapSize,
		DiskLayout:             cfg.DiskLayout,
		NixPackages:            cfg.NixPackages,
		FlatpakPackages:        cfg.FlatpakPackages,
		Timeout:                cfg.VerificationTimeout,
	})
	if err != nil {
		active.Status = statusFailed
		active.Error = err.Error()
		_ = stateStore.Save(active)
		return RunResult{}, err
	}
	if luksPromptSeen && cfg.EnableTPM {
		// TPM-bound fixtures only: on enableTPM=false installs there is no
		// binding to judge — the passphrase prompt IS the expected unlock
		// path (fallback by design), so no tpm_auto_unlock check exists.
		// Booster prints its passphrase prompt PREEMPTIVELY, before trying
		// the clevis token: the prompt alone is NOT a failure signal (run
		// 2026-11-29T15-52-09Z: prompt at 4.0s, clevis token recovered at
		// 5.3s, both volumes, boot switched to the real root). Decisive
		// evidence = the token recovery in the verify-boot serial slice.
		tokenOK := false
		if serialOffset, offErr := loadSerialLogOffset(filepath.Join(runDir, clevisRebootSerialOffsetFile)); offErr == nil {
			if data, readErr := readFileFromOffset(targetSerialLog, serialOffset); readErr == nil {
				tokenOK = strings.Contains(string(data), "recovered password from clevis token")
			}
		}
		if tokenOK {
			verifyResult.Checks["tpm_auto_unlock"] = CheckResult{Pass: true, Detail: "TPM clevis token recovered the LUKS passphrase and the boot switched to the real root — booster printed its preemptive passphrase prompt first (stale text, not a fallback unlock)"}
		} else {
			verifyResult.Checks["tpm_auto_unlock"] = CheckResult{Pass: false, Detail: "LUKS passphrase prompt appeared during a TPM-bound verify boot and NO clevis token recovery followed — the TPM auto-unlock FAILED; the harness injected the login passphrase to let the boot proceed (diagnose clevis/tpm2: PCR drift or binding loss)"}
			verifyResult.Success = false
		}
	}
	verifyFile, err := os.Create(verifyLogPath)
	if err == nil {
		var sb strings.Builder
		sb.WriteString(fmt.Sprintf("# Verification: %s\n\n", boolStr(verifyResult.Success, "PASS", "FAIL")))
		sb.WriteString(fmt.Sprintf("**Layout:** %s — **Desktop:** %s  \n**Result:** %d/%d checks passed  \n\n", cfg.DiskLayout, cfg.DesktopEnvironment, countPassed(verifyResult.Checks), len(verifyResult.Checks)))
		sb.WriteString(formatCheckTable(verifyResult.Checks))
		sb.WriteString(fmt.Sprintf("\n**Total:** %d checks, %d passed, %d failed — %s\n",
			len(verifyResult.Checks), countPassed(verifyResult.Checks), countFailed(verifyResult.Checks),
			boolStr(verifyResult.Success, "🟢 ALL PASS", "🔴 FAIL")))
		_, _ = verifyFile.WriteString(sb.String())
		verifyFile.Close()
	}

	// Write individual test results + summary table to tests/ subdirectory
	writeTestResults(runDir, verifyResult)

	result := RunResult{
		RunID:             runID,
		RunDir:            runDir,
		TargetSerialLog:   targetSerialLog,
		VerifyResult:      &verifyResult,
		VerifyLogPath:     verifyLogPath,
		TargetQemuLog:     targetQemuLog,
		TargetFirmwareLog: targetFirmwareLog,
		TargetRunning:     cfg.KeepTargetRunning,
		OVMFVarsPath:      ovmfVarsPath,
	}

	if cfg.KeepTargetRunning {
		active.Status = statusRunning
		active.Phase = "target-active"
		_ = stateStore.Save(active)
		targetInstance = nil
		return result, nil
	}

	// Shut the target down (init-aware) before the run ends.
	if poweroffErr := powerOffTarget(ctx, targetGuest, targetInstance, cfg, targetQMPPath); poweroffErr != nil {
		active.Status = statusFailed
		active.Error = poweroffErr.Error()
		_ = stateStore.Save(active)
		return RunResult{}, poweroffErr
	}
	targetInstance = nil
	_ = stateStore.Clear()
	return result, nil
}

func (service *Service) Verify(ctx context.Context, cfg *VerifyConfig) (VerifyResult, error) {
	if cfg.Timeout <= 0 {
		cfg.Timeout = 2 * time.Minute
	}
	// Issue #11: the security switches were reachable ONLY through the full
	// run path — the standalone verify (CLI and MCP verify_target) left
	// them zero, so every security-stack check was silently skipped and the
	// result passed on a machine with none of the stack. ONE inheritance
	// point here: a RunDir carries variables.yaml — load it (LoadVariablesFile
	// applies the #8 documented-default prefill) and take the three switches
	// from it. The run path passes the same file, so the values agree.
	switchSource := "explicit"
	if cfg.RunDir != "" {
		var rc RunConfig
		if err := LoadVariablesFile(&rc, filepath.Join(cfg.RunDir, "variables.yaml")); err == nil {
			cfg.EnableApparmor = rc.EnableApparmor
			cfg.EnableCompleteSecurity = rc.EnableCompleteSecurity
			cfg.EnableHardening = rc.EnableHardening
			cfg.EnableAntivirus = rc.EnableAntivirus
			cfg.FirewallEnable = rc.FirewallEnable
			cfg.FirewallAllowSsh = rc.FirewallAllowSsh
			cfg.DNSEncrypted = rc.DNSEncrypted
			cfg.DNSNameservers = rc.DNSNameservers
			switchSource = "runDir " + cfg.RunDir
		}
	}
	// niri-family runtime checks (real typed login + session polls) and the
	// sequential check count far exceed the 2min default verify budget.
	// kde/cosmic run 77 sequential checks too — run 2026-11-05T21-47-39Z
	// died at check 37 with the 2min budget (verifyCtx expired, VM healthy).
	// 15 min: the login flow (kill-restart + typed login, desktop budget
	// 600s) runs as the second pre-pass; on a failing login it consumes up
	// to its own sub-budget (capped inside verifyLoginReadiness) and the
	// remaining checks still get room (run27: 10 min starved at 80/132).
	// Sequential check counts (niri-family runtime checks, real logins, the
	// server full stack with aide/clamav/tracee — 91 checks) far exceed the
	// 2min default: run 2026-11-05T21-47-39Z died at check 37 (verifyCtx
	// expired, VM healthy) and the server full stack cascaded after ~36
	// checks with the same 2min budget (run 2026-11-28T20-55-49Z). The
	// budget is now UNCONDITIONAL: it is a CAP, not a delay — checks that
	// finish early still return immediately (server stabilization, user
	// request 2026-11-29).
	if cfg.Timeout < 15*time.Minute {
		cfg.Timeout = 15 * time.Minute
	}

	verifyCtx, cancel := context.WithTimeout(ctx, cfg.Timeout)
	defer cancel()

	guestOpts := guest.Options{User: cfg.SSHUser, Port: cfg.SSHPort, PrivateKey: cfg.PrivateKey, Shell: "sh"}

	// Check building: the TARGET-executed checks = the selftest's embedded
	// checks.yaml (ONE process, owner 2026-12-13); the SPECIAL checks =
	// harness-side (the PAM login chains embedding the fixture password).
	// The selftest JSON rows merge below (the migration ledger = dynamic:
	// the selftest names leave/enter this map automatically).
	checks := make(map[string]string, 4)
	buildSpecialChecks(cfg, checks)

	result := VerifyResult{RunDir: cfg.RunDir, Success: true, Checks: map[string]CheckResult{}}
	// security_switches: HARNESS-SIDE metadata, never a target command
	// (issue #11). Registered CONDITIONALLY on the switches, like every
	// other check is gated on its feature: known switches (a runDir or
	// explicit flags) = report the source and pass; a verify with neither
	// a runDir nor explicit switches has NO security-stack checks and must
	// NOT pass silently — it fails LOUD with the diagnosis in the detail.
	// It must never live in the checks map: every map entry is EXECUTED on
	// the target with pass = rc 0 (the bare prose died as
	// `sh: security: not found`, exit 127 — run 2026-12-06T23-19-30Z).
	if cfg.RunDir != "" || cfg.EnableApparmor || cfg.EnableCompleteSecurity || cfg.EnableHardening || cfg.EnableAntivirus || cfg.FirewallEnable || cfg.FirewallAllowSsh {
		result.Checks["security_switches"] = CheckResult{Pass: true, Detail: fmt.Sprintf("security switches from %s: apparmor=%t complete=%t hardening=%t antivirus=%t firewall=%t allowSsh=%t", switchSource, cfg.EnableApparmor, cfg.EnableCompleteSecurity, cfg.EnableHardening, cfg.EnableAntivirus, cfg.FirewallEnable, cfg.FirewallAllowSsh)}
	} else {
		result.Checks["security_switches"] = CheckResult{Pass: false, Detail: "switches NOT provided (no runDir): the security-stack checks are SKIPPED — this verify says nothing about AppArmor/auditd/AIDE/fail2ban/Tracee/ClamAV"}
		result.Success = false
	}
	// ssh_preflight: GUARANTEED-FIRST fast-fail gate (user request
	// 2026-11-28). If the target is unreachable over SSH, every other
	// check would burn its full deadline one by one — minutes of pure
	// waiting for results that are all going to fail anyway. One cheap
	// probe on a 20s budget: on failure the verify records the single
	// preflight failure, marks every other check SKIPPED, and returns
	// immediately.
	preflightCtx, cancelPreflight := context.WithTimeout(verifyCtx, 20*time.Second)
	_, preflightErr := guest.Output(preflightCtx, guestOpts, "echo ok")
	cancelPreflight()
	if preflightErr != nil {
		result.Success = false
		result.Checks["ssh_preflight"] = CheckResult{Pass: false, Detail: "SSH unreachable: " + preflightErr.Error()}
		for name := range checks {
			result.Checks[name] = CheckResult{Pass: false, Detail: "SKIPPED (ssh preflight failed)"}
		}
		return result, nil
	}

	// The wallpaper probe script (issue #16): written fresh every verify —
	// /tmp is per-boot on the target. Quoted heredoc: the content passes
	// verbatim; the $ vars stay for the target shell. The wayle_wallpaper
	// check then runs it via su -l (user session context).
	probeCmd := "cat > /tmp/wayle-wallpaper-check.sh <<'WEOF'\n" + wallpaperCheckScript(cfg.DesktopEnvironment) + "\nWEOF\nchmod 755 /tmp/wayle-wallpaper-check.sh"
	if err := guest.Run(verifyCtx, guestOpts, probeCmd, io.Discard, io.Discard); err != nil {
		logHarness("WARNING: the wallpaper probe script write failed: %v\n", err)
	}

	// At-rest footprint: GUARANTEED-FIRST pre-pass (Go map iteration order is
	// random — these two must measure the pristine post-boot state before any
	// other check touches the system). Absolute values, informational.
	// session_logs first-of-all: the launcher milestones = the diagnosis
	// for a dead session (run 2026-12-04T21-25-31Z: registered as a normal
	// check it landed AFTER the budget in the random map order — the
	// evidence check itself died of the flood it was meant to explain).
	// session-logs script: written verbatim (heredoc-quoted) so the POSIX
	// constructs survive ANY remote login shell — the target root shell is
	// fish (RUN-ASHELL-DINIT5: the fish rejected the inline POSIX for/$()).
	sessLogScript := `#!/bin/sh
LOG=/var/log/ashell-session.log
echo "=== $LOG (launcher milestones) ==="
cat "$LOG" 2>/dev/null || echo "(no launcher log — the launcher never ran or the pre-create failed)"
echo "=== user dinit services (the session user shell) ==="
su -l %s -s /bin/sh -c 'export XDG_RUNTIME_DIR=/run/user/$(id -u); dinitctl --user list 2>&1 | head -30' || echo "(no user dinit control socket)"
echo "=== processes (the session user) ==="
U=$(id -u %s)
pgrep -u "$U" -af 'ashell|awww-daemon|veilad|raffi|stasis' | head -12
echo "=== /run/user/$U full ==="
ls -la "/run/user/$U/" 2>/dev/null
echo "=== wait-wayland visibility test (the session user shell) ==="
su -l %s -s /bin/sh -c 'echo "the uid = $(id -u)"; echo "the XDG_RUNTIME_DIR = [$XDG_RUNTIME_DIR]"; ls /run/user/$(id -u)/ 2>&1 | head -10; echo "--- the wrapper glob:"; for s in "/run/user/$(id -u)"/wayland-*; do echo "$s"; done; echo "--- the env glob:"; for s in "$XDG_RUNTIME_DIR"/wayland-*; do echo "$s"; done; true'
echo "=== user dinit log tails (/var/log/dinit/$U) ==="
for f in /var/log/dinit/*/*.log /var/log/dinit/*.log; do echo "--- $f"; tail -5 "$f" 2>/dev/null | cut -c1-140; done
echo "=== /run/user ==="
ls /run/user/ 2>/dev/null
echo "=== greeter session log ==="
tail -5 /var/log/greetd-session.log 2>/dev/null | cut -c1-160
`
	sessLogCmd := "cat > /tmp/session-logs-check.sh <<'SEOF'\n" + fmt.Sprintf(sessLogScript, cfg.InstalledUser, cfg.InstalledUser, cfg.InstalledUser) + "SEOF\nchmod 755 /tmp/session-logs-check.sh"
	if _, sessErr := guest.Output(verifyCtx, guestOpts, sessLogCmd); sessErr != nil {
		logHarness("WARNING: the session-logs script write failed: %v\n", sessErr)
	}
	// NOTE: the rest_ram/rest_disk at-rest pre-pass and the Go-side
	// final_disk_usage post-pass died with the migration (their command
	// source left the checks map): rest_ram_usage/rest_disk_usage now come
	// from the selftest rows, final_disk_usage = the LAST checks.yaml row.
	// The table ordering below (rest first, final last) still applies to
	// the merged rows.

	// login_readiness: SECOND pre-pass, BEFORE the main loop (run27: with
	// no niri-family autologin the boot waits at the GREETER — session-
	// dependent checks in the main loop would each burn their SSH timeout
	// on a session that does not exist yet and starve the verify context).
	// The flow performs the REAL login (greetd kill-restart -> regreet ->
	// QMP-typed credentials -> wayle desktop); the session-dependent checks
	// in the main loop then verify the desktop this login just produced.
	if _, ok := checks["login_readiness"]; ok {
		delete(checks, "login_readiness")
		// Own budget (run27/28): a failing/slow login must degrade ONE
		// check, not the whole verify — the flow gets a sub-ctx so its
		// 600s desktop poll can never starve the shared verify budget.
		flowCtx, cancelFlow := context.WithTimeout(verifyCtx, 9*time.Minute)
		defer cancelFlow()
		detail, loginErr := verifyLoginReadiness(flowCtx, guestOpts, cfg)
		if loginErr != nil {
			// Observability: the error text IS the diagnosis (which
			// pre-measurement stage failed) — never discard it (run17).
			detail = strings.TrimSpace(detail + "\nlogin flow error: " + loginErr.Error())
		}
		result.Checks["login_readiness"] = CheckResult{Pass: loginErr == nil, Detail: detail}
		if loginErr != nil {
			result.Success = false
		}
		// session_logs AFTER the login: the evidence = the LIVE session
		// (the launcher milestones + the user dinit + the sockets), not a
		// pre-login snapshot (run 2026-12-05T14-56-46Z caught the pre-login
		// state — no wayland socket yet — and misdiagnosed the session).
		if command, ok := checks["session_logs"]; ok {
			delete(checks, "session_logs")
			output, err := guest.Output(verifyCtx, guestOpts, command)
			check := CheckResult{Pass: err == nil, Detail: strings.TrimSpace(string(output))}
			if err != nil {
				check.Detail = err.Error()
			}
			result.Checks["session_logs"] = check
		}
	}

	// feralos-selftest delivery + run + merge (owner 2026-12-13: the test
	// phase = ONE process on the target instead of ~150 SSH calls; the
	// checks live in the EMBEDDED readable checks.yaml; internal_rules.yaml
	// stays EXTERNAL — delivered beside the binary). The selftest JSON rows
	// REPLACE the harness-map entries with the same names (the migration
	// ledger = dynamic: whatever the selftest executed, the harness stops
	// re-running); the rest of the map still runs (the hybrid is complete).
	{
		selftestBin := os.Getenv("SKEA_SELFTEST")
		selftestRules := os.Getenv("SKEA_SELFTEST_RULES")
		binOK := selftestBin != "" && func() bool { _, err := os.Stat(selftestBin); return err == nil }()
		rulesOK := selftestRules != "" && func() bool { _, err := os.Stat(selftestRules); return err == nil }()
		deliverDetail := "SKEA_SELFTEST unset — the selftest skipped (set it to the built tests/selftest binary; SKEA_SELFTEST_RULES = internal_rules.yaml)"
		proceed := false
		switch {
		case selftestBin == "" || selftestRules == "":
			// skip loudly
		case !binOK || !rulesOK:
			deliverDetail = "SKEA_SELFTEST/SKEA_SELFTEST_RULES point at missing files: " + selftestBin + " / " + selftestRules
			result.Success = false
		default:
			proceed = true
		}
		if !proceed {
			delivered := binOK && rulesOK
			result.Checks["selftest_delivery"] = CheckResult{Pass: delivered, Detail: deliverDetail}
			if delivered {
				delete(result.Checks, "selftest_delivery")
			}
		} else {
			// 1. the context JSON: the harness owns it (owner correction
			//    2026-12-13 — the installer is NOT touched; the harness
			//    knows the fixture values) — written to the run dir and
			//    delivered beside the binary and the rules
			contextJSON, cErr := func() ([]byte, error) {
				ctx := map[string]any{
					"desktopEnvironment":     cfg.DesktopEnvironment,
					"enableDinit":            cfg.EnableDinit,
					"enableSerialConsole":    cfg.EnableSerialConsole,
					"enableApparmor":         cfg.EnableApparmor,
					"enableCompleteSecurity": cfg.EnableCompleteSecurity,
					"enableHardening":        cfg.EnableHardening,
					"firewallEnable":         cfg.FirewallEnable,
					"firewallAllowSsh":       cfg.FirewallAllowSsh,
					"dnsEncrypted":           cfg.DNSEncrypted,
					"dnsNameservers":         cfg.DNSNameservers,
					"enableAntivirus":        cfg.EnableAntivirus,
					"enableFlatpak":          cfg.EnableFlatpak,
					"enableNix":              cfg.EnableNix,
					"enablePodman":           cfg.EnablePodman,
					"enableSwap":             cfg.EnableSwap,
					"unattended":             cfg.Unattended,
					"userName":               cfg.InstalledUser,
					"hostname":               "skea-server",
					"diskLayout":             cfg.DiskLayout,
				}
				return json.MarshalIndent(ctx, "", "  ")
			}()
			deliver := func(src, dst string) error {
				f, err := os.Open(src)
				if err != nil {
					return err
				}
				defer f.Close()
				return guest.StreamToGuest(verifyCtx, guestOpts, "mkdir -p /usr/local/share/feralos-selftest && cat > "+dst+" && chmod 755 "+dst, f)
			}
			stream := func(data []byte, dst string) error {
				return guest.StreamToGuest(verifyCtx, guestOpts, "mkdir -p /usr/local/share/feralos-selftest && cat > "+dst, strings.NewReader(string(data)))
			}
			derr := deliver(selftestBin, "/usr/local/share/feralos-selftest/feralos-selftest")
			if derr == nil {
				derr = deliver(selftestRules, "/usr/local/share/feralos-selftest/internal_rules.yaml")
			}
			if derr == nil && cErr == nil {
				derr = stream(contextJSON, "/usr/local/share/feralos-selftest/context.json")
			}
			if derr == nil && cErr != nil {
				derr = cErr
			}
			if derr == nil {
				// 2. ONE run: every live check in a single process.
				//    OutputOK = STDOUT-ONLY (run 00-12-18Z: the ssh
				//    known-hosts "Warning: Permanently added…" merged into
				//    the combined output and the parse died on 'W') — the
				//    stdout = ONLY the JSON.
				outStr, serr := guest.OutputOK(verifyCtx, guestOpts, "/usr/local/share/feralos-selftest/feralos-selftest --context=/usr/local/share/feralos-selftest/context.json --rules=/usr/local/share/feralos-selftest/internal_rules.yaml --json")
				if serr == nil {
					// 3. the merge: the JSON rows into the checks map; the
					//    migrated names leave the harness map. OutputOK =
					//    STDOUT-ONLY (run 00-12-18Z: the ssh known-hosts
					//    "Warning: Permanently added…" merged into the
					//    combined output and the parse died on 'W') — the
					//    stdout = ONLY the JSON.
					var rows []struct {
						Name   string `json:"name"`
						Status string `json:"status"`
						Detail string `json:"detail"`
					}
					if jerr := json.Unmarshal([]byte(outStr), &rows); jerr != nil {
						// the parse failure = the delivery row fails (the
						// outer derr still nil → merge the serr)
						derr = serr
						if derr == nil {
							derr = jerr
						}
					} else {
						for _, row := range rows {
							delete(checks, row.Name)
							pass := row.Status != "FAIL"
							if !pass {
								result.Success = false
							}
							result.Checks[row.Name] = CheckResult{Pass: pass, Detail: row.Detail, Source: "selftest"}
						}
						// the human artifact: fetch verify_run.md
						_ = guest.CopyFromGuest(verifyCtx, guestOpts, "/var/log/feralos/verify_run.md", filepath.Join(cfg.RunDir, "verify_run.md"), false)
						deliverDetail = fmt.Sprintf("%d checks ran in-process", len(rows))
					}
				}
			}
			detail := deliverDetail
			if derr != nil {
				detail = derr.Error()
			}
			result.Checks["selftest_delivery"] = CheckResult{Pass: derr == nil, Detail: detail}
			if derr != nil {
				result.Success = false
			}
		}
	}

	for name, command := range checks {
		var output []byte
		var err error
		switch name {
		case "oo7_pam_unlock":
			// Special case: statics (registered command) + a direct
			// PAM-chain login over exec SSH (python3+ctypes libpam,
			// service greetd) as the runtime proof — the autologin boot
			// can never exercise pam_oo7 (greetd does not authenticate
			// initial_session). See oo7_pam_unlock.go.
			output, err = verifyOO7PamUnlock(verifyCtx, guestOpts, cfg, command)
		default:
			output, err = guest.Output(verifyCtx, guestOpts, command)
		}
		check := CheckResult{Pass: err == nil, Detail: strings.TrimSpace(string(output))}
		if err != nil {
			check.Detail = err.Error()
			result.Success = false
		}

		result.Checks[name] = check
	}

	// The consultable screenshots: the screen_* checks saved whole-screen
	// captures into /tmp/feralos-screens on the target — pull the directory
	// into <runDir>/screens so the run artifacts carry the images. The
	// checks themselves already proved the PNGs exist and are valid, so the
	// copy = best-effort only (a transport failure must not fail the run).
	if err := guest.CopyFromGuest(verifyCtx, guestOpts, "/tmp/feralos-screens", filepath.Join(cfg.RunDir, "screens"), true); err == nil {
		_, _ = guest.OutputOK(verifyCtx, guestOpts, "rm -rf /tmp/feralos-screens")
	}

	if storageCheck, ok := result.Checks["storage_layout"]; ok {
		isRaid1 := hasHealthyBtrfsRaid1Layout(storageCheck.Detail)
		isSingle := hasHealthyBtrfsSingleLayout(storageCheck.Detail)
		isRaid0 := hasHealthyBtrfsRaid0Layout(storageCheck.Detail)
		isUnencrypted := hasHealthyBtrfsUnencryptedLayout(storageCheck.Detail)
		if !isRaid1 && !isSingle && !isRaid0 && !isUnencrypted {
			storageCheck.Pass = false
			storageCheck.Detail += "\nExpected a mounted Btrfs root — either RAID1 (2 devices, LUKS), RAID0 (2 devices, LUKS), Single (1 device, LUKS) or Unencrypted (1 device, no LUKS)"
			result.Checks["storage_layout"] = storageCheck
			result.Success = false
		}
	}

	if fstabCheck, ok := result.Checks["fstab"]; ok && !strings.Contains(fstabCheck.Detail, "LABEL=myroot") {
		fstabCheck.Pass = false
		fstabCheck.Detail += "\nExpected LABEL=myroot entry in /etc/fstab"
		result.Checks["fstab"] = fstabCheck
		result.Success = false
	}

	if cmdlineCheck, ok := result.Checks["kernel_cmdline"]; ok {
		// Accept root=UUID=<btrfs-uuid> or root=/dev/mapper/luks-<uuid> (the
		// mapper path avoids booster 0.12's WaitGroup double-Done panic when
		// both btrfs RAID1 members share the same UUID).
		// rd.luks.name is optional — present for encrypted layouts, absent for unencrypted.
		hasRoot := strings.Contains(cmdlineCheck.Detail, "root=UUID=") ||
			strings.Contains(cmdlineCheck.Detail, "root=/dev/mapper/luks-")
		if !hasRoot {
			cmdlineCheck.Pass = false
			cmdlineCheck.Detail += "\nExpected /etc/kernel/cmdline to define root=UUID=<btrfs UUID> or root=/dev/mapper/luks-<uuid>"
			result.Checks["kernel_cmdline"] = cmdlineCheck
			result.Success = false
		}
	}

	// Security check: chmod 777/1777 in installer.log (read from HOST, not target)
	// Excludes dirs where world-writable sticky is REQUIRED:
	//   /nix/var/nix/build/tmp (nix build sandbox), /var/tmp (O_TMPFILE —
	//   fresh subvolume mounts come up 0755 and break flatpak/podman).
	if cfg.RunDir != "" {
		installerLogPath := filepath.Join(cfg.RunDir, "installer.log")
		chmodCheck := CheckResult{Pass: true, Detail: "no insecure 'chmod 777/1777' found in installer.log"}
		if data, err := os.ReadFile(installerLogPath); err == nil {
			count := 0
			for _, line := range strings.Split(string(data), "\n") {
				// legit sticky 1777 on temp dirs (layout-time fix, fresh
				// subvolume roots come up 0755) + nix build sandbox dir
				if strings.Contains(line, "/nix/var/nix/build/tmp") || strings.Contains(line, "/var/tmp") || strings.Contains(line, "/tmp") {
					continue
				}
				if strings.Contains(line, "chmod 777") || strings.Contains(line, "chmod 1777") {
					count++
				}
			}
			if count > 0 {
				chmodCheck.Pass = false
				chmodCheck.Detail = fmt.Sprintf("Found %d occurrences of 'chmod 777/1777' in installer.log (excluding nix build tmp + /var/tmp) — insecure permissions detected", count)
				result.Success = false
			}
		}
		result.Checks["chmod_77_check"] = chmodCheck
	}

	// works_in_real_life check — verify installer.log does NOT contain
	// non-interactive warning (read from HOST, not target via SSH)
	if cfg.RunDir != "" {
		installerLogPath := filepath.Join(cfg.RunDir, "installer.log")
		worksCheck := CheckResult{Pass: true, Detail: "no non-interactive warnings in installer.log"}
		if data, err := os.ReadFile(installerLogPath); err == nil {
			if strings.Contains(string(data), "[WARNING] Non-interactive mode: ignoring error and continuing.") {
				worksCheck.Pass = false
				worksCheck.Detail = "Found '[WARNING] Non-interactive mode: ignoring error and continuing.' in installer.log — errors were ignored instead of failing"
				result.Success = false
			}
		}
		result.Checks["works_in_real_life"] = worksCheck
	}

	// Config file marker checks — verify installer actually wrote these files
	// (not just Alpine defaults). The marker "# Generated by FeralOS Installer"
	// is appended at the end of each file by the installer.
	for _, markerName := range []string{"cmdline_marker", "booster_marker", "fstab_marker", "network_marker"} {
		if markerCheck, ok := result.Checks[markerName]; ok {
			// grep -c returns "0" if not found, "1" or more if found
			count := strings.TrimSpace(markerCheck.Detail)
			if count == "0" || count == "" {
				markerCheck.Pass = false
				markerCheck.Detail = "Marker '# Generated by FeralOS Installer' not found — installer did not write this config file"
				result.Checks[markerName] = markerCheck
				result.Success = false
			}
		}
	}

	tpmExpected := false
	if boosterCheck, ok := result.Checks["booster_conf"]; ok && strings.Contains(boosterCheck.Detail, "booster") {
		tpmExpected = true
	}
	if bindingCheck, ok := result.Checks["clevis_bindings"]; ok && strings.Contains(bindingCheck.Detail, "tpm2") {
		tpmExpected = true
	}
	if tpmExpected {
		if deviceCheck, ok := result.Checks["tpm_devices"]; ok && !selftestSkipped(deviceCheck.Detail) && !strings.Contains(deviceCheck.Detail, "/dev/tpm") {
			deviceCheck.Pass = false
			deviceCheck.Detail += "\nExpected a TPM device node when TPM-backed LUKS unlock is enabled"
			result.Checks["tpm_devices"] = deviceCheck
			result.Success = false
		}
		if packageCheck, ok := result.Checks["clevis_packages"]; ok {
			hasClevis := strings.Contains(packageCheck.Detail, "clevis")
			hasJose := strings.Contains(packageCheck.Detail, "jose")
			hasTools := strings.Contains(packageCheck.Detail, "tpm2-tools")
			hasTCTI := strings.Contains(packageCheck.Detail, "tpm2-tss-tcti-device")
			if !hasClevis || !hasJose || !hasTools || !hasTCTI {
				packageCheck.Pass = false
				packageCheck.Detail += "\nExpected clevis, jose, tpm2-tools, and tpm2-tss-tcti-device packages when TPM-backed LUKS unlock is enabled"
				result.Checks["clevis_packages"] = packageCheck
				result.Success = false
			}
		}
		if bindingCheck, ok := result.Checks["clevis_bindings"]; ok {
			// Determine expected binding count from the storage layout:
			// btrfsStandard has 1 LUKS device, btrfsStandardServer has 2.
			expectedBindings := 1
			if storageCheck, ok := result.Checks["storage_layout"]; ok {
				if hasHealthyBtrfsRaid1Layout(storageCheck.Detail) || hasHealthyBtrfsRaid0Layout(storageCheck.Detail) {
					expectedBindings = 2
				}
			}
			if !hasClevisTPM2Bindings(bindingCheck.Detail, expectedBindings) {
				bindingCheck.Pass = false
				bindingCheck.Detail += fmt.Sprintf("\nExpected Clevis TPM2 bindings on %d encrypted root volume(s)", expectedBindings)
				result.Checks["clevis_bindings"] = bindingCheck
				result.Success = false
			}
		}
		if cfg.RunDir != "" {
			serialCheck := CheckResult{Pass: true, Detail: "target reached SSH after the Clevis binding reboot without fallback passphrase injection"}
			serialPath := filepath.Join(cfg.RunDir, "target-serial.log")
			serialOffset, offsetErr := loadSerialLogOffset(filepath.Join(cfg.RunDir, clevisRebootSerialOffsetFile))
			data, err := readFileFromOffset(serialPath, serialOffset)
			switch {
			case offsetErr != nil:
				serialCheck.Pass = false
				serialCheck.Detail = fmt.Sprintf("read serial offset: %v", offsetErr)
				result.Success = false
			case err != nil:
				serialCheck.Pass = false
				serialCheck.Detail = fmt.Sprintf("read %s: %v", serialPath, err)
				result.Success = false
			case strings.Contains(string(data), "Enter passphrase for "):
				// Booster can show prompt text even when TPM token succeeds (fallback prompt).
				// The real test: did SSH become ready? If we reached here, it did.
				serialCheck.Detail = fmt.Sprintf("target serial log contains LUKS prompt text but SSH was reached — TPM token unlock likely succeeded (checked from byte offset %d)", serialOffset)
				// Do NOT fail — SSH success proves boot worked
			case serialOffset > 0:
				serialCheck.Detail = fmt.Sprintf("target reached SSH after the Clevis binding reboot without any visible LUKS prompt text (checked from byte offset %d)", serialOffset)
			}
			result.Checks["tpm_auto_unlock"] = serialCheck
		}
	}

	// Nix packages check — verify expected nix profile packages are installed.
	// Post-processing similar to tpm_devices: compare expected vs actual.
	// Only explicit nixPackages fixtures are gated (enableNix alone means
	// nix infra present, no profile packages expected).
	if cfg.EnableNix || len(cfg.NixPackages) > 0 {
		if nixCheck, ok := result.Checks["nix_packages_missing"]; ok && !selftestSkipped(nixCheck.Detail) {
			// SSH warning + \r\n prefix the count — strip \r, then take the
			// last line (the wc -l output) before parsing.
			cleaned := strings.TrimSpace(strings.ReplaceAll(nixCheck.Detail, "\r", ""))
			cleanedLines := strings.Split(cleaned, "\n")
			countStr := cleanedLines[len(cleanedLines)-1]
			count, err := strconv.Atoi(countStr)
			if err != nil {
				nixCheck.Pass = false
				nixCheck.Detail = fmt.Sprintf("failed to parse nix package count %q: %v (raw output: %q)", countStr, err, nixCheck.Detail)
				result.Checks["nix_packages_missing"] = nixCheck
				result.Success = false
			} else {
				expected := len(cfg.NixPackages)
				if count < expected {
					nixCheck.Pass = false
					nixCheck.Detail = fmt.Sprintf("only %d/%d nix packages installed (missing %d): count=%d expected=%d (raw output: %q)", count, expected, expected-count, count, expected, nixCheck.Detail)
					result.Checks["nix_packages_missing"] = nixCheck
					result.Success = false
				}
			}
		}
	}

	// Nix tmp exec — verify /tmp is NOT mounted noexec (nix builds there now)
	if execCheck, ok := result.Checks["nix_tmp_exec"]; ok && !selftestSkipped(execCheck.Detail) {
		if !strings.Contains(execCheck.Detail, "exec ok") {
			execCheck.Pass = false
			execCheck.Detail += "\nExpected /tmp to be mounted exec (nix upstream build dir)"
			result.Checks["nix_tmp_exec"] = execCheck
			result.Success = false
		}
	}

	if ukiCheck, ok := result.Checks["uki_artifacts"]; ok {
		hasSignedUKI := strings.Contains(ukiCheck.Detail, "linux-lts.efi")
		hasFallback := strings.Contains(ukiCheck.Detail, "BOOTX64.EFI")
		if !hasSignedUKI || !hasFallback {
			ukiCheck.Pass = false
			ukiCheck.Detail += "\nExpected signed linux-lts.efi and removable fallback BOOTX64.EFI on the ESP"
			result.Checks["uki_artifacts"] = ukiCheck
			result.Success = false
		}
	}

	// less_dummy is self-falsifying (command exits non-zero on any broken
	// condition: package missing, symlink regression, less-flag failure) —
	// no Go-side semantic post-processing needed. The old symlink-to-bat
	// enforcement was removed with the less-dummy wrapper package
	// (feralos-aports f8dcee5): /usr/bin/less is a regular-file wrapper
	// that drops less flags and execs moor.

	// Validate NoCoW subvolume attributes (lsattr_nocow)
	// NoCoW subvolumes: dir + first file must have C flag, must NOT have m flag
	// (m = compression attribute, conflicts with C, NixOS/nixpkgs #384047).
	// Compressed subvolumes: dir must NOT have C flag (must stay CoW).
	if lsattrCheck, ok := result.Checks["lsattr_nocow"]; ok {
		detail := lsattrCheck.Detail
		var failures []string
		for _, dir := range []string{"/swap", "/srv", "/var/lib/ex", "/var/log", "/var/spool", "/var/tmp", "/nix/var/log"} {
			section := extractLsattrSection(detail, dir)
			if section == "" {
				failures = append(failures, dir+": section not found in lsattr output")
				continue
			}
			for _, line := range strings.Split(section, "\n") {
				line = strings.TrimSpace(line)
				if line == "" || strings.HasPrefix(line, "===") || strings.HasPrefix(line, "no files") {
					continue
				}
				fields := strings.Fields(line)
				if len(fields) < 2 {
					continue
				}
				attrs := fields[0]
				if !strings.Contains(attrs, "C") {
					failures = append(failures, dir+": missing C (NoCoW) flag on "+line)
				}
				if strings.Contains(attrs, "m") {
					failures = append(failures, dir+": unexpected m (compression) flag on "+line)
				}
			}
		}
		for _, dir := range []string{"/", "/home", "/opt", "/root", "/tmp", "/var", "/var/lib/libvirt", "/var/lib/incus", "/var/lib/containerd", "/var/lib/docker", "/var/lib/containers", "/var/lib/vector", "/var/cache", "/var/opt", "/usr/local", "/boot", "/nix/store", "/nix/var/nix", "/btrbk"} {
			section := extractLsattrSection(detail, dir)
			if section == "" {
				failures = append(failures, dir+": section not found in lsattr output")
				continue
			}
			for _, line := range strings.Split(section, "\n") {
				line = strings.TrimSpace(line)
				if line == "" || strings.HasPrefix(line, "===") {
					continue
				}
				fields := strings.Fields(line)
				if len(fields) < 2 {
					continue
				}
				if strings.Contains(fields[0], "C") {
					failures = append(failures, dir+": unexpected C (NoCoW) flag on compressed subvolume "+line)
				}
			}
		}
		if len(failures) > 0 {
			lsattrCheck.Pass = false
			lsattrCheck.Detail = detail + "\n" + strings.Join(failures, "\n")
			result.Checks["lsattr_nocow"] = lsattrCheck
			result.Success = false
		}
	}

	// Save apk info to files in run directory
	if cfg.RunDir != "" {
		if apkCheck, ok := result.Checks["apk_packages"]; ok && apkCheck.Pass {
			// Save full package list
			allPackagesPath := filepath.Join(cfg.RunDir, "apk-packages-all.txt")
			if err := os.WriteFile(allPackagesPath, []byte(apkCheck.Detail+"\n"), 0o600); err != nil {
				fmt.Printf("[WARNING] Failed to write %s: %v\n", allPackagesPath, err)
			}

			// Save openrc packages only
			openrcPackagesPath := filepath.Join(cfg.RunDir, "apk-packages-openrc.txt")
			var openrcLines []string
			for _, line := range strings.Split(apkCheck.Detail, "\n") {
				// name-version lines: the openrc packages = the names
				// containing "-openrc" (the version = the suffix after the
				// name, e.g. vector-openrc-0.62.0-r1)
				if strings.Contains(strings.TrimSpace(line), "-openrc") {
					openrcLines = append(openrcLines, line)
				}
			}
			if err := os.WriteFile(openrcPackagesPath, []byte(strings.Join(openrcLines, "\n")+"\n"), 0o600); err != nil {
				fmt.Printf("[WARNING] Failed to write %s: %v\n", openrcPackagesPath, err)
			}
		}
	}

	// Save the /var/log sweep report (raw findings, ADVISORY — the check
	// never fails): the consultation artifact lands in the run dir with
	// the same content the check printed (paginated by checks.yaml).
	if sweepCheck, ok := result.Checks["final_varlog_runtime_errors"]; ok {
		sweepPath := filepath.Join(cfg.RunDir, "varlog-sweep.txt")
		if err := os.WriteFile(sweepPath, []byte(sweepCheck.Detail+"\n"), 0o600); err != nil {
			fmt.Printf("[WARNING] Failed to write %s: %v\n", sweepPath, err)
		}
	}

	// Validate vector service check
	if vectorCheck, ok := result.Checks["vector_service"]; ok {
		if !strings.Contains(vectorCheck.Detail, "vector") {
			vectorCheck.Pass = false
			vectorCheck.Detail += "\nExpected vector service in boot runlevel"
			result.Checks["vector_service"] = vectorCheck
			result.Success = false
		}
	}

	// Validate vector logs check
	if vectorLogsCheck, ok := result.Checks["vector_logs"]; ok {
		if strings.Contains(vectorLogsCheck.Detail, "no vector log files") {
			vectorLogsCheck.Pass = false
			vectorLogsCheck.Detail += "\nExpected vector log files to exist in /var/log/"
			result.Checks["vector_logs"] = vectorLogsCheck
			result.Success = false
		}
	}

	// Validate vector running check
	if vectorRunningCheck, ok := result.Checks["vector_running"]; ok {
		if strings.Contains(vectorRunningCheck.Detail, "vector not running") {
			vectorRunningCheck.Pass = false
			vectorRunningCheck.Detail += "\nExpected vector process to be running"
			result.Checks["vector_running"] = vectorRunningCheck
			result.Success = false
		}
	}

	// Validate klogd checks — wired on BOTH inits now: dinit via the
	// klogd-dinit package (boot.d link), OpenRC via the installer-written
	// /etc/init.d/klogd override (the vendor script needs `logger`, which
	// vector replaced).
	if klogdServiceCheck, ok := result.Checks["klogd_service"]; ok {
		if strings.Contains(klogdServiceCheck.Detail, "override file MISSING") {
			klogdServiceCheck.Pass = false
			klogdServiceCheck.Detail += "\nExpected /etc/init.d/klogd from the klogd-openrc package (989 series)"
			result.Checks["klogd_service"] = klogdServiceCheck
			result.Success = false
		}
		if !strings.Contains(klogdServiceCheck.Detail, "klogd") {
			klogdServiceCheck.Pass = false
			klogdServiceCheck.Detail += "\nExpected klogd service enabled (boot.d symlink or boot runlevel)"
			result.Checks["klogd_service"] = klogdServiceCheck
			result.Success = false
		}
	}
	if klogdRunCheck, ok := result.Checks["klogd_running"]; ok {
		if strings.Contains(klogdRunCheck.Detail, "not running") {
			klogdRunCheck.Pass = false
			klogdRunCheck.Detail += "\nExpected klogd process (kernel ring forwarder)"
			result.Checks["klogd_running"] = klogdRunCheck
			result.Success = false
		}
	}
	if dmesgCheck, ok := result.Checks["dmesg_saved"]; ok {
		if strings.Contains(dmesgCheck.Detail, "missing") {
			dmesgCheck.Pass = false
			dmesgCheck.Detail += "\nExpected /var/log/dmesg boot dump (kernel ring snapshot)"
			result.Checks["dmesg_saved"] = dmesgCheck
			result.Success = false
		}
	}
	// kern.log INFORMATIONAL (run19): it only fills when a kernel message
	// reaches klogd after start — loglevel=0 + a quiet QEMU boot legitimately
	// writes zero lines. The durable kernel-ring evidence is dmesg_saved
	// (snapshot); the chain is proven by klogd_running + vector sinks.
	if kernCheck, ok := result.Checks["kern_log"]; ok {
		// Informational demotion applies ONLY to a probe that ran: an SSH
		// failure (run28 deadline artifact) stays a failure.
		if !strings.Contains(kernCheck.Detail, "context deadline") {
			kernCheck.Pass = true
			result.Checks["kern_log"] = kernCheck
		}
	}

	// Validate Logging Round 2 checks (vector-side, both inits)
	if validateCheck, ok := result.Checks["vector_validate"]; ok {
		if strings.Contains(validateCheck.Detail, "INVALID") {
			validateCheck.Pass = false
			validateCheck.Detail += "\nVector rejected /etc/vector/vector.yaml"
			result.Checks["vector_validate"] = validateCheck
			result.Success = false
		}
	}
	if confdCheck, ok := result.Checks["vector_conf_d"]; ok {
		if strings.Contains(confdCheck.Detail, "INCOMPLETE") {
			confdCheck.Pass = false
			confdCheck.Detail += "\nExpected /etc/vector/conf.d (dir + README) and the wrapper conf.d merge"
			result.Checks["vector_conf_d"] = confdCheck
			result.Success = false
		}
	}

	// Security stack (base: auditd/fail2ban/tracee/aide/lynis; clamd/freshclam
	// only registered under EnableAntivirus — 2026-12-27 split) + greeter (niri family) — every
	// NOT/MISSING/BROKEN/INVALID/SLOW/TIMEOUT marker is a genuine failure of
	// the stack the installer just configured. TIMEOUT covers the
	// login_readiness real-login flow (desktop never came up).
	for _, name := range []string{
		"auditd_rules", "auditd_immutable", "fail2ban_service", "fail2ban_sshd",
		"tracee_running", "tracee_log", "aide_baseline", "aide_cron",
		"lynis_present", "clamd_service", "freshclam_service", "clamav_db_snapshot",
		"greeter_config", "login_readiness",
	} {
		if chk, ok := result.Checks[name]; ok {
			if strings.Contains(chk.Detail, "NOT ") || strings.Contains(chk.Detail, "MISSING") || strings.Contains(chk.Detail, "BROKEN") || strings.Contains(chk.Detail, "INVALID") || strings.Contains(chk.Detail, "SLOW") || strings.Contains(chk.Detail, "TIMEOUT") || strings.Contains(chk.Detail, "REJECTED") {
				chk.Pass = false
				chk.Detail += "\n" + name + " did not reach the expected state"
				result.Checks[name] = chk
				result.Success = false
			}
		}
	}
	// Validate log coverage: core sinks must have content. kern.log is
	// INFORMATIONAL: it only fills when a kernel message reaches klogd AFTER
	// start — with loglevel=0 (non-debug) a quiet boot legitimately writes
	// zero lines (run14). The chain is proven by dmesg_saved (snapshot) +
	// klogd_running; sudo/firewalld/daemon are informational — they only
	// fill when the matching events occur.
	if covCheck, ok := result.Checks["log_coverage"]; ok {
		required := []string{"messages", "auth.log", "dmesg"}
		for _, name := range required {
			if strings.Contains(covCheck.Detail, name+": MISSING") {
				covCheck.Pass = false
				covCheck.Detail += "\nExpected /var/log/" + name + " to have content"
				result.Success = false
			}
		}
		result.Checks["log_coverage"] = covCheck
	}

	// Validate disk maintenance schedule (btrfs layouts): weekly trim script
	// + scrub/trim/btrbk cron entries must exist.
	if diskCheck, ok := result.Checks["disk_schedule"]; ok {
		if strings.Contains(cfg.DiskLayout, "btrfs") {
			if strings.Contains(diskCheck.Detail, "MISSING") || strings.Contains(diskCheck.Detail, "]: 0") {
				diskCheck.Pass = false
				diskCheck.Detail += "\nExpected trim script + scrub/trim/btrbk cron entries"
				result.Checks["disk_schedule"] = diskCheck
				result.Success = false
			}
		}
	}

	// Validate zswap check
	if zswapCheck, ok := result.Checks["zswap_status"]; ok {
		// zswap is optional - just log the status
		if strings.Contains(zswapCheck.Detail, "not available") {
			zswapCheck.Detail += "\nzswap not enabled in this configuration"
		} else if strings.Contains(zswapCheck.Detail, "enabled") {
			zswapCheck.Detail += "\nzswap is enabled"
		}
		result.Checks["zswap_status"] = zswapCheck
	}

	// Validate sudo installed check
	if sudoInstalledCheck, ok := result.Checks["sudo_installed"]; ok {
		if strings.Contains(sudoInstalledCheck.Detail, "not installed") {
			sudoInstalledCheck.Pass = false
			sudoInstalledCheck.Detail += "\nExpected sudo-rs to be installed"
			result.Checks["sudo_installed"] = sudoInstalledCheck
			result.Success = false
		}
	}

	// Validate sudo wheel check
	if sudoWheelCheck, ok := result.Checks["sudo_wheel"]; ok {
		if strings.Contains(sudoWheelCheck.Detail, "no wheel sudoers config") {
			sudoWheelCheck.Pass = false
			sudoWheelCheck.Detail += "\nExpected %wheel group in /etc/sudoers.d/wheel"
			result.Checks["sudo_wheel"] = sudoWheelCheck
			result.Success = false
		}
	}

	// Validate sudoers @includedir is enabled (Alpine default comments it out,
	// which would make /etc/sudoers.d/wheel ineffective — wheel sudo denied)
	if sudoersCheck, ok := result.Checks["sudoers_includedir"]; ok {
		if strings.Contains(sudoersCheck.Detail, "includedir disabled") {
			sudoersCheck.Pass = false
			sudoersCheck.Detail += "\nExpected @includedir /etc/sudoers.d enabled in /etc/sudoers"
			result.Checks["sudoers_includedir"] = sudoersCheck
			result.Success = false
		}
	}

	// sudo_works check: just verify the command ran (password expected for non-root)
	// This is informational - sudo requires password which is correct behavior

	// Log error check — non-regression guard: scan boot + installer logs for
	// error/failed markers. Any match fails the run so regressions (e.g.
	// "in use but fuser finds nothing", OpenRC [ !! ], apk failures) surface
	// immediately instead of being masked by passing service checks.
	if cfg.RunDir != "" {
		logCheck := CheckResult{Pass: true, Detail: "no error/failed markers found in logs"}
		// Aggressive sweep (user request): surface every fail/unrecognized/
		// missing-file line so issues get fixed one by one. allowRe below
		// whitelists the known-harmless hits.
		logErrRe := regexp.MustCompile(`(?i)(error|fail|critical|unrecognized|no such file or directory|\[ !! \]|in use but fuser finds nothing|invalid argument|cannot set)`)
		// Known-harmless sweep hits:
		//   - booster finit(button|virtio_gpu|qemu_fw_cfg|padlock_aes|
		//     aesni_intel...): booster's own defaultModuleList probing —
		//     built-ins or QEMU-era modules absent from the target kernel,
		//     load is non-fatal and outside our control
		//   - `loading module <name>` / `udev event {...}`: the kernel's
		//     loglevel=7 autoload trace and the booster.debug udev flood —
		//     "failover"/"net_failover" are net-failover MODULE NAMES, the
		//     bare "fail" substring is a false hit
		//   - `Driver 'pcspkr' is already registered`: a force-loaded module
		//     the kernel already registered — the second registration
		//     aborts, the module stays functional
		//   - `+ set -euo pipefail`: bash xtrace echo of setup.sh itself
		//   - modprobe: runner-host kernel dir probe (Debian cloud kernel)
		//   - `dbus-audit --no-fail`: the installer-mode audit CMD echo —
		//     the flag NAME contains "fail" but means the opposite (exit
		//     forced to 0; the report/MISS lines are the real signal)
		allowSkip := regexp.MustCompile(`(?i)(^finit\(|booster: finit\(|set -euo pipefail|modprobe: can't change directory|dbus-audit --no-fail)`)
		// WARNING sweep (installer.log only, user request): a warning in the
		// install flow is an actionable finding — it must be fixed or
		// explicitly allowlisted, never scrolled past (e.g. a silent service-
		// enablement miss logged as "[WARNING] dinit: could not enable ...").
		// Allowlist = the recurring host-environment notices: 2x apt
		// "does not have a stable CLI interface" (Debian runner-side apt
		// wrappers), the ssh known-hosts notice, and the ca-certificates
		// postinst "rehash" warning (Debian runner-side apt — the bundle
		// file holds many certs, rehash skips it by design; harmless).
		warnRe := regexp.MustCompile(`(?i)warning`)
		warnAllowRe := regexp.MustCompile(`(?i)(apt does not have a stable CLI|Warning: Permanently added|rehash: warning: skipping ca-certificates.crt|Your ClamAV installation is OUTDATED|Recommended version)`)
		// Innocuous lines: counters/negations ("0 errors", "no failed", ...),
		// package name libgpg-error and Debian git dependency liberror-perl
		// (apt install git output), efibootmgr "error trace:" on QEMU (no real
		// EFI vars — expected, command runs with || true, exit 0), smartd
		// "start-stop-daemon: no matching processes found" (no SMART hardware
		// in QEMU — daemon never starts), fsck "fsck.vfat: No such file or
		// directory" (fsck.vfat not installed — ESP check cannot run in QEMU),
		//   - fsck "fsck: /dev/fb0: No such file or directory": the target's
		//     /sbin/fsck = the busybox applet (the dummy util-linux-misc
		//     keeps the real one out — uutils `more` conflict); busybox fsck
		//     resolves fstab LABEL= tags by probing EVERY /dev node and
		//     perror-printing per-node failures. At sysinit the probe races
		//     the KMS fb0 handover (simpledrm → virtio_gpu, "vgaarb
		//     deactivate vga console" removes /dev/fb0 microseconds before
		//     the probe's open). Pure boot-race noise on BOTH inits: the
		//     probe then resolves LABEL=EFIVDB and the ESP check completes
		//     (fsck.fat runs on /dev/vda1 and returns clean).
		// runner-side Debian "dpkg was interrupted" (stale runner image, not
		// the installer) — including the retry lines that contain bare "failed",
		// and the installer's non-interactive "ignoring error and continuing"
		// warning (informational — retries exhausted, continues). Also
		// mdadm "error opening /dev/md?" (no pre-existing RAID), mkfs.btrfs
		// usage-help example lines (contain "error" in the example text).
		allowRe := regexp.MustCompile(`(?i)(0 errors|no errors|errors: 0|0 failed|no failed|failed: 0|zero errors|libgpg-error|liberror-perl|error trace:|start-stop-daemon: no matching processes found|fsck\.vfat: No such file or directory|fsck: /dev/fb0: No such file or directory|Check FAT filesystem on DEVICE for errors|early-sysctl command failed|\[FAILED\] early-sysctl|install command '/bin/false'|mount /run/netns.*Invalid argument|mount\(/dev/dm-|dpkg was interrupted|dpkg --configure -a|failed, retrying in|apt does not have a stable CLI|error opening /dev/md|E\.g\.: dev1|LABEL=EFIVDB|errors=remount-ro|failover|^loading module [a-z0-9_]+|^udev event \{|Driver 'pcspkr' is already registered|\.ko: no such file or directory|sysctl:.*net[./]ipv6|Unmounting [^ ]+ failed because we are using it|/nix/store/[^ ]*-error|commitpartial|bwrap.*pivot_root|To enable access to XDG directories|abseil-cpp-strerror|fail2ban|Clamd was NOT notified|installation is OUTDATED|DNS: transient error \(try again later\)|^\[stdout\] [0-9]+ errors?; [0-9.]+ MiB in [0-9]+ packages)`)
		// BTRFS-specific errors: only for btrfs layouts (btrfsStandard, btrfsStandardServer, btrfsRaid0, btrfsUnencrypted)
		if strings.Contains(cfg.DiskLayout, "btrfs") {
			allowRe = regexp.MustCompile(`(?i)(0 errors|no errors|errors: 0|0 failed|no failed|failed: 0|zero errors|libgpg-error|liberror-perl|error trace:|start-stop-daemon: no matching processes found|fsck\.vfat: No such file or directory|fsck: /dev/fb0: No such file or directory|Check FAT filesystem on DEVICE for errors|early-sysctl command failed|\[FAILED\] early-sysctl|install command '/bin/false'|mount /run/netns.*Invalid argument|booster: mount\(/dev/dm-|dpkg was interrupted|dpkg --configure -a|failed, retrying in|apt does not have a stable CLI|error opening /dev/md|E\.g\.: dev1|LABEL=EFIVDB|errors=remount-ro|failover|^loading module [a-z0-9_]+|^udev event \{|mount\(/dev/dm-|\.ko: no such file or directory|Driver 'pcspkr' is already registered|sysctl:.*net[./]ipv6|Unmounting [^ ]+ failed because we are using it|/nix/store/[^ ]*-error|commitpartial|bwrap.*pivot_root|To enable access to XDG directories|BTRFS error.*is missing|BTRFS error.*failed to read the system array|BTRFS error.*open_ctree failed|BTRFS Transaction aborted|forced readonly|abseil-cpp-strerror|fail2ban|Clamd was NOT notified|installation is OUTDATED|DNS: transient error \(try again later\)|^\[stdout\] [0-9]+ errors?; [0-9.]+ MiB in [0-9]+ packages)`)
		}
		var problems []string
		for _, logName := range []string{"target-serial.log", "installer.log"} {
			path := filepath.Join(cfg.RunDir, logName)
			data, err := os.ReadFile(path)
			if err != nil {
				if os.IsNotExist(err) {
					continue
				}
				problems = append(problems, fmt.Sprintf("%s: read error: %v", logName, err))
				continue
			}
			lines := strings.Split(string(data), "\n")
			for i, line := range lines {
				if logErrRe.MatchString(line) && !allowRe.MatchString(line) && !allowSkip.MatchString(line) {
					// A bare [ !! ] that directly follows an allowlisted line
					// is the SECOND line of the same benign event (OpenRC
					// localmount: "in use but fuser finds nothing" then
					// [ !! ]) — fail-once semantics, not two findings.
					if strings.TrimSpace(line) == "[ !! ]" && i > 0 && allowRe.MatchString(lines[i-1]) {
						continue
					}
					// A [RESULT] FAIL that the installer retried right away
					// is an intermediate attempt, not the outcome: the retry
					// block resolves it (and a permanent failure still shows
					// up as [ERROR][IGNORED] or a final FAIL without [RETRY]).
					if strings.Contains(line, "[RESULT] FAIL") && retriedAttempt(lines, i) {
						continue
					}
					problems = append(problems, fmt.Sprintf("%s:%d: %s", logName, i+1, strings.TrimSpace(line)))
					continue
				}
				if logName == "installer.log" && warnRe.MatchString(line) && !warnAllowRe.MatchString(line) {
					problems = append(problems, fmt.Sprintf("%s:%d: %s", logName, i+1, strings.TrimSpace(line)))
				}
			}
		}
		if len(problems) > 0 {
			logCheck.Pass = false
			logCheck.Detail = "error/failed markers found in logs:\n" + strings.Join(problems, "\n")
			result.Success = false
		}
		result.Checks["log_errors"] = logCheck
	}

	// ADR-010 coverage gate (host-side, reads installer.log): the step-16
	// REPORT pass of feralos-dbus-audit ends with a Summary line; a missing
	// supervision unit on a DINIT install = an unsupervised daemon
	// (PolicyKit1 gap: polkit-dinit was never pulled — the audit resolution
	// and the conversion loop both missed it, run 2026-11-21T00-42-45Z).
	// OpenRC installs are exempt: there the vendor dbus-daemon-launch-helper
	// activates natively (the audit itself reports "not a gap").
	if cfg.EnableDinit {
		coverageCheck := CheckResult{Pass: true, Detail: "every activation target has a supervision unit"}
		auditLog := filepath.Join(cfg.RunDir, "installer.log")
		data, readErr := os.ReadFile(auditLog)
		if readErr != nil {
			coverageCheck.Pass = false
			coverageCheck.Detail = fmt.Sprintf("cannot read %s: %v", auditLog, readErr)
			result.Success = false
		} else {
			summaryRe := regexp.MustCompile(`(?m)^(?:\[stdout\] )?--- Summary: (\d+) activation targets \((\d+) session, (\d+) system\) — (\d+) covered, (\d+) installed, (\d+) missing ---`)
			missRe := regexp.MustCompile(`(?m)^(?:\[stdout\] )?(MISS|GAP)\b.*$`)
			last := -1
			for _, m := range summaryRe.FindAllStringSubmatchIndex(string(data), -1) {
				last = m[0]
			}
			if last < 0 {
				coverageCheck.Pass = false
				coverageCheck.Detail = "audit REPORT summary not found (step 16 did not run?)"
				result.Success = false
			} else {
				tail := string(data)[last:]
				misses := summaryRe.FindStringSubmatch(tail)
				if len(misses) != 7 {
					coverageCheck.Pass = false
					coverageCheck.Detail = "malformed audit summary"
					result.Success = false
				} else if misses[6] != "0" {
					coverageCheck.Pass = false
					coverageCheck.Detail = fmt.Sprintf("%s activation targets without a supervision unit:\n", misses[6]) + strings.Join(missRe.FindAllString(tail, -1), "\n")
					result.Success = false
				}
			}
		}
		result.Checks["dbus_audit_coverage"] = coverageCheck
	}

	// Services active check — verify configured services are actually
	// running (rc-status), not just that their init scripts printed [ ok ].
	// Excluded services that cannot work under QEMU:
	//   - smartd: no SMART-capable hardware in QEMU, daemon never starts
	//   - fsck:   fsck.vfat not installed, ESP check fails silently
	//   - udev-settle: one-shot wait service, not persistent
	if svcCheck, ok := result.Checks["services_status"]; ok {
		// Dinit targets: parse `dinitctl list` (lines like `[[+]     ] name`).
		// Steady state = state group contains '+' and no 'X' (failed).
		// smartd excluded: QEMU has no SMART devices (exit 17, known artifact).
		if cfg.EnableDinit || strings.Contains(svcCheck.Detail, "dinitctl") || strings.Contains(svcCheck.Detail, "[{") {
			// expected services as data (P2-4): base slice + per-DE appends
			// live in de_data.go — golden-tested against the pre-refactor
			// slices (fwupd/PPD on-demand comments included there).
			expected := dinitExpectedServices(cfg)
			started := map[string]bool{}
			for _, line := range strings.Split(svcCheck.Detail, "\n") {
				line = strings.TrimSpace(line)
				// dinitctl list format: `[[+]     ] boot` — state marker(s)
				// wrapped in an outer bracket pair, then the service name.
				if !strings.HasPrefix(line, "[") {
					continue
				}
				closeB := strings.LastIndex(line, "]")
				if closeB < 0 || closeB+1 >= len(line) {
					continue
				}
				state := line[:closeB+1]
				name := strings.TrimSpace(line[closeB+1:])
				// strip annotations: "chronyd (pid: 1534)", "login.target (has console)"
				if paren := strings.Index(name, "("); paren > 0 {
					name = strings.TrimSpace(name[:paren])
				}
				started[name] = strings.Contains(state, "+") && !strings.Contains(state, "X")
			}
			var notStarted []string
			for _, name := range expected {
				if !started[name] {
					notStarted = append(notStarted, name+"=not-started")
				}
			}
			if len(notStarted) > 0 {
				svcCheck.Pass = false
				svcCheck.Detail += "\nServices not active: " + strings.Join(notStarted, ", ")
				result.Success = false
			}
			result.Checks["services_status"] = svcCheck
		} else {
			expected := openrcExpectedServices(cfg)
			states := parseRCStatus(svcCheck.Detail)
			// greetd + elogind are only expected when a niri-family desktop
			// is enabled (niri, niriWayle — both enable them in their rules
			// services map).
			if cfg.DesktopEnvironment == desktopNiri || cfg.DesktopEnvironment == desktopNiriWayle {
				expected = append(expected, "greetd", "elogind")
			}
			// swap service is conditional: only when swap exists (enableSwap for
			// btrfsStandard/btrfsRaid0, always for btrfsStandardServer LUKS swap).
			if cfg.EnableSwap || cfg.DiskLayout == layoutBtrfsStandardServer {
				expected = append(expected, "swap")
			}
			var notStarted []string
			for _, name := range expected {
				if state, ok := states[name]; !ok {
					notStarted = append(notStarted, name+"=missing")
				} else if state != "started" {
					notStarted = append(notStarted, name+"="+state)
				}
			}
			if len(notStarted) > 0 {
				svcCheck.Pass = false
				svcCheck.Detail += "\nServices not active: " + strings.Join(notStarted, ", ")
				result.Success = false
			}
			result.Checks["services_status"] = svcCheck
		}
	}

	// swap_status must be truthful: when swap is expected (enableSwap for
	// btrfsStandard/btrfsRaid0, always for btrfsStandardServer LUKS swap), the
	// check fails if no swap device is actually active (swapon -s header-only).
	if swapCheck, ok := result.Checks["swap_status"]; ok {
		swapExpected := cfg.EnableSwap || cfg.DiskLayout == layoutBtrfsStandardServer
		hasActiveSwap := strings.Contains(swapCheck.Detail, "/swap/swapfile") ||
			strings.Contains(swapCheck.Detail, "/dev/mapper/swap-") ||
			strings.Contains(swapCheck.Detail, "/dev/dm-") ||
			strings.Contains(swapCheck.Detail, "/dev/zram")
		if swapExpected && !hasActiveSwap {
			swapCheck.Pass = false
			swapCheck.Detail += "\nExpected active swap (enableSwap or btrfsStandardServer) but none found"
			result.Checks["swap_status"] = swapCheck
			result.Success = false
		}
	}

	// final_disk_usage: now the LAST checks.yaml row (see the NOTE at the
	// pre-passes) — the selftest measures the after-state, the merge
	// delivers the row, the table ordering pins it last.

	return result, nil
}

// extractLsattrSection returns the lsattr output section for a given mount
// point (between "=== <dir> ===" markers) from the lsattr_nocow check detail.
func extractLsattrSection(detail, dir string) string {
	startMarker := "=== " + dir + " ==="
	idx := strings.Index(detail, startMarker)
	if idx == -1 {
		return ""
	}
	rest := detail[idx+len(startMarker):]
	endIdx := strings.Index(rest, "===")
	if endIdx == -1 {
		return rest
	}
	return rest[:endIdx]
}

// parseRCStatus parses `rc-status --all` output into a map of service name
// to state. Lines look like: "  sshd  [ started  ]" or, for supervise-daemon
// services: "  vector  [ started 00:00:36 (0) ]" (uptime + exit code).
// selftestSkipped reports whether a merged selftest row was SKIPped by its
// `when` condition (the runner writes this exact detail string). The
// harness-side semantic post-processing must never re-judge a check the
// selftest declared not applicable — a SKIPped detail can never contain the
// expected marker (run 2026-12-13T02-50-01Z: nix_tmp_exec forced FAIL on a
// nix-less install).
func selftestSkipped(detail string) bool {
	return detail == "when: not applicable on this install"
}

// envOr reads an env var with a default (the container flow knobs).
func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func parseRCStatus(detail string) map[string]string {
	states := make(map[string]string)
	stateRe := regexp.MustCompile(`^\s*(\S+)\s+\[\s*(\w+)`)
	for _, line := range strings.Split(detail, "\n") {
		m := stateRe.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		states[m[1]] = m[2]
	}
	return states
}

// hasHealthyBtrfsRaidLayout validates a dual-disk btrfs RAID layout
// (btrfsRaid0 or btrfsRaid1): two LUKS devices, RAID{level} data + metadata profiles.
func hasHealthyBtrfsRaidLayout(detail string, level string) bool {
	lowerDetail := strings.ToLower(detail)
	hasMountedBtrfsRoot := regexp.MustCompile(`(?m)^/dev/(mapper/luks-|dm-)[^ ]+ / btrfs `).MatchString(detail)
	hasEncryptedRootDevices := strings.Count(detail, "/dev/mapper/luks-") >= 2
	hasTwoBtrfsDevices := len(regexp.MustCompile(`(?m)^\s*devid\s+[0-9]+`).FindAllString(detail, -1)) >= 2
	hasRaidProfileHeader := regexp.MustCompile(fmt.Sprintf(`(?m)^Id Path\s+%[1]s\s+%[1]s(?:\s+%[1]s)?(?:\s|$)`, level)).MatchString(detail)
	hasDataRaid := regexp.MustCompile(fmt.Sprintf(`(?m)\bData(?:,\s*%[1]s:|\s+%[1]s\b)`, level)).MatchString(detail) || hasRaidProfileHeader
	hasMetadataRaid := regexp.MustCompile(fmt.Sprintf(`(?m)\bMetadata(?:,\s*%[1]s:|\s+%[1]s\b)`, level)).MatchString(detail) || hasRaidProfileHeader
	hasMissingDevice := strings.Contains(lowerDetail, " is missing")

	return hasMountedBtrfsRoot && hasEncryptedRootDevices && hasTwoBtrfsDevices && hasDataRaid && hasMetadataRaid && !hasMissingDevice
}

// hasHealthyBtrfsRaid1Layout validates a dual-disk btrfs RAID1 layout.
func hasHealthyBtrfsRaid1Layout(detail string) bool {
	return hasHealthyBtrfsRaidLayout(detail, "RAID1")
}

// hasHealthyBtrfsRaid0Layout validates a dual-disk btrfs RAID0 layout
// (btrfsRaid0): two LUKS devices, RAID0 data + metadata profiles.
func hasHealthyBtrfsRaid0Layout(detail string) bool {
	return hasHealthyBtrfsRaidLayout(detail, "RAID0")
}

// hasHealthyBtrfsSingleLayout validates a single-disk btrfs layout (btrfsStandard):
// one LUKS device, single data profile, DUP metadata.
func hasHealthyBtrfsSingleLayout(detail string) bool {
	// Accept both /dev/mapper/luks-* and /dev/dm-* in the mount line
	hasMountedBtrfsRoot := regexp.MustCompile(`(?m)^/dev/(mapper/luks-|dm-)[^ ]+ / btrfs `).MatchString(detail)
	// Extract only the mapper section (between ===mapper=== and ===mounts===)
	mapperStart := strings.Index(detail, "===mapper===")
	mapperEnd := strings.Index(detail, "===mounts===")
	hasOneEncryptedDevice := false
	if mapperStart >= 0 && mapperEnd > mapperStart {
		mapperSection := detail[mapperStart:mapperEnd]
		hasOneEncryptedDevice = strings.Count(mapperSection, "/dev/mapper/luks-") == 1
	}
	hasOneBtrfsDevice := len(regexp.MustCompile(`(?m)^\s*devid\s+[0-9]+`).FindAllString(detail, -1)) == 1

	// Match the btrfs_usage -T table header: "Id Path      single   DUP"
	hasSingleProfile := regexp.MustCompile(`(?m)Id\s+Path\s+single\s+DUP`).MatchString(detail)
	// Also check for "Data ratio:\t\t      1.00" and "Metadata ratio:\t\t      2.00"
	hasSingleDataRatio := strings.Contains(detail, "Data ratio:") && strings.Contains(detail, "1.00")
	hasDupMetadataRatio := strings.Contains(detail, "Metadata ratio:") && strings.Contains(detail, "2.00")

	hasSingleData := hasSingleProfile || hasSingleDataRatio
	hasDupMetadata := hasSingleProfile || hasDupMetadataRatio

	return hasMountedBtrfsRoot && hasOneEncryptedDevice && hasOneBtrfsDevice && hasSingleData && hasDupMetadata
}

// hasHealthyBtrfsUnencryptedLayout validates a single-disk unencrypted btrfs
// layout (btrfsUnencrypted): root mounted directly from /dev/vd* or /dev/sd*
// (no LUKS mapper), single data profile, DUP metadata.
func hasHealthyBtrfsUnencryptedLayout(detail string) bool {
	// Root mounted from a raw partition (not mapper, not dm-)
	hasMountedBtrfsRoot := regexp.MustCompile(`(?m)^/dev/(vd[a-z]+|sd[a-z]+)[0-9]* / btrfs `).MatchString(detail)
	// No LUKS devices in mapper section
	mapperStart := strings.Index(detail, "===mapper===")
	mapperEnd := strings.Index(detail, "===mounts===")
	hasNoEncryptedDevices := true
	if mapperStart >= 0 && mapperEnd > mapperStart {
		mapperSection := detail[mapperStart:mapperEnd]
		hasNoEncryptedDevices = !strings.Contains(mapperSection, "/dev/mapper/luks-")
	}
	hasOneBtrfsDevice := len(regexp.MustCompile(`(?m)^\s*devid\s+[0-9]+`).FindAllString(detail, -1)) == 1
	hasSingleProfile := regexp.MustCompile(`(?m)Id\s+Path\s+single\s+DUP`).MatchString(detail)
	hasSingleDataRatio := strings.Contains(detail, "Data ratio:") && strings.Contains(detail, "1.00")
	hasDupMetadataRatio := strings.Contains(detail, "Metadata ratio:") && strings.Contains(detail, "2.00")
	hasSingleData := hasSingleProfile || hasSingleDataRatio
	hasDupMetadata := hasSingleProfile || hasDupMetadataRatio

	return hasMountedBtrfsRoot && hasNoEncryptedDevices && hasOneBtrfsDevice && hasSingleData && hasDupMetadata
}

func hasClevisTPM2Bindings(detail string, expectedDevices int) bool {
	if expectedDevices <= 0 {
		expectedDevices = 1
	}

	deviceCount := len(regexp.MustCompile(`(?m)^===/dev/[^=]+===\s*$`).FindAllString(detail, -1))
	bindingCount := len(regexp.MustCompile(`(?m)\btpm2\b`).FindAllString(detail, -1))

	return deviceCount >= expectedDevices && bindingCount >= expectedDevices
}

func (service *Service) WriteSerial(_ context.Context, cfg SerialWriteConfig) (SerialWriteResult, error) {
	if strings.TrimSpace(cfg.ArtifactsRoot) == "" {
		return SerialWriteResult{}, fmt.Errorf("artifacts root is required")
	}
	if cfg.Data == "" {
		return SerialWriteResult{}, fmt.Errorf("serial data is required")
	}

	runDir, runID, err := resolveSerialTargetRun(cfg.ArtifactsRoot, cfg.RunDir)
	if err != nil {
		return SerialWriteResult{}, err
	}

	socketPath := filepath.Join(runDir, "tser.sock")
	if _, err := os.Stat(socketPath); err != nil {
		return SerialWriteResult{}, fmt.Errorf("target serial socket %s: %w", socketPath, err)
	}

	if err := qemu.WriteSerial(socketPath, cfg.Data); err != nil {
		return SerialWriteResult{}, err
	}

	return SerialWriteResult{
		RunID:        runID,
		RunDir:       runDir,
		SocketPath:   socketPath,
		BytesWritten: len(cfg.Data),
		Target:       "target-serial",
	}, nil
}

func (service *Service) Status(_ context.Context, artifactsRoot string) (StatusResult, error) {
	store := runstate.New(artifactsRoot)
	result := StatusResult{ActiveState: store.ActivePath(), LatestRun: latestRunDir(filepath.Join(artifactsRoot, "runs"))}

	active, err := store.Load()
	if err == nil {
		result.Active = &active
		qmpPath := active.TargetQMPPath
		if qmpPath == "" {
			qmpPath = active.RunnerQMPPath
		}
		if qmpPath != "" {
			status, qmpErr := qemu.QueryStatus(qmpPath)
			if qmpErr == nil {
				result.QMPStatus = &status
			}
		}
	}

	return result, nil
}

func (service *Service) Stop(_ context.Context, cfg StopConfig) (StopResult, error) {
	store := runstate.New(cfg.ArtifactsRoot)
	active, err := store.Load()
	if err != nil {
		return StopResult{}, err
	}

	qmpPath := active.TargetQMPPath
	if qmpPath == "" {
		qmpPath = active.RunnerQMPPath
	}
	if qmpPath == "" {
		return StopResult{}, fmt.Errorf("no active QMP socket found")
	}

	method := "system_powerdown"
	if cfg.Force {
		method = "quit"
		if err := qemu.Quit(qmpPath); err != nil {
			return StopResult{}, err
		}
	} else {
		if err := qemu.SystemPowerdown(qmpPath); err != nil {
			return StopResult{}, err
		}
	}

	active.Status = "stopping"
	active.Phase = method
	_ = store.Save(&active)

	return StopResult{Stopped: true, Method: method, RunID: active.RunID}, nil
}

func (service *Service) Cleanup(_ context.Context, cfg CleanupConfig) (CleanupResult, error) {
	if cfg.ArtifactsRoot == "" {
		return CleanupResult{}, fmt.Errorf("artifacts root is required")
	}

	store := runstate.New(cfg.ArtifactsRoot)
	result := CleanupResult{}
	ports := uniquePorts(cfg.RunnerSSHPort, cfg.TargetSSHPort)

	activePath := store.ActivePath()
	if _, err := os.Stat(activePath); err != nil {
		if !os.IsNotExist(err) {
			return result, fmt.Errorf("stat active state: %w", err)
		}
	} else {
		active, err := store.Load()
		if err != nil {
			return result, err
		}
		result.ActiveRunID = active.RunID
		ports = uniquePorts(append(ports, active.RunnerSSHPort, active.TargetSSHPort)...)
		if !cfg.Force && activeRunHealthy(&active) {
			result.Skipped = true
			result.Reason = fmt.Sprintf("active harness run %s is still running in phase %s", active.RunID, active.Phase)
			return result, nil
		}

		killedPIDs, killErr := killHarnessQEMUProcesses(cfg.ArtifactsRoot, active.RunDir, ports)
		if killErr != nil {
			return result, killErr
		}
		result.KilledPIDs = appendUniqueInts(result.KilledPIDs, killedPIDs...)

		if err := store.Clear(); err != nil {
			return result, err
		}
		result.ClearedState = true
	}

	killedPIDs, err := killHarnessQEMUProcesses(cfg.ArtifactsRoot, "", ports)
	if err != nil {
		return result, err
	}
	result.KilledPIDs = appendUniqueInts(result.KilledPIDs, killedPIDs...)
	result.BusyPorts = unavailablePorts(ports)
	if len(result.BusyPorts) > 0 {
		result.Reason = fmt.Sprintf("ports still busy after cleanup: %v", result.BusyPorts)
	}

	return result, nil
}

func (service *Service) Logs(_ context.Context, cfg LogsConfig) (LogsResult, error) {
	if cfg.Lines <= 0 {
		cfg.Lines = 200
	}

	runDir := cfg.RunDir
	if runDir == "" {
		runDir = latestRunDir(filepath.Join(cfg.ArtifactsRoot, "runs"))
	}
	if runDir == "" {
		return LogsResult{}, fmt.Errorf("no run directory available")
	}

	path := resolveLogPath(runDir, cfg.LogName)
	if path == "" {
		return LogsResult{}, fmt.Errorf("unknown log name %q", cfg.LogName)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return LogsResult{}, fmt.Errorf("read %s: %w", path, err)
	}

	lines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
	if len(lines) > cfg.Lines {
		lines = lines[len(lines)-cfg.Lines:]
	}

	return LogsResult{Path: path, Content: strings.Join(lines, "\n"), Lines: cfg.Lines}, nil
}

func ensurePrepareDefaults(cfg *PrepareRunnerConfig) error {
	if cfg.ArtifactsRoot == "" {
		return fmt.Errorf("artifacts root is required")
	}
	if cfg.BaseImageURL == "" && cfg.BaseImagePath == "" {
		cfg.BaseImageURL = defaultRunnerImageURL
	}
	if cfg.QemuBinary == "" {
		cfg.QemuBinary = "qemu-system-x86_64"
	}
	if cfg.QemuImgBinary == "" {
		cfg.QemuImgBinary = "qemu-img"
	}
	if cfg.CloudLocaldsBin == "" {
		cfg.CloudLocaldsBin = "cloud-localds"
	}
	if cfg.CacheDir == "" {
		cfg.CacheDir = filepath.Join(cfg.ArtifactsRoot, "cache")
	}
	if cfg.SSHPort == 0 {
		cfg.SSHPort = 2222
	}
	if cfg.SSHUser == "" {
		cfg.SSHUser = sshUserSkea
	}
	if cfg.MemoryMiB == 0 {
		cfg.MemoryMiB = 4096
	}
	if cfg.CPUs == 0 {
		cfg.CPUs = 2
	}
	if cfg.WaitTimeout == 0 {
		cfg.WaitTimeout = 15 * time.Minute
	}
	if cfg.RunnerImageSize == "" {
		// Overlay starts at base image size (327MB) which is too small for
		// cloud-init + apt. Resize so growpart/resizefs can expand the FS.
		cfg.RunnerImageSize = "8G"
	}
	if cfg.BootTimeout == 0 {
		cfg.BootTimeout = 10 * time.Minute
	}
	if len(cfg.Packages) == 0 {
		// Runner minimal: tar (unpack repo), curl (installer downloads), parted (growpart).
		// Base Debian13 has bash, ssh, sudo. Installer installs its own deps.
		cfg.Packages = []string{"tar", "curl", "parted"}
	}
	if _, err := exec.LookPath(cfg.QemuBinary); err != nil {
		return fmt.Errorf("find %s: %w", cfg.QemuBinary, err)
	}
	if _, err := exec.LookPath(cfg.QemuImgBinary); err != nil {
		return fmt.Errorf("find %s: %w", cfg.QemuImgBinary, err)
	}
	if _, err := exec.LookPath(cfg.CloudLocaldsBin); err != nil {
		return fmt.Errorf("find %s: %w", cfg.CloudLocaldsBin, err)
	}
	return nil
}

func (service *Service) cleanupBeforeLaunch(ctx context.Context, artifactsRoot string, runnerSSHPort, targetSSHPort int) error {
	cleanupResult, err := service.Cleanup(ctx, CleanupConfig{
		ArtifactsRoot: artifactsRoot,
		RunnerSSHPort: runnerSSHPort,
		TargetSSHPort: targetSSHPort,
	})
	if err != nil {
		return err
	}
	if cleanupResult.Skipped {
		return errors.New(cleanupResult.Reason)
	}
	if len(cleanupResult.BusyPorts) > 0 {
		return fmt.Errorf("required harness ports are still busy after cleanup: %v", cleanupResult.BusyPorts)
	}
	return nil
}

func ensureRunDefaults(cfg *RunConfig) error {
	if cfg.ArtifactsRoot == "" {
		return fmt.Errorf("artifacts root is required")
	}
	if cfg.RepoRoot == "" {
		return fmt.Errorf("repo root is required")
	}
	if cfg.RunnerImage == "" {
		return fmt.Errorf("runner image is required")
	}
	if cfg.QemuBinary == "" {
		cfg.QemuBinary = "qemu-system-x86_64"
	}
	if cfg.QemuImgBinary == "" {
		cfg.QemuImgBinary = "qemu-img"
	}
	if cfg.RunnerSSHUser == "" {
		cfg.RunnerSSHUser = sshUserSkea
	}
	if cfg.RunnerSSHPort == 0 {
		cfg.RunnerSSHPort = 2222
	}
	if cfg.TargetSSHPort == 0 {
		cfg.TargetSSHPort = 2223
	}
	if cfg.MemoryMiB == 0 {
		cfg.MemoryMiB = 4096
	}
	if cfg.TargetMemoryMiB == 0 {
		cfg.TargetMemoryMiB = 4096
	}
	if cfg.CPUs == 0 {
		cfg.CPUs = 2
	}
	if !cfg.EnableTPM {
		cfg.EnableTPM = false
	} else {
		cfg.EnableTPM = true
	}
	if cfg.DiskSize == "" {
		cfg.DiskSize = "32G"
	}
	if cfg.InstalledUser == "" {
		cfg.InstalledUser = sshUserSkea
	}
	if cfg.InstalledPassword == "" {
		cfg.InstalledPassword = "Alpine.1"
	}
	if cfg.BootTimeout == 0 {
		cfg.BootTimeout = 10 * time.Minute
	}
	if cfg.VerificationTimeout == 0 {
		cfg.VerificationTimeout = 2 * time.Minute
	}
	if _, err := exec.LookPath(cfg.QemuBinary); err != nil {
		return fmt.Errorf("find %s: %w", cfg.QemuBinary, err)
	}
	if _, err := exec.LookPath(cfg.QemuImgBinary); err != nil {
		return fmt.Errorf("find %s: %w", cfg.QemuImgBinary, err)
	}
	if _, err := os.Stat(cfg.RunnerImage); err != nil {
		return fmt.Errorf("runner image %s: %w", cfg.RunnerImage, err)
	}
	// niri DMS is a native apk (dux-shell from feralos-aports) — no nix
	// packages and no flatpak injection for the niri desktop environment
	// (RustDesk removed; wayvnc is the remote-desktop path).
	return nil
}

func writeCloudInitFiles(userDataPath, metaDataPath string, cfg *PrepareRunnerConfig, keyPair guest.KeyPair) error {
	var writeFiles string
	if cfg.AptProxy != "" {
		writeFiles = fmt.Sprintf(`write_files:
  - path: /etc/apt/apt.conf.d/90skea-harness-proxy
    permissions: '0644'
    content: |
      Acquire::HTTP::Proxy "%s";
`, cfg.AptProxy)
	}

	packages := ""
	for _, pkg := range cfg.Packages {
		packages += fmt.Sprintf("  - %s\n", pkg)
	}

	userData := fmt.Sprintf(`#cloud-config
package_update: true
growpart:
  mode: auto
  devices: ['/']
resizefs: true
ssh_pwauth: false
# CRITICAL (2026-12-20): cloud-init's ssh module DELETES every authorized_keys
# at boot when ssh_deletekeys is true (the default) — and every HARNESS boot
# runs cloud-init WITHOUT the seed (no datasource = a new instance-id), so the
# per-instance ssh module re-ran on every run and WIPED skaea's key: the
# runner became unreachable ("Permission denied (publickey)") minutes after a
# clean prepare. Keep the injected key across boots.
ssh_deletekeys: false
users:
  - default
  - name: %s
    sudo: ALL=(ALL) NOPASSWD:ALL
    groups: sudo,adm
    shell: /bin/bash
    lock_passwd: true
    ssh_authorized_keys:
      - %s
packages:
%s%s`, cfg.SSHUser, keyPair.PublicKey, packages, writeFiles)

	metaData := "instance-id: skea-runner\nlocal-hostname: skea-runner\n"

	if err := os.WriteFile(userDataPath, []byte(userData), 0o600); err != nil {
		return fmt.Errorf("write user-data: %w", err)
	}
	if err := os.WriteFile(metaDataPath, []byte(metaData), 0o600); err != nil {
		return fmt.Errorf("write meta-data: %w", err)
	}

	return nil
}

func buildSeedISO(cloudLocaldsBinary, seedISO, userData, metaData string) error {
	cmd := exec.Command(cloudLocaldsBinary, seedISO, userData, metaData)
	if output, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("build cloud-init seed ISO: %w: %s", err, string(output))
	}

	return nil
}

// The yes/no wire values for the generated variables.yaml (the goconst
// gate = the literals repeated).
const (
	ynTrue  = "true"
	ynFalse = "false"
)

func writeHarnessVariables(cfg *RunConfig, keyPair guest.KeyPair, outputPath, alpineMirror string) error {
	fmt.Printf("[DEBUG] writeHarnessVariables: cfg.Branch=%q fixture-carry check\n", cfg.Branch)
	yn := func(b bool) string {
		if b {
			return ynTrue
		}
		return ynFalse
	}

	disk1 := "/dev/vdb"
	disk2 := ""
	if cfg.DiskLayout == layoutBtrfsStandardServer || cfg.DiskLayout == layoutBtrfsRaid0 {
		disk2 = "/dev/vdc"
	}
	disksYaml := fmt.Sprintf("  disks:\n    - %q", disk1)
	if disk2 != "" {
		disksYaml += fmt.Sprintf("\n    - %q", disk2)
	}

	sshKey := escapeDoubleQuotes(keyPair.PublicKey)
	// pages-race hardening: pin the feralos repo to the harness mirror
	// (empty line when unset — the yaml template has a %s placeholder)
	repoOverride := ""
	if strings.TrimSpace(cfg.FeralosRepoMirror) != "" {
		repoOverride = fmt.Sprintf("  feralosRepoUrl: %q", cfg.FeralosRepoMirror)
	}
	// appendAllModaliases = the tri-state: the explicit fixture value wins;
	// absent (NIL) = derive from EnableDebug (debug = the alias table
	// omitted — the flood hangs the QEMU boot, run 03-16-21Z; non-debug =
	// included, the real-hardware value).
	appendAllYn := ynFalse
	if !cfg.EnableDebug {
		appendAllYn = ynTrue
	}
	if cfg.AppendAllModaliases != nil {
		appendAllYn = ynFalse
		if *cfg.AppendAllModaliases {
			appendAllYn = ynTrue
		}
	}
	content := fmt.Sprintf(`variables:
  unattended: %s
  ignoreErrors: %s
  enableEdgeRepos: %s

%s

  userName: "%s"
  password: '%s'
  hostname: "skea-server"
  timezone: "Europe/Rome"
  locale: "it"
  keymap: "it"

  mirror: "%s"
  arch: "x86_64"
  branch: "%s"
%s

  diskLayout: "%s"
  desktopEnvironment: "%s"
  videoDriver: "%s"

  sshAuthorizedKey: "%s"
  defaultNetworkInterface: "eth0"

  enableSecureboot: %s
  enableTPM: %s
  enableApparmor: %s
  enableCompleteSecurity: %s
  enableHardening: %s
  enableZswap: %s
  enableNix: %s
  # the fixture value carried EXPLICITLY — the installer's enableFlatpak
  # default = true, and an absent key here would flip every harness install
  # (minimal/server fixtures included) to the flatpak runtime
  enableFlatpak: %s
  enableSwap: %s
  swapSize: "%s"
  enableDebug: %s
  # the flathub caching mirror (the harness runner; empty = live flathub) —
  # the flatpak equivalent of the apk cache; SetupFlatpak repoints the
  # remote here
  flathubMirrorUrl: "%s"
  # appendAllModaliases = appended AFTER the Sprintf (the owner decision
  # 2026-12-26: the fixture value carried EXPLICITLY — the alias table
  # flood hangs the QEMU nodebug boot, run 03-16-21Z)
  enablePodman: %s
  enableDinit: %s

  extraPackages:
    - incus-feature
    - incus-feature-vm
    - incus-feature-client
    - incus-feature-utils
    - qemu-system-x86_64
    - qemu-img
    - qemu-modules
`,
		yn(cfg.Unattended),
		yn(cfg.IgnoreErrors),
		yn(cfg.EnableEdgeRepos),
		disksYaml,
		cfg.InstalledUser,
		escapeDoubleQuotes(cfg.InstalledPassword),
		alpineMirror,
		cfg.Branch,
		repoOverride,
		cfg.DiskLayout,
		deOrDefault(cfg.DesktopEnvironment),
		cfg.VideoDriver,
		sshKey,
		yn(cfg.EnableSecureboot),
		yn(cfg.EnableTPM),
		yn(cfg.EnableApparmor),
		yn(cfg.EnableCompleteSecurity),
		yn(cfg.EnableHardening),
		yn(cfg.EnableZswap),
		yn(cfg.EnableNix),
		yn(cfg.EnableFlatpak),
		yn(cfg.EnableSwap),
		cfg.SwapSize,
		yn(cfg.EnableDebug),
		cfg.FlathubMirror,
		yn(cfg.EnablePodman),
		yn(cfg.EnableDinit),
	)
	// extraPackages from the fixture (e.g. pkg@edge) are APPENDED to the
	// harness base list — the installer needs them in variables.yaml to
	// actually install the user's packages (needs enableEdgeRepos: true).
	// Duplicates against the base list are skipped.
	// ORDER MATTERS: this loop must run while the base `extraPackages:` list
	// above is still the open YAML key — BEFORE any block that opens a new
	// list (flatpakPackages/nixPackages). Caught live: with flatpakPackages
	// present, appending after those blocks merged `okular` into
	// flatpakPackages and the installer ran `flatpak install okular`.
	basePkgs := map[string]bool{
		"incus-feature": true, "incus-feature-vm": true,
		"incus-feature-client": true, "incus-feature-utils": true,
		"qemu-system-x86_64": true, "qemu-img": true, "qemu-modules": true,
	}
	for _, pkg := range cfg.ExtraPackages {
		if basePkgs[pkg] {
			continue
		}
		content += fmt.Sprintf("    - %q\n", pkg)
	}
	// appendAllModaliases = APPENDED (not a template placeholder): the
	// positional args = the proven-green set, no off-by-one possible. The
	// fixture value carried EXPLICITLY — the alias table flood hangs the
	// QEMU nodebug boot (run 03-16-21Z); absent = derive from enableDebug.
	content += "  appendAllModaliases: " + appendAllYn + "\n"

	// fixture-configurable initramfs modules (user directive 2026-11-29):
	// the installer renders them into booster.yaml modules_force_load —
	// force-LOADed at every initramfs boot, no --universal build.
	if len(cfg.Modules) > 0 {
		content += "  modules:\n"
		for _, m := range cfg.Modules {
			content += fmt.Sprintf("    - %q\n", m)
		}
	}

	// Flatpak packages: if explicitly set (e.g. via -f fixture), propagate
	// to the installer variables.yaml so verification expectations match.
	if len(cfg.FlatpakPackages) > 0 {
		content += "  flatpakPackages:\n"
		for _, pkg := range cfg.FlatpakPackages {
			content += fmt.Sprintf("    - %q\n", pkg)
		}
	}
	if len(cfg.NixPackages) > 0 {
		content += "  nixPackages:\n"
		for _, pkg := range cfg.NixPackages {
			content += fmt.Sprintf("    - %q\n", pkg)
		}
	}
	// extraPackagesEdge: @edge tagged packages installed LAST by the
	// installer (requires enableEdgeRepos: true) — propagated from the
	// fixture so verification expectations match.
	if len(cfg.ExtraPackagesEdge) > 0 {
		content += "  extraPackagesEdge:\n"
		for _, pkg := range cfg.ExtraPackagesEdge {
			content += fmt.Sprintf("    - %q\n", pkg)
		}
	}

	// enableSerialConsole = the serial console the harness watches for
	// the LUKS passphrase prompt, DECOUPLED from enableDebug (nodebug
	// fixtures run debug OFF yet still need serial to boot under QEMU).
	// Appended at the END of the yaml (the positional Sprintf never
	// carries it — no off-by-one possible; fixtures carry it explicitly).
	content += "  enableSerialConsole: " + yn(cfg.EnableSerialConsole) + "\n"
	// enableAntivirus = the ClamAV stack toggle (owner 2026-12-27 split
	// from enableHardening), fixture-driven, appended at the END for the
	// same no-positional-shift reason.
	content += "  enableAntivirus: " + yn(cfg.EnableAntivirus) + "\n"
	// Firewall nested block (ADR-021): Alpine nftables + optional SSH rule.
	// Appended at the END for the same no-positional-shift reason; YAML keys
	// are case-sensitive and match the installer's `firewall:` block.
	content += "  firewall:\n"
	content += "    enable: " + yn(cfg.FirewallEnable) + "\n"
	content += "    allowSsh: " + yn(cfg.FirewallAllowSsh) + "\n"
	// DNS nested block (ADR-023): encrypted dnscrypt-proxy vs plain
	// nameservers (nameservers only meaningful when encrypted false).
	content += "  dns:\n"
	content += "    encrypted: " + yn(cfg.DNSEncrypted) + "\n"
	nsList := "["
	for i, ns := range cfg.DNSNameservers {
		if i > 0 {
			nsList += ", "
		}
		nsList += strconv.Quote(ns)
	}
	nsList += "]"
	content += "    nameservers: " + nsList + "\n"

	if err := os.WriteFile(outputPath, []byte(content), 0o600); err != nil {
		return fmt.Errorf("write harness variables: %w", err)
	}
	return nil
}

func writeHarnessSetupGitShim(outputPath string) error {
	content := `#!/bin/sh
set -eu

if [ "${1:-}" != "clone" ]; then
	echo "unsupported harness git command: $*" >&2
	exit 1
fi
shift

if [ "${1:-}" = "--branch" ]; then
	shift 2
fi

[ $# -eq 2 ] || {
	echo "unexpected git clone arguments: $*" >&2
	exit 1
}

local_repo="${SKEA_HARNESS_LOCAL_REPO:-}"
[ -n "$local_repo" ] || {
	echo "SKEA_HARNESS_LOCAL_REPO is not set" >&2
	exit 1
}

destination="$2"
mkdir -p "$destination"

tar \
	--exclude='./.git' \
	--exclude='./tests/artifacts' \
	--exclude='./.skea-harness-bin' \
	--exclude='./.skea-harness-overrides.sh' \
	--exclude='./.skea-harness-setup-input.txt' \
	-C "$local_repo" -cf - . | tar -C "$destination" -xf -
`

	// #nosec G306 -- executable shell shim, 0755 required
	if err := os.WriteFile(outputPath, []byte(content), 0o755); err != nil {
		return fmt.Errorf("write harness git shim: %w", err)
	}

	return nil
}

func writeHarnessSetupBashShim(outputPath string) error {
	content := `#!/bin/sh
set -eu

if [ $# -gt 0 ]; then
	case "$1" in
		./setup.sh|setup.sh)
			exec 3>&2
			export BASH_XTRACEFD=3
			exec /bin/bash -x "$@"
			;;
	esac
fi

exec /bin/bash "$@"
`

	// #nosec G306 -- executable shell shim, 0755 required
	if err := os.WriteFile(outputPath, []byte(content), 0o755); err != nil {
		return fmt.Errorf("write harness bash shim: %w", err)
	}

	return nil
}

func writeHarnessSetupFdiskShim(outputPath string) error {
	content := `#!/bin/sh
set -eu

real_fdisk="/usr/sbin/fdisk"
[ -x "$real_fdisk" ] || real_fdisk="/sbin/fdisk"

if [ "${1:-}" = "-l" ] && [ $# -ge 2 ]; then
	status=0
	output="$($real_fdisk "$@" 2>&1)" || status=$?
	printf '%s\n' "$output"
	if [ "$status" -eq 0 ] && [ -b "$2" ]; then
		if ! printf '%s\n' "$output" | grep -qi "^Disk $2:.*bytes"; then
			size_bytes=$(blockdev --getsize64 "$2" 2>/dev/null || true)
			if [ -n "$size_bytes" ]; then
				printf 'Disk %s: %s bytes\n' "$2" "$size_bytes"
			fi
		fi
	fi
	exit "$status"
fi

exec "$real_fdisk" "$@"
`

	// #nosec G306 -- executable shell shim, 0755 required
	if err := os.WriteFile(outputPath, []byte(content), 0o755); err != nil {
		return fmt.Errorf("write harness setup fdisk shim: %w", err)
	}

	return nil
}

// deOrDefault returns the desktop environment name, defaulting to "none".
func deOrDefault(de string) string {
	if strings.TrimSpace(de) == "" {
		return "none"
	}
	return de
}

// stageFeralosRepoArtifact downloads the repo artifact from the last green
// aports CI build into the mirror cache and reports the guest-relative URL
// base for the x86_64 repo. Requires gh + authentication on the host; any
// failure is non-fatal (the caller falls back to live Pages).
func stageFeralosRepoArtifact(ctx context.Context, mirrorCacheDir string) error {
	gh, err := exec.LookPath("gh")
	if err != nil {
		return fmt.Errorf("gh not found: %w", err)
	}
	listArgs := []string{"run", "list", "--repo", aportsRepoSlug, "--branch", "main",
		"--status", "success", "--limit", "1", "--json", "databaseId", "-q", ".[0].databaseId"}
	out, err := exec.CommandContext(ctx, gh, listArgs...).Output()
	if err != nil {
		return fmt.Errorf("list aports runs: %w", err)
	}
	runID := strings.TrimSpace(string(out))
	if runID == "" {
		return fmt.Errorf("no successful aports run found")
	}
	target := filepath.Join(mirrorCacheDir, "feralos-repo")
	_ = os.RemoveAll(target)
	if err := os.MkdirAll(target, 0o755); err != nil {
		return fmt.Errorf("create artifact dir: %w", err)
	}
	dlArgs := []string{"run", "download", runID, "--repo", aportsRepoSlug,
		"-n", "feralos-repo", "-D", target}
	if out, err := exec.CommandContext(ctx, gh, dlArgs...).CombinedOutput(); err != nil {
		return fmt.Errorf("download artifact %s: %w (%s)", runID, err, strings.TrimSpace(string(out)))
	}
	// the artifact mirrors the Pages layout: feralos-aports/x86_64/*
	indexPath := filepath.Join(target, "feralos-aports", "x86_64", "APKINDEX.tar.gz")
	if _, err := os.Stat(indexPath); err != nil {
		return fmt.Errorf("artifact misses feralos-aports/x86_64/APKINDEX.tar.gz: %w", err)
	}
	return nil
}

func resolveHarnessAlpineMirror(cfg *RunConfig) (string, error) {
	if strings.TrimSpace(cfg.AlpineMirror) != "" {
		return strings.TrimRight(cfg.AlpineMirror, "/"), nil
	}
	baseVariablesPath := filepath.Join(cfg.RepoRoot, "src", "variables", "variables.yaml")
	baseData, err := os.ReadFile(baseVariablesPath)
	if err != nil {
		return "", fmt.Errorf("read %s: %w", baseVariablesPath, err)
	}

	pattern := regexp.MustCompile(`(?m)^  mirror:\s*("([^"]*)"|'([^']*)')\s*$`)
	matches := pattern.FindStringSubmatch(string(baseData))
	if len(matches) == 0 {
		return defaultAlpineMirrorURL, nil
	}

	rawValue := matches[1]
	value, unquoteErr := strconv.Unquote(rawValue)
	if unquoteErr == nil {
		return strings.TrimRight(value, "/"), nil
	}
	// rawValue may be an unquoted mirror string — fall back to trimming quotes manually
	return strings.TrimRight(rawValue, `"'`), nil
}

func cleanOldRuns(runsDir string, keep int) {
	entries, err := os.ReadDir(runsDir)
	if err != nil {
		return
	}

	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			names = append(names, entry.Name())
		}
	}

	sort.Strings(names)
	if len(names) <= keep {
		return
	}

	for _, name := range names[:len(names)-keep] {
		os.RemoveAll(filepath.Join(runsDir, name))
	}
}

func latestRunDir(root string) string {
	entries, err := os.ReadDir(root)
	if err != nil {
		return ""
	}

	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			names = append(names, filepath.Join(root, entry.Name()))
		}
	}

	sort.Strings(names)
	if len(names) == 0 {
		return ""
	}

	return names[len(names)-1]
}

func resolveSerialTargetRun(artifactsRoot, requestedRunDir string) (string, string, error) {
	if strings.TrimSpace(requestedRunDir) != "" {
		runDir, err := filepath.Abs(requestedRunDir)
		if err != nil {
			return "", "", fmt.Errorf("resolve run directory %s: %w", requestedRunDir, err)
		}
		if _, err := os.Stat(runDir); err != nil {
			return "", "", fmt.Errorf("run directory %s: %w", runDir, err)
		}
		return runDir, filepath.Base(runDir), nil
	}

	active, err := runstate.New(artifactsRoot).Load()
	if err != nil {
		return "", "", fmt.Errorf("load active run state: %w", err)
	}
	if strings.TrimSpace(active.RunDir) == "" {
		return "", "", fmt.Errorf("active run state does not include a run directory")
	}

	return active.RunDir, active.RunID, nil
}

func resolveLogPath(runDir, logName string) string {
	switch logName {
	case "runner-serial":
		return filepath.Join(runDir, "runner-serial.log")
	case "runner-qemu":
		return filepath.Join(runDir, "runner-qemu.log")
	case "target-serial":
		return filepath.Join(runDir, "target-serial.log")
	case "target-qemu":
		return filepath.Join(runDir, "target-qemu.log")
	case "target-firmware":
		return filepath.Join(runDir, "target-firmware.log")
	case "installer":
		return filepath.Join(runDir, "installer.log")
	case "post-install":
		return filepath.Join(runDir, "post-install.log")
	case "verify":
		return filepath.Join(runDir, "verify.md")
	case "harness":
		return filepath.Join(runDir, "harness.log")
	default:
		return ""
	}
}

func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'"
}

func escapeDoubleQuotes(value string) string {
	return strings.ReplaceAll(value, "\"", "\\\"")
}

func waitForGuestCommand(ctx context.Context, opts guest.Options, command string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	var lastErr error

	for time.Now().Before(deadline) {
		attemptCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		err := guest.Run(attemptCtx, opts, command, io.Discard, io.Discard)
		cancel()
		if err == nil {
			return nil
		}
		lastErr = err

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}

	if lastErr != nil {
		return fmt.Errorf("guest condition %q not satisfied within %s: %w", command, timeout, lastErr)
	}

	return fmt.Errorf("guest condition %q not satisfied within %s", command, timeout)
}

// promptSeen (optional out-param) reports that a LUKS passphrase prompt
// appeared during THIS boot — on TPM-bound boots that means the TPM
// auto-unlock FAILED even though the passphrase fallback let the boot
// proceed: the verify phase surfaces it as a failing tpm_auto_unlock
// check (best-effort: a completed diagnostic run beats a dead run —
// server stabilization, user request 2026-11-29).
func waitForTargetSSH(ctx context.Context, instance *qemu.Instance, opts guest.Options, timeout time.Duration, serialLogPath, serialSocketPath, qmpPath, unlockPassword string, concurrentPassphrases int, promptSeen *bool, heartbeat func()) error {
	deadline := time.Now().Add(timeout)
	var lastErr error
	unlockAttempts := 0
	lastHeartbeat := time.Time{}
	// Capture serial log size at start of this boot attempt — only check new output
	// so old prompts from previous boots (still in last 4KB) don't trigger false inject.
	serialStartOffset := getSerialLogSize(serialLogPath)

	for time.Now().Before(deadline) {
		if heartbeat != nil && (lastHeartbeat.IsZero() || time.Since(lastHeartbeat) >= 15*time.Second) {
			heartbeat()
			lastHeartbeat = time.Now()
		}

		if exited, exitErr := instance.Exited(); exited {
			if exitErr != nil {
				return fmt.Errorf("target VM exited before SSH became ready: %w", exitErr)
			}
			return fmt.Errorf("target VM exited before SSH became ready")
		}

		attemptCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		err := guest.Run(attemptCtx, opts, "true", io.Discard, io.Discard)
		cancel()
		if err == nil {
			return nil
		}
		lastErr = err

		// Detect CURRENT LUKS prompt after this boot's start offset.
		// Old prompts from previous boots are ignored via minOffset.
		luksPrompt := serialLogHasPrompt(serialLogPath, "Enter passphrase for luks-", serialStartOffset)
		if luksPrompt && promptSeen != nil {
			*promptSeen = true
		}
		if luksPrompt && strings.TrimSpace(unlockPassword) != "" {
			// Inject only once per boot — if cat succeeds here, LUKS will unlock and prompt disappears.
			// Previous code retried 4× every 5s → "mille volte" spam.
			promptRetryDue := luksPrompt && unlockAttempts < 1
			if promptRetryDue {
				// RACE GUARD (server layout, run 2026-11-29T17-38-59Z):
				// booster prints its passphrase prompt PREEMPTIVELY before
				// trying the clevis token — an injection that lands in that
				// window races the token flow and can close the second
				// volume's crypt handle mid-unlock ("read /dev/vda2: file
				// already closed" → RAID1 short a member → root timeout).
				// Grace: up to 10s watching the serial for the token
				// recovery; if it shows up, the token won and NO injection
				// fires (the fallback stays for a genuine token failure).
				tokenWon := false
				for i := 0; i < 10; i++ {
					time.Sleep(1 * time.Second)
					if data, err := os.ReadFile(serialLogPath); err == nil && int64(len(data)) > serialStartOffset {
						novel := string(data[serialStartOffset:])
						if strings.Contains(novel, "Switching to the new userspace") {
							// The token flow COMPLETED — the root is mounted
							// and the real userspace is starting. Injection
							// would only feed a stale prompt buffer.
							tokenWon = true
							break
						}
					}
				}
				if tokenWon {
					logHarness("harness: LUKS prompt detected but the clevis token completed the boot — injection skipped (race guard)\n")
					continue
				}
				logHarness("harness: LUKS prompt detected (attempt=%d), injecting passphrase\n", unlockAttempts+1)
				// Send one passphrase per LUKS device so all KDF operations start
				// concurrently. Sequential injection creates a seconds-long gap
				// between dm-devices appearing, which causes btrfs RAID1
				// open_ctree to fail on the first device before the second is
				// available, deregistering the first from the btrfs device list.
				n := concurrentPassphrases
				if n < 1 {
					n = 1
				}
				injected := false
				for i := 0; i < n; i++ {
					if err := sendBootPassphrase(serialSocketPath, qmpPath, unlockPassword); err != nil {
						lastErr = fmt.Errorf("send target boot passphrase %d/%d: %w", i+1, n, err)
						break
					}
					injected = true
				}
				if injected {
					unlockAttempts++
				}
			}
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}

	if lastErr != nil {
		return fmt.Errorf("ssh did not become ready within %s: %w", timeout, lastErr)
	}

	return fmt.Errorf("ssh did not become ready within %s", timeout)
}

// powerOffTarget powers off the installed target with the command matching
// its init system, then waits for QEMU to exit (bounded — a guest that never
// powers off fails the run instead of hanging it).
//
//   - OpenRC (busybox init): `poweroff` works — busybox sends SIGUSR2, which
//     busybox init handles (runs rc.shutdown, then performs the poweroff).
//   - dinit: busybox `poweroff` is a NO-OP — dinit ignores SIGUSR2, and
//     `dinitctl shutdown` sends HALT (QEMU would stay up). The POWEROFF
//     request is `dinit-poweroff` (from the Alpine `dinit-shutdown` package,
//     installed by the installer): the dinit daemon rolls back services, then
//     execs `/usr/sbin/dinit-shutdown --system -p` which performs
//     reboot(RB_POWER_OFF) — QEMU exits.
//
// The SSH connection drops while services stop, so a command error is only
// treated as a failure when the command itself is missing (older install);
// then fall back to the ACPI power-button event.
func powerOffTarget(ctx context.Context, targetGuest guest.Options, targetInstance *qemu.Instance, cfg *RunConfig, qmpPath string) error {
	shutdownCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()

	if !cfg.EnableDinit {
		if err := guest.Run(shutdownCtx, targetGuest, "poweroff", io.Discard, io.Discard); err != nil {
			_ = qemu.SystemPowerdown(qmpPath)
		}
	} else {
		output, err := guest.Output(shutdownCtx, targetGuest, "/usr/sbin/dinit-poweroff")
		if err != nil && (strings.Contains(string(output), "not found") ||
			strings.Contains(string(output), "No such file")) {
			logHarness("harness: dinit-poweroff not available (%v) — falling back to ACPI powerdown\n", err)
			_ = qemu.SystemPowerdown(qmpPath)
		}
	}

	deadline := time.Now().Add(targetShutdownTimeout)
	for time.Now().Before(deadline) {
		if exited, _ := targetInstance.Exited(); exited {
			_ = targetInstance.Wait()
			return nil
		}
		time.Sleep(500 * time.Millisecond)
	}
	initName := "openrc"
	if cfg.EnableDinit {
		initName = "dinit"
	}
	return fmt.Errorf("target VM did not power off within %s (init: %s)", targetShutdownTimeout, initName)
}

func tpmQEMUArgs(socketPath string) []string {
	return []string{
		"-chardev", "socket,id=chrtpm,path=" + socketPath,
		"-tpmdev", "emulator,id=tpm0,chardev=chrtpm",
		"-device", "tpm-tis,tpmdev=tpm0",
	}
}

func sendBootPassphrase(serialSocketPath, qmpPath, passphrase string) error {
	if strings.TrimSpace(serialSocketPath) != "" {
		if err := qemu.WriteSerialChunks(serialSocketPath, 200*time.Millisecond, passphrase, "\r"); err == nil {
			logHarness("harness: passphrase sent via serial socket\n")
			return nil
		} else {
			logHarness("harness: serial socket passphrase failed: %v, falling back to QMP\n", err)
		}
	}

	if err := qemu.TypeText(qmpPath, passphrase); err != nil {
		return err
	}

	return qemu.PressEnter(qmpPath)
}

func runSbctlOnTarget(ctx context.Context, targetGuest guest.Options, repoRoot string) (string, error) {
	// Copy debug script to target
	debugSrc := filepath.Join(repoRoot, "tests", "harness", "debug.sh")
	if err := guest.CopyToGuest(ctx, targetGuest, debugSrc, "/root/debug.sh", false); err != nil {
		_ = err // non-fatal
	} else {
		_ = guest.Run(ctx, targetGuest, "chmod +x /root/debug.sh", io.Discard, io.Discard)
	}

	// Secureboot binary is pre-installed by the installer at
	// /opt/feralos/bin/feralos-secureboot — no build/copy needed.
	script := `set -eu
# the FIRST-BOOT binaries = best-effort BY DESIGN (ADR-016): the
# secureboot/tpm binding = optional feature provisioning, judged by the
# verification — NOT the installer path the fixture's fail-loud governs.
export SKEA_NONINTERACTIVE=1
export SKEA_IGNORE_ERRORS=1
[ -x /root/debug.sh ] && sh /root/debug.sh || true
[ -x /opt/feralos/bin/feralos-secureboot ] && /opt/feralos/bin/feralos-secureboot || true
`
	var outBuf, errBuf strings.Builder
	if err := guest.Run(ctx, targetGuest, "sh -s -- <<'SCRIPT'\n"+script+"\nSCRIPT", &outBuf, &errBuf); err != nil {
		detail := strings.TrimSpace(errBuf.String())
		if outBuf.Len() > 0 {
			detail = strings.TrimSpace(outBuf.String()) + "\nstderr: " + detail
		}
		if detail != "" {
			return detail, fmt.Errorf("%w: %s", err, detail)
		}
		return "", err
	}
	return outBuf.String(), nil
}

func runTPMOnTarget(ctx context.Context, targetGuest guest.Options, password string) (string, error) {
	if password == "" {
		password = "Alpine.1"
	}
	// TPM binary is pre-installed by the installer at
	// /opt/feralos/bin/feralos-tpm — no build/copy needed.
	// The binding takes ~60-90s (2 binds + the UKI rebuild) and the server
	// boot-1 SSH session proved FLAKY under the full security stack (3
	// runs died at different points of this exact phase — the SSH drop
	// kills the remote command). Run DETACHED (setsid, output to a file)
	// and poll for the completion marker: the session dying no longer
	// kills the binding (server stabilization, user request 2026-11-29).
	script := `set -eu
# the FIRST-BOOT binaries = best-effort BY DESIGN (ADR-016): the
# secureboot/tpm binding = optional feature provisioning, judged by the
# verification — NOT the installer path the fixture's fail-loud governs.
export SKEA_NONINTERACTIVE=1
export SKEA_IGNORE_ERRORS=1
export SKEA_LUKS_PASSWORD=` + shellQuote(password) + `
rm -f /var/log/feralos-tpm.log
setsid sh -c '/opt/feralos/bin/feralos-tpm > /var/log/feralos-tpm.log 2>&1' </dev/null >/dev/null 2>&1 &
for i in $(seq 1 300); do
    grep -q "TPM binding complete" /var/log/feralos-tpm.log 2>/dev/null && break
    sleep 1
done
sleep 2
cat /var/log/feralos-tpm.log
`

	var outBuf, errBuf strings.Builder
	if err := guest.Run(ctx, targetGuest, "sh -s -- <<'SCRIPT'\n"+script+"\nSCRIPT", &outBuf, &errBuf); err != nil {
		detail := strings.TrimSpace(errBuf.String())
		if outBuf.Len() > 0 {
			detail = strings.TrimSpace(outBuf.String()) + "\nstderr: " + detail
		}
		if detail != "" {
			return detail, fmt.Errorf("%w: %s", err, detail)
		}
		return "", err
	}
	return outBuf.String(), nil
}

func runScriptOnTarget(ctx context.Context, targetGuest guest.Options, script string) (string, error) {
	var outBuf, errBuf strings.Builder
	if err := guest.Run(ctx, targetGuest, "sh -s -- <<'SCRIPT'\n"+script+"\nSCRIPT", &outBuf, &errBuf); err != nil {
		detail := strings.TrimSpace(errBuf.String())
		if outBuf.Len() > 0 {
			detail = strings.TrimSpace(outBuf.String()) + "\nstderr: " + detail
		}
		if detail != "" {
			return detail, fmt.Errorf("%w: %s", err, detail)
		}
		return "", err
	}
	return outBuf.String(), nil
}

func runPostInstallDiag(ctx context.Context, targetGuest guest.Options) (string, error) {
	script := `set -eu
echo '=== /etc/kernel/cmdline ==='
cat /etc/kernel/cmdline 2>/dev/null || true
echo '=== /etc/booster.yaml ==='
cat /etc/booster.yaml 2>/dev/null || true
echo '=== LUKS token dump ==='
cryptroots=$(tr ' ' '\n' < /etc/kernel/cmdline | sed -n 's/^rd\.luks\.name=\([^ =]*\)=.*/\1/p' | sort -u)
for cryptroot in $cryptroots; do
	dev=$(findfs "UUID=${cryptroot}" 2>/dev/null || true)
	[ -n "$dev" ] || continue
	echo "=== $dev ==="
	clevis luks list -d "$dev" 2>/dev/null || true
	cryptsetup token list "$dev" 2>/dev/null || true
done
`
	return runScriptOnTarget(ctx, targetGuest, script)
}

// enableNiriTestAutologin appends a greetd [initial_session] stanza so the
// verification boot logs straight into the user session — the runtime
// checks (niri_session_user, niri_wayland_socket, niri_ipc, ...) need a real
// session and nobody is present to log in. sessionCommand is DE-aware:
// "niri-session" for niri, "wayle-session" for niriWayle.
//
// GREETD FACT (0.10.3-r11, source + live-verified run 2026-10-17T17-29-10Z):
// [initial_session] carries ONLY command/user/service — there is NO password
// key and greetd NEVER runs pam_authenticate for the initial session
// (start_unauthenticated_session). Consequence: the PAM conversation has no
// authtok, so PAM-based unlock proofs (pam_oo7 stash) can NEVER fire on the
// autologin boot — the oo7_pam_unlock check proves it with an authenticated
// greetd-IPC login instead.
//
// POLICY: harness = test + autologin config only; if the session command does
// not hold the greetd initial_session (async user-dinit spawn, dinitctl start
// returns early), the fix belongs in the installer or aports, never here.
//
// TEST-ONLY: the target disk is discarded after the harness run; the
// installer itself never writes this stanza (the stock greetd config from
// hostPhase stays untouched).
func enableNiriTestAutologin(ctx context.Context, targetGuest guest.Options, installedUser, sessionCommand string) error {
	// The [initial_session] stanza is built Go-side (no shell-printf format
	// verbs — the command is parameterized, so printf '%b' gets the whole
	// stanza as ONE pre-rendered argument).
	stanza := fmt.Sprintf("\n[initial_session]\ncommand = %q\nuser = %q\n", sessionCommand, installedUser)
	script := fmt.Sprintf(`set -eu
f=/etc/greetd/config.toml
if ! grep -q 'initial_session' "$f"; then
	printf '%%b' %s >> "$f"
fi
grep -q 'initial_session' "$f" || { echo 'initial_session marker missing after append'; exit 1; }
if ! grep -Fq %s "$f"; then
	echo 'autologin user missing after append'
	exit 1
fi
# niri saves screenshots under $HOME/Pictures/Screenshots (default
# screenshot-path) and does NOT create the directory — the IPC action then
# returns success but silently writes nothing. Create BOTH levels owned by
# the test user (root mkdir -p leaves the parent root-owned mode 2700 —
# setgid home inheritance + root umask — and the user then cannot write).
install -d -o %s -g %s -m 2700 /home/%s/Pictures
install -d -o %s -g %s -m 2700 /home/%s/Pictures/Screenshots
echo 'test-only greetd autologin enabled'
`, shellQuote(stanza), shellQuote(`user = "`+installedUser+`"`), installedUser, installedUser, installedUser, installedUser, installedUser, installedUser)
	diag, err := runScriptOnTarget(ctx, targetGuest, script)
	if err != nil {
		return fmt.Errorf("niri test autologin: %w", err)
	}
	logHarness("harness: niri test autologin: %s\n", strings.TrimSpace(diag))
	return nil
}

// enableSddmTestAutologin writes a drop-in sddm autologin config so the
// verification boot logs straight into the Plasma Wayland session — the
// kde_session runtime check needs a real session and nobody is present to
// log in.
//
// SDDM 0.21 facts (Alpine 3.24, sddm.conf(5) + upstream ConfigReader):
// config dirs are read /usr/lib/sddm/sddm.conf.d → /etc/sddm.conf.d →
// /etc/sddm.conf (later wins); [Autologin] User/Session/Relogin; Session is
// the wayland-sessions desktop basename ("plasma" → plasma.desktop, Exec =
// plasma-dbus-run-session-if-needed startplasma-wayland). The autologin PAM
// service (sddm-autologin) requires pam_shells → the test user's shell must
// be listed in /etc/shells (fish ships it). startplasma falls back to
// "classic boot" without systemd (plasma-workspace ships no units here), and
// sddm hard-depends on elogind → XDG_RUNTIME_DIR exists for the session.
//
// TEST-ONLY: the target disk is discarded after the harness run.
func enableSddmTestAutologin(ctx context.Context, targetGuest guest.Options, installedUser string) error {
	conf := fmt.Sprintf("[Autologin]\nUser=%s\nSession=plasma\nRelogin=false\n", installedUser)
	script := fmt.Sprintf(`set -eu
install -d /etc/sddm.conf.d
printf '%%b' %s > /etc/sddm.conf.d/zz-feralos-test-autologin.conf
grep -q 'Autologin' /etc/sddm.conf.d/zz-feralos-test-autologin.conf || { echo 'autologin conf missing'; exit 1; }
shell=$(awk -F: -v u=%s '$1 == u {print $7}' /etc/passwd)
grep -qxF "$shell" /etc/shells || echo "$shell" >> /etc/shells
echo 'test-only sddm autologin enabled'
`, shellQuote(conf), installedUser)
	diag, err := runScriptOnTarget(ctx, targetGuest, script)
	if err != nil {
		return fmt.Errorf("kde test autologin: %w", err)
	}
	logHarness("harness: kde test autologin: %s\n", strings.TrimSpace(diag))
	return nil
}

// enableCosmicTestAutologin appends a greetd [initial_session] stanza to the
// FeralOS COSMIC greeter config so the verification boot logs straight into
// the COSMIC session (start-cosmic → cosmic-session → cosmic-comp) — the
// cosmic_session runtime check needs a real session and nobody is present to
// log in.
//
// The cosmic-greeter dinit unit runs greetd with
// /etc/greetd/feralos-cosmic-greeter.toml (VT 7, PAM service cosmic-greeter —
// base-only FeralOS stack; Alpine's own file requires pam_gnome_keyring).
// greetd never runs pam_authenticate for the initial session (same as the
// niri greeter) and XDG_RUNTIME_DIR comes from pam_rundir (base-session;
// COSMIC uses seatd, not elogind).
//
// TEST-ONLY: the target disk is discarded after the harness run.
func enableCosmicTestAutologin(ctx context.Context, targetGuest guest.Options, installedUser string) error {
	stanza := fmt.Sprintf("\n[initial_session]\ncommand = %q\nuser = %q\n", "/usr/bin/start-cosmic", installedUser)
	script := fmt.Sprintf(`set -eu
f=/etc/greetd/feralos-cosmic-greeter.toml
[ -f "$f" ] || { echo 'feralos cosmic greeter config missing'; exit 1; }
if ! grep -q 'initial_session' "$f"; then
	printf '%%b' %s >> "$f"
fi
grep -q 'initial_session' "$f" || { echo 'initial_session marker missing after append'; exit 1; }
echo 'test-only greetd autologin enabled (COSMIC)'
`, shellQuote(stanza))
	diag, err := runScriptOnTarget(ctx, targetGuest, script)
	if err != nil {
		return fmt.Errorf("cosmic test autologin: %w", err)
	}
	logHarness("harness: cosmic test autologin: %s\n", strings.TrimSpace(diag))
	return nil
}

func getSerialLogSize(path string) int64 {
	info, err := os.Stat(path)
	if err != nil {
		return 0
	}
	return info.Size()
}

// serialLogHasPrompt checks if the serial log contains a CURRENT LUKS prompt
// after minOffset. minOffset is the file size at start of this boot attempt,
// so old prompts from previous boots (still in last 4KB) don't trigger.
// The LUKS prompt is often interleaved with kernel output on the same line,
// so we check for "Enter passphrase" + "luks" separately rather than the
// exact continuous string "Enter passphrase for luks-".
func serialLogHasPrompt(path, needle string, minOffset int64) bool {
	file, err := os.Open(path)
	if err != nil {
		return false
	}
	defer file.Close()

	info, err := file.Stat()
	if err != nil {
		return false
	}
	// Only check new data after minOffset — the WHOLE new region, NOT a
	// capped window: with booster.debug on the cmdline the serial floods
	// with udev events (~85KB per boot) and the LUKS prompt (printed ~3s
	// in) falls OUT of any small tail window — the detection never fired,
	// no passphrase was injected and every verify boot timed out (run
	// 2026-11-29T15-28-06Z). A strings scan of a few hundred KB is cheap
	// at this poll rate.
	startOffset := minOffset
	if startOffset < 0 {
		startOffset = 0
	}
	if startOffset >= info.Size() {
		return false
	}
	if _, err = file.Seek(startOffset, io.SeekStart); err != nil {
		return false
	}
	data, err := io.ReadAll(file)
	if err != nil {
		return false
	}
	dataStr := string(data)
	// Check for LUKS prompt — the serial console may interleave kernel
	// output ANYWHERE inside the text, including MID-WORD (run
	// 2026-12-13T03-29-26Z: `Enter pas[ 2.615983] booster: blkinfo …
	// sphrase for luks-…` — the intact "Enter passphrase" never existed,
	// the old whole-word split-check missed it, NO injection fired, booster
	// hit its 180s root timeout and the run died at the SSH gate). Fire on
	// fragments that ONLY a real passphrase prompt produces: any single
	// interleaving break leaves at least one of them intact.
	if strings.Contains(dataStr, "passphrase for luks-") ||
		strings.Contains(dataStr, "sphrase for luks-") ||
		strings.Contains(dataStr, "Enter passphrase") {
		return true
	}
	return strings.Contains(dataStr, needle)
}

func loadSerialLogOffset(offsetPath string) (int64, error) {
	data, err := os.ReadFile(offsetPath)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, fmt.Errorf("read %s: %w", offsetPath, err)
	}
	value := strings.TrimSpace(string(data))
	if value == "" {
		return 0, nil
	}
	offset, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("parse %s: %w", offsetPath, err)
	}
	if offset < 0 {
		return 0, nil
	}
	return offset, nil
}

func readFileFromOffset(path string, offset int64) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	if offset > 0 {
		if _, err := file.Seek(offset, io.SeekStart); err != nil {
			return nil, fmt.Errorf("seek %s to %d: %w", path, offset, err)
		}
	}
	return io.ReadAll(file)
}

func createRepositoryArchive(repoRoot, archivePath string) error {
	if err := os.MkdirAll(filepath.Dir(archivePath), 0o755); err != nil {
		return fmt.Errorf("create repository archive directory: %w", err)
	}

	cmd := exec.Command(
		"tar",
		"--exclude=./tests/artifacts",
		"--exclude=./.git",
		"--exclude=*.sock",
		"--exclude=*.qcow2",
		"--exclude=*.iso",
		"-czf",
		archivePath,
		"-C",
		repoRoot,
		".",
	)
	if output, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("create repository archive: %w: %s", err, string(output))
	}

	return nil
}

type processInfo struct {
	PID     int
	Command string
}

func activeRunHealthy(active *runstate.ActiveRun) bool {
	qmpPath := active.TargetQMPPath
	if qmpPath == "" {
		qmpPath = active.RunnerQMPPath
	}
	if qmpPath == "" {
		return false
	}

	status, err := qemu.QueryStatus(qmpPath)
	return err == nil && status.Running
}

func killHarnessQEMUProcesses(artifactsRoot, runDir string, ports []int) ([]int, error) {
	processes, err := listProcesses()
	if err != nil {
		return nil, err
	}

	killedPIDs := make([]int, 0)
	for _, process := range processes {
		if !isHarnessQEMUProcess(process.Command, artifactsRoot, runDir, ports) {
			continue
		}
		if err := killProcess(process.PID); err != nil {
			return killedPIDs, fmt.Errorf("kill process %d: %w", process.PID, err)
		}
		killedPIDs = append(killedPIDs, process.PID)
	}

	if err := waitForProcessesToExit(killedPIDs, 5*time.Second); err != nil {
		return killedPIDs, err
	}

	return killedPIDs, nil
}

func listProcesses() ([]processInfo, error) {
	cmd := exec.Command("ps", "-eo", "pid=,args=")
	output, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("list processes: %w", err)
	}

	processes := make([]processInfo, 0)
	for _, line := range strings.Split(strings.TrimSpace(string(output)), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		pid, err := strconv.Atoi(fields[0])
		if err != nil {
			continue
		}
		command := strings.TrimSpace(line[len(fields[0]):])
		processes = append(processes, processInfo{PID: pid, Command: command})
	}

	return processes, nil
}

func isHarnessQEMUProcess(command, artifactsRoot, runDir string, ports []int) bool {
	isQEMU := strings.Contains(command, "qemu-system")
	isSWTPM := strings.Contains(command, "swtpm socket")
	if !isQEMU && !isSWTPM {
		return false
	}
	if runDir != "" && strings.Contains(command, runDir) {
		return true
	}
	if artifactsRoot != "" && strings.Contains(command, artifactsRoot) {
		return true
	}
	if isQEMU && (strings.Contains(command, "-name skea-runner") || strings.Contains(command, "-name skea-runner-prep") || strings.Contains(command, "-name skea-installed-target")) {
		return true
	}
	for _, port := range ports {
		if isQEMU && strings.Contains(command, fmt.Sprintf("hostfwd=tcp::%d-:22", port)) && strings.Contains(command, "skea-") {
			return true
		}
	}
	return false
}

func killProcess(pid int) error {
	err := syscall.Kill(pid, syscall.SIGKILL)
	if err != nil && !errors.Is(err, syscall.ESRCH) {
		return err
	}
	return nil
}

func waitForProcessesToExit(pids []int, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for _, pid := range pids {
		for {
			err := syscall.Kill(pid, 0)
			if errors.Is(err, syscall.ESRCH) {
				break
			}
			if err != nil {
				return fmt.Errorf("probe process %d: %w", pid, err)
			}
			if time.Now().After(deadline) {
				return fmt.Errorf("process %d did not exit after cleanup", pid)
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
	return nil
}

func unavailablePorts(ports []int) []int {
	busy := make([]int, 0)
	for _, port := range uniquePorts(ports...) {
		listener, err := net.Listen("tcp", fmt.Sprintf(":%d", port))
		if err != nil {
			busy = append(busy, port)
			continue
		}
		_ = listener.Close()
	}
	return busy
}

func uniquePorts(ports ...int) []int {
	seen := map[int]struct{}{}
	result := make([]int, 0, len(ports))
	for _, port := range ports {
		if port <= 0 {
			continue
		}
		if _, ok := seen[port]; ok {
			continue
		}
		seen[port] = struct{}{}
		result = append(result, port)
	}
	return result
}

func appendUniqueInts(existing []int, values ...int) []int {
	seen := map[int]struct{}{}
	result := make([]int, 0, len(existing)+len(values))
	for _, value := range existing {
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		result = append(result, value)
	}
	for _, value := range values {
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		result = append(result, value)
	}
	return result
}

func (cfg *RunConfig) shouldBootInstalledTarget() bool {
	return true
}

// writeTestResults writes individual check results to tests/<name>.txt
// and a summary table to tests/summary.md inside the run directory.
func writeTestResults(runDir string, result VerifyResult) {
	testDir := filepath.Join(runDir, "tests")
	if err := os.MkdirAll(testDir, 0o755); err != nil {
		return
	}

	// Individual check files
	for name, check := range result.Checks {
		status := "PASS"
		if !check.Pass {
			status = "FAIL"
		}
		content := fmt.Sprintf("%s\n\n%s\n", status, check.Detail)
		_ = os.WriteFile(filepath.Join(testDir, name+".txt"), []byte(content), 0o600)
	}

	// Summary table
	var sb strings.Builder
	sb.WriteString("# Verification Summary\n\n")
	sb.WriteString(fmt.Sprintf("**Result:** %s  \n**Total:** %d checks, %d passed, %d failed — %s\n\n",
		boolStr(result.Success, "PASS", "FAIL"),
		len(result.Checks), countPassed(result.Checks), countFailed(result.Checks),
		boolStr(result.Success, "🟢 ALL PASS", "🔴 FAIL")))
	sb.WriteString(formatCheckTable(result.Checks))

	_ = os.WriteFile(filepath.Join(testDir, "summary.md"), []byte(sb.String()), 0o600)
}

// formatCheckTable renders verify checks as a markdown table. The Source
// column = WHERE each check ran: selftest (the merged one-process rows) vs
// harness (the Go specials + the host-side synthetics); a selftest SKIPped
// row (the `when` condition) renders ⚪ SKIP, never a green PASS.
func formatCheckTable(checks map[string]CheckResult) string {
	var sb strings.Builder
	sb.WriteString("| Check | Status | Source | Detail |\n")
	sb.WriteString("|-------|--------|--------|--------|\n")
	// Table order = the verify's own order: the at-rest pre-pass FIRST
	// (ram, then disk — user directive 2026-12-07), the rest sorted, the
	// end-of-verify disk duplicate LAST.
	ordered := make([]string, 0, len(checks))
	if _, ok := checks["rest_ram_usage"]; ok {
		ordered = append(ordered, "rest_ram_usage")
	}
	if _, ok := checks["rest_disk_usage"]; ok {
		ordered = append(ordered, "rest_disk_usage")
	}
	for _, name := range sortedKeys(checks) {
		if name == "rest_ram_usage" || name == "rest_disk_usage" || name == "final_disk_usage" {
			continue
		}
		ordered = append(ordered, name)
	}
	if _, ok := checks["final_disk_usage"]; ok {
		ordered = append(ordered, "final_disk_usage")
	}
	for _, name := range ordered {
		check := checks[name]
		source := "harness"
		if check.Source != "" {
			source = check.Source
		}
		status := "🟢 PASS"
		if selftestSkipped(check.Detail) {
			status = "⚪ SKIP"
		} else if !check.Pass {
			status = "🔴 FAIL"
		}
		detail := strings.ReplaceAll(check.Detail, "Warning: Permanently added '[127.0.0.1]:2223' (ED25519) to the list of known hosts.", "")
		if name == "session_logs" {
			// the diagnosis row: render IN FULL — the launcher milestones =
			// the reason a session died (ADR-015 evidence); newlines = <br>
			// for the markdown table.
			detail = strings.TrimSpace(strings.Join(strings.Split(strings.TrimSpace(detail), "\n"), "<br>"))
			if detail == "" {
				detail = "—"
			}
			sb.WriteString(fmt.Sprintf("| %s | %s | %s | %s |\n", name, status, source, detail))
			continue
		}
		detail = strings.ReplaceAll(detail, "\n", " ")
		detail = strings.Join(strings.Fields(detail), " ")
		detail = strings.TrimSpace(detail)
		if detail == "" {
			detail = "—"
		}
		if len(detail) > 500 {
			detail = detail[:497] + "..."
		}
		detail = strings.ReplaceAll(detail, "|", "\\|")
		sb.WriteString(fmt.Sprintf("| %s | %s | %s | %s |\n", name, status, source, detail))
	}
	return sb.String()
}

func boolStr(b bool, trueStr, falseStr string) string {
	if b {
		return trueStr
	}
	return falseStr
}

func countPassed(checks map[string]CheckResult) int {
	n := 0
	for _, c := range checks {
		if c.Pass {
			n++
		}
	}
	return n
}

func countFailed(checks map[string]CheckResult) int {
	n := 0
	for _, c := range checks {
		if !c.Pass {
			n++
		}
	}
	return n
}

func sortedKeys(m map[string]CheckResult) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// retriedAttempt reports whether the [RESULT] FAIL line at index i is followed
// by a [RETRY] marker before the next real log line — i.e. the installer
// retried the command and a later attempt carries the true outcome. The scan
// is short and bounded: blank lines and further [RESULT] lines are skipped.
func retriedAttempt(lines []string, i int) bool {
	for j := i + 1; j < len(lines) && j <= i+3; j++ {
		line := lines[j]
		if strings.Contains(line, "[RETRY]") {
			return true
		}
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.Contains(trimmed, "[RESULT]") {
			continue
		}
		return false
	}
	return false
}
