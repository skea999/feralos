# ADR-021 — nftables firewall with nested `firewall` variables

## Status

Accepted — AMENDED 2026-12-30 (owner default): `firewall.allowSsh` default `false` (SSH closed unless opted in; was `true` in the original decision)

## Date

2026-12-28

## Context

FeralOS used Alpine `firewalld` as the host firewall. Alpine builds firewalld
nftables-only, but the runtime is still a resident Python D-Bus daemon with
XML/INI configuration and its own zone abstraction.

The owner decided to move to plain Alpine `nftables`:

- no firewalld daemon;
- no firewalld-dinit package;
- no iptables service;
- no custom firewall config package;
- standard Alpine `nftables` ruleset and service;
- the firewall gets its own variables block.

Two related facts:

- Podman 6 uses Netavark 2.1, which creates nftables rules natively; the old
  explicit `iptables` dependency in the Podman feature was obsolete.
- Alpine `fail2ban 1.1.1` still depends on the `iptables` package. The owner
  accepts that dependency. It must not create or enable an iptables firewall
  service, and `iptables-dinit` remains an optional package for users who
  explicitly want plain iptables persistence.

## Decision

### Variables

The variables block is nested:

```yaml
firewall:
  enable: true
  allowSsh: true
```

Defaults are both `true`, prefilled before YAML decoding in both loaders
(installer and harness). Explicit values — including `false` — win.

### Package and service

`firewall.enable` installs Alpine `nftables`. Service enablement is standard
`internal_rules.yaml` packageLogic:

```yaml
nftables:
  services: {"nftables": "default"}
```

The normal dinit conversion installs `nftables-dinit` from `nftables-openrc`.
The service loads Alpine’s shipped `/etc/nftables.nft` at boot.

### SSH exception

Alpine’s shipped ruleset has input policy drop and no SSH rule. When
`firewall.allowSsh` is true, the installer writes one variable-dependent
drop-in:

```text
/etc/nftables.d/10-allow-ssh.nft
add rule inet filter input tcp dport 22 accept comment "FeralOS: allow SSH"
```

Alpine’s `/etc/nftables.nft` already includes `/etc/nftables.d/*.nft`.

### Podman and fail2ban

- Podman no longer installs `iptables`; Netavark 2.1 uses nftables natively.
- Alpine fail2ban is unchanged. It may pull the `iptables` package, but
  FeralOS does not enable any iptables service.

## Consequences

- The base firewall is a standard Alpine package and a declarative nftables
  ruleset.
- There is no resident firewall manager and no firewall D-Bus API.
- Tools that expect firewalld/ufw backends (for example desktop firewall UIs)
  cannot manage this firewall.
- A future router/OpenWrt-replacement firewall controller must generate
  nftables rules or extend the declarative model.

## Verification

Selftest checks:

- `config_packages_firewall` — package, ruleset, service enablement, no
  firewalld;
- `firewall_ssh_rule` — SSH drop-in and loaded accept rule;
- `firewall_disabled` — no firewall service enablement when disabled.
