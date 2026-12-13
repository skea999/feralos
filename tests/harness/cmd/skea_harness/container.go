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
)

const containerImage = "feralos-run"

// hostKVMgid looks up a host group id (kvm/render) — empty when absent.
func envOrDefault(key, def string) string {
	if v := os.Getenv(key); v != "" {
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
	// the REPO ROOT on the host (walk up for the harness module marker):
	// the bind mount = the repo at the IDENTICAL host path (qcow2 backing
	// files carry absolute paths), while the workdir stays the caller's cwd.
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
	// image present? else build once from tests/Containerfile (context = tests/)
	if err := exec.Command("docker", "image", "inspect", containerImage).Run(); err != nil {
		fmt.Println("[INFO] building the " + containerImage + " image (tests/Containerfile)...")
		b := exec.Command("docker", "build", "-f", "tests/Containerfile", "-t", containerImage, "tests/")
		b.Stdout, b.Stderr = os.Stdout, os.Stderr
		if err := b.Run(); err != nil {
			return true, fmt.Errorf("build %s: %w", containerImage, err)
		}
	}

	// SKEA_* passthrough + the container-flow defaults
	dockerArgs := []string{"run", "--rm",
		"--device", "/dev/kvm", "--device", "/dev/dri/renderD128",
		"--user", "1000:1000",
		"-v", repoRoot + ":" + repoRoot,
		"-w", cwd,
		"-e", "SKEA_IN_CONTAINER=1",
		"-e", "SKEA_NO_TPM=1",
		"-e", "SKEA_QEMU_VGA_DEVICE=virtio-gpu-gl-pci",
		"-e", "SKEA_QEMU_EXTRA_ARGS=-device qemu-xhci -device usb-tablet",
		"-e", "SKEA_SELFTEST=/usr/local/bin/feralos-selftest",
		"-e", "SKEA_SELFTEST_RULES=" + repoRoot + "/src/variables/internal_rules.yaml",
		"-e", "SKEA_NOVNC=/usr/local/bin/feralos-novnc",
	}
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "SKEA_") {
			dockerArgs = append(dockerArgs, "-e", kv)
		}
	}
	for _, g := range []string{"kvm", "render"} {
		if gid := hostKVMgid(g); gid != "" {
			dockerArgs = append(dockerArgs, "--group-add", gid)
		}
	}
	if os.Getenv("SKEA_VNC") == "1" {
		// SKEA_VNC_HOST_PORT / SKEA_NOVNC_HOST_PORT: the host-side ports
		// (defaults 5900/6080; override when another service holds them)
		hostVNC := envOrDefault("SKEA_VNC_HOST_PORT", "5900")
		hostNovnc := envOrDefault("SKEA_NOVNC_HOST_PORT", "6080")
		dockerArgs = append(dockerArgs,
			"-p", "127.0.0.1:"+hostVNC+":5900",
			"-p", "127.0.0.1:"+hostNovnc+":6080",
			"-e", "SKEA_VNC_BIND=0.0.0.0")
		fmt.Printf("[INFO] VNC on 127.0.0.1:%s — browser: 127.0.0.1:%s/vnc.html\n", hostVNC, hostNovnc)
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
