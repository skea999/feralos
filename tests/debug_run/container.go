package main

// container.go — the debug_run Docker re-exec (owner 2026-12-13: debug_run
// works IDENTICALLY to skea_harness run — same tests/harness/config.yaml,
// same container image with its own QEMU; the host never runs QEMU).
//
// `feralos-debug-run` on the HOST re-executes ITSELF inside the
// tests/Containerfile.<distro> image (distro = the config's `distro:`,
// the image = `image:` with the feralos-run-<distro> default). Inside the
// container the baked ENV SKEA_IN_CONTAINER=1 marks the nested invocation:
// no recursion. TPM = unconditional (no opt-out anywhere).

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

// harnessConfig = the SHARED tests/harness/config.yaml (the launch knobs;
// debug_run consumes image/distro/artifactsDir/vnc the same way the harness
// does). Empty strings/zero values = the re-exec defaults apply.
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
	SSHHostPort   string `yaml:"sshHostPort"`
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

func pathOrDefault(v, def string) string {
	if v != "" {
		return v
	}
	return def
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

// reexecInContainer mirrors the harness re-exec (cmd/skea_harness/container.go)
// with the debug binary. Returns (false, nil) when already in the container
// or docker is missing (host-side attempt = fail loud on the missing qemu).
func reexecInContainer(args []string) (bool, error) {
	if os.Getenv("SKEA_IN_CONTAINER") == "1" {
		return false, nil
	}
	// no docker on the host: proceed host-side (fail loud later) — deliberate
	if _, lookErr := exec.LookPath("docker"); lookErr != nil {
		return false, nil //nolint:nilerr // no docker = host-side attempt, not an error
	}

	cwd, wdErr := os.Getwd()
	if wdErr != nil {
		return true, wdErr
	}
	// the repo root on the host (walk up for the harness module marker):
	// the bind mount = the repo at the IDENTICAL host path (qcow2 backing
	// files carry absolute paths)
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

	// NOTE: no --run-dir injection — debug_run auto-detects the LATEST run
	// dir (latestRunDir over the artifacts root); pinning the runs ROOT here
	// would break it (the latest subdir lives UNDER it).
	if err := exec.Command("docker", "image", "inspect", containerImage).Run(); err != nil {
		fmt.Println("[INFO] building the " + containerImage + " image (tests/Containerfile." + distro + ")...")
		b := exec.Command("docker", "build", "-f", containerfile, "-t", containerImage, filepath.Join(repoRoot, "tests"))
		b.Stdout, b.Stderr = os.Stdout, os.Stderr
		if err := b.Run(); err != nil {
			return true, fmt.Errorf("build %s: %w", containerImage, err)
		}
	}

	dockerArgs := []string{"run", "--rm",
		"--device", "/dev/kvm", "--device", "/dev/dri/renderD128",
		"--user", "1000:1000",
		"-v", repoRoot + ":" + repoRoot,
		"-w", repoRoot,
		"-e", "SKEA_IN_CONTAINER=1",
	}
	// the repo-built binaries = mounted RO over the baked paths (the image
	// never builds our code — same rule as skea_harness's re-exec; a missing
	// binary = built host-side, static: the host may be glibc, the
	// container musl)
	hostBinaries := []struct{ src, dst, dir, pkg string }{
		{repoRoot + "/tests/debug_run/feralos-debug-run", "/usr/local/bin/feralos-debug-run", repoRoot + "/tests/debug_run", "."},
	}
	for _, b := range hostBinaries {
		if _, statErr := os.Stat(b.src); statErr != nil {
			fmt.Printf("[INFO] %s missing — building host-side (%s in %s)...\n", filepath.Base(b.src), b.pkg, b.dir)
			buildCmd := exec.Command("go", "build", "-o", filepath.Base(b.src), b.pkg) //nolint:gosec // hardcoded internal list
			buildCmd.Dir = b.dir
			buildCmd.Env = append(os.Environ(), "CGO_ENABLED=0")
			buildCmd.Stdout, buildCmd.Stderr = os.Stdout, os.Stderr
			if buildErr := buildCmd.Run(); buildErr != nil {
				return true, fmt.Errorf("host build failed: %w", buildErr)
			}
		}
		dockerArgs = append(dockerArgs, "-v", b.src+":"+b.dst+":ro")
	}
	dockerArgs = append(dockerArgs, "-v", repoRoot+"/tests/fixtures:"+repoRoot+"/tests/fixtures:ro")
	// NO host SKEA_* passthrough: every knob lives in config.yaml
	for _, g := range []string{"kvm", "render"} {
		if gid := hostKVMgid(g); gid != "" {
			dockerArgs = append(dockerArgs, "--group-add", gid)
		}
	}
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
	// the guest SSH = reachable from the HOST too: the QEMU hostfwd (guest
	// port 22) publishes onto the container loopback = publish the same
	// port on the host loopback (default 2224 = the debug default, mirror
	// in config.yaml `sshHostPort`). Without it the host can only reach
	// the target via docker exec.
	hostSSH := cfg.SSHHostPort
	if hostSSH == "" {
		hostSSH = "2224"
	}
	dockerArgs = append(dockerArgs,
		"-p", "127.0.0.1:"+hostSSH+":"+hostSSH)
	fmt.Printf("[INFO] SSH on 127.0.0.1:%s\n", hostSSH)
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
	dockerArgs = append(dockerArgs, containerImage, "/usr/local/bin/feralos-debug-run")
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
