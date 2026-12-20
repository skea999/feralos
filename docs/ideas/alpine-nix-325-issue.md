# Alpine bug report — pronto da incollare

**URL:** https://gitlab.alpinelinux.org/alpine/aports/-/issues/new
(serve account GitLab Alpine — registrazione gratuita; seleziona il progetto `aports`)

---

## Title

```
community/nix 2.31.5-r3 is uninstallable on 3.25-stable: depends on so:liblowdown.so.4 which lowdown-libs 3.2.1 does not provide
```

## Body

```markdown
### Description

`nix 2.31.5-r3` on 3.25-stable cannot be installed: it depends on
`so:liblowdown.so.4`, but the branch ships `lowdown-libs 3.2.1-r0` which
only provides `so:liblowdown.so.5`. The nix package appears to have been
built against lowdown 3.0.x and was not rebuilt after the lowdown
3.2.1 bump, so `apk add nix` fails for everyone on 3.25.

### Reproducer

```
$ docker run --rm alpine:3.25 sh -c 'apk update && apk add nix'
ERROR: unable to select packages:
  so:liblowdown.so.4 (no such package):
    required by: nix-2.31.5-r3[so:liblowdown.so.4]
```

Also reproduces in a full world solve (any `apk add` transaction that
includes `nix` fails with exit 3).

### Facts

- nix-2.31.5-r3 (3.25-stable/community) depends on: `so:liblowdown.so.4`
- lowdown-libs-3.2.1-r0 (3.25-stable/community) provides: `so:liblowdown.so.5=5` only
- 3.24-stable was consistent: nix 2.31.5-r0 + lowdown-libs 3.0.1 (so.4)
- edge has nix 2.36.0 (rebuilt, no issue) — but that is not usable on the stable branch
- The 3.25-stable APKBUILDs are still `nix pkgrel=3` / `lowdown pkgrel=0`,
  so no fix has landed at the time of this report.

### Expected fix

A rebuild of nix against lowdown 3.2.1 (pkgrel bump to r4) on the
3.25-stable branch.

### Environment

- Alpine 3.25-stable (x86_64), apk-tools 3.0.x
- Observed during a full-desktop install transaction (exit 3, the whole
  `apk add` fails — nix blocks unrelated packages too)
```

---

**Dopo il submit:** link dell'issue → lo registro nel CHANGELOG FeralOS
(nella voce della migrazione 3.25) e imposto un check periodico:
`nix-2.31.5-r4` (o 2.36) su `v3.25/community` = il via per riabilitare
`enableNix` nelle fixture.
