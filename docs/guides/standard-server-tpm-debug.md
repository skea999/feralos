# Standard server + TPM: known limitation with debug enabled

## Status (2026-11-30)

**Configuration valid, pending upstream fix.** No installer or fixture
change is needed or wanted: when Alpine updates `booster` to a release
containing the multi-device mount fix, the standard-server TPM
configuration works as-is. NOTHING must be changed in our code or
fixtures when that happens.

## The symptom

`btrfsStandardServer` + `enableTPM` + `enableDebug: true`: the verify
boot (the one after the TPM binding) intermittently fails with
`Timeout waiting for root filesystem`. Frequency ~50%: same code, same
fixture, one run passes (22-32-02Z), the next fails (23-01-17Z).

## The mechanism (from the booster.debug serial)

1. Both LUKS root members unlock via clevis TPM2 token (~3.2s), both
   passwords match (~3.5s).
2. booster creates dm-0 (3.53s) and mounts it IMMEDIATELY — but the
   RAID1 needs BOTH members, and dm-1 is still ~40ms away (3.58s).
3. btrfs: `open_ctree failed: devid missing` — the failed open leaves
   the fsid registered; every later mount of the partner hits
   `fs is already mounted` + `ioctl busy` and booster gives up.

## Why it is only the server layout

btrfsRaid0 wins the same race by timing luck. The single-disk layouts
have no multi-member fs at all. skeaSimpleServer (the reference
implementation) documents the identical journey in
`installer/chroot.sh` (comments around line 276): same booster 0.12
race, mitigated by `device=<second mapper>` in rootflags — which
FeralOS already carries (`rootflags=subvol=@,device=/dev/mapper/luks-<u2>`
in `btrfsStandardServer/partitioning.go`) — plus residual flakiness.

## The amplifying factor: the console flood

`enableDebug: true` puts `loglevel=7` + `booster.debug` on the kernel
cmdline. booster prints every uevent to the console; the slowed event
loop widens the dm-0/dm-1 gap and (on minimal fixtures with
`append_all_modaliases`, see boot.go) can even overflow the udev
monitor (`no buffer space available` → zero blkinfo → dead boot,
run 2026-11-29T18-42-12Z). The kernel request list itself is complete:
FeralOS force-loads everything skeaSimpleServer force-loads and more.

## The upstream fix (already on booster master)

`waitForBtrfsDevicesReady` (init/btrfs.go): booster polls the
`BTRFS_NR_DEVICES_READY` ioctl on /dev/btrfs-control and mounts a
multi-device root only after EVERY member is registered. Not present in
booster 0.12 (Alpine, what we install) nor 0.13 — master only.

## What to do when Alpine ships it

Nothing. `apk upgrade` pulls the fixed booster; the next install/verify
boot is deterministic. If it does NOT become deterministic after the
upgrade, THEN the fallback work item is a feralos-aports `booster`
package at a master snapshot (makedepends=go; upstream ships
packaging/arch/PKGBUILD as the base) — but that is a fallback, not the
plan.

## Do NOT

- Do not change the kernel cmdline of the server layout: the text is
  byte-identical to the working skeaSimpleServer line (verified across
  runs: passed vs failed boot differ only in the per-install UUIDs).
- Do not "fix" the race in the installer: it lives inside booster's
  mount sequencing.
- Do not drop `booster.debug`/`loglevel=7`: they are the only reason
  this is diagnosable from run artifacts (the TPM verdict check reads
  the booster serial for the clevis token evidence).
