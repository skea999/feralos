# ADR-017 — Pin the Alpine Branch to v3.24 (defer the 3.25 migration)

**Status:** Accepted (user directive 2026-12-04 — "rimanere sulla 3.24 per il momento, quando sarà più stabile faremo il passaggio alla 3.25")
**Date:** 2026-12-04

## Context

The installer branch was `latest-stable`, a moving target. During the
niriAshell flagship verification round (2026-12-03/04) it started resolving
to **Alpine 3.25** — freshly released, **mid-migration to the APK v3 package
format**. Every bootstrap began failing with the same deterministic subset
(8–9 packages: `bridge`, `ifupdown-ng`, `alpine-keys`, `libssl3`, `libcrypto3`
sometimes, `zlib`, `libapk`, `ca-certificates-bundle`, `apk-tools`):

```
ERROR: zlib-1.4-r0: v2 package integrity error
[[bootstrap]][RESULT] FAIL exit=8
```

The diagnosis eliminated our side completely:

- The harness mirror cache bodies are **byte-identical to the CDN** (sha256
  proven on the cached `zlib` copy).
- A host-side replication (a 20-line python mirror over the same cache +
  the same `apk-tools-static`) **fails identically** — the VM, slirp and the
  Go proxy are exonerated.
- **The SAME `apk-tools-static-3.0.11-r0` against the `v3.24` repo installs
  27/27 clean.**

Conclusion: the 3.25 repositories ship v2-format packages whose integrity
data does not pass apk-tools 3.0.11's verification (an upstream repository
problem, confirmed by the user). Not our bug — but it breaks every install
that floats to 3.25.

## Decision

**Pin the Alpine branch to `v3.24` everywhere** until the 3.25 repositories
stabilize (user directive):

- `src/variables/variables.yaml`: `branch: "v3.24"` (was `latest-stable`).
- The harness `writeHarnessVariables` template: `branch: "v3.24"`.
- All 31 fixtures in `tests/fixtures/variables/`: `branch: v3.24`.

Branch pinning is repo-wide on purpose: FeralOS is Alpine 3.24-based
(the kded5 note, the mesa 3.24 pins, the 3.24-oriented porting notes in
every doc) — `latest-stable` was a latent drift hazard that fired now.

## Consequences

- Bootstrap installs are deterministic and verified (27/27) again.
- The drift hazard is gone until we choose to move.
- **Migration checklist (the 3.25 pass, when the repositories stabilize):**
  1. Verify the 3.25 repo passes a full `apk.static` bootstrap host-side
     (the same python-mirror replication used for this diagnosis).
  2. Rebuild the aports packages against the 3.25 toolchain (the aports CI
     container = `alpine:latest` — flip it in the same change).
  3. Re-verify the flagship fixture (btrfs_standard_niriashell) end-to-end.
  4. Update this ADR (status → Superseded) + the branch pins in ONE commit.
- The fail-loud harness chain (ADR-016 + `ignoreErrors: false`) is what
  surfaced this in one run instead of wasting the verify budget — keep it.
