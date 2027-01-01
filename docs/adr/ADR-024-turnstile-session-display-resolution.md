# ADR-024: Turnstile Session Display Resolution (elogind override)

- **Status**: Accepted
- **Date**: 2027-01-01
- **References**: ADR-010 (D-Bus activation), ADR-004 (no compat), `aports/src/elogind/README.md`, `docs/guides/niri.md#secrets-oo7`

## Context

FeralOS runs every user-session daemon (compositor, oo7-daemon, portals,
GUI helpers) in the turnstile-spawned per-user dinit instance. Turnstile
registers that user manager in logind through its own PAM service
(`/etc/pam.d/turnstiled` → `pam_elogind`), so logind sees a **shared**
seatless session (`Service=turnstiled`, `Class=background`,
`Type=unspecified`). The real graphical login session (greetd →
`Type=wayland`, `Class=user`) is a separate session `cN` created by the
display manager PAM stack.

Consumer software that asks logind for the session of a PID therefore gets
the turnstiled background session. `oo7-daemon` chooses its interactive
prompter from `Manager.GetSessionByPID(pid)` → `Session.Type`:
graphical (`wayland`/`x11`) → GNOME backend
(`org.gnome.keyring.SystemPrompter` → `krytis-prompter`); anything else
(`unspecified`, `tty`) → CLI backend
(`org.freedesktop.secrets.CliPrompter`, only provided transiently by
`oo7-cli`), which fails with `ServiceUnknown ... cliPrompter` for GUI apps
(KeyRack, flatpak, browsers). The same shared-session limitation exists on
Chimera Linux.

## Decision

Carry one FeralOS patch on the **elogind** package (989 override series,
`aports/src/elogind/0011-turnstile-session-resolve-to-display.patch`,
ported from Chimera cports `main/elogind/patches/turnstile-dbus-session.patch`
by q66):

- `Manager.GetSessionByPID` resolves the session for the PID as before; if
  that session's `Service` is `"turnstiled"` and the owning user has a
  `display` session elected by logind (`user->display`), it returns the
  **display session** path instead. Without a display session the
  turnstiled session is returned unchanged.
- The helper (`turnstile_session()`) is the same semantics Chimera applies
  to `Session.SetBrightness`.
- No hardcoded session type: `user->display` is elected dynamically by
  logind (wayland/x11/tty), so a graphical login started after the user
  manager is picked up automatically; a tty-only login stays
  non-graphical and keeps the CLI prompter.
- The turnstile session itself is left untouched (still `Service=turnstiled`,
  Class=background, Type=unspecified); the existing polkit turnstile patch
  (`aports/src/polkit/patches/turnstile.patch`) continues to ignore it and
  fall back to `sd_uid_get_display`.
- No `pam_env` static configuration, no turnstiled PAM modification, no
  hardcoded `XDG_SESSION_TYPE`.

The shared session remains seatless by design: Seat/TTY are **not**
forwarded into the turnstiled PAM stack because elogind refuses a second
session on an occupied VT (`Already occupied by a session` in
`CreateSession`).

## Consequences

- oo7-daemon (`oo7` stock Alpine, unmodified) selects the GNOME backend and
  activates `org.gnome.keyring.SystemPrompter` (krytis-prompter) for
  user-dinit processes; KeyRack unlock/create dialogs work.
- D-Bus session lookups in general resolve turnstile-managed processes to
  the user's display session (consistent with the polkit fallback).
- Limitation: libelogind's cgroup-based `sd_pid_get_session()` (no D-Bus)
  still reports the turnstiled session; polkit remains covered by its own
  patch. Other libelogind consumers keep the old behavior unless patched
  the same way.
- Maintenance: `elogind` is now a FeralOS override (`989.255.24`). Update
  procedure (re-sync Alpine APKBUILD + patches, rebase the patch, test the
  selftest `turnstile_display_lookup` check) lives in
  `aports/src/elogind/README.md`.
- Verified by selftest `turnstile_display_lookup` (`GetSessionByPID` of the
  user dinit returns the display session with `Type=wayland`).
