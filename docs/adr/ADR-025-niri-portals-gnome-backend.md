# ADR-025: Niri ScreenCast/Screenshot via xdg-desktop-portal-gnome

- **Status**: Accepted
- **Date**: 2027-01-01
- **References**: ADR-010 (D-Bus activation), ADR-013 (`*-config` packages), `aports/src/xdg-desktop-portal-gnome/README.md`

## Context

OBS Studio and Discord/Electron ScreenCast failed on niriAshell (OBS logs
`Failed to select source, denied or cancelled by user`, portal-wlr log
`wlroots: no output found`). Root cause: niri implements screencasting
through the GNOME portal D-Bus APIs (`org.gnome.Mutter.ScreenCast`, built
with `xdp-gnome-screencast`) and screenshots through
`org.gnome.Shell.Screenshot`. Upstream niri requires
`xdg-desktop-portal-gnome` and ships `niri-portals.conf` with
`default=gnome;gtk;`. `xdg-desktop-portal-wlr` is made for wlroots
compositors, cannot enumerate niri outputs, and was never functional for
a ScreenCast/Screenshot despite being configured as the backend.

FeralOS had replaced `xdg-desktop-portal-gnome` with an empty 999 shadow
dummy (to satisfy Alpine `niri-portalsconf`'s dependency without pulling
`nautilus`) and routed ScreenCast/Screenshot to the wlr backend.

## Decision

1. **Real `xdg-desktop-portal-gnome`** in `feralos-aports`
   (`pkgver=999.51.0`, port of Alpine community 51.0): keeps upstream
   source + `gsettings-desktop-schemas-dep.patch`; drops `nautilus` from
   `depends`; builds `-Dsystemd=disabled` with no `-systemd` subpackage.
   Closure adds only `gnome-desktop`, `libgnome-bg-4`, `libgnome-desktop-4`
   on niri-family installs (all other linked libs already present).
2. **niri portals conf** (`niri-base-config`
   `/etc/xdg-desktop-portal/niri-portals.conf`):
   ```
   [preferred]
   default=gtk;
   org.freedesktop.impl.portal.ScreenCast=gnome;
   org.freedesktop.impl.portal.Screenshot=gnome;
   org.freedesktop.impl.portal.Secret=oo7-portal;
   ```
   `default=gtk` keeps FileChooser and other generic interfaces on the GTK
   backend — that is why nautilus is not needed (xdp-gnome's FileChooser
   talks to Nautilus, never routed here).
3. **Supervision**: `xdg-desktop-portal-gnome-user-dinit` (unit
   `org.freedesktop.impl.portal.desktop.gnome.user` + dinit override +
   `xdg-desktop-portal-gnome-session` wrapper resolving
   `WAYLAND_DISPLAY` and pinning `GDK_BACKEND=wayland`), ADR-010.
4. **Rules**: `xdg-desktop-portal-gnome` replaces `xdg-desktop-portal-wlr`
   in the niri/niriWayle/niriAshell package lists and in
   `dinitSkipSessionManaged`; `xdg-desktop-portal-wlr-user-dinit` is
   retired (the wlr portal is no longer installed).
5. **Screenshot** also routes to the gnome backend (niri implements
   `org.gnome.Shell.Screenshot`).

## Consequences

- OBS Studio, Discord and any xdg-desktop-portal ScreenCast client get the
  native niri source/window picker and PipeWire stream; Screenshot portal
  uses `org.gnome.Shell.Screenshot`.
- Selftest `screencast_portal` guards the package/binary/portal file,
  portal pins, unit and wrapper; harness golden user-service lists expect
  the gnome portal unit instead of wlr.
- Maintenance: update procedure for the override lives in
  `aports/src/xdg-desktop-portal-gnome/README.md` (re-sync Alpine
  APKBUILD/patches, keep no-nautilus and dinit flags, verify niri's
  `xdp-gnome-screencast` + `org.gnome.Shell.Screenshot` interfaces).
