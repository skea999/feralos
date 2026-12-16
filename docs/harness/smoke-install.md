# Smoke-install policy: ASHELL FLAGSHIP ONLY in the shared root

**Owner decision (2026-12-14)**: the CI smoke-install (`build.yml` → "Smoke-install built packages") installs **only the niriAshell flagship package set** in the shared root. It was already decided this way — this file records it.

## Why

- The DE config packages are **mutually exclusive** (one DE per install): `greetd-ashell-config` / `greetd-dux-config` / `greetd-wayle-config` all ship `/etc/greetd/config.toml` — co-installing them in one apk root = the overwrite error ("trying to overwrite ... owned by").
- The other variants (dux vs wayle statics, incus vs incus-feature, keyring vs oo7) = the same class: never co-installed on a real machine.

## The two-layer smoke

1. **Per-package isolated smoke** (every apk, fresh root each): proves every single package installs cleanly on its own — including the non-flagship variants. Nothing skipped here.
2. **Shared-root install**: ONLY the `keep_pkgs` set in `build.yml` (the niriAshell flagship: ashell, ashell-config, greetd-ashell-config, greetd-config, niri-base-config, dinit-chimera, satty, log-notify-session, the user-dinit glue, oo7, matugen). Everything else = skipped with "not flagship". `dinit-chimera` is in the set because the shared-root artifact checks verify the dinit boot service + the init wrapper it ships.

## Rule for new packages

A new package lands in `keep_pkgs` ONLY if it belongs to the flagship install flow. Everything else = covered by layer 1.

## History

- 2026-12-14: the skip-list grew per-conflict (wayle/dux greeter configs); the owner directed the inversion — the keep-list approach = the policy forever.
