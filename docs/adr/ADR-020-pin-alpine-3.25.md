# ADR-020 — Pin the Alpine Branch to v3.25 (the 2026-12 migration, verified)

**Status:** Accepted (user directive 2026-12-21 — "si parti e togli tutti gli edge quindi"; verified 164/164, run `2026-12-21T18-01-24Z` + `2026-12-22T00-51-34Z`)
**Date:** 2026-12-22
**Supersedes:** ADR-017 (pin v3.24)

## Context

ADR-017 pinned the branch to v3.24 because the 3.25 repositories were mid-APK-v3
migration (v2 integrity errors at bootstrap). Since then the 3.25 repos
stabilized, AND a hard requirement landed: the niriAshell VM needs **3D
acceleration** (niri/wlroots = EGL on virgl), and **3.24's mesa 26.1.6 build
does NOT contain the virgl gallium driver** (string-verified in `libgallium`;
edge mesa 26.2.4+ restored it — the reason the edge transaction existed).

The edge transaction itself proved UNSAFE on a stable world (the apk3 solver
prefers edge candidates for untagged members and splits exact-versioned
families: clamav-libs 1.5.5 vs clamav-daemon 1.4.7 = the daemon died;
live-reproduced in a clean alpine:3.25 container). The only clean path to the
new mesa = the branch move.

## Decision

**Pin the branch to `v3.25` everywhere** (template, the 40 fixtures, the
harness carry) with **the edge step disabled** (`enableEdgeRepos: false`,
`extraPackagesEdge: []`) — NEVER mix edge packages into the stable world
(the 2026-12-20/21 lesson: five stacked failures in one day, all from edge
mixing or soname transitions):

- mesa 26.3.2-r0 (virgl included) via the `videoDrivers.virtio` rule — 7
  explicit mesa packages (gl/egl/gles/gbm are NOT transitive deps of
  dri-gallium on 3.25).
- `liblowdown-4`: the `so:liblowdown.so.4` compat library (lowdown 3.1.1,
  the last so.4 release) — 3.25's nix needs it, lowdown-libs 3.2.1 = so.5.
- `vector-openrc 989.0.62.0-r0`: the 989 override takeover (Alpine 0.62
  dropped the initd; ours = the proven 0.55 verbatim).
- `fish-tools` removed (dropped upstream in 3.25).
- greetd PAM: the vendor file moved to `/usr/lib/pam.d` — the installer reads
  both, writes the override to `/etc/pam.d` (Linux-PAM precedence).
- auditd runs `-n` (nofork), NEVER `-f` (audit 4.x: `-f` = stderr+debug mode
  — no audit.log, and a SIGHUP after a config change segfaults).
- ashell-config: `radius = "lg"` (the 0.12.x token schema; `radius = 16` is
  invalid) — the bar look preserved (the rounded ENDS on the full-width bar).

## Consequences

- The harness verification on the 3.25 base = **164/164 ALL PASS**
  (`btrfs_standard_niriashell_full_nosbtpm`, run `2026-12-21T23-33-06Z`).
- niri 25.11 → 26.04, greetd-regreet 0.2.0 → 0.5.0, elogind 127 → 128,
  pipewire 11.0.5 → 11.1.4: the flagship desktop = on the new versions.
- The aports CI container = alpine:3.25 (everything rebuilt on the same
  toolchain).
- The known upstream gaps, each with our compensations (the backlog Cleanup
  watchlist tracks the removals):
  - nix: `liblowdown-4` (remove when Alpine rebuilds nix against so.5).
  - vector: the `vector-openrc 989` initd takeover (remove when Alpine ships
    an initd again).
  - fish-tools: gone from 3.25 (removed from standardPackages).
- The edge mechanism stays IN the installer (inert: `enableEdgeRepos: false`
  in every fixture) for future one-off needs — with the RULE: never mix edge
  packages into the stable world without a coherent-family plan.
- The sb/tpm verification on 3.25 = pending (the first nosbtpm+nonix run was
  the migration proof; the sb/tpm full run = next).
