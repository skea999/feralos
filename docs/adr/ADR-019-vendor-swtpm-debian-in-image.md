# ADR-019 — Vendor swtpm from Debian inside the container image (TPM unconditional)

## Status

Superseded by the finding below — 2026-12-13. The vendoring DID NOT fix the handshake: the vendored Debian swtpm (own glibc loader, gcompat dropped) reproduces the IDENTICAL `CMD_SET_DATAFD` failure against Alpine QEMU 11 — so the incompatibility is **QEMU 11 ↔ swtpm 0.10 protocol/build**, not the Alpine swtpm packaging. Open options: vendor a QEMU 10 binary the same way, or a swtpm 0.11+ build. TPM stays unconditional per owner directive. (owner directive: "non avere dipendenze dall'host, tutto dentro il container"; "il TPM è sempre presente in tutte le run")

## Context

The container desktop flow (`tests/Containerfile`, ADR-017 pins Alpine 3.24) runs the whole FeralOS lifecycle with the harness's own QEMU. The harness passes swtpm to EVERY run — TPM devices are unconditional (owner directive 2026-12-13: nobody can exclude them; `SKEA_NO_TPM` was removed). The spike measured that **Alpine 3.24's swtpm build cannot complete the QEMU 10+ ctrl handshake**: `CMD_SET_DATAFD` fails instantly (QEMU: "tpm-emulator: Failed to send CMD_SET_DATAFD"; the reference client `swtpm_ioctl -i --tcp` times out too — the data channel never processes commands). Alpine 3.23 and edge identical; 3.24 + edge QEMU identical. So a TPM-inclusive run inside the container stalls at QEMU init. Host (Debian) swtpm works, but the owner rules out ANY host dependency: the host keeps only docker + `/dev/kvm` + `/dev/dri/renderD128`.

## Decision

**Vendor the Debian swtpm into the image via a multi-stage build** — the same pattern as the BIOS/cloud-image artifacts the harness already fetches (nothing from the HOST is used; the build pulls the upstream Debian image):

```dockerfile
FROM debian:trixie-slim AS swtpm-src   # apt-get install swtpm
FROM alpine:3.24                        # + gcompat
COPY --from=swtpm-src /usr/bin/swtpm /usr/bin/swtpm_ioctl /usr/bin/
COPY --from=swtpm-src /usr/lib/x86_64-linux-gnu/{libswtpm_libtpms.so.0,libtpms.so.0} /usr/lib/
```

Runtime closure (ldd-proven, 2026-12-13): `libswtpm_libtpms.so.0 libtpms.so.0` (vendored) + `libc` (gcompat) + `libseccomp.so.2 libcrypto.so.3 libz libzstd` (Alpine packages, same sonames). Every image build re-vendors the CURRENT Debian swtpm — never a host binary, never a stale copy in the repo.

## Options

- **Selected — multi-stage Debian vendor**: self-contained image build, TPM unconditional, no host installs; accepted cost = glibc-on-musl via `gcompat` for one daemon + Debian image pull at build time.
- **Rejected — Alpine swtpm + TPM opt-out**: the TPM must be present in EVERY run; an opt-out (the former `SKEA_NO_TPM`) would let someone exclude it — removed entirely.
- **Rejected — build swtpm statically on Alpine**: long toolchain build in the image, same libtpms code path that already misbehaves on musl.
- **Could work but — Debian base image entirely**: drifts from ADR-017 (Alpine 3.24) and pulls the whole Debian userland for one binary.

## Consequences

- The container TPM path works without any host package; `SKEA_NO_TPM` stays deleted.
- gcompat must stay in the image; a Debian swtpm ABI change (soname bump) fails at the COPY/build — caught at build time, not runtime.
- The vendored swtpm writes its state with Debian uid semantics — same uid 1000 runtime as the rest of the image.
- If a future Alpine swtpm fixes the handshake, the multi-stage can be dropped (supersede this ADR).

## Finding (2026-12-13, later runs): the container TPM saga closed, the GL tradeoff recorded

- The swtpm hunt was a FALSE trail: the harness-exact swtpm invocation (`--flags not-need-init,startup-clear`, no `--server`) makes the CMD_SET_DATAFD handshake work in-container on QEMU 11 + swtpm 0.10.2 (my manual probes used wrong flags). TPM = unconditional, nothing to exclude, nothing vendored.
- The REAL container-vs-host delta (first attempt) = the vendored QEMU could not use the HOST's Mesa stack — but the fix was simpler (owner: "installa mesa nel container e passagli la gpu"): **both variants are now ALL-NATIVE** — the container's own QEMU + its own Mesa (Debian: libgl/libegl/libgbm/mesa-dri; Alpine: mesa-gl/egl/gbm/dri-gallium) + the passed `/dev/dri/renderD128` = hardware GL for the guest virgl, proven clean (no EGL errors, VNC banner green) in BOTH images. The software-GL fallback stayed only in the first-attempt Containerfiles (removed).
- The render-sensitive checks (niri_screenshot, the wlr portal pair) must be re-verified on the hardware-GL runs before any exception is even considered (owner rule: never add exceptions unasked).

## CLOSED — the full green proof (run 2026-12-13T22-52-57Z, the Debian container image)

- **The GPU config was the key** (owner diagnosis: "prima funzionava, controlla come viene impostato qemu rispetto a prima"): the container runs must use the SAME QEMU GPU config as the host runs and the owner's virt-manager VM (virtio + accel3d + egl-headless) — `virtio-vga-gl`, NOT the `virtio-gpu-gl-pci` the alpine-segfault workaround had forced globally. The `vgaDevice` is now a per-distro default (debian = `virtio-vga-gl` = no override; alpine = `virtio-gpu-gl-pci` for its segfaulting module), overridable in config.yaml.
- With the GPU config restored + the harness-exact swtpm invocation: **164/164, verify PASS, in-container** — TPM unconditional, hardware GL path green: `niri_screenshot` (a real 250KB PNG), `user_dinit_no_crash` (the wlr portal did NOT crash), `dbus_probe_session` 18/18 — ZERO exceptions.
- Plus one harness robustness fix the run exposed: the verification boot now retries 3× like the install boot (the booster udev ENOBUFS race — the device burst drops the LUKS uevents → no prompt → root timeout; not used in the green run, the race hit only once in six runs).
