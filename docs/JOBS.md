# Local jobs and recovery

[CLI](CLI.md) · [Installation](INSTALLATION.md) · [v0.3.1 acceptance](milestones/v0.3.md#v031-queue-and-local-agent)

**Local agent.** One local root operator can queue work on an initialized Ubuntu test host. The agent has no network listener. Sites keep serving when it stops. Direct CLI commands, timers and restricted SSH deployments share the host writer lock with the agent. [Worker groups and the application scheduler](CLI.md#production-processes) are managed through the direct CLI. The agent never queues group changes or resumes suspended definitions.

## Waiting for the host writer

The CLI, restricted CI, systemd timers and active agent requests share host-local tickets. The oldest eligible ordinary ticket goes first. A waiting agent job retains its ticket until dispatch or withdrawal. Check `keelstead agent status` for the current blocker. Pausing or stopping the agent withdraws its waiter. A disconnected queue client leaves its accepted job intact.

Ordinary CLI changes wait five seconds. Restricted CI waits up to ten minutes, shortened by an earlier caller deadline. A timeout before admission leaves no hidden deployment. Standalone backups acquire their slot before the writer. Once the inventory snapshot and reservations are ready, the copy releases the writer. Each site becomes available for changes once its files have been captured. A later ordinary change can pass a reservation-blocked change only if they share no site. A promotion covers both staging and production. Host restore, site import, masked seed, initialization and recovery wait for the entire copy. Reconcile can still repair unreserved sites.

**v0.3.13.** Ordinary changes and long data jobs have separate
limits of one per environment and two per host. A server job counts
once. An archive verification or transfer, even waiting for I/O, does
not reserve sites. Database creation, schedule changes and private
upload copies protect their own targets. Review holds still apply.

The rollback target is writer acquisition within five seconds while
long work is stalled. Short snapshot, publication sync and final record
sections are measured under load. A frozen or failing disk can delay
rollback beyond five seconds, including when the backup directory is
on a separate mount. Rollback also needs to commit to the data disk.
The live rehearsal ran normal timing only, without injecting faults.

Within the queue, a pending site backup precedes later changes to that site, even while waiting for the backup slot. A pending host backup covers every site. After the snapshot, individual reservations decide which sites can change. Emergency rollbacks retain priority. A timer waiting for the slot does not reserve sites.

The agent runs at most one change and one standalone backup concurrently. `keelstead agent status` shows a single job under `Active`. When both executors are occupied, `Active` shows the change and `Backup` shows the capture. Once an executor takes a request, follow its `WaitReason` there until it starts. Pausing or stopping withdraws waiters and lets running jobs finish. Use matching builds throughout the host, including timers and restricted SSH commands. Older binaries cannot see the reservations.

### Find out why a job is queued

Read `Status.Waits` in `keelstead agent status`. Each queued request has an `ID` and a `WaitReason`. Run `keelstead job status ID` for the same reason under `Job.WaitReason`. Follow an earlier job ID to see what holds it up. A reserved site is named by domain, including the staging domain when a promotion needs both environments. The agent recalculates reasons as work proceeds. A request ready for its next turn shows `ready for dispatch`.

For example, a review hold on site A prevents a full backup from starting. A deployment to site B submitted after that backup must wait its turn too. `Paused` can be false and `BlockReason` empty because the queue is respecting request order. The deployment points to the backup ID. The backup names the hold ID and gives two options.

1. **Keep the backup.** Inspect `keelstead job journal HOLD_ID` and [resolve the hold](#which-control-to-use). Once the work is settled, run `keelstead job ack HOLD_ID`. The backup can start when all its holds clear. Site B can deploy once the backup releases it.
2. **Skip this backup.** Run `keelstead job cancel BACKUP_ID`. Site B can proceed if it has no other blocker. Site A still needs review. Submit a new backup when ready.

The queued backup does not take the host writer while waiting for review. Direct commands and eligible emergency rollbacks can still run.

The [optional API probe](INSTALLATION.md#optional-management-probe) uses a different socket, peer check and protocol. The sole administrator can read [redacted history](milestones/v0.3.8-job-history.md) including terminal jobs. The audit retains the actor. Dashboard [registration](milestones/v0.3.9-registration.md) and [rollback](milestones/v0.3.9-rollback.md) use distinct checks and share durable retry bindings. [Step D](milestones/v0.3.4-step-d.md) allows one unfinished API backup per environment and two on the host, with a 15-minute interval between new acceptances per environment. A retry uses the same key, UUID and revision. Acceptance starts the interval even if a job later fails stale or is cancelled before starting. This bounds queue churn as well as captures. Refusals before acceptance consume no interval. Show `retryAfterSeconds` from a cooldown response, or the outstanding job limit when there is no estimate. Logout and expiry preserve accepted work. Root revoke, reset and disable cancel work that has not started. The root CLI socket and job runner remain independent.

From `v0.3.4-rc.1`, `keelstead backup history` reports `storage`, `stale_target`, `cancelled` or `other` for unsuccessful capture attempts. Older entries can lack a reason. A refusal before capture creates no attempt. A failed browser backup can report `resultCode: storage` while its full job record is retained. The compact retry record preserves the failed state only. Check `keelstead doctor` locally for storage paths and required free bytes. The browser receives no path or error text.

## Enable the agent

The agent is optional. Complete [installation and recovery confirmation](INSTALLATION.md) first. **Before the first queued operation**, verify a [full backup](BACKUP-RECOVERY.md#encrypted-backups), retain the matching binaries and save the configuration and application data. The first request that starts an inventory transaction can advance the whole host to schema 24, including a backup request. The v0.2.2 CLI reads through schema 22 and the initial v0.3.1 development build reads through schema 23. A binary downgrade alone cannot reverse the change. Neither agent startup nor dispatch applies the [schema 25 worker migration](CLI.md#worker-inventory-upgrade).

A release package already holds both programs and the unit. Otherwise build both programs from the same checkout. Choose `amd64` or `arm64` to match the server. Transfer the two binaries and the [service unit](../packaging/systemd/keelstead-agent.service) to a private directory on the host.

```bash
mkdir -p bin/linux
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o bin/linux/ ./cmd/keelstead ./cmd/keelstead-agent
```

On a test host with no running agent, as root in that directory, verify the versions and install the pair. For a running agent follow the [upgrade order](#upgrade-order) first.

```bash
./keelstead version
./keelstead-agent version
install -m 0755 keelstead keelstead-agent /usr/local/bin/
install -m 0644 keelstead-agent.service /etc/systemd/system/
systemctl daemon-reload
systemctl enable --now keelstead-agent.service
keelstead agent status
```

The first start creates the queue. If the check reports a missing `agent.sock`, repeat it after a second.

## Submit and inspect

Save a fresh lowercase UUID before submitting. Send one JSON object on standard input, at most 1 MiB. A successful submission acknowledges receipt. Check the job's final state separately.

```bash
id=$(cat /proc/sys/kernel/random/uuid)
echo "$id"
printf '{"ID":"%s","Operation":"backup"}\n' "$id" | keelstead job submit
keelstead job status "$id"
keelstead job list
```

For a successful backup, use the `Result` archive UUID with `keelstead backup verify`. The request UUID, backup attempt and archive have different identities. A lost connection does not cancel a request. Look it up by ID. Resubmitting the same UUID and inputs returns the existing entry. If the queue was recreated, a matching terminal inventory record can recover the result. The agent rejects conflicting input, unverified legacy records and unfinished inventory requests. An entry that never started may exist only in the queue. Protect the queue separately and never submit replacements blindly. The list shows the latest 50 submissions.

All site requests require `Domain` and the current `ExpectedRevision` from `keelstead site status DOMAIN`. Zero denotes a site with no deployment. Use the canonical lowercase domain. The agent checks the site, settings revision and inventory identity again under the writer lock.

| Operation | Additional fields and checks |
|---|---|
| `backup` | Omit the site fields for a local full-host backup. Include both for a single environment. |
| `deploy` | `Image` is an authorized digest-pinned container image. Set `Mode` to `local` or `public`. The job launches and activates the candidate. Existing visibility must match. |
| `discard` | Set `CandidateID` to the pending private candidate UUID shown by `site status`. Check the active revision and reconcile unfinished switches first. A stale or active ID is refused. |
| `rollback` | Every queued rollback has emergency priority. Use a current revision of at least 2 and review the previous release first. |
| `migrate` | Supply `MigrationID`, `BackupConfirmed` set to true after verifying a backup, and `Commands` containing one argument array. Optional `Image` selects an approved digest. The managed database and [migration rules](CLI.md#one-off-application-commands) apply. |
| `promote` | Use the production domain and revision. Supply `Stage`, `StageRevision`, `Baseline` and `Confirm` from a fresh [promotion check](CLI.md#promote-a-tested-release). Containers require `Schema` set to `unchanged` or `expand`. For `expand` include the exact pending `Commands` in order. Omit schema and commands for static and proxy sites. Include the reviewed production `Upstream` for a proxy. |

For example, a migration command has the shape `[["php","artisan","migrate","--force"]]`. Use a trusted producer to stream the complete request. Keep credentials out of arguments, shell history and CI logs. Application processes and Docker may expose arguments during execution.

**Direct CLI only.** Use the existing commands for settings and secrets, recovery material, restore and its input keys, forced worker removal, retirement, reconciliation, previews and any operation outside this table. Permanent deletion is planned as a local command. The queue accepts no raw host commands. Do not expose the socket to applications, CI keys or the future API.

## Stop, cancel and recover

```bash
keelstead agent pause
keelstead agent status
keelstead job status "$id"
keelstead job journal "$id"
```

An operator pause persists across restarts. It accepts ordinary submissions while a running change finishes. A new rollback is refused with the direct CLI command. Check the current revision and pending operations before using it. `Active` becomes null when idle. `Queued` counts requests waiting outside both executors. `systemctl stop keelstead-agent` closes admission and waits for running work. The unit uses [mixed signal delivery](https://man7.org/linux/man-pages/man5/systemd.kill.5.html) and [an unlimited stop timeout](https://man7.org/linux/man-pages/man5/systemd.service.5.html). The process ignores `SIGHUP`. Each PostgreSQL dump, validation, restore and staging mask gets up to six hours within the caller’s remaining budget. Administrative queries have two minutes, Caddy validation and reload have 45 seconds each, and the IP route helper has ten seconds.

**New in v0.8.1: restart from the dashboard.** An administrator can restart the agent, the API and file transfer under **Services**, each after one confirmation, with a code if two-factor login is on. There is no stop, and the other services only restart in the terminal.

- **The agent waits for running jobs.** No new job starts meanwhile, but you can still add some, and a rollback still goes first. If a job is still running after ten minutes, nothing is restarted and the page says so. This waiting is not a pause: it ends with the restart.
- **Some work is not a job,** such as a check of uploaded files or a copy in the file manager. It ends with the agent, as with `systemctl restart`.
- **File transfer** ends its open connections. Somebody who is sending a file has to send it again.
- **The sites keep serving.** The page finds the server again by itself.

**New in v0.8.1: turning the public address on or off** is no job either. The agent answers at once and goes on by itself, also when the page is closed. It is in the audit trail as *Public address turned on* or *turned off*. A restart of the agent in between takes the address away again, within a minute of the next start. One such change runs at a time. It waits for a job that changes sites, and the page says so if that takes too long.

**Before a reboot**, pause dispatch and check the active request. Shutdown waits for it to drain, which can take longer than six hours across several databases. For a genuinely stalled standalone backup, request `keelstead job cancel ID` and check the result. If the socket is already closed during shutdown, use the [database helper recovery procedure](BACKUP-RECOVERY.md#stopping-a-stalled-database-helper). Avoid killing the agent or interrupting a promotion to speed up a reboot.

| Job state | Operator action |
|---|---|
| `queued` or `waiting` | The operation has not started. Check `WaitReason`. A `waiting` job has an executor and is waiting for host admission, which may include the backup slot. Use `keelstead job cancel "$id"` to withdraw the request. |
| `running` | Read the journal for detailed steps. Only standalone queued backups accept `job cancel`. Wait for the final result. A published archive may already exist. |
| `succeeded`, `failed` or `cancelled` | Check the recorded result and site state. Inspect `keelstead backup history` for partial captures and fallback archives. |
| `incompatible` | Unstarted work from an older build is set aside together. Inspect `Incompatible` and `OldestIncompatible` in agent status. Cancel old entries before deliberately submitting equivalent new requests under new UUIDs. |
| `review` | Inspect the journal and real effects. Uncertainty creates a hold tied to this request. |
| `switched` | Traffic committed. Read the committed revision in `Result`. When the final worker check identifies missing or unhealthy slots, the result also names them. Check worker and scheduler health, cleanup and `site reconcile`. A second rollback could send traffic back to the release you just left. |

**New in v0.8.1.** A backup whose copy did not reach its destination ends as `failed` with `copy_failed`. The local archive is complete and stays. `keelstead backup history` has [the reason](BACKUP-RECOVERY.md#a-copy-that-failed). Send it again with `keelstead backup push ID --to=NAME` or from the dashboard. Do not take a new backup for that.

### Which control to use

- `Paused` means an operator stopped dispatch. Use `keelstead agent resume` when ready.
- `BlockedID` and `BlockReason` identify a pre-start host or inventory failure. Requests remain queued. Repair the problem, run `keelstead doctor` and resume. A persistent fault blocks again.
- A registration has a domain but no environment until it succeeds. A registration review holds that name only. Other domains can proceed. Site reviews do not stop unrelated registrations. Full backups retain queue order. A queued full backup waiting on a site hold can therefore still delay later work.
- `Holds` lists outstanding review and switched requests. A site hold covers its environment, any linked staging environment and overlapping full backups. Unrelated queued changes can proceed unless they depend on an earlier job, such as a [full backup waiting on that hold](#find-out-why-a-job-is-queued). A host-wide hold covers all ordinary jobs. Inspect and resolve the issue, then use `keelstead job ack ID` for that specific request. This releases waiting work immediately if other controls permit. Resume alone leaves holds intact. Acknowledgement neither reruns the request nor repairs the site.

An eligible rollback goes ahead of ordinary work and waiting exclusive operations. The queue allows rollback during a review hold. An operator pause or dispatch block still prevents a new queued rollback. Direct rollback works with the agent stopped. Check the previous distinct release, current revision and site state before submitting.

In `v0.3.4-rc.1`, if another site's migration, promotion after intent or route switch still owns the writer, direct rollback waits and the agent accepts an eligible queued rollback. The rollback checks the current revision and unfinished operations again before switching. If the owner dies or leaves cleanup unfinished, inspect the journal and run `keelstead site reconcile` before retrying. A rollback refused at that point leaves a running backup alone.

On `v0.3.2-dev.6` the same live work can produce an incorrect interruption warning. Check the active job and let it finish before retrying. Use reconciliation if an unfinished entry remains after the writer exits.

An eligible direct or queued rollback can ask a running standalone backup to stop, including a timer or a backup started in another process. Keelstead checks eligibility before requesting cancellation and rechecks the target under the writer. The rollback waits for safe cleanup or completion. Conditions can change before the switch. Migrations, traffic switches and restores stay protected.

A rollback leaves a copy of an unrelated or already released site running. Only an interrupted [nightly backup](BACKUP-RECOVERY.md#scheduled-backups) can retry automatically after yielding. Inspect `keelstead backup history` before resubmitting other captures.

A promotion holds the writer even when it backs up a different site. An eligible rollback can interrupt that safety backup. If the promotion reports `cancelled, no production changes`, the rollback still has to pass its own checks. Any verified backup remains available. Review a fresh promotion plan before resubmitting.

Once `site.promote.intent` appears in the journal, rollback waits for the promotion to finish and checks the revision again. This entry identifies the first planned action. It does not establish that a migration ran or traffic switched. After a crash, inspect the remaining steps and the actual site before acknowledging a review hold. From v0.4.5 a promotion, a rollback or a restart from the dashboard that did not switch leaves no hold. The agent removes its private release and records why it failed.

**Recovery since `v0.3.2-dev.2`.** The agent records `switched` with the committed revision or `review` when the outcome is uncertain. From v0.4.5, if Docker does not answer when the agent starts, a request for a container site keeps running for up to two minutes until Docker is back. Other changes wait behind it. The sites stay as they are. These states describe the request. A related migration may still be running. Check the linked steps in `keelstead job journal ID`, available offline. If a busy writer prevented the agent from updating the journal on restart, `keelstead site reconcile` records the recovered outcome under the writer lock. Repeat reconciliation after a running command exits.

`job ack` checks the inventory identity and refuses to release a hold with unfinished steps or an uncertain migration awaiting [review](CLI.md#reconcile-migration-history). Acknowledgement releases the queue hold and preserves the historical result. `doctor` skips intentionally stopped sites. On a running site it reports outstanding drains, missing or restarting processes, conflicting container IDs and workers without inventory records. For a missing or exited scheduler, `site scheduler DOMAIN --status` names worker slots blocking startup. Worker failures leave a running scheduler on the committed release in place.

**Interrupted staging upload copy.** Leave production stopped during
inspection. Check `keelstead job journal ID` and the files on both sides
before accepting the result. If a failed cleanup still reserves both
sites, correct the storage problem, then run `keelstead job ack ID` on
v0.3.13. This retries cleanup for that interrupted request and clears
the review hold only after settlement. If it refuses, inspect the cause
and retry the same ID once resolved. Never remove the work ticket or
scratch by hand. Recovery cannot replay the copy or replace live files.
Check staging and start production explicitly when ready.

A process can be running between crashes. For a process with at least two Docker restarts and less than two minutes of current uptime, `doctor` checks for two exits in the last two minutes. A container created within that window already has enough evidence in its restart count. For older containers it checks recent Docker events by container ID. Docker history can be incomplete. If the query fails or returns no matching exits, the warning says history is unavailable. After two minutes of continuous uptime the restart warning clears. This check never restarts a worker or changes scheduler ownership.

**Recovery caution for `v0.3.1-dev.3`.** The [live drill](milestones/v0.3.1-review.md#live-vps-drill) showed that `job ack` can release a hold while a migration is still running. Wait for every linked operation to finish and [reconcile the migration](CLI.md#reconcile-migration-history) before acknowledging. The request journal can still show `started` after recovery. Compare the queue result, site revision and database effects before acting. Check `keelstead site worker DOMAIN --status` after a switch because `doctor` can report OK while a worker repeatedly restarts.

After an unexpected exit, only unstarted waiters return to the queue. A running request with a committed journal outcome recovers that outcome. If only the route committed, check `switched`. Other uncertain requests enter review even if the inventory has no committed entry. There is no automatic replay.

1. Use `keelstead job journal "$id"` even when the agent is down. An absent journal entry alone cannot prove a queued request was cancelled. Check the queue after restart.
2. Inspect site status, routes, migration history and affected database records, or verify backup receipts as appropriate. Use `keelstead site reconcile` for interrupted site operations. Investigate any open candidate or ambiguous migration separately.
3. Resolve the original request before issuing a replacement. Use direct CLI recovery under the same host lock when needed. Review waiting jobs and cancel stale ones. Acknowledge each resolved hold with `keelstead job ack "$id"`. Resume separately after an operator pause or host block.

## Alerts

**New in v0.8.1.** The agent looks every minute, and only while email or Slack is set up. It tells once when a problem begins, once when it is over, and once a day while it lasts.

| Alert | It begins when | It is over when |
|---|---|---|
| A backup failed or is overdue | The last backup of a site or of the whole server failed or is incomplete, or a schedule that is on made none for more than its usual time | The next one succeeds |
| A copy elsewhere failed | The last copy to a place outside this server failed | The next one arrives |
| A site is down | Its health path fails, and again one and two minutes later | It answers, and again one and two minutes later |
| A deployment failed | A deployment from the dashboard or CI failed or stopped halfway | Told once |
| A certificate ends in 14 days | The certificate of a public site ends in 14 days and was not renewed, or has expired | It is renewed |
| A service stopped | Caddy, PostgreSQL, MySQL, Docker or the network protection is stopped for two minutes, or the dashboard failed | It runs again |
| The disk is filling up, CPU, memory, load average | The value is at the threshold or above. CPU, memory and load need five minutes of it | The value is below 95 % of the threshold, for as long |
| An account was added or changed | Somebody did it in the dashboard or the terminal | Told once |
| Many wrong passwords | There were ten within ten minutes | There were fewer than ten in an hour |

- **The check of a site** asks its health path on this server, as the overview does, and never through public DNS. It happens every five minutes unless you choose another interval. A site that is stopped, private, being changed or a staging copy is not checked.
- **An operation in the terminal** that fails says so there, and sends nothing, except for backups.
- **Everything that is new goes into one message** for each person. Fifty sites that fail together are one email.
- **If a service does not take a message,** the agent tries again for an hour, with longer and longer waits. Then the dashboard shows the reason and the time until a message arrives. Email and Slack do not wait for each other.
- **After a restart** the agent goes on where it was. In one case a message comes twice: the service took it, and the agent was killed before it could write that down. Keelstead sends it again, because an alert that is lost is worse. Both have the same message ID.
- **A problem that is switched off, or whose site is stopped or removed,** ends without a message.
- **Alerts are in `queue.db`,** so they are in no backup. The services and their keys are in the inventory. A restored server has them too and sends its own alerts.

## Holds after restore

After a **single-site restore**, use the ordinary `keelstead job ack ID` after verifying the original effects and settling the linked operations. An imported site gets its own identity. Queued jobs keep their original targets and still undergo revision checks.

A **whole-host restore** requires an empty, freshly initialized target and excludes the source queue. A server installed with v0.4.1 or later is refused as soon as its queue has held any job. The rest of this section applies to a target installed with an earlier release. In rare cases its agent may have stopped after marking a full backup running but before writing any inventory intent. Its local review hold can outlive the restore. Keep dispatch paused, inspect `keelstead agent status`, `keelstead job status ID` and `keelstead backup history`, and confirm that the old backup was requested on the empty target. Then run `keelstead job ack ID --after-host-restore` with that single request ID.

This option requires the same target server, its original initialization UUID, a subsequent host restore and no matching request in the restored inventory. It cannot release a site hold or skip a migration check. Review remaining holds, cancel stale waiters and resume separately. Never copy the source queue, delete the queue file or edit the journal to clear a hold.

## Return from v0.3.13 to v0.3.12

**Verified in the [lab](milestones/v0.3.13.md#candidate-checks-at-703a67a) and [live](milestones/v0.3.13.md#f--return-replay-and-final-state).** Cancel expiry policies, stop
producers, drain work, resolve and acknowledge holds, pause dispatch
and verify the recovery set before a swap. An unfinished upload copy or
unresolved review blocks the return and purge of either site.

Finish or settle every long job in v0.3.13 first. A job shown as
**Running** can be in queue 6 state `background`, even between capture
and transfer. Disabling management revokes access but does not withdraw
a claimed job. If interrupted, inspect the evidence and resolve any
review before acknowledging it. The v0.3.12 agent refuses to open a
queue containing this state. If that happens, reinstall v0.3.13 with
the same queue and settle the work there before trying again. Never
edit the rows, substitute an older queue or resubmit a claimed job.

On v0.3.12 a finished upload copy appears as **Other** under staging
only. Its absence from the production count does not indicate a missing
job. Keep the current queue intact. On v0.3.13 the signed source record
links that same job to both IDs even after staging has been purged.
This exception applies only to `stage-copy-uploads`. Never resubmit a
copy to repair a count.

## Upgrade order

**v0.3.8 to v0.3.9.** Perform the [read-only layout check](#queue-4-layout-check) before changing the host. Freeze producers and drain the queue, resolve reviews, disable management and pause dispatch. Protect the matching inventory, queue, configuration, key recovery material and programs off-host. Check the full backup separately. Start the matching v0.3.9 agent with a settled queue 4. It validates the layout and upgrades to queue 5 transactionally. Inventory stays at its existing version. Confirm paused state and job history before resuming.

**Returning with current history.** Follow the [offline return procedure](REHEARSAL-v0.3.9.md#e--export-the-current-queue). With management disabled, dispatch paused, the agent stopped and work settled, run `keelstead queue export --to=4 --output=NEW_DIRECTORY` using the v0.3.9 CLI as root. Use a new absolute path in a private root-owned 0700 directory. The command publishes a checked copy, action evidence and checksums. Browser sessions are discarded. Keep the evidence private. Install only the verified copy offline, together with the matching v0.3.8 binaries. An earlier queue snapshot would lose subsequent jobs. A later upgrade recovers retry bindings from authenticated terminal requests. Never submit the evidence file as work.

### Queue 4 layout check

Run as root against the current v0.3.8 queue before any swap. Schema number alone is insufficient.
This uses the same ordered fields and NUL separators as `inspect.LayoutHash`. Stop if it fails.
If SQLite is busy, let the writer finish before repeating. Never delete a sidecar or edit the layout.

```bash
python3 - <<'PY'
import hashlib, pathlib, sqlite3, stat
path = pathlib.Path("/var/lib/keelstead/queue.db")
info = path.lstat()
if not stat.S_ISREG(info.st_mode) or info.st_uid or info.st_nlink != 1 or stat.S_IMODE(info.st_mode) != 0o600:
    raise SystemExit("Stop and inspect queue ownership and mode")
for suffix in ("-journal", "-wal", "-shm"):
    sidecar = pathlib.Path(str(path) + suffix)
    if sidecar.exists() or sidecar.is_symlink():
        raise SystemExit("Stop and inspect queue sidecar")
db = sqlite3.connect(path.as_uri() + "?mode=ro", uri=True)
db.execute("PRAGMA query_only=ON")
db.execute("BEGIN")
if db.execute("PRAGMA user_version").fetchone() != (4,):
    raise SystemExit("Expected queue schema 4")
digest = hashlib.sha256()
for row in db.execute("""SELECT type,name,tbl_name,coalesce(sql,'') FROM sqlite_schema
                         WHERE name NOT GLOB 'sqlite_stat*' ORDER BY type,name"""):
    for value in row:
        digest.update(value.encode("utf-8") + bytes(1))
db.rollback()
db.close()
print("Queue 4 layout", digest.hexdigest())
if digest.hexdigest() != "baf9d7e016869359f04603e99b1ec0309c3c0d8a75727a7f8a0c7fc9fc481f7b":
    raise SystemExit("Stop before upgrade and review schema differences")
PY
```

Recheck after draining. Settle queued, waiting, running and incompatible jobs, unfinished or
payload-bearing requests, outstanding backup bindings, unacknowledged review and switched holds
and any dispatch block with the previous agent. Acknowledged history is allowed. Keep the complete
protected set until the return and re-upgrade are verified. Export retries in the same private
parent clean up interrupted v0.3.9-rc.2 staging directories for this host under the agent and
writer locks. Foreign, unrecognized and older unmarked directories are left alone.

### Earlier releases

For a downgrade from schema 25, [stop and remove all labelled worker and scheduler containers](BACKUP-RECOVERY.md#downgrading-from-schema-25) before starting the older binaries.

For dev.9 hosts, use the [candidate upgrade and rollback runbook](UPGRADE-v0.3.4.md). The local `queue.db` has its own schema version, 4 on v0.3.4 through v0.3.8. Startup upgrades earlier queues in place. Drain schema 2 or 3 first. A queued, waiting or running request on either version prevents upgrade. Schema 4 adds durable API backup attribution and cancellation on account generation changes. Schema 3 adds the operator, session digests, audit events and minute counters. The migration commits all four tables together. Version 2 permits one backup and one change. An older agent cannot open the upgraded file. Save the drained queue and its matching binaries before upgrading. If startup reports a newer queue schema, keep the queue intact and install a compatible agent and CLI. Do not clear the version marker or recreate the file. Inventory schema 25 and socket protocol 1 are separate compatibility checks.

1. Disable management with the matching CLI if installed. On Step B or later export the audit to private storage. Stop new submissions and coordinate CI, scheduled backups and direct operators. Drain the queue or cancel waiting requests. Resolve reviews first.
2. Run `keelstead agent pause` and check `keelstead agent status` for `Paused` true, `Active` null and `Queued` and `Incompatible` zero, no outstanding holds and no host block. Stop the unit and wait for it to exit.
3. Verify a compatible full backup. Keep a separate private, encrypted local rollback copy of the stopped, drained `queue.db` alongside the matching inventory, configuration and binaries. Host restore excludes the queue. Never copy pending requests onto a replacement host.
4. Replace both binaries and the unit together. If the optional management probe is installed, disable it first and update its matching binary and units using the [probe guide](INSTALLATION.md#optional-management-probe). Reload systemd, start the service and compare `keelstead version`, `keelstead-agent version` and `keelstead agent status`. The two programs must agree on the socket protocol. Protocol 1 allows status, list, inspection, pause and cancellation across builds. Submission, acknowledgement and resume require matching builds. Use the previous matching pair to drain a pre-protocol installation.
5. Inspect job history and host health. Resume dispatch explicitly and restore the normal submission schedule.

**Rollback before new work.** Disable the API, export audit, drain and pause the queue, then stop the agent, API and password units. Restore the complete matching schema 2 or 3 set saved in step 3, including prior units, Caddy configuration, application inventory, settings and binaries. Keep the password units when returning to dev.4. When returning to v0.3.3-dev.9 remove the password units and the optional management units and their dedicated runtime paths. Confirm ownership and dependencies before removing a dedicated account. Reload systemd and verify pause state, history, site health and agent version before resuming. Never replay an older queue against newer work. If anything changed since the snapshot, reconcile that state first.

### Queue 8 on v0.8.1

Queue 8 holds the [accounts of a team](SECURITY.md#accounts-and-roles) and the [alerts](#alerts) that were sent or still wait. The first start of the new agent moves the queue from 7 or 6 to 8. It does not wait for an inventory upgrade.

- **One-way.** v0.7.1 and older refuse queue 8 and leave the file as it is. Returning needs the complete set from before the upgrade: programs, inventory, queue and settings.
- The present account keeps its password, two-factor login, history, sessions and waiting jobs. It becomes the first administrator. Its name and email are empty until it has some.
- Jobs are not lost, and a pause is not needed. As after every upgrade, a job that waited for another version of Keelstead does not start by itself.
- All of it is one transaction. A kill leaves the old or the new layout complete.
- If the agent finds an unknown layout, it changes nothing, writes the reason to its log and does not start. The sites stay online.
- `keelstead queue export --to=5` refuses queue 8.
- Each job and release shows who started it. A job from the terminal shows *Terminal*. The name stays after the account is removed.
- If an account is changed, disabled or removed, its waiting jobs are cancelled. A running job finishes.

### Queue 7 on v0.4.3

Queue 7 adds one table for [two-factor login](SECURITY.md#two-factor-login). The agent moves the queue from 6 to 7 only when the inventory is at [schema 31](CLI.md#inventory-schema-31). Until then it stays at 6, and v0.4.2 can be installed again.

- **One-way, like the inventory.** v0.4.2 refuses queue 7 and leaves the file as it is. It cannot open inventory 31 either. Returning needs the complete set from before the upgrade: programs, inventory, queue and settings.
- The move changes no job, session or password, and needs no pause. A kill leaves 6 or 7 complete.
- If the agent finds an unknown layout, it stays at 6 and writes the reason to its log. Everything but two-factor login works. The inventory upgrade to 31 checks the layout first and refuses.
- `keelstead queue export --to=5` refuses queue 7. No release with queue 5 can open inventory 31.

### Queue 6 on v0.3.10

Follow the [queue 5 layout check](REHEARSAL-v0.3.10.md#a--read-only-baseline) before any swap.
Upgrade from v0.3.9 with producers frozen, all requests settled, reviews acknowledged,
dispatch paused, management disabled and an offline recovery set. Stop the old agent.
Starting the matching new agent upgrades queue 5 transactionally and expires sessions.
Inventory stays at 27. Compare all jobs and audit history before resuming.

For an approved temporary return, repeat those precautions and use the v0.3.10 CLI
offline with `keelstead queue export --to=5 --output=NEW_DIRECTORY`. Protect the copy
and evidence as root-only. Install the checked copy with v0.3.9, keeping management off.
v0.3.9 recognizes dashboard `discard` as **discard**. Unfamiliar finished actions
appear as **Other**. Their signed records stay in the requests table.
While those records exist, purge, export to queue 4 and an inventory upgrade requiring
the queue check will refuse. Retired and recovery status reads and CLI backups still work.
Re-upgrade the current queue to recover the action bindings. Never substitute a stale
queue or feed the evidence file to the agent. See the [return matrix](milestones/v0.3.10-plan.md#what-v039-can-do-during-the-return).
