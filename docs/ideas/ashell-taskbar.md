# ashell Taskbar module — the plan (patch on the official upstream)

> Status: APPROVED design, not started. Owner directives: Windows-taskbar semantics (grow/shrink on open/close, click = focus, right-click = menu), implemented as a PATCH carried by the `ashell` APKBUILD against the OFFICIAL upstream tag — no fork.

## Decision recap

| Choice | Value | Why |
|---|---|---|
| Vehicle | Rust module INSIDE ashell (patch) | the icons live in the bar: palette, radius, margins for free; no second layer surface |
| Source | OFFICIAL MalpenZibo tag tarball, PINNED as today | the pinning rule (tag = version contract, sha512 = guard) stays intact — the upstream sha512 never changes |
| Our delta | one `.patch` file in `aports/src/ashell/`, listed in `source=` | abuild `default_prepare` applies it; precedent: `dinit-chimera` carries 3 patches this way |
| Protocol | `wlr-foreign-toplevel` (niri supports it; ashell already uses it for Tray/Privacy) | toplevel id = stable identity: no slot race, native grow/shrink, minimized state when the compositor exposes it |

Escalation path if the patch outgrows carrying: upstream PR first (preferred — it may be absorbed), full fork last.

## Semantics to implement (owner-approved)

- One button per open window; grows/shrinks on toplevel add/remove (event-driven, no polling).
- Focused window's button = highlighted (pressed state).
- Left click = `activate` that toplevel. Right click = context menu per button (close; later: move-to-workspace as the minimize equivalent, pin-to-all-workspaces as the pin equivalent).
- Optional design-time decisions (NOT blocking): grouping by app-id (submenu), ordering (open-order vs most-recent), minimize if niri 26.04 exposes the state via the protocol.

## Development workflow (the clone lives in artifacts)

The clone = throwaway and regenerable: it lives under `tests/artifacts/harness/cache/upstream/ashell` — `cache/` is NEVER auto-pruned (`cleanOldRuns` touches only `runs/`), and everything under `tests/artifacts/` is gitignored, so the clone never pollutes the repo.

```bash
# 1. the dev clone (once)
mkdir -p tests/artifacts/harness/cache/upstream
git clone --branch v0.12.1 --depth 1 https://github.com/MalpenZibo/ashell \
  tests/artifacts/harness/cache/upstream/ashell

# 2. dev loop: write the Taskbar module, test with cargo on the clone
cd tests/artifacts/harness/cache/upstream/ashell
cargo test --lib && cargo build

# 3. freeze the delta: the patch file lands in the aports package dir
cd tests/artifacts/harness/cache/upstream/ashell
git add -A && git commit -m "wip: Taskbar module"
git format-patch -1 --stdout > /home/skem/Progetti/feralos/aports/src/ashell/taskbar-module.patch

# 4. wire the package (aports/src/ashell/APKBUILD):
#    source="<official tag tarball, UNCHANGED>
#            taskbar-module.patch"
#    sha512sums="<official sha, UNCHANGED>
#                <sha512 of the patch>"
#    pkgrel bump
# 5. push aports -> CI builds OFFICIAL tag + our patch -> Pages -> harness run
#    -> screens/desktop.png shows the taskbar
```

Upstream source untouched: the official sha512 stays byte-identical, our delta = one explicit, versioned, diff-able file.

## CI on the patch ONLY (the ursine pattern: all the gates, scoped to OUR code)

Problem: fmt/clippy/test run on the WHOLE patched tree — upstream style would flood the gates with noise we must not "fix" (upstream is not ours to touch).

Design = **baseline-diff linting**: run the gate twice (pristine tag vs patched tag) and gate ONLY on the delta our patch introduces.

New workflow `verify-patch.yml` in `feralos-aports` (sibling of the existing `verify-sources.yml`):

```text
job verify-patch:
  1. checkout the official tag tarball twice:
       base/  (pristine)          patched/ (tag + taskbar-module.patch applied)
  2. cargo fmt --check            on the FILES the patch touches only:
       git -C patched diff --name-only --diff-filter=AM <tag> -- '*.rs'
       -> rustfmt --check --edition 2021 <those files>
  3. cargo clippy --no-deps       run on BOTH trees; keep only the diagnostics
       whose file:line falls inside the patch delta (baseline diff) — any NEW
       warning = fail; upstream pre-existing warnings = ignored (not ours)
  4. cargo test --lib             on the patched tree, only the tests the patch
       adds or touches must pass (upstream tests must keep passing too — a
       breaking upstream test = the patch is wrong, fail loud)
  5. secrets/PII scan             on the patch file itself (the information-scan
       patterns), never on upstream
  6. shellcheck / docs check      n/a for the patch (no shell, but the aports
       repo docs gate still applies to this workflow file itself)
```

Same gate family as the ursine repo CI (fmt, clippy, tests, secrets), but every check is scoped so our fixes = only on our code — upstream stays byte-untouched and byte-ungated.

## Selftest integration (when the module ships)

- `ashell_layout` gains the Taskbar name in the asserted `[modules]` string (byte-exact, as done for Tempo).
- A new `taskbar_toplevels` check: `niri msg --json windows` non-empty while the bar runs; visual proof = `screens/desktop.png` (the bar carries the window buttons).

## Checklist

- [ ] dev clone + module skeleton (ToplevelState, button list, activate)
- [ ] click/scroll + right-click menu (close first)
- [ ] icons: app-id → Nerd Font/emoji fallback + FeralOS Icons font glyphs
- [ ] focused-state styling from the ashell palette
- [ ] patch file + APKBUILD wiring + pkgrel bump
- [ ] `verify-patch.yml` green (baseline-diff gates)
- [ ] harness run: 170+/170 + screens/desktop.png visual
