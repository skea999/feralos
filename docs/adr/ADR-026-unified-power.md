# ADR-026: Unified Power Management — acpid Single Owner + feralos-power + Patched elogind

- **Status**: Accepted
- **Date**: 2027-01-02
- **Supersedes**: the durable-workaround parts of ADR-021/ADR-023 around power commands; extends ADR-024's elogind override series
- **References**: ADR-006 (no backward compatibility), ADR-007 (dinit shutdown ordering), ADR-010 (D-Bus activation), ADR-013 (`*-config` packages), ADR-024 (elogind override)

## Context

Hypervisor shutdown/reboot and ReGreet power buttons did not work reliably. Live tests on the installed target established the root causes:

- virt-manager **Shut Down** and **Reboot** both use the QEMU ACPI Power Button (`system_powerdown`). Libvirt's `qemuDomainReboot()` without a guest agent sends `system_powerdown` and sets a fake-reboot flag: the guest must perform a clean poweroff, then libvirt restarts it. There is no separate ACPI reboot event.
- `acpid` and `elogind` both watched the same `/dev/input/event*` Power Button. On a live QMP test `acpid` called `/usr/bin/poweroff` (`dinit-poweroff`) while `elogind` concurrently logged `Power key pressed short.` and started a suspend action (`e-suspend`); shutdown was slow and racy.
- A second boot race hid the Power Button entirely: `internal_rules.yaml` virtio `modules` listed `tiny_power_button` (Alpine's `/etc/modprobe.d/blacklist.conf` blacklists it: incompatible with acpid, Alpine aports #12999), and booster loaded explicit modules ignoring the blacklist. When `acpi-tiny-power-button` bound `LNXPWRBN:00` before `button`, no Power Button input device existed and QMP `system_powerdown` did nothing. `tiny_power_button` was removed from the virtio modules list; the standard `button` driver must own `LNXPWRBN:00`.
- `elogind` was built with `-Dhalt-path=/sbin/halt -Dreboot-path=/sbin/reboot`. `loginctl reboot` executed the busybox `/sbin/reboot` after the `/etc/elogind/system-shutdown/50-feralos-dinit.sh` hook; under dinit this raced with the hook and ended as HALT instead of REBOOT.
- ReGreet runs as the unprivileged `greeter` user. `/usr/bin/reboot` (dinit-config) talks to `/run/dinitctl` mode 0600 root; under OpenRC `/sbin/reboot` busybox returns EPERM. `loginctl reboot` as greeter was denied by polkit (`Interactive authentication required`).
- Headless installs have no elogind and no desktop, so a logind-only solution cannot cover them.
- niri 26.04 hardcodes `KEY_XF86PowerOff` to `Action::PowerKeySuspend` (a blocking `org.freedesktop.login1.Manager.Suspend` call) and adds a logind `handle-power-key` block inhibitor unless `input { disable-power-key-handling }` is set. On a hypervisor power button both acpid (`/usr/bin/poweroff` -> dinit shutdown) and niri (D-Bus suspend) fired at once: the guest suspended mid-shutdown and QEMU stayed running after only part of the services stopped. The hang was the suspend race, not the turnstile stop-command.
- Ashell, Wayle, Raffi and DMS each carried custom power/logout commands to work around these issues; every new app needed manual configuration.

## Decision

### 1. ACPI single owner: acpid on every install

- `acpid` is the only handler for physical ACPI/button events on **all** installs (desktop, headless, dinit, OpenRC).
- `turnstile` dinit unit gains `stop-command = /usr/libexec/turnstile-dinit-stop` (`stop-timeout = 30`): mirroring the OpenRC `turnstiled.initd` stop(), it ends all user sessions (`pkill -TERM -u <uid>` for `/run/user/*`, bounded grace then KILL) BEFORE stopping turnstiled. Without it, dinit signalled only turnstiled and shutdown hung waiting on user-dinit teardown.
- `acpid-config` (static aports package, `replaces="acpid"`) ships `/etc/acpi/handler.sh`:
  - power button → absolute `/usr/bin/poweroff` (never PATH-dependent bare `poweroff`);
  - sleep button / lid close → `/usr/libexec/feralos-power suspend` (fallback `/sys/power/state` without elogind);
  - preserves the Alpine AC/lid logic via `/usr/share/acpid/power-supply-ac`.
- `elogind-config` (static aports package) ships `/etc/elogind/logind.conf` with all `HandlePowerKey`, `HandleSuspendKey`, `HandleHibernateKey`, `HandleLidSwitch*` (and long-press) set to `ignore`, so elogind never acts on the same event a second time.
- niri-family sessions and the niri greeter set `input { disable-power-key-handling }` (in `niri-base-config` `/usr/share/niri/base.kdl`, `dux-config` `/usr/share/dux/niri/base.kdl`, and the installer-written `/var/lib/greetd/.config/niri/config.kdl`). niri no longer takes the logind power-key inhibitor nor sends `Manager.Suspend` on `KEY_XF86PowerOff`; acpid is the single power-button owner in the greeter and in every niri-family session.
- Installed on every desktop with elogind (niri, niriWayle, niriAshell, cosmic). Headless installs have no elogind and need no config file.

### 2. Central init-aware power layer: `feralos-power`

- New aports package `feralos-power` installed on **all** systems via `standardPackages` (headless included).
- `/usr/libexec/feralos-power` dispatches root actions:
  - dinit (`/run/dinitctl` socket) → `/usr/sbin/dinit-{poweroff,reboot,halt,soft-reboot}`;
  - OpenRC → `/sbin/{poweroff,reboot,halt}` (busybox init handles these);
  - `suspend` → `loginctl suspend` when elogind/DBus is present, otherwise `/sys/power/state`;
  - `hibernate`/`hybrid-sleep`/`suspend-then-hibernate` → `loginctl`;
  - `kexec` → `/sbin/kexec -e` when available.
- Standard front-ends `/usr/bin/{reboot,poweroff,halt,shutdown,soft-reboot,systemctl}` are symlinks to the helper:
  - root → direct init-aware dispatch;
  - non-root → `loginctl <action>` (polkit), never direct init access;
  - `shutdown` parses standard flags (`-r`, `-h`/`-P`/`-p`, `-H`, `-f`, `-n`, `-t`, `now`); `shutdown now` means poweroff;
  - `systemctl` is a minimal power-action shim (`poweroff|reboot|halt|suspend|hibernate|hybrid-sleep|suspend-then-hibernate`, common flags); every other verb exits non-zero with an explicit “FeralOS has no systemd” message. This lets apps whose defaults hardcode `systemctl` work unchanged.
- `feralos-reboot`, its `zz-power` sudoers rule, and `dinit-config` (wrappers + elogind shutdown hook) are deleted.

### 3. elogind override patch 0012

`aports/src/elogind/0012-feralos-power-and-logout.patch` (on top of FeralOS 0011):

- **Reboot/shutdown/halt**: `elogind_run_helper()` executes `/usr/libexec/feralos-power <verb>` as root instead of `/sbin/{poweroff,reboot,halt}`. Existing `/etc/elogind/system-shutdown/*` hooks remain supported, but FeralOS no longer ships one. `loginctl poweroff/reboot/halt` now works identically on dinit and OpenRC; no REBOOT→HALT race.
- **Logoff**: `bus_session_method_terminate()` logs the user out when the target session is the shared `turnstiled` user-manager session (`user_stop(user, force=true)` instead of stopping only that session). This makes standard `loginctl terminate-session` work from apps running under turnstile; `loginctl kill-user $(whoami)` already worked live on dinit and remains covered.

### 4. Polkit

`polkit-power-config` rule allows `wheel` (as before) **and** `subject.isInGroup("greeter")` for `org.freedesktop.login1.{power-off,reboot,halt}` (and their multiple-sessions variants). ReGreet's default `reboot`/`poweroff` commands therefore work through `/usr/bin` wrappers → `loginctl` → patched elogind → helper → init, without sudo or setuid.

### 5. Per-application configuration removed

- **ReGreet** (`greetd-config/regreet.toml`): `[commands] reboot/poweroff` removed; ReGreet's built-in defaults work.
- **Ashell** (`ashell-config/config.toml`): power/logout overrides removed; only `lock_cmd = "veila lock"` remains because niri has no logind Lock handler. Defaults work: `shutdown now` → `/usr/bin/shutdown`; `systemctl reboot/suspend` → shim; `loginctl kill-user $(whoami)` → elogind.
- **Raffi** (`raffi-config/raffi.yaml`): only `lock: [veila, lock]` and `hide: [hibernate]` remain; suspend/reboot/shutdown use Raffi defaults through the systemctl shim; logout uses niri's compositor detection.
- **Wayle** (`wayle-config/config.toml`): reboot/poweroff overrides removed (defaults go through the shim); lock (`veila lock`) and logout (`niri msg action quit`) remain app-specific.
- **DMS** (`dux-config/skel-settings.json`): `customPowerActionReboot` removed; default power actions use the standard layer.

## Consequences

- One power implementation for every context:
  - hypervisor Shut Down/Reboot → ACPI power button → `acpid-config` → `/usr/bin/poweroff` → `feralos-power` → init; libvirt’s fake-reboot restarts the cleanly powered-off guest;
  - headless: no elogind needed — acpid and the standard root commands both call the helper; non-root standard commands fail with normal permission errors;
  - desktop: ReGreet/Ashell/Raffi/Wayle/DMS defaults go through standard wrappers/shim → `loginctl` → polkit → patched elogind → helper → init;
  - OpenRC and dinit use the same user-visible commands and the same elogind path.
- No `zz-power` NOPASSWD sudoers rule, no `feralos-reboot` wrapper, no `dinit-config` wrappers/hook.
- `lock` remains app-specific (veila) until a logind Lock bridge exists; this ADR does not cover it.
- `systemctl` shim is deliberately limited to power verbs; other systemd operations fail loudly.
- Regression tests: selftest `power_layer`, `dinit_power_helpers`, `elogind_buttons_ignored`, `niri_power_key_disabled`, updated DE config checks; live `debug_run` matrix (QMP powerdown, loginctl reboot/poweroff, greeter commands, logout) and harness dinit + OpenRC fixtures.
- Live verification: with `disable-power-key-handling` active, QMP `system_powerdown` on dinit reaches `Sending TERM/KILL to all processes...` -> `Issuing shutdown via kernel...` -> `reboot: Power down` and QEMU exits in ~1.6 s (no suspend, no `will suspend` log, no hung services).
