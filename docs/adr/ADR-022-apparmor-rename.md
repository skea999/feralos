# ADR-022: baseSecurity Renamed to apparmor (Variable + Package + File)

- **Status**: Accepted
- **Date**: 2026-12-29
- **References**: ADR-013 (`*-config` package pattern), ADR-014 (security variables), ADR-006 (no backward compat), `docs/architecture/security_stack.md`, `docs/architecture/feature_confinement.md`

## Context

ADR-014 split the always-on security stack into four independent toggles.
One of them, `enableBaseSecurity`, ships ONLY the AppArmor family: the
AppArmor stack, the LSM cmdline fragment (`40-apparmor.conf`), and the
userns AppArmor sysctl (`98-apparmor-userns.conf`) — all packaged as
`base-security-config` with the owner file `chrootPhase/features/basesecurity.go`
(originally `basesecurity.go`).

The name no longer says what the toggle is. "Base security" reads as a
security LEVEL (implying less than "complete security"), but the variable
is a technology choice: AppArmor on or off. The other three toggles
(`enableCompleteSecurity`, `enableHardening`, `enableAntivirus`) mix both
styles. The naming rules for this repo require camelCase variables and
snake_case files that name the thing directly (the `firewall` precedent:
`firewall.enable` + `features/firewall.go`, ADR-021).

## Decision

Rename the AppArmor toggle everywhere — installer, aports, harness, docs —
with NO backward compatibility (ADR-006, the installer runs once, fresh):

| Item | Old | New |
|------|-----|-----|
| YAML variable | `enableBaseSecurity` | `enableApparmor` |
| Go field | `User.EnableBaseSecurity` | `User.EnableApparmor` |
| Go funcs | `BaseSecurityPackages` / `SetupBaseSecurity` | `ApparmorPackages` / `SetupApparmor` |
| Owner file | `chrootPhase/features/basesecurity.go` | `chrootPhase/features/apparmor.go` |
| aports package | `base-security-config` | `apparmor-config` (`0.1.0-r0`, fresh package) |
| apk trigger | `base-security-config.trigger` | `apparmor-config.trigger` |
| packageLogic key | `base-security-config:` | `apparmor-config:` (`apparmor: boot` unchanged) |
| Harness check | `config_packages_base_security` | `config_packages_apparmor` |
| Wizard prompt | "Enable Base Security (AppArmor)" | "Enable AppArmor" |

Semantics unchanged: `enableApparmor: true` (default) installs
`apparmor-config`, which enables the AppArmor LSM via the cmdline fragment
and the `apparmor` service at the `boot` runlevel.

Firewall is NOT touched: `firewall.enable` / `firewall.allowSsh` already
comply with the naming rules (camelCase keys, snake_case file) — verified
during this rename, no change.

## Consequences

- `variables.yaml`, all 44 harness fixtures, the wizard template and the
  generator carry `enableApparmor`; an old `enableBaseSecurity` key fails
  loudly as an unknown key (fail-loud, ADR-016 posture).
- aports: `base-security-config` is DELETED (renamed dir), no
  `replaces=`/provides shim — no compatibility (ADR-006).
- Harness check id `config_packages_apparmor`; the selftest binary must be
  REBUILT after the `checks.yaml` rename (go:embed — the 2026-12-29 Dock
  round proved a stale binary runs stale assertions).
- The other three security toggles keep their names — `completeSecurity`
  describes the STACK it enables (the enterprise observability family) and
  `hardening`/`antivirus` are already technology-named; renaming them is
  out of scope.
