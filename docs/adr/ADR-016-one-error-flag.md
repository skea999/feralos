# ADR-016 — One Error Decision Flag (the SKEA_NONINTERACTIVE_DECISION removal)

**Status:** Accepted (user directive 2026-12-03: "an installer error must fail the harness")
**Date:** 2026-12-04

## Context

`shell.ExecuteCmd` had TWO overlapping error gates:

1. `SKEA_IGNORE_ERRORS=1` (from the config `ignoreErrors`) → log `[ERROR][IGNORED]`, continue.
2. `SKEA_NONINTERACTIVE=1` + `SKEA_NONINTERACTIVE_DECISION=ignore|skip|fail` → warn and continue / abort.

Two flags doing the same job = two chances to disagree. The failure that forced this ADR: the harness passed `SKEA_NONINTERACTIVE_DECISION=ignore` while the fixture said `ignoreErrors: false` — the bootstrap integrity failure printed `RESULT FAIL exit=8` and the install CONTINUED with a half-installed `alpine-base` (the `chroot apk add` then died with 127 — no `apk` in the target) and the run kept going. Three separate fixes were needed to even reach this ADR: respect the fixture's `ignoreErrors` (the harness forced best-effort), forward it into the runner `variables.yaml` (`writeHarnessVariables` had `ignoreErrors: true` HARDCODED in the template), and the DECISION gate documented here.

## Decision

**ONE flag decides continue-vs-abort: `ignoreErrors` (env `SKEA_IGNORE_ERRORS`).**

After the 3 retries, in order:

1. **`critical` steps always abort** — luksFormat, passwd, and the other can't-continue steps bypass every flag (strengthened: they previously only bypassed the DECISION gate, not `SKEA_IGNORE_ERRORS`).
2. **`SKEA_IGNORE_ERRORS=1`** → `[ERROR][IGNORED]`, continue (best-effort).
3. **`SKEA_NONINTERACTIVE=1` without it** → abort (no human to ask, no best-effort declared).
4. **Otherwise** → the interactive `[s]top / [i]gnore / [r]etry` prompt (real hardware).

`SKEA_NONINTERACTIVE` now means ONE thing: never prompt. `SKEA_NONINTERACTIVE_DECISION` is REMOVED from the code, the harness install script, the firstBoot wrappers (`SKEA_IGNORE_ERRORS=1` replaces it — same best-effort semantics for the standalone secureboot/tpm binaries), and the docs.

## Harness

- The install script exports `SKEA_NONINTERACTIVE=1` only; the error decision arrives via the installer config.
- `writeHarnessVariables` carries the fixture's `ignoreErrors` value (`yn(cfg.IgnoreErrors)`) — no hardcoded `true`.
- `write.go` (`WriteFile`/`WriteFileAppend`) honors the same single flag.
- Every fixture in `tests/fixtures/variables/` sets `ignoreErrors: false` explicitly (fail-loud matrix); best-effort stays available per-run by setting it `true`.

## Consequences

- One knob, one place: the fixture decides, the runner carries it, the installer enforces it, the harness dies with the real error.
- Fail-visible: a silently-continuing half-install is impossible in harness runs unless the fixture explicitly asks for best-effort.
- The interactive prompt survives for real-hardware installs (unattended and non-interactive are harness/container concepts, not real-hardware ones).
