# FeralOS Security Stack

**Canonical detail source for the security stack** (ADR-012 enterprise stack + ADR-014 variables). `AGENTS.md` links here; this file owns the per-tool inventory, file paths, and the deferred-work TODOs.

## Variables (ADR-014 — the 2026-11-22 split)

Four INDEPENDENT toggles (defaults, owner 2026-12-30: `enableApparmor: true`,
`enableCompleteSecurity: false` (opt-in — was true until 2026-12-30),
`enableHardening: false`, `enableAntivirus: false`; no layering — they do not
imply each other; antivirus split from hardening per owner 2026-12-27):

| Variable | Package | What rides it |
|---|---|---|
| `enableApparmor` | `apparmor-config 0.1.0-r0` (renamed from `base-security-config r6`, ADR-022) | the AppArmor stack + `40-apparmor.conf` (`apparmor=1 security=apparmor`; the tokens LEFT `50-hardening.conf`) + `98-apparmor-userns.conf` (`kernel.unprivileged_userns_apparmor_policy=1` — AppArmor-only sysctl, moved from hardening 2026-12-27) — enablement `apparmor: boot` rides the `base-security-config` packageLogic key |
| `enableCompleteSecurity` | `complete-security-config` | the enterprise stack below (audit/AIDE/fail2ban/Tracee/lynis) + `audit.rules` + `aide.conf` + daily cron — enablement (`auditd/fail2ban/tracee: default`) rides the family key |
| `enableHardening` | `hardening-config r13` | static kernel hardening (sysctls 93-99, modprobe blacklist, umask, `50-hardening.conf`) + `set-permissions` (boot) — enablement rides the `hardening-config` family key (ClamAV moved out, 2026-12-27) |
| `enableAntivirus` | `clamav-config r4` | ClamAV stack via the Alpine `clamav` meta package (pulls `clamav-scanner` + `clamav-daemon` → `clamdscan`/`freshclam`/libs) + static `clamd.conf`/`freshclam.conf` + `/etc/clamav/certs` — enablement (`clamd/freshclam: default`) rides the `clamav-config` family key |

`internal/security_stack.go` is DELETED (ADR-013 wave B): the static configs
are package-shipped; `BaselineAide` lives in `features/completesecurity.go`
(step 18 — the baseline must capture the FINAL filesystem state) and gates on
BOTH the variable and the `aide` package in the live pkg list.

## Principle

Local-only desktop stack, minimum tool count, every tool logs to `/var/log` (Vector collects; manual remote shipping later = one `conf.d` drop-in). Memory-safe preference — the two C exceptions (auditd userspace, AIDE) are documented in ADR-012 with rationale. NOT always-on anymore (ADR-014): the enterprise stack is `enableCompleteSecurity`-gated.

## Stack inventory

| Layer | Package(s) | Service units (both inits) | Config (installer-written) | Log path | Vector source |
|---|---|---|---|---|---|
| Syscall audit | `audit` + `audit-openrc` + `audit-dinit` (auto via conversion) — dep-installed via `complete-security-config` | `auditd` | `/etc/audit/audit.rules` (`complete-security-config` — fully static: ALL watches ship in the file, `-e 2` LAST) | `/var/log/audit/audit.log` (self-rotated by auditd.conf) | `audit_logs` |
| File integrity | `aide` (feralos port of Alpine testing; no daemon) — dep-installed via `complete-security-config` | — (daily cron `/etc/periodic/daily/aide-check`, package-shipped) | `/etc/aide.conf` (`complete-security-config`) + baseline db (step 18, `features/completesecurity.go`) | `/var/log/aide/aide.log` | `aide_logs` |
| Brute-force IPS | `fail2ban` + `fail2ban-dinit` (BOTH-INIT override, `replaces=fail2ban-openrc`) — dep-installed via `complete-security-config` | `fail2ban` | `/etc/fail2ban/jail.d/50-feralos.conf` (`fail2ban-config`) | `/var/log/fail2ban.log` (own logrotate) | `fail2ban_logs` |
| Runtime detection | `tracee` (feralos port — first musl packaging; SHARED build) | `tracee` | `/etc/dinit.d/config/tracee.conf` (tuning; also `/etc/conf.d/tracee`) | `/var/log/dinit/tracee.log` (dinit) / `/var/log/tracee.log` (OpenRC) | rides `dinit_services` (dinit) |
| Conformance report | `lynis` (feralos port; no daemon) | — (daily cron from package) | none (package default.prf) | `/var/log/lynis.log` | `lynis_logs` |
| Malware (ANTIVIRUS-gated) | `clamav` meta (`clamav-daemon` + `clamav-scanner` + `freshclam` + `clamdscan`/libs) + `clamav-daemon-dinit` + `freshclam-dinit` (dep-installed via `clamav-config`) | `clamd` (depends-on freshclam), `freshclam` | `/etc/clamav/clamd.conf` + `freshclam.conf` (`clamav-config`, ADR-013) | `/var/log/clamav/clamd.log` + `freshclam.log` (own logrotate) | `clamav_logs` |

## File ownership (installer)

- `src/chrootPhase/internal/security_stack.go` — BASE stack configs (audit rules, fail2ban jail, aide config/cron), called step 2b; `BaselineAide` at step 18 (AFTER the edge install — the baseline must capture the final filesystem state).
- ClamAV packages ride as apk DEPENDENCIES of `clamav-config` (ADR-013 R2 family consolidation; owner 2026-12-27 split) — enablement rides the `clamav-config` packageLogic key, gated by `enableAntivirus` (`features/antivirus.go`). AppArmor does NOT ride hardening (ADR-014 — `base-security-config`).
- `src/chrootPhase/internal/logging.go` — Vector gated sources + `conf.d` drop-in dir + README + install-time `vector validate --skip-healthchecks`.
- aports: `audit-dinit`, `fail2ban-dinit`, `tracee`, `aide`, `lynis`, `clamav-daemon-dinit`, `freshclam-dinit` (all tag-pinned).

## Key mechanics

- **audit.rules**: lean baseline, fully STATIC (sudo-rs + openssh are always in the FeralOS base — the sudo/ssh watches ship in the file, RedHat static-rules.d style; doas dropped, not in the base), `-e 2` immutable-until-reboot LAST; loaded by `auditctl -R` best-effort (dinit wrapper `|| true` — immutable reloads fail with EPERM by design and must never kill the daemon). auditd.conf (package default) self-rotates.
- **auditd runs `-n`, never `-f`** (audit-dinit r1, 2026-12-21): in audit 4.x `-f` sets `D_FOREGROUND` AND switches the message mode to stderr+debug (`MSG_STDERR/DBG_YES`, auditd.c) — the audit records then land on dinit's logfile instead of `/var/log/audit/audit.log` (the file never exists: log-notify's audit source is dead, the first-boot `log_group` grant has nothing to grant), and a SIGHUP after a config change (`log-notify-access` sets `log_group` on the first boot) reopens a NULL log FILE and segfaults. Measured live on the target (Alpine 3.25 audit 4.2.1, run `2026-12-21T01-09-52Z`: `segfault at 8c in ld-musl` — on Alpine `libc.so` IS `ld-musl`, same binary; reproduced + fixed with `tests/debug_run`). `-n` = nofork: the process stays in the foreground for dinit with normal file logging, and the same SIGHUP reopens the log with the new group (live-verified).
- **fail2ban**: `nftables-multiport` banaction (nftables CLI comes from the firewall package; the f2b table is independent of the FeralOS `inet feralos` table); sshd jail tails vector's `/var/log/auth.log` (polling backend); first-boot race (vector not yet written auth.log) self-heals via smooth-recovery.
- **Tracee**: shared musl build ON PURPOSE (static loads ZERO Go-signature plugins); `builtin.so` compiled in the same musl/Go env (abuild); binary at `/usr/libexec/tracee/tracee` (signatures MUST sit in `<dir-of-exe>/signatures/`); libbpf 1.5.1 vendored-submodule pinned as a second tag-archived source; eBPF object compiled at build time (clang19) and `go:embed`-ed. Tuning: `TRACEE_ARGS` (event scope, `--perf-buffer-size`) — default loads the full event catalog; third-party idle RAM ≈ 500MB.
- **lockdown=integrity** (hardening cmdline, ADR-012): `LOCKDOWN_BPF_READ_KERNEL` (confidentiality-only) rejects kernel-memory-read BPF programs — Tracee cannot load under confidentiality.
- **ClamAV**: `clamd --foreground` (CLI overrides config file — clamd.c argv scan); `freshclam --daemon --foreground --user clamav` (dinit) / package initd (OpenRC); DB init = freshclam's job on the target (the installer-time snapshot is GONE — no snapshot pull, no snapshot check); clamd depends-on freshclam (the Alpine `rc_need="freshclam"` semantic). **freshclam >= 1.5 requires `/etc/clamav/certs` to EXIST** (hardcoded default certs dir — a missing dir = hard init failure "Failed to create a new code-signature verifier", then no DB and clamd never starts); Alpine 3.24 (1.4.7) and edge (1.5.5-r1) ship NO certs dir — `clamav-config` r2 creates it empty (0755): the classic embedded CVD RSA signature needs no cert file. Measured live run `2026-12-20T16-42-08Z` (edge upgrade pulled clamav-libs 1.4.7 → 1.5.5-r1): freshclam init failed → `clamd_service` + `freshclam_service` FAIL.
- **Vector conf.d**: `/etc/vector/conf.d/*.yaml` merged on top of the base config by the wrapper (shell-resolved glob — empty dir = no extra args); manual remote shipping = one admin file; README documents component-ID collisions.

## TODO (deferred by owner decision, 2026-11-15)

1. **CrowdSec offline port** (engine + `cs-firewall-bouncer` + baked hub; research done: engine ~160MB RSS, bouncer ~26MB, hub MIT, CAPI off config verified) → **replaces fail2ban** when landed.
2. **firewalld replacement** — DONE: replaced by Alpine nftables + `firewall.enable`/`firewall.allowSsh` (ADR-021). A future FeralOS router firewall controller remains backlog work.

## Verification

Harness (gated per variable, ADR-014): under EnableCompleteSecurity `auditd_service`, `auditd_rules`, `auditd_immutable`, `fail2ban_service`, `fail2ban_sshd`, `tracee_running`, `tracee_log`, `aide_baseline`, `aide_cron`, `lynis_present`, `config_packages_complete_security`; under EnableApparmor `config_packages_apparmor` (cmdline `apparmor=1` + boot enablement); under EnableHardening `config_packages_hardening` (sysctls + set-permissions); under EnableAntivirus `config_packages_antivirus` (clamav-config + configs + service enablement), `clamd_service`, `freshclam_service` (the `clamav_db_snapshot` check is REMOVED — the installer snapshot is gone, freshclam owns the DB init; a snapshot check could only fail); `services_status` golden lists append `auditd`/`fail2ban`/`tracee` ONLY under EnableCompleteSecurity; `vector_conf_d` proves the drop-in mechanism.
