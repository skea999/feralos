# DNS

Canonical detail for FeralOS DNS (ADR-023). Index pointer: `AGENTS.md`.

## Modes

`variables.yaml`:
```yaml
dns:
  encrypted: true            # default true (ApplySecurityDefaults)
  nameservers: ["9.9.9.9"]   # ONLY when encrypted: false (required; IPv4/IPv6)
```

| Mode | Runtime | resolv.conf |
|---|---|---|
| `encrypted: true` | `dnscrypt-proxy` (Alpine, Go) loopback stub on 127.0.0.1:53 → DoH/DNSCrypt upstreams | only `nameserver 127.0.0.1` |
| `encrypted: false` | no daemon | one `nameserver` line per `dns.nameservers` |

`ValidateConfig` (via `ValidateNameservers`) rejects `encrypted: false` with
an empty/invalid list — fail loud at load; with `encrypted: true` the list
is ignored.

## Encrypted mode (dnscrypt-proxy)

- Alpine `dnscrypt-proxy` package provides binary + complete default
  config `/etc/dnscrypt-proxy/dnscrypt-proxy.toml` (listen 127.0.0.1:53,
  DoH+DNSCrypt, `require_nolog`, bootstrap IPs, `ignore_system_dns`,
  cache) + OpenRC initd. **No FeralOS config package.**
- dinit unit: `feralos-aports` `dnscrypt-proxy-dinit`
  (`/lib/dinit.d/dnscrypt-proxy`, wrapper `/usr/lib/dinit/dnscrypt-proxy`,
  env `/etc/dinit.d/config/dnscrypt-proxy.conf`; runs as user `dnscrypt`;
  CAP_NET_BIND_SERVICE applied as file capability by post-install +
  trigger because Alpine's dinit is built without capability support).
  OpenRC initd ships with the Alpine package (install_if on base).
- Enablement: `internal_rules.yaml` packageLogic (key = installed package):
  `dnscrypt-proxy: services: {"dnscrypt-proxy": "default"}` — never a
  `*-config` key. Both inits consume the same services map.
- First boot fetches the public-resolvers list (cached in
  `/var/cache/dnscrypt-proxy`). Fail-closed: if the daemon is down, the
  system has no DNS (no plaintext fallback).

## Installer flow

- `features/dns.go` (owner): `DNSPackages` → `["dnscrypt-proxy"]` when
  encrypted; `SetupDNS` → writes final `/etc/resolv.conf`, prints the mode
  line, and writes the NetworkManager drop-in when NM is present.
- `chrootPhase` step 9b runs `features.SetupDNS` right AFTER
  `desktops.Setup` (last writer of `resolv.conf`).
- DHCP clients neutralized by `SetupDNS` in BOTH modes:
  - `/etc/udhcpc/udhcpc.conf` → `RESOLV_CONF=no` (busybox default.script
    sources it; without this ifupdown-ng udhcpc overwrote `resolv.conf`
    with the DHCP DNS at every boot/renew — proven by harness run
    `2026-12-30T01-16-39Z`: `10.0.2.3` came back after install);
  - `/etc/NetworkManager/conf.d/99-feralos-dns.conf` → `[main] dns=none` +
    `rc-manager=unmanaged` when NetworkManager is present (detected via
    `/etc/NetworkManager` dir — Alpine ships NO `NetworkManager.conf`).
- `internal_rules.yaml` `resolvNameservers` = INSTALL-TIME chroot bootstrap
  only (chroot_phase.go step 0 for apk) — not the shipped system config.
- Wizard (`createConfig`): prompts encrypted DNS; asks nameservers only
  when plain.

## NetworkManager (desktop)

NM rewrites `/etc/resolv.conf` on DHCP renewals when `dns=default`. The
installer detects NM (`/etc/NetworkManager` dir in the chroot — Alpine has
no `NetworkManager.conf`, config lives in `conf.d/10-manage.conf`) and
writes `/etc/NetworkManager/conf.d/99-feralos-dns.conf`:
```
[main]
dns=none
rc-manager=unmanaged
```
Applies in both modes. NM has no native DoT/DoH client (only
systemd-resolved delegation, absent on Alpine).

## Harness

- context keys: `dnsEncrypted` (bool), `dnsNameservers` (list).
- checks (`tests/selftest/checks.yaml`): `config_packages_dns`,
  `dns_encrypted_setup` (resolv.conf → 127.0.0.1, service running, live
  query resolves), `dns_plain_setup` (resolv.conf == configured
  nameservers, no dnscrypt), `nm_dns_off` (drop-in present when NM is),
  `firewall_dns_egress` / `firewall_dns_egress_plain` (conditional
  netfilter-dns-config, see above).
- fixture: `btrfs_standard_dns_plain.yaml` (`encrypted: false`).

## Firewall plaintext DNS egress block

When `firewall.enable: true` **and** `dns.encrypted: true`, the installer
selects the static aports `netfilter-dns-config` package (ADR-013 package
selection, `features/firewall.go` `FirewallPackages`). It ships
`/etc/nftables.d/70-feralos-dns.nft`, included by Alpine's `/etc/nftables.nft`:

- output chain: allow UDP/TCP 53 on `lo` (the local `dnscrypt-proxy` stub on
  127.0.0.1:53) and from the `dnscrypt` service user (Alpine's default
  `bootstrap_resolvers` + `netprobe_address` still use plaintext port 53);
- drop all other UDP/TCP 53 egress with the `FeralOS: block plaintext DNS
  egress` comments (counter + comment, no log prefix — not a Vector source).

`dns.encrypted: false` does not install the package, so plain mode keeps
direct UDP/TCP 53 egress to the configured nameservers. `firewall.enable:
false` installs neither nftables nor the drop-in. DoH/DNSCrypt upstream
traffic (port 443) is unaffected.

Harness: `firewall_dns_egress` (`firewallEnable: true, dnsEncrypted: true`,
drop-in + loaded rules), `firewall_dns_egress_plain` (`firewallEnable: true,
dnsEncrypted: false`, package/drop-in absent and rules not loaded);
`firewall_disabled` asserts the package is absent.
