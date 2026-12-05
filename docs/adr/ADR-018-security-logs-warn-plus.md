# ADR-018: Security stack logs warn-and-above

Date: 2026-12-05 — Status: accepted

## Context

Issue #5: on a hardening-on validation run, `/var/log/dinit/tracee.log`
reached ~450 MB in ~35 minutes (and `/var/log/messages` grew alongside).
The tracee service runs the upstream default = the FULL syscall event
catalog; fail2ban logs at the default INFO; the daily logrotate gave no
size cap between runs.

## Decision

The security stack ships a warn-and-above posture by default, WITHOUT
reducing detection capability:

- **tracee**: `--events` scoped to the 30 built-in signature detections
  (anti_debugging … system_request_key_config_modification) +
  `sched_process_exec` (one small JSON line per exec: keeps the log
  non-empty and gives a compact process timeline), and `--log warn`
  for tracee's own operational logger (default info). The signature
  engine derives its findings from base events internally — selecting
  the signature events loses NO detection; what drops is the raw
  syscall firehose meant for manual forensics.
- **fail2ban**: `loglevel = WARNING` in jail.d/50-feralos.conf. Bans,
  jails and actions unchanged — only the chatter drops.
- **auditd**: unchanged. The shipped rules were already lean (identity
  watches, modules, time-change — no all-syscall watch); auditd.conf
  self-rotates at its own size cap.
- **Rotation**: already size-based since 2026-11-28 (`logrotate-config`:
  `maxsize 20M` + the hourly cron) — unchanged by this ADR.

## Consequences

- Tracee log volume drops from ~450 MB/h to the detection set (a few
  MB/h worst case); the live file stays under the 20M maxsize cap.
- The full catalog remains available: an empty `TRACEE_ARGS` in a local
  edit of `/etc/dinit.d/config/tracee.conf` (dinit) or
  `/etc/conf.d/tracee` (OpenRC) restores the upstream default.
- `enableDebug` does NOT change the security posture: the harness and
  the validation runs get the same scoped set. The ~450 MB observation
  behind issue #5 was the debug-era volume; with this ADR the posture is
  uniform, and the harness check `security_log_posture` guards it.
- Regression-guarded by the `security_log_posture` harness check
  (tracee `--log warn` + the event scope present, fail2ban WARNING,
  auditd lean) and by the security-switch table tests
  (`security_log_posture` rides `enableCompleteSecurity`).

## References

- Issue #5 (the 450 MB observation), ADR-015 (logs under /var/log).
- tracee v0.24.1 event list: docs/docs/events/builtin/security-events.md
  (man pages generated from the same release definitions).
