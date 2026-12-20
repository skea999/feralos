package main

// container.go — the run-command Docker re-exec (owner 2026-12-13: "skea_harness
// run must do EVERYTHING via the container QEMU, never the host's").
//
// `skea_harness run` on the HOST transparently re-executes ITSELF inside the
// tests/Containerfile image (Alpine 3.24 — its own QEMU, virglrenderer, OVMF,
// Go). The host needs only docker + /dev/kvm + /dev/dri/renderD128. The repo
// is bind-mounted at the IDENTICAL host path (qcow2 backing files carry
// absolute paths), the process runs as uid 1000 (artifacts land readable on
// the host) with the host kvm/render gids. Inside the container the image
// ENV SKEA_IN_CONTAINER=1 marks the nested invocation: no recursion.
// Host runs keep working unchanged when docker is absent (fail loud then).

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

var containerImage = "feralos-run-debian"

// hostKVMgid looks up a host group id (kvm/render) — empty when absent.
func pathOrDefault(v, def string) string {
	if v != "" {
		return v
	}
	return def
}

// harnessConfig = tests/harness/config.yaml (the launch knobs; see the
// file header). Empty strings = the re-exec defaults apply.
type harnessConfig struct {
	Distro        string `yaml:"distro"`
	Image         string `yaml:"image"`
	ArtifactsDir  string `yaml:"artifactsDir"`
	Variables     string `yaml:"variables"`
	SelftestPath  string `yaml:"selftestPath"`
	RulesPath     string `yaml:"selftestRulesPath"`
	NovncPath     string `yaml:"novncPath"`
	VNC           bool   `yaml:"vnc"`
	VNCBind       string `yaml:"vncBind"`
	VNCDisplay    string `yaml:"vncDisplay"`
	VNCHostPort   string `yaml:"vncHostPort"`
	NoVNCHostPort string `yaml:"novncHostPort"`
	QemuKeymap    string `yaml:"qemuKeymap"`
	QemuDisplay   string `yaml:"qemuDisplay"`
	VGADevice     string `yaml:"vgaDevice"`
	QemuExtraArgs string `yaml:"qemuExtraArgs"`
}

func loadHarnessConfig(repoRoot string) harnessConfig {
	var cfg harnessConfig
	b, err := os.ReadFile(filepath.Join(repoRoot, "tests", "harness", "config.yaml"))
	if err != nil {
		return cfg // no file = all defaults
	}
	_ = yaml.Unmarshal(b, &cfg)
	return cfg
}

func hasFlag(args []string, name string) bool {
	for _, a := range args {
		if a == name || strings.HasPrefix(a, name+"=") {
			return true
		}
	}
	return false
}

func hostKVMgid(group string) string {
	out, err := exec.Command("getent", "group", group).Output()
	if err != nil {
		return ""
	}
	parts := strings.Split(strings.TrimSpace(string(out)), ":")
	if len(parts) < 3 {
		return ""
	}
	return parts[2]
}

// reexecInContainer: the run command on the host re-launches itself inside
// the container image; returns false when already in the container (or when
// docker is missing — then the caller proceeds host-side and fails loud on
// the missing qemu).
func reexecInContainer(args []string) (bool, error) {
	if os.Getenv("SKEA_IN_CONTAINER") == "1" {
		return false, nil
	}
	// no docker on the host: proceed host-side (fail loud later on the
	// missing qemu binary) — the lint-off is the deliberate semantics
	if _, lookErr := exec.LookPath("docker"); lookErr != nil {
		return false, nil //nolint:nilerr // no docker = host-side attempt, not an error
	}

	cwd, wdErr := os.Getwd()
	if wdErr != nil {
		return true, wdErr
	}
	repoRoot := cwd
	for {
		if _, statErr := os.Stat(filepath.Join(repoRoot, "tests", "harness", "go.mod")); statErr == nil {
			break
		}
		parent := filepath.Dir(repoRoot)
		if parent == repoRoot {
			return true, fmt.Errorf("container re-exec: no repository root above %s", cwd)
		}
		repoRoot = parent
	}
	cfg := loadHarnessConfig(repoRoot)
	// distro → image tag + containerfile (config.yaml; explicit `image`
	// still overrides the tag)
	distro := cfg.Distro
	if distro == "" {
		distro = "alpine"
	}
	if cfg.Image != "" {
		containerImage = cfg.Image
	} else {
		containerImage = "feralos-run-" + distro
	}
	containerfile := filepath.Join(repoRoot, "tests", "Containerfile."+distro)

	// the workdir = the repo root (the fixture/artifact paths in the config
	// are relative to it); -f/-artifacts-root from the config when the
	// caller gave no explicit flags
	if !hasFlag(args, "-f") && cfg.Variables != "" {
		args = append(args, "-f", cfg.Variables)
	}
	if !hasFlag(args, "-artifacts-root") && cfg.ArtifactsDir != "" {
		args = append(args, "-artifacts-root", filepath.Join(repoRoot, cfg.ArtifactsDir))
	}
	// the workdir = the caller's cwd (lives under the repo mount)
	_ = cwd
	// image present? else build once from tests/Containerfile (context = tests/)
	if err := exec.Command("docker", "image", "inspect", containerImage).Run(); err != nil {
		fmt.Println("[INFO] building the " + containerImage + " image (tests/Containerfile." + distro + ")...")
		b := exec.Command("docker", "build", "-f", containerfile, "-t", containerImage, filepath.Join(repoRoot, "tests"))
		b.Stdout, b.Stderr = os.Stdout, os.Stderr
		if err := b.Run(); err != nil {
			return true, fmt.Errorf("build %s: %w", containerImage, err)
		}
	}

	// the repo-built binaries = mounted RO over the baked paths — the
	// container is NEVER self-contained for OUR binaries (the 2026-12-20
	// lesson: the image baked the 12-13 harness, so every fixture-declared
	// branch ran v3.24 no matter what the host tree said). Missing binary
	// = built host-side right here (the same go build the developer runs).
	// SKEA_* passthrough + the container-flow defaults
	dockerArgs := []string{"run", "--rm",
		"--device", "/dev/kvm", "--device", "/dev/dri/renderD128",
		"--user", "1000:1000",
		"-v", repoRoot + ":" + repoRoot,
		"-w", cwd,
		"-e", "SKEA_IN_CONTAINER=1",
		"-e", "SKEA_SELFTEST=" + pathOrDefault(cfg.SelftestPath, "/usr/local/bin/feralos-selftest"),
		"-e", "SKEA_SELFTEST_RULES=" + pathOrDefault(cfg.RulesPath, repoRoot+"/src/variables/internal_rules.yaml"),
		"-e", "SKEA_NOVNC=" + pathOrDefault(cfg.NovncPath, "/usr/local/bin/feralos-novnc"),
	}
	// the repo-built binaries = mounted RO over the baked paths — the
	// container is NEVER self-contained for OUR binaries (the 2026-12-20
	// lesson: the image baked the 12-13 harness, so every fixture-declared
	// branch ran v3.24 no matter what the host tree said). Missing binary
	// = built host-side right here (the same go build the developer runs).
	hostBinaries := []struct{ src, dst, dir, pkg string }{
		{repoRoot + "/tests/harness/skea_harness", "/usr/local/bin/skea_harness", repoRoot + "/tests/harness", "./cmd/skea_harness"},
		{repoRoot + "/tests/selftest/feralos-selftest", "/usr/local/bin/feralos-selftest", repoRoot + "/tests/selftest", "."},
		{repoRoot + "/tests/novnc/feralos-novnc", "/usr/local/bin/feralos-novnc", repoRoot + "/tests/novnc", "."},
		{repoRoot + "/tests/debug_run/feralos-debug-run", "/usr/local/bin/feralos-debug-run", repoRoot + "/tests/debug_run", "."},
	}
	for _, b := range hostBinaries {
		if _, statErr := os.Stat(b.src); statErr != nil {
			fmt.Printf("[INFO] %s missing — building host-side (%s in %s)...\n", filepath.Base(b.src), b.pkg, b.dir)
			// gosec G204 false positive: b.dir/b.pkg = the hardcoded
			// internal list above, never user input
			buildCmd := exec.Command("go", "build", "-o", filepath.Base(b.src), b.pkg) //nolint:gosec
			buildCmd.Dir = b.dir
			// CGO_ENABLED=0 = static: the host may be glibc while the
			// container is musl — a dynamic guest binary execs with ENOENT
			// (the loader does not exist there)
			buildCmd.Env = append(os.Environ(), "CGO_ENABLED=0")
			buildCmd.Stdout, buildCmd.Stderr = os.Stdout, os.Stderr
			if buildErr := buildCmd.Run(); buildErr != nil {
				return true, fmt.Errorf("host build failed: %w", buildErr)
			}
		}
		dockerArgs = append(dockerArgs, "-v", b.src+":"+b.dst+":ro")
	}
	// the fixtures = repo-owned as well, RO submount over the repo root
	dockerArgs = append(dockerArgs, "-v", repoRoot+"/tests/fixtures:"+repoRoot+"/tests/fixtures:ro")
	// NO host SKEA_* passthrough: every knob lives in config.yaml — the env
	// is only the INTERNAL transport the re-exec fills from the config below
	for _, g := range []string{"kvm", "render"} {
		if gid := hostKVMgid(g); gid != "" {
			dockerArgs = append(dockerArgs, "--group-add", gid)
		}
	}
	// the desktop flow = config-driven (tests/harness/config.yaml)
	if cfg.VNC {
		hostVNC := cfg.VNCHostPort
		if hostVNC == "" {
			hostVNC = "5900"
		}
		hostNovnc := cfg.NoVNCHostPort
		if hostNovnc == "" {
			hostNovnc = "6080"
		}
		dockerArgs = append(dockerArgs,
			"-p", "127.0.0.1:"+hostVNC+":5900",
			"-p", "127.0.0.1:"+hostNovnc+":6080",
			"-e", "SKEA_VNC_BIND="+cfg.VNCBind,
			"-e", "SKEA_VNC_DISPLAY="+cfg.VNCDisplay,
			"-e", "SKEA_VNC=1")
		if cfg.QemuKeymap != "" {
			dockerArgs = append(dockerArgs, "-e", "SKEA_QEMU_KEYMAP="+cfg.QemuKeymap)
		}
		fmt.Printf("[INFO] VNC on 127.0.0.1:%s — browser: 127.0.0.1:%s/vnc.html\n", hostVNC, hostNovnc)
	}
	// the GL VGA device: the DEFAULT is per-distro — debian keeps the
	// host-proven virtio-vga-gl; alpine 3.24's virtio-vga-gl module
	// SEGFAULTS (gdb-proven) → virtio-gpu-gl-pci there. The config value
	// (vgaDevice) always wins.
	vga := cfg.VGADevice
	if vga == "" && distro == "alpine" {
		vga = "virtio-gpu-gl-pci"
	}
	if vga != "" {
		dockerArgs = append(dockerArgs, "-e", "SKEA_QEMU_VGA_DEVICE="+vga)
	}
	if cfg.QemuDisplay != "" {
		dockerArgs = append(dockerArgs, "-e", "SKEA_QEMU_DISPLAY="+cfg.QemuDisplay)
	}
	if cfg.QemuExtraArgs != "" {
		dockerArgs = append(dockerArgs, "-e", "SKEA_QEMU_EXTRA_ARGS="+cfg.QemuExtraArgs)
	}
	dockerArgs = append(dockerArgs, containerImage, "/usr/local/bin/skea_harness")
	dockerArgs = append(dockerArgs, args...)

	cmd := exec.Command("docker", dockerArgs...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			os.Exit(exitErr.ExitCode())
		}
		return true, err
	}
	os.Exit(0)
	return true, nil // unreachable
}
