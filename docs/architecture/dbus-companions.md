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
4. **No runtime generation — ever, for any class** (owner decision
   2026-12-12: "meglio lasciare senza supervisione piuttosto che fare una
   cosa non funzionante"). Every companion is hand-written, shipped, and
   verified by us; the audit detects, derives the name, installs.

## The resolution flow (`feralos-dbus-audit`)

`auditActivationTargets` scans the activation inventories — the flatpak
session exports (since 0.1.3), `/usr/share/dbus-1/services`,
`/usr/share/dbus-1/system-services`, the nix profile dirs (v0.1.5) — and
dedupes by bus name (**first dir wins**). The scan order mirrors the
`XDG_DATA_DIRS` precedence — flatpak exports FIRST, then the apk dirs, then
nix — so when the same bus name exists from two classes, the dedupe resolves
the companion of the class that WINS on the live bus (a dual-source name
supervised through the other twin would route the activation to the wrong
binary; the v0.1.5 order fix makes this deliberate — before it, apk was
scanned first).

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

- **GUI apps** (Snapshot, Flatseal; KeyRack is native apk `key-rack` since 2026-12-31, same unit shape): GApplication service mode, the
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
| `key-rack-user-dinit` | `app.drey.KeyRack` | GUI (native apk `key-rack` since 2026-12-31; was `app-drey-keyrack-flatpak-user-dinit`; unit = `key-rack-session` wrapper) |
| `xdg-desktop-portal-gnome-user-dinit` | `org.freedesktop.impl.portal.desktop.gnome` | portal backend (ScreenCast/Screenshot for niri, ADR-025; unit = `xdg-desktop-portal-gnome-session` wrapper) |
| `krytis-prompter-user-dinit` | `org.gnome.keyring.SystemPrompter` | GUI prompter for oo7 (ADR-024; unit = `krytis-prompter-session` wrapper) |
| `com-github-tchx84-flatseal-flatpak-user-dinit` | `com.github.tchx84.Flatseal` | GUI |

`depends="dinit flatpak feralos-dbus-activate"`; overrides in
`/usr/share/dinit/dbus-services/`; APKBUILD template = `dconf-user-dinit`.

## Source class 3 — nix (DESIGNED 2026-12-12, build-ready — the runbook makes first contact mechanical)

The flatpak pattern extends with ONE structural difference: nix Execs are
`/nix/store/<hash>/…` — generation-pinned, they die on upgrade + GC, so a unit
can NEVER embed them. The guarantee stays identical: **hand-written per-app
companions, no generation, no exemptions** (owner 2026-12-12: "meglio lasciare
senza supervisione piuttosto che fare una cosa non funzionante"). Without a
companion the activation still works (native dbus-spawn, unsupervised) — the
loud GAP is the reminder, never a malfunction.

### The resolver: `feralos-dbus-nix-resolve` (standalone Go repo)

A companion unit cannot carry a store path, so its command is the RESOLVER:

```text
feralos-dbus-nix-resolve <busname>
```

At unit START it reads `$HOME/.nix-profile/share/dbus-1/services/<bus>.service`
(fallback: the root profile `/nix/var/nix/profiles/profile/share/dbus-1/
services/`), parses `Exec=` and `execvp`s it — the unit process becomes the
daemon; dinit supervises the vendor's own command. The profile symlink always
points at the current generation → upgrade-safe and GC-safe by construction;
an app removed + GC'd → exit 1 loud. Standalone repo (`skea999/
feralos-dbus-nix-resolve`), Go, the feralos-dbus-audit CI pattern verbatim
(blocking fmt/vet/golangci-lint+gosec/test/build/govulncheck/gitleaks/yamllint/
editorconfig/typos/markdownlint) — a maintained tool, not a dead script. The
resolution is a pure `(bus) → (path, argv)` function (unit-tested without
exec'ing). aports package: source = the release tag archive (pinning policy),
installs to `/usr/libexec/dinit/feralos-dbus-nix-resolve`.

### The companion convention (mirrors flatpak, infix `-nix-`)

```text
package name:  <full-reversed-DNS-app-ID-normalized>-nix-user-dinit   (chosen per app, by us)
resolution:    <bus>-nix-user-dinit                                   (the audit's candidate)
binding:       VERSIONED provides= of every bus name in that form
```

Same normalization as flatpak (lowercase, `.`→`-`, `_`→`-`, leading non-alnum
stripped per element), same full-DNS-no-heuristics rationale for the package
name. ONE package per nix app, N units inside (the epiphany 2-in-1 /
evolution-data-server 4-in-1 precedent). **The binding is `provides=`** — a
nix `.service` carries NO app identity (only the bus name + the store Exec),
so the audit's candidate is the bus name with the infix
(`<bus>-nix-user-dinit`) and the per-app package declares a VERSIONED provide
for EVERY bus name it supervises — the R1b provides rule (UNVERSIONED
provides are virtual and `apk add` refuses to select the provider):

```sh
provides="org.gnome.Epiphany.SearchProvider-nix-user-dinit=${pkgver}-r${pkgrel}
          org.gnome.Epiphany.WebAppProvider-nix-user-dinit=${pkgver}-r${pkgrel}"
```

Unit name = canonical bus name + `.user` (unchanged); the override ships
shim-routed in `/usr/share/dinit/dbus-services/` (the `--` fallback = the
resolver, shape consistency). `depends="dinit feralos-dbus-activate
feralos-dbus-nix-resolve"`. Without nix installed the companion is inert (no
`.service` anywhere → never activated). Unit template:

```text
# feralos <companion>: D-Bus activation target for <bus> (ADR-010).
# The nix profile Exec is generation-pinned — the resolver reads the CURRENT
# profile .service at every start and execs the vendor command.
type = process
command = /usr/libexec/dinit/feralos-dbus-nix-resolve <bus>
smooth-recovery = <false for idle-exit apps, true for persistent daemons — decided per app, hand-written>
restart = on-failure
working-dir = $HOME
load-options = sub-vars
logfile = /var/log/dinit/$USER/<bus>.log
depends-on = dbus.user
```

### The audit integration (v0.1.5)

- `scanTargets` over `/nix/var/nix/profiles/profile/share/dbus-1/services`
  (root profile) + `/home/*/.nix-profile/share/dbus-1/services` (user profiles
  — glob; the auditor runs as root; the UNITS are system-wide while the
  resolver reads `$HOME` at start → each session resolves its own profile;
  single-primary-user desktop — re-check only if profiles diverge per user).
- **Scan order mirrors `XDG_DATA_DIRS`** — flatpak exports FIRST, then
  `/usr/share` (apk), then the nix dirs LAST (v0.1.5 fixes the order: the
  dedupe is first-wins and a dual-source bus name must resolve the companion
  of the class that WINS on the live bus — flatpak > apk > nix; supervising
  the other twin would route the activation to the wrong binary).
- who-owns returns "" for store paths naturally (no launcher trap). The
  candidate = the bus name with the `-nix-` infix; the per-app companion
  binds it via VERSIONED provides (see the convention above — the nix
  `.service` carries no app identity, the bus name is the only mechanical
  handle).
- A nix target without a shipped companion = GAP, exit 1, the candidate name
  in the MISS line = the contract (ship the companion declaring that
  provide).

### Runbook — when the first nix dbus-activatable app lands

1. Find the bus name(s): read the app's profile services
   (`cat ~<user>/.nix-profile/share/dbus-1/services/*.service`) — NEVER embed
   the store-path Exec anywhere; the unit carries only the bus name.
2. Create `src/<norm>-nix-user-dinit/`: APKBUILD (template =
   `dconf-user-dinit`, deps above) + one `<bus>.user` unit per service
   (resolver command + per-app restart semantics) + one shim-routed
   `<bus>.service` override + the VERSIONED provides of every bus name in
   the `<bus>-nix-user-dinit` form (the audit's resolution candidate —
   UNVERSIONED provides are virtual and `apk add` refuses them).
3. sha512sums, pkgrel discipline, CI → Pages.
4. Nothing else: the audit (≥ 0.1.5) derives the name, apk-adds the companion
   at install, and `dbus_audit_coverage` turns the GAP green.
5. If the app is GUI: the session env (incl. `WAYLAND_DISPLAY`) reaches the
   unit through the shim's `forward_env` — the gnome-firmware/flatpak-GUI
   precedent; no wrapper.

Today there are ZERO nix companions to ship (no dbus-activatable app in the
nix-enabled fixtures) and no harness run is required — the audit build+tests
+lint and both CIs are the verification. The first app in the rules = the
first companion, mechanically, per this runbook.

## History / decision record

- 2026-11-21/22: the audit becomes a standalone repo (`skea999/feralos-dbus-audit`), the two-pass install flow, `dbus_audit_coverage` gate.
- 2026-12-11: the flatpak session exports join the scan (0.1.3 `54f6983`) — the 5 GAPs of run `2026-12-11T23-55-37Z` exposed the launcher trap ("installed flatpak-user-dinit but unit still missing").
- 2026-12-12: owner rejects runtime generation AND exemptions for apk/flatpak ("non deve funzionare la maggior parte, devono funzionare tutti sempre" — a generic unit can break an activation dbus-spawn serves fine, e.g. GUI env; the loud GAP stays the guarantee). The full-DNS `-flatpak-user-dinit` convention chosen over last-label normalization; the 4 companions shipped; the audit 0.1.4 derivation + who-owns skip + collision guard. PROVEN: run `2026-12-12T01-47-34Z` **123/123** (`dbus_audit_coverage` PASS — every flatpak target FIXED/OK via the companions).
- 2026-12-12 (same day, the nix round): the owner rejects generation for nix TOO (same principle — per-app companions there as well; "la rilevazione deve farla tutta dbus audit" = the DETECTION is audit-total: pure filesystem, no nix CLI, no rules flag). The resolver = a STANDALONE Go repo (`feralos-dbus-nix-resolve`, the audit CI pattern — not a dead script) because the nix Execs are generation-pinned and can never be embedded in a unit; the companions depend on it. The scan-order fix (flatpak exports before `/usr/share` — mirror `XDG_DATA_DIRS`, supervise the winning twin) rides audit 0.1.5. No harness run (zero nix dbus apps today) — the runbook above makes the first companion mechanical.
