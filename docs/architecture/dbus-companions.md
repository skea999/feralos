# D-Bus Supervision Companions — the package system behind ADR-010

**Rule (ADR-010): every D-Bus-activatable daemon is a supervised dinit unit.**
The *companion* is what carries the supervision for one activation target: the
dinit unit (`<bus>.user` for session scope, `/lib/dinit.d/<unit>` for system)
plus the D-Bus override that routes the activation through the
`feralos-dbus-activate` shim. This file is the CANONICAL reference for how
companions are named, shipped, discovered and guaranteed — per activation-file
source class. The mechanism itself (shim, materialization, launch-helper gate,
troubleshooting) lives in [dbus-activation.md](dbus-activation.md); the aports
side view in `feralos-aports` `DBUS-ACTIVATION.md`.

## The guarantee model (owner principle: "devono funzionare tutti sempre")

1. **Hand-written wins**: a unit shipped by an aports package is never touched
   by the audit (`unitExists` → `OK`).
2. **The audit resolves and installs**: for a target without a unit,
   `feralos-dbus-audit --install` (chroot step 8a) resolves the companion
   package and `apk add`s it.
3. **Everything uncovered = GAP, exit 1** — the harness `dbus_audit_coverage`
   check fails, the install fails loud. The GAP is the guarantee mechanism:
   nothing is ever silently unsupervised, and nothing is silently guessed.
4. **No runtime generation for apk or flatpak** (owner decision 2026-12-12, see
   the history section). Generation exists ONLY for nix (planned, v0.1.5) — the
   one source class where per-app hand-written companions cannot exist.

## The resolution flow (`feralos-dbus-audit`)

`auditActivationTargets` scans the activation inventories —
`/usr/share/dbus-1/services`, `/usr/share/dbus-1/system-services`, the flatpak
session exports (since 0.1.3), the nix profile dirs (planned, v0.1.5) — and
dedupes by bus name (**first dir wins**; the scan order mirrors the
`XDG_DATA_DIRS` precedence: apk `/usr/share` before the flatpak exports, and
the nix profile is last — so when the same bus name exists from two classes,
the higher-priority class serves it and the duplicate never becomes a target).

For a target without a unit, `candidateNames` lists the companion-package
candidates **in resolution order**:

- **apk-sourced target** (R1b): the owner of the Exec binary first —
  `apk info --who-owns` → `<owner>-user-dinit` (session) / `<owner>-dinit`
  (system) — then the bus name (`<bus>-user-dinit`, which resolves versioned
  `provides=` aliases).
- **flatpak-sourced target**: the derived companion from the flatpak app ID
  FIRST; the who-owns candidate is **skipped** — the Exec binary is
  `/usr/bin/flatpak` (the launcher), whose owner package can never carry the
  unit. v0.1.3 resolved those targets to `flatpak-user-dinit` and reported
  "installed flatpak-user-dinit but unit still missing" GAPs — the launcher
  trap. The derived name in the MISS line = **the contract** naming exactly
  which aports package to ship next.

A `MISS` after every candidate = the GAP (exit 1). No generation, no
exemption — the report names what is missing and what to ship.

## Source class 1 — apk (25+ companions, the reference pattern)

Every upstream apk that exposes a `.service` gets a companion package named
after **the daemon's apk package** — NOT the bus name (a bus name is an API
identity: two daemons can claim one, e.g. `org.freedesktop.secrets` =
gnome-keyring/oo7). A daemon's activation files group into ONE owner-named
package (`evolution-data-server-user-dinit` ships 4 units; the 15 Plasma KAuth
helpers live in 9 owner-named system packages). Aliases ship as separate
`<Alias>.service` override files pointing at the same unit. Versioned
`provides=` only where the Exec gives no derivable owner (bare command or
shell wrapper) — **UNVERSIONED provides are virtual and `apk add <alias>`
refuses to select the provider** (run 2026-11-03T22-09-15Z proved it).

Unit shape (session):

```text
type = process
command = <real binary>
smooth-recovery = <true for persistent daemons, false for idle-exit agents>
restart = on-failure
working-dir = $HOME
load-options = sub-vars        # $USER / $HOME expand in logfile / working-dir
logfile = /var/log/dinit/$USER/<bus>.log
depends-on = dbus.user
```

Full adding-a-service checklist: [dbus-activation.md § Checklist](dbus-activation.md).
Inventory: the coverage table in [dbus-activation.md](dbus-activation.md).

## Source class 2 — flatpak (4 companions, shipped 2026-12-12)

The flatpak apps export their own activation files to
`/var/lib/flatpak/exports/share/dbus-1/services` (scanned since audit 0.1.3;
**per-user exports** `~/.local/share/flatpak/exports/…` stay OUT — the auditor
runs as root at boot, before any user exists; the dir may not exist on base
installs — exists-or-skip). A flatpak app cannot ship an apk, so the companion
is hand-written by us and **derived by name**:

### The naming convention (owner, 2026-12-12)

```text
<full-reversed-DNS-app-ID-normalized>-flatpak-user-dinit
```

- Normalization for apk: lowercase; `.` → `-`; `_` → `-`; leading non-alnum
  stripped **per element** (the digit-start workaround `org._7_zip.Archiver`
  lands on an apk-legal leading digit). Basis: flatpak/D-Bus app-ID charset =
  `[A-Za-z0-9_-]` per element, dash only in the last element per D-Bus
  (docs.flatpak.org conventions); abuild `verify_pkgname` allows
  `[a-zA-Z0-9._+-]` and forbids `_` plus a leading non-alnum.
- **Full DNS, not last-label**: the reverse-DNS domain is globally unique, so
  the mapping is mechanical and collision-free by construction. Last-label
  heuristics break (`io.github.user.App` → "app").
- The `-flatpak-` infix marks the source IN the name — never collides with an
  apk-side companion or an apk package of the same app. Example pair:
  `epiphany-user-dinit` (if an apk existed) vs `org-gnome-epiphany-flatpak-user-dinit`.
- Residual theoretical collisions (case-only IDs — bus names are
  case-sensitive — or `_`/`-` element equivalence) **fail loud**:
  `companionCollisionLines` names both IDs; the targets stay missing until a
  curated exception lands.

### The unit shapes

- **GUI apps** (Snapshot, KeyRack, Flatseal): GApplication service mode, the
  gnome-firmware precedent — `--gapplication-service` on the command,
  `smooth-recovery = false`, `restart = on-failure`. **No wrapper needed**: the
  shim's `forward_env` forwards the ENTIRE D-Bus activation environment
  (including `WAYLAND_DISPLAY`) into dinit via `dinitctl setenv` before the
  unit starts — the session env reaches the unit process.
- **Headless agents** (the Epiphany SearchProvider/WebAppProvider): the
  evolution idle-exit pattern — `smooth-recovery = false`, "do NOT respawn":
  on a clean idle exit (rc 0) the unit stops and the next activation restarts
  it; `restart = on-failure` catches crashes only.

### The Execs

VERBATIM from the stable-branch flatpak exports (`flatpak run --branch=stable
--arch=x86_64 --command=/app/bin/<bin> <app-id> [args]`): references by app ID
and branch, **upgrade-safe, never store hashes**. Capture method (no VM
needed): install the apps in a disposable container
(`docker run alpine:3.24 … flatpak --user install -y --no-deps …`) and read the
exported `.service` files — the exports are written even without runtimes.

### Shipped companions (aports `c5757ec`, audit 0.1.4 `c409ab6`)

| Companion package | Bus name(s) | Kind |
|---|---|---|
| `org-gnome-epiphany-flatpak-user-dinit` | `org.gnome.Epiphany.SearchProvider`, `org.gnome.Epiphany.WebAppProvider` | headless agents |
| `org-gnome-snapshot-flatpak-user-dinit` | `org.gnome.Snapshot` | GUI |
| `app-drey-keyrack-flatpak-user-dinit` | `app.drey.KeyRack` | GUI |
| `com-github-tchx84-flatseal-flatpak-user-dinit` | `com.github.tchx84.Flatseal` | GUI |

`depends="dinit flatpak feralos-dbus-activate"`; overrides in
`/usr/share/dinit/dbus-services/`; APKBUILD template = `dconf-user-dinit`.

## Source class 3 — nix (PLANNED, v0.1.5 direction — design recorded 2026-12-12)

The flatpak pattern CANNOT extend as-is: nix is an **open universe** — the user
can `nix profile install` any package, so per-app hand-written companions are
impossible ("mille servizi"). The owner direction: the audit executable does
EVERYTHING — detection = pure filesystem (no `nix` CLI, no curated lists, no
rules flag; the dirs' existence IS the gate), resolution = the same binary.

1. **Detection**: `scanTargets` over `/nix/var/nix/profiles/profile/share/
   dbus-1/services` (root profile) and `/home/*/.nix-profile/share/dbus-1/
   services` (user profiles — glob, the auditor runs as root). Exists-or-skip:
   no `/nix` → no targets, no noise. Bus names also present from apk are
   deduped away (apk scanned first — same precedence as `XDG_DATA_DIRS`,
   where the nix profile is last).
2. **The resolver = a mode of the same binary** (no wrapper script, no extra
   helper): `feralos-dbus-audit --resolve-nix <bus>` — at unit START reads
   `$HOME/.nix-profile/share/dbus-1/services/<bus>.service` (fallback: the
   root profile), parses the Exec with the existing parser and `execvp`s it —
   the unit process becomes the daemon. The profile symlink always points at
   the current generation → **upgrade-safe and GC-safe by construction**; a
   GC'd bus name fails loud at activation.
3. **Generation** (--install, only for uncovered nix targets): unit
   `/etc/dinit.d/user/<bus>.user` with
   `command = /usr/libexec/dinit/feralos-dbus-audit --resolve-nix <bus>`, the
   conservative template (idle-exit semantics, `working-dir = $HOME`,
   `sub-vars`, logfile, `depends-on = dbus.user`), plus the shim-routed
   override in `/usr/share/dinit/dbus-services/`. Files carry the marker
   header `# feralos-dbus-audit generated (nix)` — the audit touches ONLY
   marked files, hand-written units always win.
4. **Evergreen units**: because the resolver resolves at every start, an
   upgrade never invalidates a generated unit — no per-boot regeneration.
   Stale generated files (a bus name that vanished) are harmless: the resolver
   fails loud, the override shadows only a nonexistent name. A cleanup sweep
   is a possible follow-up, not required for correctness.
5. **Multi-user**: the unit file is system-wide (the standing model); the
   resolver reads `$HOME` at start → each session resolves its OWN profile.
   FeralOS = single-primary-user desktop; multi-user worth re-checking only
   if profiles diverge per user.

**Open points to close before implementing** (owner review):

- Per-app aports packages for nix: the design assumes NONE (universe open;
  audit-total generation). The `-nix-user-dinit` suffix stays RESERVED for a
  future hand-written companion (the escape hatch, same hierarchy as
  flatpak). Confirm.
- The resolver inside the audit binary (as designed) vs a separate helper
  binary — owner directive says inside; confirm the Go binary as unit command
  is acceptable (fast exec, no practical cost).
- The proof vehicle EXISTS: `tests/fixtures/variables/btrfs_raid0_niriashell_full.yaml`
  (niriAshell + nix + full security, `enableNix: true`). The current flagship
  fixture runs `enableNix: false` → the audit skips nix silently → the 123/123
  proof stays unaffected (backward-compatible by construction).

## History / decision record

- 2026-11-21/22: the audit becomes a standalone repo (`skea999/feralos-dbus-audit`), the two-pass install flow, `dbus_audit_coverage` gate.
- 2026-12-11: the flatpak session exports join the scan (0.1.3 `54f6983`) — the 5 GAPs of run `2026-12-11T23-55-37Z` exposed the launcher trap ("installed flatpak-user-dinit but unit still missing").
- 2026-12-12: owner rejects runtime generation AND exemptions for apk/flatpak ("non deve funzionare la maggior parte, devono funzionare tutti sempre" — a generic unit can break an activation dbus-spawn serves fine, e.g. GUI env; the loud GAP stays the guarantee). The full-DNS `-flatpak-user-dinit` convention chosen over last-label normalization; the 4 companions shipped; the audit 0.1.4 derivation + who-owns skip + collision guard. PROVEN: run `2026-12-12T01-47-34Z` **123/123** (`dbus_audit_coverage` PASS — every flatpak target FIXED/OK via the companions).
