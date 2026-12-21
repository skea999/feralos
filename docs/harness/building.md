# Harness — Building

> Where to put the compiled harness so it never gets committed. Shim: `tests/harness/README.md`. Rules: `AGENTS.md`.

## Build

From repo root:

```bash
cd tests/harness && CGO_ENABLED=0 go build -o skea_harness ./cmd/skea_harness/
# or run without building
go run ./cmd/skea_harness -- prepare-runner
go run ./cmd/skea_harness -- run -f tests/fixtures/variables/btrfs_standard_minimal.yaml
```

The module is `feralos/tests/harness` (`tests/harness/go.mod`, Go 1.22, `gopkg.in/yaml.v3`).

## Where the binary lives (gitignored)

Preferred location — `tests/harness/skea_harness` (next to `go.mod`):

```bash
cd tests/harness && CGO_ENABLED=0 go build -o skea_harness ./cmd/skea_harness/
./skea_harness status
./skea_harness logs --log installer
```

This path is explicitly gitignored:

```gitignore
# .gitignore (root, excerpt)
tests/harness/skea_harness
tests/harness/work/
tests/harness/iso/
tests/harness/coverage.out
tests/artifacts/**/*
!tests/artifacts/**/
!tests/artifacts/**/.gitkeep
*.qcow2
*.iso
feralos_installer
feralos_create_config
feralos_secureboot
feralos_tpm
```

Do **not** commit the binary. `go vet ./...` in `tests/harness` still passes with it present.

## The run container mounts the binaries — the image never builds our code (2026-12-21)

`skea_harness run` and `feralos-debug-run` re-execute inside `tests/Containerfile.<distro>` (the `feralos-run-<distro>` image, `tests/harness/config.yaml`). The image = **dependencies only** (QEMU, virglrenderer, OVMF, swtpm, the noVNC *assets*); it does NOT build our tools. The re-exec mounts the host builds **read-only** over the baked paths:

| host build | container path |
|---|---|
| `tests/harness/skea_harness` | `/usr/local/bin/skea_harness` |
| `tests/selftest/feralos-selftest` | `/usr/local/bin/feralos-selftest` |
| `tests/novnc/feralos-novnc` | `/usr/local/bin/feralos-novnc` |
| `tests/debug_run/feralos-debug-run` | `/usr/local/bin/feralos-debug-run` (debug_run mounts its own) |
| `tests/fixtures/` | the same path, read-only submount |

A missing binary is built host-side by the re-exec itself (`CGO_ENABLED=0` = static: the host may be glibc while the container is musl — a dynamic guest binary execs with `ENOENT`). **Rebuild the binaries, not the image, after a code change**; rebuild the image only when its dependencies change (`docker build -f tests/Containerfile.debian -t feralos-run-debian tests`). Why: the 2026-12-13 image baked a harness with `branch: "v3.24"` hardcoded — every run until 2026-12-21 silently installed 3.24 whatever the host tree or the fixtures said.

## Alternative — `artifacts/harness/bin/`

`tests/harness/run_mcp.sh` (MCP wrapper) auto-builds to `artifacts/harness/bin/skea_harness` when missing or stale (checks `*.go` newer than binary via `find -newer`):

```bash
./tests/harness/run_mcp.sh        # builds artifacts/harness/bin/skea_harness if needed, then execs mcp
./generate_mcp_config.sh          # writes absolute-path MCP config for the editor
```

`artifacts/harness/bin/` is under `tests/artifacts/**/*` so it is gitignored by the same pattern — but it is **ephemeral** (prunable with other artifacts). Prefer `tests/harness/skea_harness` for a stable local binary.

## Keys, images, caches — also gitignored

All under `tests/artifacts/harness/`:

- `cache/base-images/*.qcow2`, `cache/runner-images/*.qcow2` → `*.qcow2` + `tests/artifacts/**/*`
- `cache/keys/id_ed25519*` → `tests/artifacts/**/*`
- `runs/*/ *.log`, `prepare/*/ *.log` → `tests/artifacts/**/*` + `*.log`
- `state/active.json` → `tests/artifacts/**/*`

Never commit them. Preserve empty dirs with `.gitkeep` (already present at `tests/artifacts/.gitkeep`, `tests/artifacts/harness/.gitkeep` etc.):

```bash
touch tests/artifacts/harness/cache/.gitkeep
git add -f tests/artifacts/harness/cache/.gitkeep  # tracked via !**/.gitkeep exception
```

## Verify

```bash
git check-ignore -v tests/harness/skea_harness
# .gitignore:43:tests/harness/skea_harness  tests/harness/skea_harness

git check-ignore -v tests/artifacts/harness/cache/base-images/debian-13-genericcloud-amd64.qcow2
# .gitignore:47:tests/artifacts/**/*  ...

git check-ignore -v tests/artifacts/harness/runs/2026-08-27T10-00-00Z/installer.log
# .gitignore:47:tests/artifacts/**/*  ...
```

If `git status` shows any of these, `.gitignore` is misconfigured — fix before committing.
