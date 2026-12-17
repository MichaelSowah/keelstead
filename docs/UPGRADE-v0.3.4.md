# Upgrade and rollback rehearsal for v0.3.4-rc.1

**Review before use.** This procedure covers an existing v0.3.3-dev.9 host with queue schema 2, inventory 25, standard paths and the packaged systemd agent. [Step E evidence](milestones/v0.3.4-step-e.md) comes from a disposable ARM64 lab. No VPS change has been approved. Allow for Caddy reloads during enable and disable. Keep an independent root console available.

## Establish a recovery point

1. Confirm the running CLI and agent both report `v0.3.3-dev.9`. Record the host identity, architecture, unit paths and overrides, timer state, job list, site IDs, revisions, worker and scheduler IDs, database and upload checks, Caddyfile hash and HTTPS responses. Check `keelstead doctor`. Inventory existing accounts and paths named `keelstead-api` so a downgrade never removes another service's resources.
2. Freeze new CLI, CI and timer submissions. Pause external automation at its source. Allow all jobs and standalone captures to finish. Inspect review holds and settle their journals first. Never acknowledge or cancel work just to pass this check. Then run the following on the host.

```bash
set -euo pipefail
umask 077
keelstead agent pause
keelstead agent status
keelstead backup history
```

Require `Paused=true`, `Active=null`, no queued or incompatible work, holds, host block, unresolved attempts or in-flight operations. Pause stops dispatch only. Keep external submissions frozen for the whole change window. Use only the agreed test jobs after the upgrade checkpoint. If work arrived, drain it on the old pair first.

3. Capture a full host backup with `keelstead backup create`. Require a complete host set. Verify the ciphertext, copy the archive and receipt off-host, compare checksums and [verify its decrypted manifest](BACKUP-RECOVERY.md#encrypted-backups) on the workstation. Keep the recovery identity off the server. Do not rely on that archive alone. It excludes the local queue.
4. Stop the drained agent and wait for it to exit. Require no other writers. Save a separate encrypted rollback set to a new private directory. The following example uses a public age recipient and the default paths. Include any unit overrides, nonstandard storage paths and additional configuration separately. Record ownership, modes and checksums. SQLite files must be closed, including any journals or sidecars. Do not copy a running database.

```bash
set -euo pipefail
umask 077
: "${RECIPIENT:?set the off-host public age recipient}"
systemctl stop keelstead-agent.service
if systemctl is-active --quiet keelstead-agent.service; then exit 1; fi
SAVE=$(mktemp -d /root/keelstead-before-034.XXXXXXXX)
cd /
extra=()
if test -f var/lib/keelstead/Caddyfile.previous; then extra+=(var/lib/keelstead/Caddyfile.previous); fi
tar cf - usr/local/bin/keelstead usr/local/bin/keelstead-agent \
  etc/systemd/system/keelstead-agent.service etc/keelstead etc/caddy \
  var/lib/keelstead/queue.db* var/lib/keelstead/keelstead.db* \
  var/lib/keelstead/backup-attempts "${extra[@]}" | age -r "$RECIPIENT" -o "$SAVE/undo.age"
sha256sum "$SAVE/undo.age"
```

Copy the encrypted set off-host. Check its hash, decrypt to private staging on the workstation and verify its contents against the stopped originals. Never put keys, raw databases or this archive in a review package.

## Install with dispatch paused

Verify the architecture and package SHA-256 against the [reviewed build](milestones/v0.3.4-step-e.md). Extract into an empty private directory. Inspect `REVISION` and run the following from there as root. The agent start is the queue migration boundary.

```bash
set -euo pipefail
sha256sum -c SHA256SUMS
./keelstead version
./keelstead-agent version
./keelstead-api version
install -m 0755 keelstead keelstead-agent keelstead-api /usr/local/bin/
install -D -m 0644 keelstead-api.sysusers /etc/sysusers.d/keelstead-api.conf
install -D -m 0644 keelstead-api.tmpfiles /etc/tmpfiles.d/keelstead-api.conf
systemd-sysusers /etc/sysusers.d/keelstead-api.conf
systemd-tmpfiles --create /etc/tmpfiles.d/keelstead-api.conf
install -m 0644 keelstead-agent.service keelstead-api.service keelstead-api.socket \
  keelstead-password.socket keelstead-password@.service /etc/systemd/system/
systemctl daemon-reload
systemctl enable --now keelstead-password.socket
systemctl start keelstead-agent.service
keelstead agent status
keelstead doctor
```

- Expect queue 4, inventory 25, pause preserved and the same completed job IDs, site revisions and process bindings. Verify both databases with read-only SQLite `PRAGMA user_version`, `integrity_check` and `foreign_key_check`. Require `ok` and no foreign key rows. Check both sites over HTTPS. Confirm the API socket is inactive and 9443 has no listener. Do not rerun the worker upgrade.
- After interruption, keep submissions frozen. Inspect the schema before selecting binaries. For schema 2 with outstanding jobs, use the old matching pair to drain. For schema 4 use the candidate to inspect and settle state. Never edit `user_version` or discard a queue. If a check fails, use the rollback procedure.
- Only after the checkpoint, resume dispatch with `keelstead agent resume`. Keep other producers frozen for the rehearsal. Use the [operator setup and SSH tunnel](INSTALLATION.md#optional-management-probe). Create the operator in a terminal and enable management explicitly. Verify the CA fingerprint in an isolated browser profile. Never trust the management root system-wide.
- Sign in, check the intended environment and revision, submit a backup, replay the same key and verify the same job, completion and archive. Log out and confirm a protected read returns 401. Use the [HTTP contract](milestones/v0.3.4-step-d.md#request-contract) until a dashboard exists. If testing a restart, first arrange a separate outage window. Verify the boot ID changed, units, routes, customer traffic, workers, scheduler, audit and a fresh login before releasing the freeze.

## Return to dev.9

**Preserve the current state before restoring anything.** Dev.9 rejects schema 4. Only the original drained schema 2 history will appear in its job list. Later jobs, API attribution, retry keys and audit records must remain available in a separate encrypted archive. A rollback does not transfer those records into the old UI or queue.

1. Freeze producers. Use the candidate CLI to run `keelstead api disable`. Confirm the API service and socket are inactive and the management listener has gone. Disable revokes sessions and cancels unstarted API work. Allow started work to settle. Check job outcomes, holds, active captures and the request journal. Pause and verify the same idle conditions as before. Export `keelstead audit export` to a mode 0600 file.
2. If the API was used or host data changed, take a new complete host backup and verify both ciphertext and plaintext. Record all work since the snapshot. Stop the password socket, wait for any password helper to exit and stop the agent. Save a second verified encrypted set with the **current** stopped queue, inventory, settings, units, binaries, Caddy configuration, history and audit export. Retain both sets off-host. Never run a saved queue against another inventory.
3. Compare host and inventory identities and all post-upgrade operations. With no changes, restore the matching original set together, retaining identical files in place. With new completed work, retain the latest compatible schema 25 inventory, journals, files, databases, receipts, settings and customer routes. Confirm dev.9 supports all current state. Stop if identities changed, requests remain unresolved, or the inventory or configuration cannot be reconciled. Keep the current matching pair for recovery. Restoring an old inventory over newer data could silently lose changes.
4. Disable the candidate-only units. With services stopped, move the schema 4 queue and all its sidecars out of the active directory to private storage. Retire the disabled `/etc/keelstead/api.state` if created by this upgrade. Restore the original **paused, empty of pending work** schema 2 queue with its saved sidecars, both dev.9 binaries, the original agent unit and overrides. Restore owners and modes. Do not overlay SQLite files with sidecars from another snapshot. Do not resubmit archived requests.
5. Remove only candidate-installed `keelstead-api.service`, `keelstead-api.socket`, `keelstead-password.socket`, `keelstead-password@.service`, `/usr/local/bin/keelstead-api` and the two `keelstead-api.conf` definitions. Check for leftover managed sockets and remove the empty `/run/keelstead-control` and `/run/keelstead-http` directories. Leave the root agent directory intact. Reload systemd. Check for remaining service references, processes, group membership and file ownership across mounts before removing the dedicated account and group, and only if created during this installation.
6. Start dev.9 with dispatch still paused. Check the version, host identity and saved queue history. Compare current inventory, site responses, worker and scheduler IDs, database writes and uploads. Verify post-upgrade backups with dev.9. Check `keelstead doctor` and that management remains closed. Resume once, submit one fresh test job and verify no historical jobs ran. Only then restore the prior timer and CI schedule.

Returning to the candidate later requires a fresh upgrade from the then-current drained queue. Preserve the old audit as offline evidence. Never replace a newer working queue with an archived schema 4 file.
