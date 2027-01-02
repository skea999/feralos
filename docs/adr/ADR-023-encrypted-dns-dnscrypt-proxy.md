# ADR-023: Encrypted DNS via dnscrypt-proxy (Nested `dns` Variables)

- **Status**: Accepted — amended 2027-01-02 (plaintext DNS egress block implemented via `netfilter-dns-config`)
- **Date**: 2026-12-30
- **References**: ADR-006 (no backward compat), ADR-013 (`*-config` pattern), ADR-014/022 (security toggles), ADR-021 (nested `firewall` variables), `docs/architecture/dns.md`

## Context

The installer wrote a static plaintext `/etc/resolv.conf` from the
`internal_rules.yaml` `resolvNameservers` tunable (OpenDNS, UDP/53, no
encryption). A flat optional `nameservers` user variable overrode it per
install. DNS on the wire was always unencrypted, and on desktops
NetworkManager could rewrite `resolv.conf` with DHCP-provided servers.

Owner request (2026-12-30): encrypted DNS configurable by variable, with a
memory-safe implementation.

## Decision

1. **Nested `dns` variables** in `variables.yaml`:
   ```yaml
   dns:
     encrypted: true            # default true (ApplySecurityDefaults)
     nameservers: ["9.9.9.9"]   # ONLY used when encrypted: false
   ```
   Validation: `encrypted: false` requires ≥1 valid IPv4/IPv6 address in
   `nameservers` (fail loud at load); with `encrypted: true` the list is
   ignored. The old flat `nameservers` variable is REMOVED (ADR-006).
   `internal_rules.yaml` `resolvNameservers` stays as the INSTALL-TIME
   chroot bootstrap only (apk needs plain DNS during install) — it no
   longer drives the shipped system config.

2. **encrypted: true → `dnscrypt-proxy` (Alpine community, Go =
   memory-safe)**: the Alpine package ships a complete working default
   config (`/etc/dnscrypt-proxy/dnscrypt-proxy.toml`: listen
   `127.0.0.1:53`, DoH + DNSCrypt servers with `require_nolog`,
   `bootstrap_resolvers` IPs, `ignore_system_dns = true`, cache 4096) and
   the OpenRC initd — FeralOS ships **NO `dnscrypt-config`
   package** and no config override. The dinit unit comes from
   `feralos-aports` `dnscrypt-proxy-dinit` (runs as `dnscrypt` +
   CAP_NET_BIND_SERVICE file capability applied by post-install/trigger).
   Enablement rides the internal_rules packageLogic key = the installed
   package name: `dnscrypt-proxy: services: {"dnscrypt-proxy": "default"}`
   — never a `*-config` key. Final `/etc/resolv.conf` = `nameserver
   127.0.0.1`.

3. **encrypted: false → plain** `/etc/resolv.conf` with a `nameserver`
   line per configured address; no dnscrypt-proxy.

4. **DHCP/NM neutralized** in BOTH modes: the installer writes
   `/etc/udhcpc/udhcpc.conf` with `RESOLV_CONF=no` (ifupdown-ng udhcpc
   must not rewrite `resolv.conf`), and when NetworkManager is present
   (desktop; detected by the `/etc/NetworkManager` dir — Alpine ships no
   `NetworkManager.conf`) writes `/etc/NetworkManager/conf.d/99-feralos-dns.conf`
   with `[main] dns=none` + `rc-manager=unmanaged`. NM itself has no
   DoT/DoH client (only delegates to systemd-resolved, absent on Alpine).

5. **Owner file** `src/chrootPhase/features/dns.go` (`DNSPackages` /
   `SetupDNS`), called from `packages.go` (+ rules reapply) and
   `chroot_phase.go` step 9b (AFTER desktops.Setup — last writer of
   `resolv.conf`).

## Consequences

- Fail-closed: `encrypted: true` points `resolv.conf` at 127.0.0.1; if
  dnscrypt-proxy is down, no plaintext fallback happens. First start
  fetches the public-resolvers list (cached in `/var/cache/dnscrypt-proxy`).
- Harness: fixture loading/context carries `dnsEncrypted`/`dnsNameservers`;
  new checks `config_packages_dns`, `dns_encrypted_setup`,
  `dns_plain_setup`, `nm_dns_off`; new fixture
  `btrfs_standard_dns_plain.yaml`.
- **Implemented 2027-01-02**: when `firewall.enable: true` and
  `dns.encrypted: true`, `FirewallPackages` selects the static aports
  `netfilter-dns-config` package (`/etc/nftables.d/70-feralos-dns.nft`):
  output UDP/TCP 53 is allowed on loopback and for the `dnscrypt` service
  user (Alpine default `bootstrap_resolvers`/`netprobe` still use port 53),
  then dropped for everything else. Plain mode does not install it;
  `firewall.enable: false` installs neither nftables nor the drop-in.
  Harness checks: `firewall_dns_egress` + `firewall_dns_egress_plain`.
