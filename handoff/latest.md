# Handoff — 2026-12-20 (fine round sweep /var/log + upower)

## Stato di fine sessione
- aports: `d8f16c5` (pushed, CI da verificare — comando: `gh run list --repo skea999/feralos-aports --branch main --limit 1`)
- feralos develop: `c19d9e2` (pushed, CI da verificare)
- log-notify upstream: `v0.2.10` tag (main `0b57f0e`) — pubblicato, verde
- Runner harness: `skea-runner.qcow2` RICOSTRUITO pulito (1.86 GB) + cloud-init disabilitato dopo il provisioning (flag `/etc/cloud/cloud-init.disabled`)

## Cosa è atterrato (tutto verificato live in run 2026-12-20T00-54-57Z, 165/165)
1. Sweep `/var/log`: check `final_varlog_runtime_errors` (selftest, LAST row): grep raw advisory, mai fail, apk.log escluso, report impaginato → `varlog-sweep.txt` nel run dir.
2. Fix alla fonte (righe sweep md 1-30 in `docs/harness/varlog-runtime-sweep.md`):
   - xcursor: `niri-base-config` r6 (alias `/usr/share/icons/default/index.theme` + blocco cursor skel)
   - power key: `niri-base-config` r7 (polkit rule `50-feralos-login-inhibit.rules` — i processi di sessione NON hanno loginuid kernel)
   - stasis: r5 skel seed `~/.config/stasis/stasis.rune` (allineato a desktop-settings v0.28.0)
   - rtkit: `rtkit-dinit` (bus-named on-demand) + `rtkit` su tutte le desktop
   - wireplumber-logind, pipewire-pulse, pipewire-spa-bluez (BT audio era ROTTO)
   - log-notify 0.2.10: dropped log = `~/.local/state/log-notify/dropped.log`
   - awww-session r4: pre-crea `~/.cache/awww`
3. **upower = RIGA 3 (decisione finale)**: il pacchetto `upower` su ogni desktop list; NIENTE voci nel services map (la row-2 boot-enable con initd self-shipped = SBAGLIATA, revert `d8f16c5`; ADR-010 amendment corretto). Il consumatore (SPA bluez5 battery-%) attiva upowerd via dbus su ENTRAMBI gli init.

## La lezione grande del runner (per la prossima sessione)
cloud-init ha `ssh_deletekeys: true` di default: CANCELLA tutte le authorized_keys ad ogni boot. Ogni boot harness del runner avviene SENZA seed ISO → nuovo instance-id → i moduli per-instance ri-girano → la chiave di skaea cancellata → phase 2 "Permission denied (publickey)". Fix in `service.go` (226aea0): `ssh_deletekeys: false` nel user-data + `touch /etc/cloud/cloud-init.disabled` dopo il provisioning. NON interrompere mai `prepare-runner` (l'immagine a metà = 18 MB).

## Trappole per l'agente (tutte morsicate oggi)
- L'utente ssh del runner = **`skea`** (4 lettere) — non skaea.
- `pkill -f` matcha la tua stessa shell → self-SIGTERM 143. Usa `pkill -x`.
- Edit degli sha512sums negli APKBUILD: MAI via regex/heredoc python (2 push rotti per hash/filename mangiati + un byte 0x02). Dopo ogni edit: `sh -n APKBUILD` + confronto hash completo.
- I check sweep = raw senza allowlist (direttiva owner): le classi si correggono alla fonte o si documentano in `docs/harness/varlog-runtime-sweep.md`.

## Prossima sessione
1. Verifica CI: `gh run list --repo skea999/feralos-aports --branch main --limit 1` e idem feralos develop. Se verde → passo 2.
2. `cd tests/harness && ./skea_harness run -f tests/fixtures/variables/btrfs_standard_niriashell_dinit_nodebug.yaml` (NON interrompere prepare-runner se parte).
3. Verifiche: 165/165; in `varlog-sweep.txt`: `percentage from UPower` = 0, power key = 0, BLE MIDI = 0, xcursor = 0, rtkit = 0, support.logind = 0, stasis = 0; report completo (finisce con "end of report").
4. Se il services step fallisse ancora: leggere `installer.log` nel run dir — l'initd `upower` ora esiste (upower-dinit installato esplicitamente prima del services step).
