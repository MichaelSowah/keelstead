# v0.3.9 VPS rehearsal

[All seven gates passed on 20 December 2026](milestones/v0.3.9.md#vps-rehearsal).
The steps below include the corrections from that run. One reviewer operates the host and monitor
after separate operator approval for each gate, including the first read. The operator handles passphrases, browser
login and typed confirmations. The author stays off the host. Use UTC throughout. Stop at the first
unexpected result. No reboot, emergency fault injection, external deployment or waiver.

Before transfer require independent review of [both contracts and package identity](milestones/v0.3.9.md),
native AMD64 lab acceptance, final operator scans, published matching source and separate permission.
Keep the approved v0.3.8 package from `5d72bdd` available. The [private restore drill](PRIVATE-RESTORES-v0.3.7.md#results)
has passed. Use the existing test host only with six new operator-approved synthetic names.
Never target either hello site or any earlier retirement.

## A · Read-only baseline

Follow the [read-only host and SQLite checks](REHEARSAL-v0.3.7.md#a--read-only-baseline) up to
the monitor step. Compare with [v0.3.8 attempt 2](milestones/v0.3.8.md#vps-rehearsal-attempt-2).
Require the three v0.3.8 programs, AMD64, inventory 27, queue 4, clean doctor, dispatch running,
management off and 9443 closed. Record operator state, complete job fingerprint, audit high-water mark,
holds, services, free space, Caddyfile hash, site and container identities and timer states. The CLI
job list alone shows only the latest 50. Record timer enablement and activity separately, even if empty.

```bash
systemctl list-unit-files --type=timer --no-legend --no-pager |
  awk '$1 ~ /^keelstead-backup-.*\.timer$/{print $1,$2}' | sort
systemctl list-units --type=timer --all --no-legend --no-pager |
  awk '$1 ~ /^keelstead-backup-.*\.timer$/{print $1,$3,$4}' | sort
```

**Before Gate B**, run the [read-only queue 4 layout check](JOBS.md#queue-4-layout-check)
as root. Require schema 4 and exactly
`baf9d7e016869359f04603e99b1ec0309c3c0d8a75727a7f8a0c7fc9fc481f7b`.
Stop on a mismatch, even with valid integrity and foreign keys. Preserve the old queue and programs.
Report the schema differences privately before considering any compatibility change.

## B · Monitor, freeze and protect

Create new private 0700 evidence directories `/root/ks039` and `~/ks039-review`. Stop if either
exists. Keep previous evidence intact. Adapt the [Mac monitor](REHEARSAL-v0.3.6.md#2-mac--reviewer-starts-the-external-monitor)
to the new directory and only `hello.keelstead.dev` (public r6). Monitor `hello.keelstead.test`
(local r10) on the host with the local CA on 8443. Keep both running through Gate G.

Verify both candidate packages locally using [the recorded hashes](milestones/v0.3.9.md#rehearsed-candidate-rc2),
transfer only AMD64 and check the same archive digest, REVISION, dashboard and extracted SHA256SUMS
on the host. Verify the saved v0.3.8 files separately. Stop on any unit or configuration drift.

Follow [the recovery checklist](REHEARSAL-TEMPLATE.md#b--freeze-writes-and-prepare-recovery).
Freeze direct, CI and scheduled producers. Stop only previously active backup timers. Drain jobs and
captures, clear incompatible jobs, resolve and acknowledge holds and clear dispatch blocks
before pausing dispatch. Repeat the Gate A layout check while frozen. Pausing alone still allows submissions. Take and verify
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

## C · Upgrade to queue 5

Use the [program replacement sequence](UPGRADE-v0.3.6.md#3-install-v036-while-keeping-schema-25)
with the approved candidate only. Leave the identical units in place. Compare installed bytes
before starting the agent and password socket. Expect all three versions `v0.3.9-rc.2`,
dashboard hash as recorded, paused dispatch, **queue 5** after agent startup and **inventory 27**
throughout. No inventory upgrade command. Verify all prior jobs, acknowledgements, audit continuity,
original routes, containers and health before resuming dispatch. Timers and outside submissions
stay frozen until Gate G.

## D · Operator actions through the tunnel

Enable management with the matching CLI. Check 9443 is loopback only. Use the existing SSH tunnel,
a dedicated Firefox profile with profile-local CA trust and manual sign-in. Keep credentials,
cookies and tokens out of evidence. Verify Jobs totals, filters and pagination against the queue.

1. Register one new local `.test` name each for static, PHP, Go, Node.js, Docker and reverse proxy.
   Check the preview, cancel once and verify no job. Confirm one at a time and wait for completion.
   Five registrations are allowed per rolling 900 seconds. Allow the oldest to age out before
   confirming the sixth. Do not automate retries. Reauthenticate manually if needed.
2. Match each job, audit event and environment ID. Expect six new production records at revision
   zero with **Not deployed yet**, no route, database, process or image authorization.
3. On the **new static name alone**, use [private static deployment](CLI.md) and local activation.
   Create two separate private source directories with distinct marker text in `index.html`.
   Set `SITE` to the approved synthetic static name, `DIR` to the first directory and `REV` to 0.
   Run separately, setting `CANDIDATE` from each new deployment before activation.

```bash
keelstead site deploy "$SITE" --dir="$DIR" --private --expected-revision="$REV"
```

```bash
keelstead site activate "$SITE" --candidate="$CANDIDATE" --local --expected-revision="$REV"
keelstead site status "$SITE"
curl -fsS --cacert /var/lib/caddy/.local/share/caddy/pki/authorities/local/root.crt \
  --resolve "$SITE:8443:127.0.0.1" "https://$SITE:8443/"
```

4. Check r1 and its marker. Repeat with the second directory and `REV=1`. Expect r2 and its marker.
   Preview rollback to the first digest. Cancel once and check no submission. Preview again and
   type the exact name. Require one successful rollback job, committed r3 and the first marker on
   the same local URL. A switched result requires review, never a second rollback.
5. Expect six registrations and one rollback, plus four direct CLI operations (two deploys
   and two activations). Only dashboard actions add queue jobs. Count the rollback's two
   journal rows as one request. Match each successful action to its binding and accepted audit
   event. Stop on any discrepancy. Document and obtain approval for any deviation before continuing.
6. In the private host evidence directory, record the reconciled dashboard job IDs in
   `gate-d-actions.txt`, one distinct ID per line, no header. Its line count is the expected
   total for Gates E and G. Exclude cancellations, refusals and direct CLI commands. Keep the
   approved synthetic environment IDs separately for cleanup. Confirm no new processes.
   Check both monitors and original sites. Sign out, drain and disable management. Verify 9443
   closed and the management socket and service inactive.

## E · Export the current queue

Freeze, settle, pause and repeat Gate B's full backup and verified offline recovery set at schema 5.
Keep the agent and all activation paths stopped. Check the private runtime directory exists,
the queue has no SQLite sidecars and no competing writer is present. Run each block in a root
Bash shell with error checking. Use the installed **v0.3.9** CLI.

```bash
set -euo pipefail
umask 077
cd /root/ks039
test ! -e return4
sha256sum /var/lib/keelstead/queue.db >settled5.sha256
keelstead queue export --to=4 --output=/root/ks039/return4
sha256sum -c settled5.sha256
(cd return4 && sha256sum --strict -c SHA256SUMS)
stat -c '%U %a %n' return4 return4/*
```

Expect unchanged source, root 0700 directory and root 0600 files. Check the manifest's server and
inventory IDs against the baseline. Validate the copy independently before approval to install.

```bash
cd /root/ks039
python3 - <<'PY'
from pathlib import Path
import json
import sqlite3
def read(path, version):
    for suffix in ('-journal', '-wal', '-shm'):
        if Path(path+suffix).exists():
            raise SystemExit('unexpected SQLite sidecar')
    db = sqlite3.connect(Path(path).resolve().as_uri()+'?mode=ro', uri=True)
    db.execute('PRAGMA query_only=ON')
    db.execute('BEGIN')
    if (db.execute('PRAGMA user_version').fetchone()[0] != version or
        db.execute('PRAGMA integrity_check').fetchall() != [('ok',)] or
        db.execute('PRAGMA foreign_key_check').fetchone()):
        raise SystemExit('invalid queue')
    return db
a = read('/var/lib/keelstead/queue.db', 5)
b = read('return4/queue.db', 4)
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
with open('return4/api_actions.jsonl','rb') as f:
    exported = sorted(json.loads(line)['Job'] for line in f)
if live != expected or exported != expected:
    raise SystemExit(f'expected {len(expected)} Gate D actions, check IDs in queue and export')
print(f'queue history matches, sessions empty, {len(expected)} actions preserved as evidence')
PY
```

Verify the export off-host with the schema 5 set. Keep action evidence private. Never load JSONL
into the queue or run any of its contents.

## F · Return with current history

Require explicit approval to replace the stopped queue. Reconfirm no active units, producers,
writers or sidecars. Recheck the Gate E digests. Stage on the live filesystem and replace atomically.

```bash
set -euo pipefail
cd /root/ks039
(cd return4 && sha256sum --strict -c SHA256SUMS)
q=/var/lib/keelstead/queue.db
for suffix in -journal -wal -shm; do test ! -e "$q$suffix"; done
tmp=$(mktemp /var/lib/keelstead/.return4.XXXXXXXX)
install -o root -g root -m 0600 return4/queue.db "$tmp"
cmp "$tmp" return4/queue.db
sha256sum -c settled5.sha256
mv -T "$tmp" "$q"
sync -f "$q"
cmp "$q" return4/queue.db
```

Keep everything stopped until all three verified v0.3.8 programs are installed. Start paused,
management off. Repeat Gate A checks against the settled Gate E job set. Unknown terminal operations
may display as **other**. Resume only after comparison. Submit [one fresh queued host backup](JOBS.md#submit-and-inspect)
with a new UUID. Verify the archive. Require exactly one extra success and no old request changes.

## G · Reinstall and close

Repeat Gates B and C against this latest state, keeping the monitors running. Require the new backup
job and all prior outcomes, queue 5, inventory 27 and all Gate D action bindings reconstructed
from retained jobs. Compare the rows by job with the protected schema 5 copy. No replay.
Resume dispatch. Keep management disabled.

After separate approval, [retire only the synthetic environments recorded in Gate D](CLI.md).
Verify a fresh complete backup with coverage for those exact targets. Review each [purge preview](CLI.md#inspect-retired-environments)
and confirm individually. Stop if any target is linked, blocked, needs a waiver or was present at
baseline. Verify history remains, all original identities and routes match and no test route survives.
Verify a final full backup. Restore only the original active timers, preserve enablement, unfreeze
producers and confirm doctor, service health and both monitors. Stop monitoring. Record UTC times,
interruptions, all job deltas, archive IDs and evidence locations. Retain all recovery sets.

## Stop and recovery rules

On outage, inconsistent state, failed export or unexpected work, freeze producers and keep the
evidence. Inspect the actual schema before starting anything. Use v0.3.9 for schema 5. For a
verified schema 4 return use v0.3.8. Before new work, a verified matching offline set can be
restored with operator approval. After new work, preserve current history and prefer forward repair.
Never install the original queue alone, edit schema markers, bypass binding failures, automatically
retry a switch or publish a partial export. Keep management off until discrepancies are resolved.
