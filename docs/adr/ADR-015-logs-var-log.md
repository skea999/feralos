# ADR-015 — All Logs Under /var/log

**Status:** Accepted (user directive 2026-12-03)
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
