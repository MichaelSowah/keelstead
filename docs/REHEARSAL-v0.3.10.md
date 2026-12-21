# v0.3.10 VPS rehearsal

**For review only.** One reviewer runs the checks and monitors. Obtain separate operator
approval before **each** gate, including the first read, and before any public test route.
The operator handles passphrases, sign-in and typed confirmations. The author stays off the
host. Use UTC. Stop at the first discrepancy. No reboot, load tests, fault injection,
waivers or unrelated cleanup. Keep management behind the SSH tunnel.

Before transfer require independent acceptance of the [source disclosure](milestones/v0.3.10-reads.md#source-disclosure-review),
[actions](milestones/v0.3.10-actions.md), queue compatibility, native AMD64 lab, final
dependency checks, reproducible [package identity](milestones/v0.3.10.md#package-identity)
and publication of the exact source. Verify the [released v0.3.9 package](milestones/v0.3.9.md#package-identity)
separately for the return. Use only new synthetic sites, a reviewed public test image
repository with immutable digests, a dedicated HTTPS upstream and a disposable loopback
responder containing only a fixed test marker. Never publish a pre-existing service.
Confirm DNS, firewall, available memory, disk, and the approved test names and destinations
before the session. No public test hostname or no consent means stop before public exposure.

## A · Read-only baseline

Follow the [read-only checks](REHEARSAL-v0.3.7.md#a--read-only-baseline) up to the monitor.
Compare against [the last recorded state](milestones/v0.3.9.md#vps-rehearsal). Verify AMD64,
the installed v0.3.9 build (last observed rc.2), all programs and units, healthy services,
inventory 27, queue 5, dispatch running, no unresolved work, management off and 9443 closed.
Reconcile any drift with the operator before continuing. Record free space, inventory identity,
every request ID and outcome, action job IDs, operator state, audit high-water mark, both
hello site revisions and containers, Caddyfile hash, and timer enablement and activity.
The CLI lists only recent jobs. Keep complete evidence private.

```bash
systemctl list-unit-files --type=timer --no-legend --no-pager |
  awk '$1 ~ /^keelstead-backup-.*\.timer$/{print $1,$2}' | sort
systemctl list-units --type=timer --all --no-legend --no-pager |
  awk '$1 ~ /^keelstead-backup-.*\.timer$/{print $1,$3,$4}' | sort
```

Run this as root before changing the host and again while frozen. Expect queue 5 with
the exact layout below. Stop on a mismatch or sidecar. Never repair it by hand.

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
if db.execute("PRAGMA user_version").fetchone() != (5,):
    raise SystemExit("Expected queue schema 5")
digest = hashlib.sha256()
for row in db.execute("""SELECT type,name,tbl_name,coalesce(sql,'') FROM sqlite_schema
                         WHERE name NOT GLOB 'sqlite_stat*' ORDER BY type,name"""):
    for value in row:
        digest.update(value.encode("utf-8") + bytes(1))
db.rollback()
db.close()
print("Queue 5 layout", digest.hexdigest())
if digest.hexdigest() != "b0c237221fc74e3beab09a9c4e8c6ad81af3a9b2afabe25d19e11258298f5307":
    raise SystemExit("Stop before upgrade and review schema differences")
PY
```

## B · Monitor, freeze and protect

Create new private 0700 evidence directories `/root/ks0310` and `~/ks0310-review`. Stop if either
exists. Keep previous evidence intact. Adapt the [Mac monitor](REHEARSAL-v0.3.6.md#2-mac--reviewer-starts-the-external-monitor)
to the new directory and only `hello.keelstead.dev` (public r6). Monitor `hello.keelstead.test`
(local r10) on the host with the local CA on 8443. Keep both monitors running through Gate G, including the temporary return.

Verify both candidate packages locally using [the recorded hashes](milestones/v0.3.10.md#rehearsed-candidate-rc3),
transfer only AMD64 and check the same archive digest, REVISION, dashboard and extracted SHA256SUMS
on the host. Verify the saved installed files and released v0.3.9 files separately. Stop on any unit or configuration drift.

Follow [the recovery checklist](REHEARSAL-TEMPLATE.md#b--freeze-writes-and-prepare-recovery).
Freeze direct, CI and scheduled producers. Stop only previously active backup timers. Drain jobs and
captures, clear incompatible jobs, resolve and acknowledge holds and clear dispatch blocks
before pausing dispatch. While frozen check the current layout. For queue 5 repeat Gate A. For queue 6
use the same read with version 6 and require layout
`bd5520f3b4c6f24c3cd1d48d6656207ceb32e420a076823926c05661eeaa18a8`.
Pausing alone still allows submissions. Take and verify
a full backup and protect a matching recovery set including the queue, inventory, audit, binaries,
units, settings and key recovery material. Host archives exclude the queue. Take offline copies with
the password socket, helpers, management and agent stopped. Require off-host verification by the
operator. Repeat these protections at each subsequent binary swap. Rerun the database checks at
each gate. Expect new backup receipts and coverage where applicable.

For each offline copy, point `OFFLINE_SET` at the new private directory with its
`units/` subdirectory. Copy the two API configuration files separately before hashing
the set. Restore each to its original path if recovery is needed.

```bash
set -euo pipefail
units="${OFFLINE_SET:?set the new offline directory}/units"
test -d "$units"
test ! -e "$units/keelstead-api.sysusers"
test ! -e "$units/keelstead-api.tmpfiles"
cp -a /etc/sysusers.d/keelstead-api.conf "$units/keelstead-api.sysusers"
cp -a /etc/tmpfiles.d/keelstead-api.conf "$units/keelstead-api.tmpfiles"
```

## C · Upgrade to queue 6

Use the [program replacement sequence](UPGRADE-v0.3.6.md#3-install-v036-while-keeping-schema-25)
for the verified v0.3.10-rc.3 binaries only. Check unchanged units and configuration.
Compare the installed bytes before starting the password socket and agent. Expect paused
dispatch, management still off, queue 6 and inventory 27. Check integrity and foreign keys.
Compare requests, audit, backup bindings and action rows by ID to the protected copy.
Save the complete pre-D set of `api_actions.job` IDs in the private evidence directory
as `baseline-actions.txt`, one UUID per line. Keep the file even if it is empty.
Sessions must be empty. Check all versions, dashboard digest, both routes and containers,
Caddyfile and doctor before resuming dispatch. Keep other producers frozen.

## D · Deploy and operate through the tunnel

Use the [browser procedure](REHEARSAL-v0.3.9.md#d--operator-actions-through-the-tunnel)
only for enabling loopback management, connecting and manual operator login.
Check that the source link resolves to the reviewed commit. Compare the existing history
and filters with Gate A. Use only fresh synthetic hostnames approved at this gate.
Keep a private ledger of domain, environment ID, starting revision, reviewed target, request
ID, terminal state, resulting revision and marker for each step. Do not record credentials,
cookies, authorization material or raw request bodies. Wait for completion and inspect
Activity and Overview before each next action. Compare direct CLI, restricted CI and
dashboard history and keep their counts separate.

1. Register a container site on a fresh local `.test` domain, with no database. Check the
   prominently displayed name and **Open Overview**. Cancel a review and verify no job.
   Review the exact repository. Mistype each confirmation separately. Check that the
   corresponding field explains the mismatch and approval is disabled. Confirm by retyping both names and
   entering the password. Check that nothing has launched. Reopen Approved sources to
   verify the binding. Check that a different name shows the warning without submitting.
2. **Deploy privately** by digest. Use two approved digests from one repository with
   the first already present locally. For the second digest compare the candidate’s per-job
   `local_images.image_id` with unfiltered `docker image inspect REPO@DIGEST` and
   the `Image` field from `docker container inspect`. Never use a platform filter for this comparison.
   Confirm the existing containers are unchanged. Check candidate ID, health and digest
   with no live revision. Discard just that candidate. Launch again and activate locally with the typed
   domain. Verify r1 over local HTTPS. Compare server and site histories. Prepare a second
   revision, check the old marker before activating and the new marker afterwards. Check
   rollback to the first release. If using restricted CI for the second revision, use a
   disposable grant scoped solely to this synthetic environment and remove it afterwards.
3. Change memory within the agreed budget. Confirm a pending limit and unchanged live
   container. Restart and check the same digest, new container and revision, actual
   memory and marker. Stop and check 503 for this site alone. Start and verify the same
   deployment and revision. Check both original sites throughout.
4. Register a synthetic static site for CLI private preparation and dashboard activation.
   Inspect the candidate and committed digest. Confirm that container controls are absent.
5. On a fresh proxy with the approved public test hostname, approve an operator-controlled HTTPS origin with a fresh password.
   Check the exact pin and no route change. Launch privately and activate. Verify the
   marker. For a local-only case use a separate `.test` proxy and a dedicated loopback
   responder on an unused port in 10000–19999. Verify no public route.
6. **Separate approval required.** On the disposable public proxy hostname only, verify
   the local responder's ownership, content, address and port again. Approve it with fresh
   verification. Launch privately. Check **Publish local service**, exact domain, port,
   visibility, warning and unchecked acknowledgement. Cancel once and check no switch.
   Reopen, acknowledge, type the domain and re-enter the password to publish. Verify the
   external test marker. Replace with the approved HTTPS target. Preview rollback to
   loopback and require the same guarded confirmation before proceeding. Verify exactly one
   switch. Return to HTTPS with an explicitly reviewed change before stopping the responder.
   Never interrupt a running public test by stopping its upstream first.
7. Reconcile every accepted action against its binding, acceptance audit, terminal event
   and resulting inventory evidence. Check password and publication audit records without
   raw destinations. Record **only** this gate's new dashboard action job IDs, one UUID
   per line, in `gate-d-actions.txt`. Leave the Gate C baseline file untouched.
   No headings. Do not use a fixed
   count. Explain every additional job. Sign out, disable management and confirm port
   closure. Keep the SSH tunnel closed during the return.

## E · Export the current queue

Freeze, settle, pause and repeat Gate B's full backup and verified offline recovery set at schema 6.
Keep the agent and all activation paths stopped. Check the private runtime directory exists,
the queue has no SQLite sidecars and no competing writer is present. Run each block in a root
Bash shell with error checking. Use the installed **v0.3.10** CLI.

```bash
set -euo pipefail
umask 077
cd /root/ks0310
test ! -e return5
sha256sum /var/lib/keelstead/queue.db >settled6.sha256
keelstead queue export --to=5 --output=/root/ks0310/return5
sha256sum -c settled6.sha256
(cd return5 && sha256sum --strict -c SHA256SUMS)
stat -c '%U %a %n' return5 return5/*
```

Expect unchanged source, root 0700 directory and root 0600 files. Check the manifest's server and
inventory IDs against the baseline. Validate the copy independently before approval to install.

```bash
set -euo pipefail
cd /root/ks0310
python3 - <<'PY'
from pathlib import Path
import json
import sqlite3
def read(path, version):
    for suffix in ('-journal', '-wal', '-shm'):
        if Path(path+suffix).exists() or Path(path+suffix).is_symlink():
            raise SystemExit('unexpected SQLite sidecar')
    db = sqlite3.connect(Path(path).resolve().as_uri()+'?mode=ro', uri=True)
    db.execute('PRAGMA query_only=ON')
    db.execute('BEGIN')
    if (db.execute('PRAGMA user_version').fetchone()[0] != version or
        db.execute('PRAGMA integrity_check').fetchall() != [('ok',)] or
        db.execute('PRAGMA foreign_key_check').fetchone()):
        raise SystemExit('invalid queue')
    return db
a = read('/var/lib/keelstead/queue.db', 6)
b = read('return5/queue.db', 5)
for table in ('control','operator','requests','acknowledgements','api_backups',
              'dispatch_block','audit','denials','sqlite_sequence'):
    def rows(db):
        return sorted(db.execute('SELECT * FROM '+table), key=repr)
    if rows(a) != rows(b):
        raise SystemExit('mismatch in '+table)
if b.execute('SELECT count(*) FROM sessions').fetchone()[0]:
    raise SystemExit('session retained')
expected = sorted(Path('gate-d-actions.txt').read_text().splitlines())
if not expected or not expected[0] or len(expected) != len(set(expected)):
    raise SystemExit('empty or duplicate Gate D action IDs')
live = sorted(row[0] for row in a.execute('SELECT job FROM api_actions'))
with open('return5/api_actions.jsonl','rb') as f:
    exported = sorted(json.loads(line)['Job'] for line in f)
before = Path('baseline-actions.txt').read_text().splitlines()
combined = sorted(before + expected)
compatible = sorted(a.execute("SELECT * FROM api_actions WHERE operation IN ('register','rollback')"), key=repr)
if sorted(b.execute('SELECT * FROM api_actions'), key=repr) != compatible:
    raise SystemExit('incorrect queue 5 action subset')
if live != combined or exported != combined:
    raise SystemExit(f'expected {len(expected)} Gate D actions, check IDs in queue and export')
print(f'queue history matches, sessions empty, {len(expected)} actions preserved as evidence')
PY
```

Verify the export off-host with the schema 6 set. Keep action evidence private. Never load JSONL
into the queue or run any of its contents.

## F · Return with current history

Require explicit approval to replace the stopped queue. Reconfirm no active units, producers,
writers or sidecars. Recheck the Gate E digests. Stage on the live filesystem and replace atomically.

```bash
set -euo pipefail
cd /root/ks0310
(cd return5 && sha256sum --strict -c SHA256SUMS)
q=/var/lib/keelstead/queue.db
for suffix in -journal -wal -shm; do test ! -e "$q$suffix"; done
tmp=$(mktemp /var/lib/keelstead/.return5.XXXXXXXX)
install -o root -g root -m 0600 return5/queue.db "$tmp"
cmp "$tmp" return5/queue.db
sha256sum -c settled6.sha256
mv -T "$tmp" "$q"
sync -f "$q"
cmp "$q" return5/queue.db
```

Keep the agent, management and password units stopped until all three verified v0.3.9 programs are installed. Start paused,
management off. Repeat Gate A checks against the settled Gate E job set. Expect dashboard **discard** to keep its name.
Unknown terminal operations may display as **other**. Resume only after comparison. Submit [one fresh queued host backup](JOBS.md#submit-and-inspect)
with a new UUID. Verify the archive. Require exactly one extra success and no old request changes.

Do not perform purge, further downgrade, inventory migration or recovery on the returned
host. See the [temporary restrictions](milestones/v0.3.10-plan.md#what-v039-can-do-during-the-return).
Check the retired list and recovery status without making changes. Freeze and pause again.
Before reinstalling, protect the current state including the additional backup job. Verify
the full backup and return set off-host. Do not reuse the copy from Gate E.

## G · Reinstall and close

Repeat the freeze, backup and upgrade checks from Gates B and C against this latest
state. Keep the monitors running, preserve the original baseline and use fresh evidence
paths for each checkpoint. Require the new backup
job and all prior outcomes, queue 6, inventory 27 and all Gate D action bindings reconstructed
from retained jobs. Compare the rows by job with the protected schema 6 copy. No replay.
Resume dispatch. Keep management disabled.

After separate approval, [retire only the synthetic environments recorded in Gate D](CLI.md).
Verify a fresh complete backup with coverage for those exact targets. Review each [purge preview](CLI.md#inspect-retired-environments)
and confirm individually. Stop if any target is linked, blocked, needs a waiver or was present at
baseline. Verify history remains, all original identities and routes match and no test route survives.
Verify a final full backup. Restore only the original active timers, preserve enablement, unfreeze
producers and confirm doctor, service health and both monitors. Stop monitoring. Record UTC times,
interruptions, all job deltas, archive IDs and evidence locations. Retain all recovery sets.

## Stop and recovery rules

The rc.2 rehearsal stopped at Gate D after a failed private launch. Preserve the job,
the registration, the approval and the original recovery sets. Do not assume the host
is still on queue 5 or repeat the queue migration. Before any continuation, obtain
approval for the reviewed candidate and re-establish the baseline, monitoring and
recovery point for the actual installed state. Confirm the old request failed with
no open candidate and no live revision. Reusing its key returns the failed job. Only
after those checks and fresh approval, review the same digest and submit a new request.

On outage, inconsistent state, failed export or unexpected work, freeze producers and keep the
evidence. Inspect the actual schema before starting anything. Use v0.3.10 for schema 6. For a
verified schema 5 return use v0.3.9. Before new work, a verified matching offline set can be
restored with operator approval. After new work, preserve current history and prefer forward repair.
Never install the original queue alone, edit schema markers, bypass binding failures, automatically
retry a switch or publish a partial export. Keep management off until discrepancies are resolved.
