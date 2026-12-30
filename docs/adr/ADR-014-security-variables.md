# ADR-014: Security Variables — baseSecurity / completeSecurity / hardening

- **Status**: Accepted — AMENDED 2026-12-29 (ADR-022): `baseSecurity` renamed `apparmor` (`enableApparmor`, package `apparmor-config`, file `apparmor.go`); the split itself is unchanged. AMENDED 2026-12-30 (owner defaults): `enableCompleteSecurity` default `false` (opt-in; was `true` in D1)
- **Date**: 2026-11-22
- **References**: `docs/architecture/security_stack.md`, `docs/architecture/package-configs.md`, `docs/architecture/feature_confinement.md`, `docs/guides/variables.md`, ADR-012, ADR-013

## Context

ADR-012 (2026-11-15) shipped the "base security stack" — auditd, AIDE,
fail2ban, Tracee, lynis — as ALWAYS-ON (hardcoded in `standardPackages`):
every install carries the enterprise observability tools whether or not the
target wants them. Tracee alone idles around 500 MB RAM. Meanwhile the
kernel hardening (sysctls, module blacklist, cmdline fragment, umask) and
AppArmor rode one `enableHardening` toggle through the `hardening-config`
family package, mixing three different concerns in one switch:

1. Mandatory access control (AppArmor) — a posture, not a tool set.
2. Enterprise observability (auditd/AIDE/fail2ban/Tracee/lynis) — heavy,
   opt-in-able by nature.
3. Static kernel hardening (+ ClamAV, the only tool exception the owner
   wants) — cheap, static, no daemons.

The installer also still wrote the last two static security configs
(`/etc/audit/audit.rules`, `/etc/aide.conf` + daily cron) — the open rows of
the ADR-013 migration inventory.

## Decision

Split the security work into THREE INDEPENDENT variables (owner decisions
2026-11-22 — defaults D1: `enableBaseSecurity: true`,
`enableCompleteSecurity: true`, `enableHardening: false`; D2: set-permissions
stays in the hardening family; D3: `enable*` YAML prefix; D4: no layering —
the toggles do not imply each other):

| Variable | Go owner (`features/`) | Package (ADR-013 R2) | Content |
|---|---|---|---|
| `enableBaseSecurity` | `basesecurity.go` | `base-security-config` | AppArmor stack + `40-apparmor.conf` LSM cmdline fragment (trigger: reassemble + UKI rebuild) |
| `enableCompleteSecurity` | `completesecurity.go` | `complete-security-config` | audit, aide, fail2ban (+ fail2ban-config), tracee, lynis + `audit.rules` + `aide.conf` + daily cron |
| `enableHardening` | `hardening.go` (existing) | `hardening-config r5` | sysctls 93-99, module blacklist, `50-hardening.conf`, umask, ClamAV stack, `set-permissions` (boot) |

- AppArmor LEAVES `hardening-config` and `50-hardening.conf`: the LSM
  enablement (`apparmor=1 security=apparmor` fragment + stack deps + boot
  enablement) is a base-security concern.
- The enterprise stack LEAVES `standardPackages`: nothing security-related is
  always-on anymore; only infrastructure (klogd, vector, feralos-dbus-audit).
- `internal/security_stack.go` is DELETED: `writeAuditRules`/`writeAideConfig`
  move to the `complete-security-config` package (the vendor audit package
  ships no `audit.rules`; r1 makes the file FULLY static — sudo-rs and
  openssh are always in the FeralOS base, so the sudo/ssh watches ship in
  the file above the `-e 2` immutable marker and no post-install exists;
  feralos-aports issue #2). `BaselineAide` stays Go in
  `features/completesecurity.go` (step 18: the baseline must capture the
  FINAL filesystem state — not packageable).
- Service enablement for dep-installed packages rides the FAMILY keys in
  `internal_rules.yaml` (`base-security-config` → apparmor boot;
  `complete-security-config` → auditd/fail2ban/tracee default;
  `hardening-config` → clamd/freshclam/set-permissions) — the standalone
  `audit`/`fail2ban`/`tracee`/`clamav-daemon` keys remain for manual apk-add
  installs only.
- `BaselineAide` gates on BOTH `enableCompleteSecurity` and the `aide` package
  being present in the live `apk info` list.

## Consequences

- A minimal install can now opt out of ~0.5 GB of Tracee RAM and the whole
  enterprise stack with `enableCompleteSecurity: false`, while keeping the
  MAC baseline on (or off) — three orthogonal knobs instead of one.
- The ADR-013 static-config inventory is EMPTY for security files: the
  chroot-installation prerequisite (spec-distro §7 item 3 — no installer
  writing configs) advances.
- Harness checks are gated per variable: the auditd/AIDE/fail2ban/Tracee/
  lynis domain only registers under `enableCompleteSecurity`, the AppArmor
  checks under `enableBaseSecurity`, clamav under `enableHardening`; the
  `services_status` golden lists append auditd/fail2ban/tracee only under
  `enableCompleteSecurity`.
- The `apparmor=1` cmdline tokens now appear in `/etc/kernel/cmdline` only
  when `base-security-config` is installed (the harness `apparmor=1` grep
  moved from `config_packages_hardening` to `config_packages_base_security`).
- ADR-012's "always-on enterprise observability OOTB" goal is superseded:
  the stack ships OOTB via the DEFAULT (`true`), but a user variables.yaml
  without the new keys gets zero-value `false` (YAML semantics) — document
  the defaults in the template and `variables.md`.


## Amendment 2026-12-06 (issue #8)

The zero-value fallback this ADR documented for files without the keys
contradicted the intent above ("the stack ships OOTB via the DEFAULT"):
the security switches have no validator, and an unattended run with a
pre-split or guide-copied variables.yaml installed nothing, silently.
Resolution: BOTH config loaders now prefill the documented default
BEFORE yaml.Unmarshal — `ApplySecurityDefaults` in the installer's
LoadConfig (src/utils/config/config.go), the same prefill in the
harness's LoadVariablesFile (the expectations are gated on the same
switches), and the no-file wizard path in main.go. Absent keys now
resolve to base on, complete on, hardening off; explicit values —
including explicit false — always win. Pinned by
TestMissingSecurityKeysConfigFile.

## Amendment 2026-12-27 (antivirus split)

`enableHardening` carried ClamAV as "the only tool exception" since the
2026-11-22 split. Owner decision: antivirus is its own independent toggle.

FOUR independent toggles (no layering — they do not imply each other):
`enableBaseSecurity` (default true), `enableCompleteSecurity` (default true),
`enableHardening` (default false), `enableAntivirus` (default false).

| Variable | Feature owner | Package | What rides it |
|---|---|---|---|
| `enableAntivirus` | `chrootPhase/features/antivirus.go` | `clamav-config 0.1.0-r4` | the ClamAV stack via the Alpine `clamav` meta package as apk dependency (pulls `clamav-scanner` + `clamav-daemon` → `freshclam`/`clamdscan`/libs) + static `clamd.conf`/`freshclam.conf` + `/etc/clamav/certs`; enablement `clamd/freshclam: default` rides the `clamav-config` packageLogic key (both inits; dinit units auto-installed from the `-openrc` subpackages) |

`enableHardening` keeps static kernel hardening + `set-permissions` only.
`clamav-config` (already the static ClamAV config package) becomes the
antivirus family package; `hardening-config` drops the ClamAV dependencies.
No installer-side ClamAV/freshclam configuration exists or is needed — all
config/service files are package-shipped (ADR-013). Default stays off
(`enableAntivirus: false`), matching the previous effective default
(`enableHardening: false` meant no ClamAV).
