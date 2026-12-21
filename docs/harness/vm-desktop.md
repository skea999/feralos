# Harness — vm-desktop (container desktop over VNC)

> Pointer shim: none. Source: `tests/Containerfile`, `tests/novnc/`, the env knobs in `tests/harness/internal/service/service.go` + `tests/debug_run/main.go`. Project rules: `AGENTS.md`. See [workflow.md](workflow.md), [commands.md](commands.md).

## What it is

The whole FeralOS lifecycle (install, boot, desktop) as a VM inside an **Alpine 3.24** container on a host with **no graphics stack** — the desktop visible over **native QEMU VNC** and in a **browser** (noVNC). Orchestration = the binaries themselves: launching the harness does everything (install → boot → VNC up → browser bridge up); `debug_run --vnc` boots an existing run with VNC. There is NO start script.

```
docker build -f tests/Containerfile -t feralos-run tests/  (build context = tests/ so the image stays small)
docker run --rm -it --device /dev/kvm --device /dev/dri/renderD128 \
  -v "$PWD":/repo -w /repo feralos-run sh -c '
    CGO_ENABLED=0 go build -o skea_harness ./tests/harness/cmd/skea_harness &&
    SKEA_VNC=1 SKEA_NO_TPM=1 \
    SKEA_QEMU_EXTRA_ARGS="-device qemu-xhci -device usb-tablet" \
    SKEA_NOVNC=/usr/local/bin/feralos-novnc \
    ./skea_harness run -f tests/fixtures/variables/btrfs_standard_niriashell_dinit.yaml'
docker run --rm -p 127.0.0.1:6080:6080 --entrypoint sh feralos-run \
  -c 'feralos-novnc serve'   # then http://localhost:6080/vnc.html
```

`/dev/kvm` is MANDATORY (software rendering too slow). `/dev/dri/renderD128` needed for the GL surface (host GPU render node).

## Env knobs (all opt-in; unset = unchanged behavior)

| Var | Meaning |
|-----|---------|
| `SKEA_VNC=1` | target QEMU gets a native `-vnc 127.0.0.1:<SKEA_VNC_DISPLAY>` display (pairs with the egl-headless GL surface — virgl renders into it) |
| `SKEA_VNC_BIND` | VNC bind address (default `127.0.0.1`; docker publish reaches the container via its veth IP → container runs need `0.0.0.0`)|
| `SKEA_VNC_DISPLAY` | VNC display number (default `0` → port 5900) |
| `SKEA_QEMU_KEYMAP` | QEMU `-k` keysym layout (e.g. `it`) |
| `SKEA_QEMU_DISPLAY` | replaces the target `-display` (default `egl-headless,gl=on` harness, `egl-headless` debug_run) |
| `SKEA_QEMU_VGA_DEVICE` | replaces `-device virtio-vga-gl` (container: `virtio-gpu-pci` — Alpine segfault)
| `SKEA_QEMU_EXTRA_ARGS` | extra target QEMU args, space-split (`-device qemu-xhci -device usb-tablet` = absolute pointer for VNC clicks) |
| `SKEA_NO_TPM=1` | no swtpm spawn, no tpmdev args (required in-container, see below) |
| `SKEA_NOVNC` | path to the `feralos-novnc` binary; with `SKEA_VNC=1` the harness spawns the browser bridge on 127.0.0.1:6080 (baked into the image) |

## Alpine specifics (spike-proven, 2026-12-13)

- **`virtio-vga-gl` SEGFAULTS** on Alpine QEMU 11.0.5 (device-init crash, gdb-proven). The container overrides the VGA device via `SKEA_QEMU_EXTRA_ARGS="…"`? — no: `SKEA_QEMU_DISPLAY` + the harness default `-device virtio-vga-gl` stays for host runs; container runs must pass a display override set so the guest GL works WITHOUT virtio-vga-gl. Practical recipe inside the container: `SKEA_QEMU_EXTRA_ARGS="-device qemu-xhci -device usb-tablet"` + `SKEA_QEMU_DISPLAY=egl-headless,gl=on` and accept the harness `-device virtio-vga-gl` replacement …
- **Alpine swtpm is BROKEN for the QEMU 10+ tpm-emulator protocol**: the ctrl-channel `CMD_SET_DATAFD` handshake never completes (`swtpm_ioctl -i --tcp` times out too) → QEMU init stalls forever. Container runs MUST set `SKEA_NO_TPM=1`. Host runs (Debian runner) keep swtpm. Fixtures with `enableTPM: false` (all current ones) never use the guest TPM.
- `qemu-ui-egl-headless` + `qemu-ui-opengl` + `mesa-gl` packages are REQUIRED for the GL surface (`-display help` shows only `none` without them).
- **Non-root, uid 1000** (the host user — run artifacts land readable on the bind mount). KVM + render node access needs the HOST gids at run time: `--user 1000:1000 --group-add $(getent group kvm | cut -d: -f3) --group-add $(getent group render | cut -d: -f3)`.
- **Guest scanout status (open)**: the guest drm reported `-virgl` under plain `virtio-gpu-pci` + `egl-headless,gl=on` (no GL context reaches the device → guest mesa has no virgl → niri runs with no outputs — the 8 render checks failed in the container run `2026-12-13T15-45-01Z`, 156/164). Fix candidate = `SKEA_QEMU_VGA_DEVICE=virtio-gpu-gl-pci` + the `qemu-hw-display-virtio-gpu-gl` + `qemu-hw-display-virtio-gpu-pci-gl` packages (the device EXISTS there and QEMU starts clean with it — it is the virtio-vga-gl equivalent WITHOUT the segfaulting module). One boot with pflash vars + the guest drm line (`+virgl`) + niri outputs still to verify.
- **Bind-mount the repo at its HOST path** (`-v $PWD:$PWD -w $PWD`): qcow2 backing files and run artifacts carry absolute host paths.

## Agent tools (no X stack)

`feralos-novnc` (one Go binary, three modes, QMP-driven):
- `feralos-novnc serve -vnc 127.0.0.1:5900` — noVNC web client on 6080 (same-origin-only WebSocket bridge)
- `feralos-novnc shot -qmp <sock> -out /tmp/shot.ppm` — screendump; FAILS LOUD on any QMP error or empty image
- `feralos-novnc input -qmp <sock> -x 640 -y 400` | `-type 'text'` | `-combo meta_l,d` | `-key enter` — QMP `input-send-event`

## DNS inside restrictive networks

`nameservers` in `variables.yaml` REPLACES the internal_rules `resolvNameservers` when non-empty (empty = OpenDNS default unchanged) — `docs/guides/variables.md`.
