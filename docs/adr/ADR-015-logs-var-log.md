# ADR-015 — All Logs Under /var/log

**Status:** Accepted (user directive 2026-12-03) — AMENDED 2026-12-24: one exception for userspace daemon self-logs
**Date:** 2026-12-03

## Context

Before this ADR, FeralOS logs were scattered across four homes:

| Log | Old home | Problem |
|---|---|---|
| Greeter session (niri+regreet output) | `/var/lib/greetd/session.log` | The greetd OpenRC initd `start_pre` re-imposes `greetd:greetd` on `/var/lib/greetd` EVERY start (`checkpath -d -m750 -o greetd:greetd`) — a greeter-spawned CREATE there fails permission-denied and the greeter dies instantly with it (run 2026-12-03T00-32-49Z: "greetd process MISSING", 0 logins, 29 session checks red). |
| Session launcher milestones | `$XDG_RUNTIME_DIR/wayle-session.log` (tmpfs, r11-era) | Dies WITH the session: every login failure deleted its own evidence. Undiagnosable. |
| User dinit service logs (all `*-user-dinit` units) | `$HOME/.local/share/dinit/<svc>.log` | Off-policy; needs a per-user skel dir shipped only via niri-base-config; invisible to a central ops sweep. |
| System logs | `/var/log/messages`, `auth.log`, `daemon.log` | Already correct (the reference home). |

## Decision

**Every FeralOS log lives under `/var/log`.** No exceptions.

1. **Greeter session log** → `/var/log/greetd-session.log`. The greetd-config post-install PRE-CREATES it owned by `greeter` (an existing greeter-owned file only needs file-write for `>>`, which no checkpath touch can revoke). All DE greeter scripts (`greeter-{niri,wayle,ashell}.sh`) redirect there.
2. **Session launcher logs** → `/var/log/wayle-session.log`, `/var/log/ashell-session.log` (wayle-session r13, ashell-session r4). The INSTALLER pre-creates them owned by the primary user (`ensureSessionLogs`, desktops.go) — packages install BEFORE user creation, so the packages cannot. A missing file = the launcher runs WITHOUT logging (the redirect is the only fatal-risk point; the wrappers no longer `mkdir -p` the runtime dir for it).
3. **User dinit service logs** → `/var/log/dinit/$USER/<svc>.log`. All 87 `*-user-dinit` unit files swept (52 packages, pkgrel bumped, checksums regenerated). `USER=` is GUARANTEED in the turnstile-spawned daemon environment (`exec_utils.cc: add_str("USER=", lgn.username)` — verified in the pinned upstream source), and dinit `sub-vars` substitutes it from the daemon env.
4. **Per-user log dirs pre-created at install**: `/var/log/dinit/<primary-user>` by the installer (`ensureSessionLogs`), `/var/log/dinit/greeter` by the greetd-config post-install. Owned by the respective user, mode 750.
5. **Rotation**: `/etc/logrotate.d/feralos-session-logs` (installer-written): `/var/log/dinit/*/*.log` + the greeter + launcher logs — weekly, rotate 4, 10M, compress, `copytruncate` (the daemons keep their fds; no HUP dance).

## Consequences

- Login failures keep their evidence: a dead session can no longer delete its own log.
- The greeter survives a checkpath churn: the log pre-creation is the fix that made greeter-ashell.sh viable at all.
- Central ops: one `ls /var/log/dinit/*/` covers every user service; logrotate handles the retention.
- The `$USER` dependency is load-bearing: if turnstile ever drops `USER=` from the spawn env, every user service fails loudly ("opening log file") — the harness session checks catch it on the next run (fail-visible by design).
- dinit does NOT mkdir the logfile parent — a missing `/var/log/dinit/$USER` fails the unit; both known users (primary + greeter) get their dirs at install/package time.

## Amendment 2026-12-24 — userspace daemon self-logs stay user-owned

**Exception (owner directive): a daemon's OWN dropped-events log, written by the
daemon as the session user, lives in the user state dir, NOT `/var/log`.**
`log-notify`'s `dropped_log` was pinned to `/var/log/log-notify.log` — the user
service could never create it (`/var/log` not user-writable → EACCES) and every
dropped event fell back to stderr (run 2026-12-24T00-42-55Z). The line is
REMOVED upstream (skea999/log-notify `14b22d9`); the daemon's default resolver
lands on `$XDG_STATE_HOME/log-notify/dropped.log` →
`~/.local/state/log-notify/dropped.log`.

The ADR-015 scope is unchanged for everything else: dinit-captured unit logs
still go to `/var/log/dinit/$USER/` (that channel WORKS — dinit, running under
turnstile, holds the fd the installer pre-created), as do the greeter and
launcher logs. The dividing line: logs the INSTALLER or dinit provisions under
`/var/log` = yes; files a userspace daemon must CREATE ITSELF at runtime = its
own state dir. Pre-creating a `/var/log` file for every userspace daemon would
re-introduce the `ensureSessionLogs` churn for each new daemon — not scalable
and unnecessary once the daemon defaults to user-writable state.

**Update 2027-01-01 (log-notify 0.2.15)**: the dropped-event log now
self-rotates by size inside log-notify (`[general] dropped_log_max_bytes`
default 1 MiB, `dropped_log_backups` default 3; `.1`..`.N` mode 0600, `0`
disables / truncates). It stays in the user state dir and needs no system
`logrotate`; the system `logrotate` policy continues to handle `/var/log`
logs only.
