# Keelstead backup and recovery

[Roadmap](ROADMAP.md) · [Security](SECURITY.md) · [Deployment](DEPLOYMENT.md)

## Capture space and receipt checks

The [Step D API](milestones/v0.3.4-step-d.md) checks space at admission. All local captures, including timers, fallback and promotion safety backups, check space again before copying. Reserve the larger of 1 GiB and 5% on each filesystem. Inventory and output estimates sharing a device count together. During capture the available space already reflects allocated scratch data. Keelstead checks each dump, upload scratch and encrypted archive write against the remaining reserve. This cannot guarantee room against unrelated concurrent writers.

Low or unknown capacity fails the attempt. Check `keelstead doctor` for the affected path and free bytes required when known. [Backup history](JOBS.md) reports a fixed failure reason for new unsuccessful attempts. Free space or expand storage, check `keelstead backup history` and retry. Keelstead never prunes automatically. Promotion stops before production changes. Rollback, reconciliation, worker changes and deploys without a backup bypass this guard.

A site shows the newest local backup that contains it: its own, or one of the whole server. Keelstead checks that the archive is there with its recorded size. It does not read the content, so run `keelstead backup verify` for that. If `keelstead doctor` flags a receipt by ID, timestamps can be incomplete. Investigate the named receipt and verify the retained backups before relying on them. Pruning remains strict about unreadable records.

## Encrypted backups

On a development host with [confirmed recovery](INSTALLATION.md#4-download-and-confirm-recovery), choose a single active environment by domain or the whole host. Resolve interrupted operations, finish provisioning and activate or discard outstanding candidates first. New uploads can continue under the [append-only conditions](#persistent-uploads). Pause application and external writers if you need an exact recovery point across the database and files. These commands leave traffic running.

```bash
keelstead site backup orders.example.com
keelstead backup create
keelstead backup verify "$ID"
```

Use the UUID printed as `Backup` for `ID`. Each capture writes `archive.tar.age` and `receipt.json` under `/var/lib/keelstead/backups/ID/`. The private receipt records IDs, completion time, size and the ciphertext SHA-256. For a backup of the whole server, `/var/lib/keelstead/backup-sites/ID.json` lists the active sites in it, so each site can show its last backup. The list is not part of the backup, and nothing else depends on it. Save it independently to detect replacement. The server verifies encrypted bytes before publishing the directory. An interrupted capture may leave a private `.capture-*` directory containing scratch data. Treat it as incomplete and sensitive. Budget space for the full archive, a SQLite snapshot, the largest database dump and a temporary copy of the largest upload. There is no automatic pruning.

The encrypted tar ends in `manifest.json` format 1. It records timing, CLI, platform, schema and key versions, environment identities, committed revisions, image references, runtime metadata, static digests, proxy pins, database roles and member hashes, numeric ownership and permissions. The capture includes scoped settings and encrypted records, migration history, approved origins, deployed static bundles, enabled uploads and assigned PostgreSQL 16 custom dumps. Keelstead reads the dumps back through `pg_restore` without executing SQL. For each site Keelstead finishes the database dump before scanning its uploads. It checks each copied file separately and rejects links and special files. `DatabaseSnapshot` records the PostgreSQL statement time when Keelstead exports the snapshot for each dump. Databases are captured at different times, also several databases of one site. Each is consistent by itself, but **two databases of a site are not copied at the same instant.** Application writes can continue during a reservation.

The main database of a site is `postgres.dump`. From v0.4.2, each further one is `databases/DATABASE_ID.dump`, and the manifest lists every database with its names, engine, exact version and added users. It never holds a password in plain text. A backup of the whole server also records what PostgreSQL stored for each login, encrypted with the server key. Older archives still restore.

A host set also includes retired environments, a checked SQLite snapshot, Keelstead YAML, rendered Caddy configuration and targets, and the host PostgreSQL access file. A site set excludes sibling environments and shared host files. Keep the matching key export separately. Preserve registry images, external upstream data, operator-managed configuration and any custom cluster roles separately. Each database has its own snapshot time. This is not continuous point-in-time recovery.

### PHP sites from files

**New in v0.4.5.** A backup holds the files of the active version, with the packages that Composer installed. A restore asks neither GitHub nor a package host. It only needs the public PHP image of that version.

- **Earlier versions are not in it.** After a restore on a new server you can deploy an older commit, but not roll back to it.
- **In the archive** they are one member, `files/DIGEST`: a list of all files, then their contents. Sites with the same files, such as staging and production, share it. `keelstead backup verify ID --stdin` reads every file of it and compares it with the list.
- **Size.** The archive is not compressed, so it grows by the size of the files. Before a backup or a restore writes anything, Keelstead checks that they fit. In the lab, 20,000 files with 136 MiB took 1 second to save and 1.2 seconds to restore, on a fast disk.
- **Damaged or missing files** stop the backup of the whole server, with the name of the site. Keelstead then saves the other sites one by one, as for every [failed backup](#attempts-and-local-retention). Check the same commit again, or upload and check the same ZIP again: the same files replace the damaged ones, and the site needs no new deployment. Or deploy another version.
- **During a backup** the site can be deployed again as soon as its data is copied. The clean-up leaves files that a backup reads.
- **Folders for each version** are never in a backup. The restore makes them again and runs the commands that create files.
- **Kept folders are in the backup,** also those that left the list and still have data. Subfolders on the leave-out list are not, such as a cache, so they are missing after a restore until the site makes them again. The data is in place before the site starts, so the first start does not fill the folder anew.
- **What a backup cannot hold is named, never followed:** links, files with a second name (hard links), sockets and other special files, other mounts, names that are not valid text, very long or deep paths, and a file that became one of these, or a folder, while the backup read it. They are missing after a restore.
- **A file that changes while it is read does not stop the backup.** Keelstead tries it up to three times. If it still changes, it is saved as it was read last, a growing one up to its size at that moment, and **named**, because it can be damaged. This is the same for logs, caches, sessions and every other file: Keelstead cannot know which one matters. Leave out what the site can make again, and keep real data in a database.
- **Where you see it.** The warnings have two numbers, "not saved" and "changed while they were saved", and the first names of both: after the backup, in `keelstead backup history` as long as the backup is there, in the plan of a restore, and in the dashboard at the backup and at the update or promotion that made it. The archive names the first 20 of each kind in each folder, a list of backups fewer. `keelstead doctor` does not warn, because a log that is always written would be there every day.
- **Files with holes** can claim a terabyte and take almost nothing on the disk. Only their data is saved and counted, and after a restore or a copy for staging the holes are holes again. The same goes for uploads with more than 64 MiB of holes. A copy for staging reads the holes as well, so the whole size counts for its limit of 20 GiB. A version before v0.4.5 refuses an archive with such a file.
- **Limits:** 200,000 files and folders in the kept folders of one backup, or fewer with very long names. The size is limited only by the disk, which keeps its usual reserve. After a restore everything in a kept folder belongs to the site.
- **One site cannot stop the backup of the others.** If the kept folders and uploads of all sites are too many or do not fit on the disk, the backup names the site that has the most of them, and its largest folder. Keelstead then saves each site alone, that one last. `keelstead backup history` shows it as `largest=`. Until you leave something out, move that data or add disk space, there is no new backup of the whole server. Data that comes while a backup is already being written can still stop it. The sites that it had read by then are saved by the next one.
- **The backup before an update or a promotion** is a complete one of the site as it was: files, database, kept folders, and the variables that were online. If a migration or a command damaged the data, restore exactly this backup with `--to` as a private copy and compare.
- **Deleting the site** first retires it, as for every site. The online version, the kept folders, uploads and the database stay, and every later backup of the server has them. The files of earlier versions and those that were checked but never deployed go with the next clean-up, unless something else still uses them. [Permanent removal](CLI.md#permanently-remove-a-retired-environment) needs a complete backup of the whole server from after that. It compares every file of the kept folders with this backup. A file that no backup has, such as a link, stops it by name: save it yourself and use `--waive-backup`.

If the version of a site cannot be made ready on the new server, for example because a command fails, that site stays stopped and the restore names the reason. The others start. A full disk, or a Docker that does not answer, stops the restore instead. Correct the cause and run `keelstead site start DOMAIN`, which makes the version ready again. If a command can never work there, add `--empty-folders`: the version then starts without what those commands make. Until the site has started it accepts no deployment.

**A site that was stopped** comes back without a version if you restore it alone with `--to`: its data is there, and nothing starts. The plan says so and names the commit or the ZIP to deploy afterwards. Keep the archive until then, because only it still has the files.

### Inventory freshness for schema 26

Starting with `v0.3.6-dev.2`, full host receipts include `InventorySHA256` for the [schema upgrade](CLI.md#inventory-schema-26). Keelstead hashes the occupied SQLite inventory pages under the same writer that takes the snapshot, before releasing sites for other work. It checks this digest against the live inventory again before migration. File modification times and archive age cannot establish that the backup includes the latest changes.

A queued full backup writes its own completion to the inventory. The agent checks that the snapshot digest still matches immediately before that write. Only on a match does it update the local receipt with the resulting digest under the same writer. Wait for the job to finish before saving the receipt. From schema 27 every full backup also records [retirement coverage](#schema-27-retirement-coverage) in the inventory after its snapshot. **Since v0.3.14** the receipt follows that write in the same way. Any other change since the snapshot leaves the original digest in place, and the upgrade refuses the backup. An interruption can leave a verifiable archive whose receipt no longer qualifies for the upgrade. Take another full backup in either case. Older archives retain their existing verification and restore behavior.

The digest covers Keelstead inventory records, including the request journal. The separate queue database, PostgreSQL application rows and upload contents can change independently. Keep the matching rollback set, and pause external writers if you need a consistent recovery point across those resources.

### Concurrent captures

In `v0.3.4-rc.1` one standalone backup can run alongside an unrelated deployment. Keelstead briefly locks the host to copy the inventory and shared configuration. A site backup reserves only its site. A host backup reserves every environment, including retained data for retired sites. Keelstead releases each site as it finishes copying its data. A later deploy, settings change or rollback on that site leaves the archive unchanged. A rollback that still needs a reserved site can stop the capture. Publication waits for the writer again.

Use the same build for the CLI, agent, timers and CI. Older writers do not enforce these reservations. Promotion keeps its safety backup and changes together under the writer. An [eligible rollback](JOBS.md#which-control-to-use) can stop that backup before production work starts. A verified archive survives cancellation. Check both backup history and the promotion result. Host restore, site import, staging seed, initialization and recovery require all standalone copies to finish.

### Check a downloaded archive

On the operator computer compare the downloaded ciphertext SHA-256 against the independently saved receipt. Use the same off-host age identity as for recovery. Run the development CLI locally with the expected backup UUID.

```bash
set -o pipefail
age -d -i recovery.identity archive.tar.age | keelstead backup verify "$ID" --stdin
```

This reads the complete decrypted stream without extraction and checks the ID, format, ordered members, hashes and required payloads. A passing check does not prove that the application will restore. Only the fresh-server drill establishes that.

## Database time limits

Each PostgreSQL dump, dump validation, restore and staging mask gets the lesser of six hours and the caller’s remaining time. Validation gets its own limit after export. Restore has the same ceiling as export. The mask’s SQL statement ceiling is also six hours. Short administrative queries retain a two-minute limit. Connection and initial dump lock waits have separate, shorter safeguards.

Manual and scheduled CLI backups share six hours across the whole run. For example, after five hours of export, the CLI has at most one hour for validation and all remaining work. A direct restore can spend up to six hours validating the dump and up to six hours loading it. A helper timeout reports the operation and effective limit. An unreadable dump is a separate error. Check the receipt and retry on a clean, isolated target before concluding that the source archive is damaged.

### Stopping a stalled database helper

1. Check `keelstead agent status`, `keelstead job journal ID` and `keelstead backup history`. Check disk space and I/O and inspect PostgreSQL lock waits before declaring a helper stuck. A long restore may still be progressing.
2. For a standalone queued backup, use `keelstead job cancel ID`. For a direct foreground backup, use Ctrl-C. For a scheduled backup, identify the exact active backup service with `systemctl list-units 'keelstead-backup-*.service'` and stop only that unit. Stopping the agent drains its active request.
3. If cancellation is unavailable, identify the exact database helper under the expected Keelstead process using `ps -eo pid,ppid,pgid,etime,comm --forest`. In PostgreSQL, check `pg_stat_activity` for the matching database, role, application and start time. For a confirmed stalled query, use [PostgreSQL query cancellation](https://www.postgresql.org/docs/16/functions-admin.html#FUNCTIONS-ADMIN-SIGNAL) with `SELECT pg_cancel_backend(PID)` in an administrative session. Use the PostgreSQL backend PID here. A validation-only `pg_restore` reads a file and has no database session.
4. If the client itself is still stuck, reconfirm its operating-system PID and parent, then send `kill -TERM CLIENT_PID` to that individual `pg_dump`, `pg_restore` or masking `psql` process. Check that the client and its session have exited. Never signal the whole process group, the PostgreSQL server or an unrelated application migration.
5. Inspect the journal and backup attempts again. A failed capture can leave fallback archives. The restore uses [one transaction](https://www.postgresql.org/docs/16/app-pgrestore.html) for the dump contents. Provisioning can still leave a private database and roles. Keep an interrupted recovery host isolated, and check for unpublished staging or import resources before retrying. Verify site state before acknowledging any review hold or resuming dispatch.

The six-hour scheduled run budget starts before admission. A timer waits for the standalone backup slot until the remaining budget reaches five seconds. Once it has the slot it can wait up to 30 minutes for the writer, still bounded by the same deadline. This leaves the final five seconds for cleanup if admission times out. Copying, verification and off-site transfer share the remaining time. A delayed run can still run out of time during capture.

An eligible rollback can stop a standalone capture at a safe point. Keelstead cleans up unfinished work and retains published archives. It tags each PostgreSQL dump with a unique session name so cancellation can also stop a server session still waiting for a table lock. If cleanup cannot be confirmed, inspect PostgreSQL and backup history before trying again.

A scheduled capture stopped for rollback can retry **once** after the rollback clears, within the original six hours. The retry takes a fresh ticket and records a new attempt. `keelstead backup history` shows `attempt=` on both entries and `retry-of=` on the second. If the remaining budget expires before the retry, inspect the timer log. A second cancellation ends that run. Manual and queued backups require a new request. This policy excludes promotion backups and off-site transfer failures.

## Attempts and local retention

**Dashboard catalogue limit.** The dashboard checks at most 4,096
entries per directory, across the host and all sites: one for the
backups and one for the attempts. At the next entry it refuses the
catalogue rather than showing an incomplete list. From schema 35 each
schedule keeps its last 100 attempts and removes older ones itself, with
the checks and transfers of backups it deleted. Attempts by hand, by
jobs and of removed schedules stay. `doctor` warns from about 3,480
entries, and a schedule that would pass the limit is refused. Before
schema 35 every attempt stays. Do not remove records by hand.

`keelstead backup history` lists captures, scheduled runs, promotion backups, per-site fallback attempts and off-site transfers, newest first. A durable `unfinished` record also covers an interrupted command. Check whether it is still running before retrying. `doctor` reports the latest local whole-host backup age, or `never`, and warns on incomplete latest attempts or an age over 36 hours. From v0.4.7 it asks the schedule of the host: the limit is 6 hours for an hourly one, 36 hours for a daily one or none, and 8 and a half days for a weekly one. Age uses receipt timestamps and file sizes. Run `backup verify` for the full checksum. Each run adds a `verify` record with its result, which the dashboard shows; `doctor` ignores those records.

Starting in `v0.3.2-dev.3`, a subsequent capture or `keelstead site reconcile` with no pending route, power or command work reclaims abandoned `.capture-*` directories. Cleanup runs under the host writer lock and skips locked directories, links, nested directories and unfamiliar files. It preserves published backups and the original attempt history. Avoid deleting scratch directories by hand while a capture may be running.

If whole-host capture fails while the caller is still active and helper cleanup is confirmed, Keelstead tries independent encrypted backups of active environments that remain reserved, using the same snapshot and backup slot. Released sites are reported as skipped because their original files may have changed. Never treat the resulting site archives as a full recovery set. It reports individual IDs and skipped environments and exits nonzero, even when every fallback succeeds. Retired environments are only in complete host sets. With `--offsite` each successful fallback is also sent. Resolve the failed job or pause changing writers and repeat the whole-host capture. Literal backslashes in Unix filenames are preserved.

Preview local retention with `keelstead backup prune --keep=7 --check`. Review every listed archive before repeating with `--confirm="$TOKEN"` in place of `--check`. Keep at least two sets per host or environment UUID. Confirmation rechecks the plan and verifies ciphertext before removing complete pairs of local archive and receipt files. Off-site objects, recovery keys and attempt history are separate. This command only runs when you start it. It counts all kinds of backups of a host or environment together, also those of a schedule, so it can remove one that a schedule would still keep.

## Schema 27 retirement coverage

The [v0.3.7 development build](CLI.md#inventory-27-and-the-retirement-audit) reads through schema 27, v0.3.14 through [schema 28](CLI.md#inventory-schema-28) and v0.4.1 through [schema 29](CLI.md#inventory-schema-29). Node.js still requires at least 26. A **full host backup** from schema 27 or later includes a frozen `host/coverage-v1.json` inside the encrypted archive. A decrypted `keelstead backup verify ID --stdin` checks the record against the manifest and captured members, then prints its SHA-256 and the status and fingerprint of each retired UUID. Older archives, fallback copies and single-site captures supply no such proof.

`captured` describes a historical snapshot only. Verify the local encrypted archive separately. The host records authenticated fingerprints after publication. A failed evidence transaction leaves the archive available for ordinary verification and recovery without partial proof rows. Restoring a host changes its identity, so old evidence stays historical. Publishing the fingerprints changes the inventory. The [inventory digest](#inventory-freshness-for-schema-26) in the receipt then covers them too, unless something else changed since the snapshot. Before v0.3.14 it always described the original snapshot.

`incomplete` means a target lacks evidence for a removal decision. Examples include a discarded static bundle outside committed history, edited schedule files and retired PostgreSQL databases. A validated database dump proves what was saved. This build cannot establish that no writes occurred afterwards. It therefore withholds the local proof for such targets. Never interpret a successful backup or a preview as permission to remove data. See the [coverage format and limits](milestones/v0.3.7-recovery.md#e1-coverage-format).

## Planned retired data removal

**E2 passed independent review. Release acceptance is pending.** Follow the [operator procedure](CLI.md#permanently-remove-a-retired-environment). Database-backed targets require a separately confirmed waiver because the current proof cannot exclude later writes. Leave them retired on the test VPS.

An interrupted operation pins its selected local archive against pruning. Full captures stay incomplete while the journal is open. Check `doctor` and `site purge UUID --status`. Follow the [interruption procedure](CLI.md#interrupted-removal). Only an untouched plan can be abandoned with `site purge UUID --abandon`. Abandonment releases the archive pin and restores full capture eligibility while keeping the environment retired. After any step starts, resolve blockers and explicitly reconfirm the same operation. Unaffected site backups remain available, including the existing fallback path. After completion take a new full backup and verify its contents. A private restore of an older set can bring back retired data. Restored proof records belong to their original host and cannot authorize a new removal.


[Site deletion](CLI.md#delete-a-site) currently archives the environment. The [v0.3.7 plan](milestones/v0.3.7.md#leaf-only-scope) limits permanent removal to retired leaves with no surviving dependencies. Linked history and shared release IDs block removal. Never rewrite history during backup, import or restore to make a target eligible. Permanent removal is unavailable in v0.3.6.

The [17 December VPS count](milestones/v0.3.7.md#vps-lineage-count) found 17 candidates among 54 retired environments before checking ownership, live work or backup coverage. The [read-only preview](CLI.md#inspect-retired-environments) recomputes dependencies and lists retained local receipts. The [coverage and upgrade design](milestones/v0.3.7-recovery.md) specifies the proof required before removal. Exclude Docker images, layers and existing archives from space estimates because removal leaves them intact.

Preview the exact retired environment UUID, managed database and roles, encrypted settings, uploads and exclusively owned releases. Show dependencies and retained copies. Refuse an active identity, an unresolved reference or a conflicting backup, restore or promotion. Bind confirmation to the reviewed identity and resource list. Recheck both under lock and record progress. After interruption, require review and fresh confirmation.

Preserve shared artifacts, external upstreams, the replacement site at a reused domain and a minimal audit record. Future host backups must omit purged payloads and remain restorable. Previous local and off-site backups can still contain the removed data. Apply their separate retention policies and warn operators before restoring an earlier copy.

## Scheduled backups

Install the development binary at `/usr/local/bin/keelstead`. Choose a quiet window in UTC. The first example covers the host. The second covers only one environment.

```bash
keelstead backup schedule --daily=02:00
keelstead backup schedule orders.example.com --daily=03:30
systemctl list-timers 'keelstead-backup-*'
journalctl -u "keelstead-backup-$SCHEDULE_ID.service"
keelstead backup unschedule "$SCHEDULE_ID"
```

Use the printed schedule UUID for `SCHEDULE_ID`. Each host or environment gets one persistent systemd timer. Repeat the command to update the time. Saving a schedule or turning it back on can start a missed backup immediately, even while dispatch is paused. A missed run can also start after downtime. If a run started before the change, refresh the stale preview. A verified catch-up after saving requires no second save. Check the journal for a new backup ID and checksum. Check disk space. From v0.8.1 the agent can [send an alert](JOBS.md#alerts) when a run fails or is overdue. Otherwise watch for that externally. Timers queue behind other scheduled captures. Each service has a six-hour limit including queue time. Ordinary changes can still make capture fail, so check the result after a busy deployment window.

**Last run failed** describes the backup service. A recognized timer remains editable. Check the service journal for the failure. You can change the time or disable the timer without `systemctl reset-failed`. An inconsistent schedule still needs inspection.

Unscheduling disables the timer and keeps its unit files, any running capture and all prior backups. Retiring a site leaves the timer bound to the retired UUID. Disable it explicitly. A new site at the same domain needs its own schedule. Recreate schedules deliberately after a restore. From schema 35 unscheduling also forgets the period, and nothing deletes the backups that this schedule made. A schedule that you make again owns none of them.

### Hourly and weekly schedules

**New in v0.4.7. Needs [inventory schema 35](CLI.md#inventory-schema-35).** Until then every schedule is daily and deletes nothing, as before.

Backups wait for each other. If an hourly backup still waits or runs when the next one is due, systemd does not start the next one, and it does not come later. At the end of the long run Keelstead names each one that was skipped, in `keelstead backup history` with `skipped` and `reason=still_running` and in the dashboard. If this comes often, choose daily.

A missed run can start with every change of the time, the kind or the destination, and after a reboot. Changing only how long backups stay does not touch the timer.

### What a schedule deletes

A schedule is on **Manual** and deletes nothing until you choose 7, 14, 30 or 90 days. After each complete backup it then deletes what is older, with these rules:

- **Only its own backups.** Each one names its schedule in its receipt. Backups by hand, before an update or a promotion, and from before schema 35 have no name and stay.
- **The newest two always stay.** They must pass a full check just before the deletion. If one does not, nothing is deleted, the backup of this run stays good, and the page and `doctor` say so until the next complete run.
- **At least as many as fit in the period stay.** Seven days of daily backups are seven backups, also after a week in which the server was off or after its clock jumped ahead. Such old copies go when enough newer ones exist. A backup from the time ahead of a wrong clock is neither counted nor deleted.
- **Hourly:** the newest 24 stay, then the last one of each day until the period ends.
- **What something else needs stays:** a backup in use, for example by a restore or a transfer, the proof of a permanent removal that began or finished, and the newest backup that covers a retired site whose data is still here.
- **A turned off or removed schedule deletes nothing.** The same is true while the timer and the saved kind differ, for example after an interrupted change.

If the backup of the whole host fails, the fallback archives of the sites belong to the schedule too. Each site then has its own newest two.

Every deleted backup is in the activity list as `backup.deleted`. A deletion that was cut off is finished by the next run, and each backup still has one entry. After a restore of the host all schedules are gone. Make them again and choose the period.

Copies at a [destination](#destinations) have a period of their own. Nothing is ever deleted at the one of `offsite.json`. Set an expiry rule at your provider there, with a period at least as long as the one here.

Before you save, the dashboard compares the size of the last backup with the free space, without the reserve and without what the other schedules will still need. A schedule that cannot fit is refused. The size can grow later. A run without enough room fails before it writes and deletes nothing.

## Off-site storage

Use a dedicated HTTPS collection outside the server's failure domain. Provision the collection first. The receiver must support authenticated GET, 404 for a missing object, atomic conditional PUT with `If-None-Match: *` and immediate read-back. Use the final URL with a trusted TLS certificate. Redirects, query strings, embedded credentials and HTTP are rejected. This interface can use compatible WebDAV storage. It does not implement S3 request signing.

Create `/etc/keelstead/offsite.json` as root with mode `0600` using a protected editor or configuration manager. Replace the placeholders before use. For HTTP Basic authentication add a `username` field and supply an application password as `token`. Otherwise Keelstead uses a bearer token. Keep an independent way to retrieve the objects after losing the server.

```json
{
  "url": "https://storage.example.com/keelstead",
  "token": "REPLACE_WITH_SCOPED_TOKEN"
}
```

```bash
keelstead backup push "$ID"
keelstead backup create --offsite
keelstead site backup orders.example.com --offsite
keelstead backup schedule orders.example.com --daily=03:30 --offsite
```

`push` copies an existing backup. The other commands request transfer after each successful capture. Rescheduling without `--offsite` returns that timer to local-only operation. Keep `--offsite` last. The service reads the current configuration on every transfer, so replacing the destination changes all opted-in jobs.

The CLI checks the local ciphertext, writes `ID.tar.age` and reads it back to compare its size and SHA-256. Only then does it publish and verify `ID.json`. This unencrypted receipt contains UUIDs, scope, time, size and checksum. The manifest and application data stay encrypted. Allow bandwidth for a full read-back. Only count a pair with a matching receipt as complete.

On failure the command exits unsuccessfully and keeps the local set. Inspect the service journal and retry `keelstead backup push "$ID"`. An identical remote object is reused. A conflicting object stops the transfer. Investigate storage errors before creating a new set. A later scheduled run creates a new ID and does not retry earlier failures. Retrieving an archive uses your storage provider's tools. Compare it against an independently retained checksum and [verify it off-host](#check-a-downloaded-archive).

## Destinations

**New in v0.8.1.** An administrator adds destinations under **Storage & backups → Destinations**. It needs inventory schema 40. Nothing leaves the server before somebody chooses a destination for a schedule or for one backup. Backups are encrypted before they leave, as always, and you need your recovery key to open them.

| Type | What it needs |
|---|---|
| S3 | Endpoint, region, bucket, access key and secret key. Any provider with this interface works, also one in your own network. Keelstead writes addresses as `https://ENDPOINT/BUCKET/NAME`. |
| SFTP | Server, port, user, and a password or the public key that the form shows |
| WebDAV | The address of a collection that exists, user and password. The rules for the receiver are those of [off-site storage](#off-site-storage). |

**Test and save** writes a small file, reads it back, compares it and removes it. Nothing is saved if a step fails, and the page names the step and the reason. With **Always** no right to delete is needed. Then the small test file may stay, and the page says so. With a period the access must be able to delete.

For a new SFTP server the first click only asks for its host key. Compare the fingerprint with the one of the server, confirm it and save. From then on Keelstead accepts only this key. If the server gets another one, every copy fails with `copy_host_key` and no password is sent. Edit the destination, enter the server again and confirm the new fingerprint.

Keelstead reads every copy back in full and compares it. Some providers charge for that traffic. A file larger than 256 MiB goes to S3 in parts of 64 MiB or more. If that is cut off, Keelstead ends the upload at the provider, so that no hidden parts stay.

### What is deleted at a destination

After each run of a schedule, its copies older than the period of the destination are deleted there, also if the new copy failed. The rules are strict:

- Only copies that this schedule made and that Keelstead has in its own list. Any other file stays, also one with a similar name.
- The newest two copies of the schedule always stay, even if newer ones have failed for weeks. The newest are those that were sent last, also if the clock of the server was wrong.
- Copies sent by hand, of a schedule that was removed, and at a destination that the schedule used before stay. Delete them at the provider.
- A bucket that keeps old versions still has the deleted files, and they cost space. Set a rule for that at the provider.

A deletion that was cut off goes on with the next run. A destination that a schedule uses cannot be removed. Removing one deletes no copy there.

### A copy that failed

The local backup stays. The job ends with `copy_failed`, and the list of destinations and `keelstead backup history` say why:

| Code | Meaning |
|---|---|
| `copy_unreachable` | No answer from this address |
| `copy_certificate` | The certificate is not valid for the address |
| `copy_denied` | The access was refused or lacks a right |
| `copy_full` | No space left |
| `copy_changed` | What came back is not what was sent |
| `copy_interrupted` | The connection was cut off |
| `copy_host_key` | The SFTP server showed another key |
| `copy_region` | The bucket is in another region or at another endpoint |
| `copy_folder` | The folder or bucket does not exist |
| `copy_clock` | The clock of this server is wrong |
| `copy_failing` | The provider has a problem |
| `copy_stopped` | The change was no longer allowed |
| `copy_refused` | Any other refusal |

### Together with offsite.json

`/etc/keelstead/offsite.json` keeps working unchanged, also for its schedules. It is in the list as **Off-site**. You can test it and send a backup there. Only root can change or remove it, in the file. Keelstead never copies its token into the inventory. To replace it, add a destination, choose it in the schedules and then remove the file.

## Disk limits

**New in v0.8.1.** **Storage & backups → Disk usage** shows the space of each site: its versions, its files, its database, its local backups and the images that no other site uses. A limit counts the total of that row.

At the limit Keelstead refuses a new upload in the dashboard, a new version, also from CI, and a new staging copy. The refusal names the limit. An upload that reaches it on the way ends, and its files are removed. Running sites, backups, rollback, deleting, SFTP and commands in the terminal go on. A limit does not stop an application that writes by itself.

The numbers come from a measurement in the background. It looks again after 10 minutes while the page is open, and every hour if a site has a limit. Before an upload or a new version Keelstead also looks at the files of that one site again, for two seconds at most. Packages that are installed during a deployment can still go over the limit.

## Persistent uploads

For each enabled environment, `site status` lists the application and environment IDs as `Application` and `ID`. Back up `/srv/keelstead/sites/APPLICATION_ID/ID/uploads/` separately from image layers. Production uses its original UUID in both positions. Include retired directories where retention requires them.

### Backing up a busy site

Starting with `v0.2.2-dev`, manual, scheduled and pre-promotion backups tolerate new uploads. For append-only storage, publish a complete file under a unique permanent name before committing its database reference. Keep those files in place through capture. Keelstead dumps PostgreSQL first and lists each upload directory once. A later upload may be included without its newer database row, or may first appear in the next backup.

Keelstead copies each file into an unlinked temporary file in the private backup directory. It rechecks the name, file identity, size, ownership, permissions and timestamps before writing that version to the encrypted archive. It reopens a changed file up to twice more.

**Changed in v0.4.7:** a file that moves away, keeps changing or is a link no longer stops the backup. The archive has everything else, and the receipt, the terminal and the dashboard name what is missing, as for kept folders. One case has no name: a file that moves into a folder that was already read is not in that backup. Such a backup does not count as proof when you delete the site for good. Before v0.4.7 one such file failed the capture of the whole site.

The trash of a site is in no backup and no staging copy. After a restore it is empty.

If the application overwrites or deletes referenced files, or requires an exact match between records and files, pause all writers including one-offs. The CLI cannot take an atomic snapshot across PostgreSQL and the filesystem.

### Checking a restore

Preserve numeric ownership, modes and file hashes in protected off-host storage. Test restoration on a separate machine. Restore the same IDs and directory hierarchy before launching the application. Parent directories are root-owned with mode `0700`. The uploads directory uses UID 65532 and mode `0700`. Verify hashes, a read and a new write. An enabled directory that goes missing causes launch to fail. The development CLI captures enabled uploads with their environment.

## Choose the operation

**Local queue.** Host archives include the inventory journal and exclude `queue.db`. A restored journal is evidence only. Before replacing inventory, drain the [agent](JOBS.md#upgrade-order), pause dispatch and stop the service. Review outstanding work before restarting. A single-site import preserves existing bindings. A whole-host restore invalidates old bindings. See [holds after restore](JOBS.md#holds-after-restore). Never import a queue from the source host.

**Node.js recovery in v0.3.6.** A verified whole-host archive at schema 26 restores to an empty, freshly initialized host and retains 26. A single-site Node.js import requires [schema 26](CLI.md#inventory-schema-26) on the target before preview and confirmation. Verify the approved digest and exact runtime again on recovery. Restored sites stay private and host process definitions stay suspended until explicit cutover and resume.

In archive format 1, `sites/<id>/node.json` records a fixed projection of the site ID, specification and ordered deployment history. Verification checks the member digest against that projection and rejects unsupported versions or missing records. Format 1 preserves its original field order and encoding even as application structs change. Keep the [original test fixture](../internal/backup/testdata/node-v1/node.json) with the verifier. Older programs including v0.3.5 cannot open inventory 26. Restore the matching pre-upgrade set to downgrade.

**Inventory compatibility.** v0.3.4-rc.1 reads schemas 1–25. It refuses an inventory at schema 26 and rejects any backup listing a `node` site before extraction. Use a compatible backup and binary pair. Never lower `user_version` manually. v0.3.2-dev.7 reads through 24. The explicit [worker upgrade](CLI.md#worker-inventory-upgrade) writes 25. A whole-host restore of schema 25 preserves earlier suspended definitions, suspends the restored workers and scheduler, and clears replica bindings. The first dispatched job can write schema 24. v0.2.2-dev reads schemas 1–22. The first successful `site clone --prepare` writes schema 17 and `--allocate` writes schema 18. Creating a promotion candidate requires at least schema 19, even if the switch fails. Workers require schema 20 and application schedulers require schema 21. A single-site target needs at least schema 22 for earlier application types. Whole-host restore starts on an [empty target](#run-the-private-restore). Scoped records include commands and desired state. Stop the old host from scheduling and consuming jobs before starting processes on a replacement. Recheck the new owner against the restored deployment. Keep the matching development binary. Include both the production and staging IDs, baseline history and separate static snapshots in a host recovery set. To go back to v0.1.6, recover a compatible inventory and matching host state. Replacing the binary alone leaves the older CLI unable to read the database. v0.1.6 reads versions 1–16 and can advance the inventory to 16. v0.1.5 can advance the inventory to schema 11. v0.1.4 supports up to schema 10. Review restricted deployment grants separately after a restore, including the target site IDs and pinned host key. v0.1.3 supports up to schema 9. Preserve `/srv/keelstead-public/` including manifests and prior release directories. Verify pinned proxy destinations on a replacement server. v0.1.2 supports up to schema 5. Preserve PostgreSQL data, roles, privileges and `/etc/postgresql/16/main/pg_hba.conf` alongside the encrypted database settings. Keep a consistent inventory with matching CLI, Caddy startup file, `/etc/caddy/keelstead/` target directories and host configuration plus an independently recoverable key. A pre-activation inventory cannot describe later routes or resource ownership. Before any downgrade, account for the active containers and routing changes. Do not restore a stale Caddyfile without checking that the expected backend still owns each port.

**Current limits.** The recovery export protects the host key. Back up application databases separately and check that the backup can be restored before a migration. From v0.4.1, **Deploy update** takes and verifies a backup of the site before every migration it runs, and a failed migration names that backup. Restoring it is still a separate step. The development CLI creates backups. [Verify retained keys](SECURITY.md#recovery-drill) before restoration. Retiring a site retains its database and disables both login roles.

| Situation | Action | Data effect |
|---|---|---|
| A container release fails with a compatible schema | Roll back to the previous verified image and configuration | Keep current production records and uploads |
| A static release is missing assets | Select the previous verified directory and routing settings | Restore the complete prior file set |
| A proxy target changes unexpectedly | Reinstate the last approved healthy route | External services and their data remain under the upstream operator's control |
| Staging needs fresh data | Refresh a named private environment | Replace only the selected staging copy after confirmation |
| Site data is lost or damaged | Restore a named recovery point onto an isolated target | Recover data up to that point, then reconcile newer writes |
| A site is deleted | Retire routing and running processes under the [CLI retention rules](CLI.md#delete-a-site) | Keep stored data and inactive encrypted settings tied to the original site ID |
| A Keelstead upgrade fails | Restore the previous Keelstead binary and compatible state | Leave live site databases untouched and reconcile actual deployments |

### Downgrading from schema 25

**Remove the newer worker and scheduler containers before starting v0.3.2-dev.7.** The older build only checks the old worker name. A schema 24 inventory alone can leave a second consumer running.

1. Stop new requests, deployments and timers. Drain the queue and stop the agent using the [upgrade procedure](JOBS.md#upgrade-order). Keep the old binaries stopped. Save current state and verify the matching pre-upgrade recovery set.
2. With the newer CLI, drain schedulers first and workers second. Let in-flight jobs finish. Resolve any stuck drains before continuing. Inspect both running and stopped containers on the host.

```bash
docker ps -a --no-trunc --filter label=dev.keelstead.role=scheduler
docker ps -a --no-trunc --filter label=dev.keelstead.role=worker
```

3. Verify ownership and stop and remove every container with either role label, including renamed containers and stopped leftovers. Do not remove web or database containers. Repeat both checks and confirm zero matching rows. If ownership is unclear, pause the downgrade.
4. Restore the matching inventory, application state, configuration and drained queue. Check that routing still matches the recovered releases. Only then start the matching older CLI and agent. Verify workers and the single scheduler owner before resuming dispatch and timers.

## Capture a recoverable set

Complete [key recovery setup](INSTALLATION.md#4-download-and-confirm-recovery) before relying on backups. The encrypted key export alone contains no site files or database records. Keep the age identity outside both the backup and the export location. Exclude all `/etc/keelstead/key-v*` files from the capture itself, including recursive configuration archives. Check the archive member list before transfer. Keep the [encrypted key export](SECURITY.md#recovery-drill) separately and verify it opens off-host.

Treat Docker inspection output, PostgreSQL role dumps and Caddy state as sensitive. Encrypt off-host copies, check every payload checksum after decryption and restore the database dumps on an isolated cluster before upgrading. Verify saved image archives against the recorded digests and platform. Never infer a successful restore from archive checksums alone.

Assign a backup ID and record the site, source revision, timestamps, component versions, checksums, storage location, key references and verification status. Define the maximum acceptable data loss and time to restore for the pilot before the drill. Retention and schedule follow those targets.

Use the [host layout](CONVENTIONS.md#host-paths) to distinguish shared Keelstead state from individual site files. Keep the full SQLite backup in the host recovery set. For a single-site backup, export only the relevant records and resources for that site. A static site needs its files and route settings. A proxy needs its routing policy and a reference to an independently managed upstream.

- **Database.** For applications with PostgreSQL, coordinate a consistent recovery point with uploads. A [logical export](https://www.postgresql.org/docs/current/app-pgdump.html) can support a small clone. Choose a production backup method appropriate to the required recovery window and data volume. Record role and ownership mappings separately.
- **Files.** Capture persistent uploads and application-owned storage with a file backup tool such as Restic. If writes cannot be coordinated while the site stays available, report the limitation and schedule a consistent capture.
- **Keelstead state.** Capture a consistent snapshot of the relevant deployment history, route definitions, encrypted settings and the versions needed to interpret them. Keep a [protected recovery copy](SECURITY.md#v01-secret-storage-and-recovery) for every required key version outside the server and backup set.
- **Images.** Retain PHP, Go and generic image digests, target architecture, build metadata and a tested way to retrieve each image after losing the host. Check that registry cleanup cannot invalidate retained backups.
- **Static bundles and files served before a proxy.** Save the complete published artifact and file hashes, index name, fallback policy and prior version needed for rollback. Restore without rebuilding from source.
- **Proxy routes.** Retain approved route revisions and destination references. Revalidate targets on the new host and document any external recovery dependencies.

Store encrypted backups off the VPS. Verify the manifest and readability after transfer. Treat a successful restore drill as stronger evidence than a successful upload.

## Fresh-server drill

1. Provision a clean supported server with a new server identity. Keep the target private, schedules paused and external integrations disabled.
2. Retrieve the manifest and independent key recovery material. Prove the matching key can decrypt a scoped fixture without displaying its contents. Confirm access to all required image digests, files and routes before changing the target. A restore must work without a CI rebuild.
3. Restore the relevant Keelstead records and configuration references. Reconcile old server IDs with the replacement host. Recreate only the roles, databases, storage and permissions assigned to this site.
4. Verify HTTPS for every restored site. For containers, start the pinned image and check readiness, representative requests and any restored data. For static sites, check file hashes, asset URLs, deep links and missing paths. For proxies, validate a test destination before enabling public traffic. Confirm no live integrations ran during the drill.
5. Record recovery duration and verify the restored release identity and, where applicable, newest transaction. Compare with the agreed targets. Coordinate traffic and any scheduler ownership separately. Keep the old environment intact until verification is complete.

### Run the private restore

Use a trusted whole-host set from a settled inventory. Only use a clean, [initialized Ubuntu server](INSTALLATION.md) of the same architecture with its own confirmed key export, working network policy and no sites. Use it unchanged. The restore accepts a [new inventory](INSTALLATION.md#the-inventory-of-a-new-server) at 29, or one at 1 from a release up to v0.3.14. It refuses a server that was upgraded or ever held a site, a backup or a job, including a cancelled one. An agent and operator account that already exist are fine. The restored server gets the version of the backup, at least 22. Reserve space for the decrypted tar, a private copy during verification, extracted data, all retained images, uploads and restored databases. Recreate any approved proxy test service on its original loopback port first. Keep the registry reachable through reboot and all verification commands. If the lab uses SSH port forwarding, reconnect it after reboot before running one-off data probes. A non-loopback active origin stops this drill. External services and their data remain the upstream operator’s responsibility.

On the operator computer, verify the ciphertext against the independently retained receipt and [check the archive](#check-a-downloaded-archive). Use a trusted SSH connection to the replacement as root. Set `TARGET` and `ID` to the new host and the backup UUID. Use the original operator identity, host key export and archive below. Keep the source host offline during verification.

```bash
set -euo pipefail
age -d -i recovery.identity archive.tar.age |
    ssh "$TARGET" 'umask 077 && set -C && cat > /root/host.tar'
age -d -i recovery.identity export.age |
    ssh "$TARGET" "keelstead backup restore '$ID' --archive=/root/host.tar --check"
```

Review both server IDs, recovery time, environment count, local names, revisions and storage. Preview validates the inventory, key, dumps, static files and active proxy responses. It writes only private scratch files and does not pull images. Copy the printed confirmation into `TOKEN`. Confirmation binds the exact tar and replacement identity.

```bash
set -euo pipefail
age -d -i recovery.identity export.age |
    ssh "$TARGET" "keelstead backup restore '$ID' --archive=/root/host.tar --confirm='$TOKEN'"
ssh "$TARGET" 'keelstead doctor && keelstead site list'
```

The replacement pulls the retained digests for active sites and recreates managed PostgreSQL roles. **Changed in v0.4.2:** every database keeps its logins and the passwords that worked at the time of the backup, users you added included, because the new server takes the place of the old one. An older password never works again. A user whose creation had not finished stays out until you repeat it. If somebody changed the owner's or the application's password directly in PostgreSQL, Keelstead makes a new one. Earlier versions made fresh passwords. Row rules and rights in PostgreSQL are as they were. If a rule names a login that Keelstead does not manage, the check names it: create it on the new server first. It restores custom dumps using the migration role, disables retired logins, restores uploads under UID 65532 and verifies local HTTPS. Stopped sites stay unstarted with a disabled route. Their runtime and readiness checks run on explicit `site start`. Public names become `SITE_UUID.restore.test`. Existing `.test` names stay local. The host keeps its own key, recipient and network settings. Backup timers and deployment access on the source machine are not installed.

**Private images.** The restore downloads them with the credentials in the backup. If a token has expired, it stops and names the image. Download that image on the new server with `docker login` and `docker pull`, then repeat the restore. See [private images](SECURITY.md#private-images).

Treat the replacement as sensitive. It contains real data and settings. Recovery uses [staging integration controls](CLI.md#staging-integration-controls) at runtime. Keep the machine isolated and confirm each application respects those controls. Workers and schedulers remain suspended. Previous migration IDs remain reserved. A fingerprint made with the original host key cannot authenticate a newly submitted command under the replacement key. Never replay a migration solely because its fingerprint differs.

After checking records and new writes, remove the private plaintext tar from the target. Retain the encrypted set and both hosts’ separate recovery material. If a [destination](#destinations) is an SFTP server with the key of Keelstead, the new server has another one: open the destination, copy its public key and allow it there. This command does not perform public cutover, resume background work or merge a site into an existing installation. If a preflight fails, correct the dependency and rerun the check. After provisioning starts, an interrupted restore can leave private files, databases or containers. Keep the host isolated and discard that disposable target before retrying. Never remove the pending marker to bypass recovery checks.

## Public cutover

Public cutover changes hostnames and [reloads Caddy once](DEPLOYMENT.md#switching-traffic), and once more if the site has further names or imported certificates. Opening or idle connections to any site on that host can reset during the reload. Keelstead generates route markers and proxy bindings from the restored inventory. Leave those files under its control. Keep the old production server offline. Check the private recovery site, original domain ownership, DNS, TLS reachability, settings, third-party delivery and database contents. Stop the recovered web container with `keelstead site stop PRIVATE_DOMAIN`. Static and reverse proxy sites do not require a stop. Resolve pending settings and candidates first.

```bash
keelstead backup cutover "$PRIVATE_DOMAIN" --check
# Review the hostname and revision before copying the confirmation to TOKEN.
keelstead backup cutover "$PRIVATE_DOMAIN" --confirm="$TOKEN"
```

Only a recovered production site with its original public name available is eligible. Confirmation starts a fresh container with production settings and network access. Integrations may run during startup, before HTTPS verification. Caddy must verify the public route before the hostname and recovery flag commit together. A failed switch restores the private route. After interruption inspect both names and use `site reconcile` until the route and candidate are settled. Re-enable workers and schedules separately after verifying writes. Staging remains private.

### Names and certificates after a restore

**New in v0.8.1.** No backup holds the firewall of the server. After a restore on another server, turn it on there and add your rules again.

**New in v0.8.1.** After a restore of the whole server the [public address of the dashboard](SECURITY.md#the-public-address-of-the-dashboard) is **off**, and its name is free. Its basic authentication and its networks are kept. Connect through the tunnel, point the domain to the new server and turn the address on again under **Security → Panel access**.

**New in v0.4.7.** Backups hold the SFTP accounts of a site with their public keys. After a restore all of them are **off**. Turn on the ones that you still want, which needs the password. Each gets a new user number then. A name that already exists on the new server is left out, and both the terminal and the panel **SSH & SFTP** name it. The SFTP service of a new server has a new identity, so programs like FileZilla ask once about the new fingerprint.

**New in v0.4.4.** Backups hold the further names of a site and its imported certificates, with their keys encrypted. A restored site answers only under its private name. After the cutover Keelstead turns the others on again with a second reload.

- **A name that another site took meanwhile** stays away, and the command names it.
- **A certificate that ended,** or that lists the name of another site now, stays away. Its names get an automatic one.
- **If this step fails,** the site is online under its main name. Run `keelstead site domain DOMAIN --return` to try again.
- **The cutover itself uses an automatic certificate** for the main name, also if you had imported one. If automatic HTTPS cannot work for that name, the cutover is refused and the site stays private.
- **To restore one site with further names,** the server needs [inventory schema 32](CLI.md#inventory-schema-32) first.

## Resume suspended workers

Whole-host restore keeps application processes off through public cutover. On an older inventory, follow the [worker upgrade instructions](CLI.md#worker-inventory-upgrade) first. Inspect the saved commands on the private site before approving cutover.

```bash
keelstead site worker "$PRIVATE_DOMAIN" --suspended
```

The list shows the argument array, timeout and generation, plus each worker group's name and count. Review arguments as data. Never evaluate this output as shell code.

| State | Operator action |
|---|---|
| `suspended` | Eligible for `--resume` by name once the site is public and running. |
| `inactive` | A disabled or superseded command stays off. |
| `name-in-use` | Check the active group's status. Resume refuses to replace it. |
| `manual-enable` | Review the scheduler command and enable it separately after worker recovery. |

Before resuming, stop the old host from consuming jobs or scheduling tasks. Complete [public cutover](#public-cutover), verify writes and check for another scheduler. Use the public name and resume only the groups you reviewed. For example, if the backup contained a mail group and the Laravel scheduler below, run

```bash
keelstead site worker orders.example.com --suspended
keelstead site worker orders.example.com --group=mail --resume
keelstead site worker orders.example.com --group=mail --status
# Repeat for any other selected groups before enabling the scheduler.
keelstead site scheduler orders.example.com --enable --drain-timeout=30 -- php artisan schedule:work
keelstead site scheduler orders.example.com --status
```

The example assumes Laravel. Graceful worker drains need PHP's pcntl extension. v0.3.12 starts the exact `php artisan schedule:work` command under Docker init and waits for foreground and background tasks before stopping it. A busy scheduler remains running at the drain limit. Wait for tasks to finish and run `keelstead site reconcile`. If a task is stuck with a pending drain, or an older scheduler has no init, use [CLI force review](CLI.md#recover-a-stuck-or-legacy-laravel-scheduler) only as a last resort. Forced removal can lose work. Reconcile afterwards. A pending disable stays disabled. A fresh restore needs no force step.

The default group accepts `--resume` without a group name. A capacity refusal keeps the saved command. A successful admission creates a fresh group and consumes its saved definition together. If the command disconnects or only some replicas start, check `--list` and `--suspended`. Run `keelstead site reconcile` for an active group. Retry resume only if the definition is still suspended and no group is active.

A second whole-host restore preserves earlier suspended commands. A newer saved generation with the same name supersedes the older one, even when the newer group was being disabled. An unfinished scale-down restores the lower count. Single-site imports and staging copies inherit no worker or scheduler definitions.

## Restore a site without overwriting production

Use a trusted site archive, including a pre-migration backup or a fallback capture, and a new `.test` name. Verify the ciphertext against the independently held receipt and decrypt to a private 0600 file on the destination as in the [fresh-server drill](#fresh-server-drill). The destination may already host other sites. Save its inventory and application data first because confirmation can advance the whole inventory to schema 22. Keep the source key on the operator computer.

```bash
set -euo pipefail
age -d -i recovery.identity export.age |
    ssh "$TARGET" "keelstead backup restore '$ID' --archive=/root/site.tar --to=recovered.test --check"
# Inspect the source, private destination and release before setting TOKEN.
age -d -i recovery.identity export.age |
    ssh "$TARGET" "keelstead backup restore '$ID' --archive=/root/site.tar --to=recovered.test --confirm='$TOKEN'"
```

The importer creates a new site ID, new PostgreSQL identities for every database, with new passwords, independent uploads and a new private route. It imports the backed-up active release and settings, re-encrypts settings locally and preserves migration name reservations. Deployment history, pending settings, prior worker commands, timers and CI grants do not transfer. A stopped or undeployed source stays unstarted. Deploy the reviewed image, or the files again, explicitly when ready. Private proxies require an available loopback origin. Already recovered sites require whole-host recovery. Users you added to the original databases are not copied. Both steps list them, so you can [add them to the copy](CLI.md#database-commands) with new passwords.

**From v0.4.4** the newest [saved commands](DEPLOYMENT.md#saved-commands) come back too. They run only after you save them again, also when a whole server was restored. Their earlier results and output are not part of a backup. [Cron jobs](DEPLOYMENT.md#cron-jobs-and-own-workers) come back turned off, and run only after you save them again with your password.

**Row rules and rights in PostgreSQL, changed in v0.4.2.** The application and the owner of the copy get the rights and the row rules (`CREATE POLICY`) that they had in the original. A rule comes along only if Keelstead can tell that it decides the same there. Its condition may use:

- columns of the table and fixed values
- ordinary functions and operators of PostgreSQL, such as `lower()`, `now()`, `COALESCE` or `LIKE`
- settings of your application, such as `current_setting('app.tenant_id')`. The name needs a dot.

Any other rule refuses the copy before a database is made, and the message names the rule and the part. Examples are a rule for a user you added, `CURRENT_USER`, a query on another table, a function or type of your own, and `CASE`. Every rule is refused in a database with its own casts or operators, because PostgreSQL does not always show where it uses them.

Keelstead never leaves a rule out or widens it, because the copy could then show rows that the original hides. Change the rule in the original and make a new backup, or recover the whole server. That keeps every login, so it accepts every rule. It needs each account that a rule or a right names. If you made one by hand, make it on the new server first.

Some differences remain possible:

- Keelstead refuses a function that runs with `SET role`, and a function or view that asks who is connected and names an account of the original. It cannot find every way to do that, for example a name that is put together or comes from a row.
- Settings stored with `ALTER ROLE … SET` are not in a backup. A rule that reads one finds it empty in the copy.
- If the administrator of PostgreSQL took away a right on a part of an extension, the owner of the copy cannot repeat that. The restore then fails.

Copies restored with an earlier version can show rows that the original hides. Check them if your databases use row rules or closed tables.

Check HTTPS, application records, upload contents and the migration list. A deployment failure after the data import leaves the new private site registered. Inspect its status before retrying. A failure before registration may leave unreferenced storage or a database. Keep the source and a current backup until verification is complete. Remove the plaintext tar after verification.

From v0.4.8 a copy restored to a `.test` name has **Open preview** in the dashboard, so you can look at it before you use it.

A [private site](DEPLOYMENT.md#private-preview) stays private. Restore its archive to an unused address of the same form, such as `--to=site-3f9a1c20.localhost`, and open it from the dashboard. A `.test` name is refused for it, and an ordinary site cannot use such an address. A whole-host restore keeps the address of every private site. The restored copy cannot be cut over, and its saved workers stay off. To make it public, [put it online](DEPLOYMENT.md#put-a-private-site-online), then resume its workers. A backup from before a site went online still restores as a private site.

This is a point-in-time copy. Reconcile subsequent writes before retiring a production hostname. [Cutover](#public-cutover) refuses a hostname still owned by another site. An import never retires the current site automatically.
