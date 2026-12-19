# v0.3.7 VPS rehearsal

**Passed on 19 December 2026 with a [private restore exception](milestones/v0.3.7.md#vps-rehearsal).** The procedure below incorporates lessons from that run. Use the [rehearsal template](REHEARSAL-TEMPLATE.md) for the next version. The exception applies only to the recorded rehearsal.

This runbook grants no access. The reviewer and operator must approve each gate separately, starting with the first read. The operator alone handles recovery identities and interactive confirmations. Use the [offline reboot lab](milestones/v0.3.7.md#release-acceptance-lab) first. Require a [reviewed release package and successful lab restore](milestones/v0.3.7.md#packaged-release-and-private-restores) and a verified matching recovery set before the VPS change. Never run lab automation on the VPS.

Scope is one upgrade from **v0.3.6, inventory 26, queue 4** to **v0.3.7, inventory 27, queue 4**, followed by a separately approved test of one newly created, database-free static identity. Keep management disabled. No existing retirement is a removal candidate. No waiver, forced interruption, reboot, pruning, manual journal repair, provider change or cleanup of the replacement is part of this rehearsal. Stop at the first mismatch. Keep access to the provider console.

## A · Read-only baseline

Compare the [last recorded state](milestones/v0.3.6.md#vps-upgrade-complete) with the live host. Record UTC time, host and server identity, architecture, free space and installed binary and unit hashes. Expect Ubuntu 24.04 AMD64, the three v0.3.6 binaries, agent running, password socket active, API socket and service inactive, port 9443 closed, no active or enabled backup timers and no outstanding work. Confirm dispatch state and existing operator state. Explain any drift before proceeding.

```bash
date -u
dpkg --print-architecture
df -h /root /var/lib/keelstead /var/lib/keelstead/backups /run /srv
for b in keelstead keelstead-agent keelstead-api; do "$b" version; done
systemctl is-active docker caddy postgresql@16-main keelstead-agent keelstead-password.socket
systemctl show keelstead-api.socket keelstead-api.service -p ActiveState
ss -H -ltn 'sport = :9443'
systemctl list-timers --all --no-pager 'keelstead-backup-*'
systemctl list-unit-files --no-pager 'keelstead-backup-*'
keelstead doctor
keelstead agent status
keelstead site list
sha256sum /etc/caddy/Caddyfile
docker ps --no-trunc --format '{{.Names}} {{.ID}} {{.State}}' | sort
```

Check both schemas, integrity, foreign keys, job IDs and outcomes with the read-only checks below. Rerun after each gate. Compare the full job fingerprint with the baseline while submissions are frozen. Stop on sidecars, failed reads or unexplained differences.

```bash
python3 - <<'PY'
import hashlib, pathlib, sqlite3
for name in ("keelstead", "queue"):
    path = pathlib.Path("/var/lib/keelstead") / (name + ".db")
    for ext in ("-journal", "-wal", "-shm"):
        if pathlib.Path(str(path) + ext).exists():
            raise SystemExit("Stop and investigate SQLite sidecar")
    with sqlite3.connect(path.as_uri()+"?mode=ro", uri=True) as db:
        db.execute("PRAGMA query_only=ON")
        db.execute("BEGIN")
        version = db.execute("PRAGMA user_version").fetchone()[0]
        print(name, "schema", version)
        if db.execute("PRAGMA integrity_check").fetchall() != [("ok",)] or db.execute("PRAGMA foreign_key_check").fetchone():
            raise SystemExit("Invalid " + name)
        if name == "queue":
            jobs = list(db.execute("SELECT id,state,started,finished FROM requests ORDER BY id"))
            print(len(jobs), "jobs", hashlib.sha256(repr(jobs).encode()).hexdigest())
        if name == "keelstead" and version == 27:
            layout = hashlib.sha256()
            for row in db.execute("""SELECT type,name,tbl_name,coalesce(sql,'') FROM sqlite_schema
                                     WHERE name NOT GLOB 'sqlite_stat*' ORDER BY type,name"""):
                for field in row:
                    layout.update(field.encode() + b"\0")
            print("layout", layout.hexdigest())
            for table, order in (("purge_intents", "id"), ("purge_resources", "operation_id,ordinal"),
                                 ("purge_completions", "operation_id"), ("purge_audit", "sequence")):
                rows = list(db.execute(f"SELECT * FROM {table} ORDER BY {order}"))
                print(table, len(rows), hashlib.sha256(repr(rows).encode()).hexdigest())
            for (archive,) in db.execute("SELECT DISTINCT archive_id FROM purge_coverage ORDER BY archive_id"):
                rows = list(db.execute("""SELECT * FROM purge_coverage WHERE archive_id=?
                                         ORDER BY inventory_id,environment_id""", (archive,)))
                print("purge_coverage", archive, len(rows), hashlib.sha256(repr(rows).encode()).hexdigest())
PY
```

Expect the original UUIDs, container IDs and responses for `hello.keelstead.dev` (public revision 6) and `hello.keelstead.test` (local revision 10). Start the [external HTTPS monitor](REHEARSAL-v0.3.6.md#2-mac--reviewer-starts-the-external-monitor) under a new private evidence directory after monitoring approval. Probe the local site on the host with the local CA throughout. Track HTTP status, expected body, revision, latency, failures and gaps. Never use insecure TLS. Stop changes if a probe fails.

The [E1 comparison](milestones/v0.3.7.md#independent-e1-acceptance--18-december-2026) is a separate read-only exercise while still at 26. Require its reviewed results before migration. No backup-bound check or confirmation for an existing retirement is in scope.

## B · Freeze and protect the baseline

1. Create new mode 0700 evidence directories on the host and encrypted workstation. Keep earlier recovery sets untouched. Verify the approved tag, release archive digest, contents, internal SHA256SUMS, architecture, versions, dashboard and units before installing. Stage the reviewed files separately. A development binary is ineligible.
2. Freeze CI, direct changes, submissions and scheduled producers. Record active and enabled states separately. Stop only the previously active backup timers. Drain all captures and jobs. Resolve holds before continuing. If dispatch was running, run `keelstead agent pause`. Verify the paused queue is idle. Pausing still allows submissions.
3. Save a verified full v0.3.6 backup and matching encrypted recovery set off-host. Include programs, units, configuration, protected key recovery material, consistent inventory and queue snapshots, Caddy configuration, schedules, operator state and audit. Follow [backup and recovery](BACKUP-RECOVERY.md). Preserve enough storage for all subsequent archives, snapshots and scratch work. Do not discard an earlier set to make space.

**Prepare both private restores before Gate E.** Match the source OS and architecture from A (Ubuntu 24.04 **amd64** for this VPS). Use a fresh, isolated, empty schema 1 guest for each archive. Confirm its own recovery export and verify registry access to every retained image digest needed by the active sites. Keep that access through verification. The restore preview checks the platform. Confirmation pulls the images.

Locate the **source host's encrypted key export** saved off-host with `keelstead recovery export` during [initialization](INSTALLATION.md#4-download-and-confirm-recovery). The operator must verify it decrypts with the matching identity. Confirmation clears the pending server download. Keep the source export separate from each guest's export. Stop before Gate E if the source export, identity, matching guests or registry access are unavailable.

**For every full capture**, run `keelstead backup create`, record its UUID, scope, time, size and ciphertext SHA-256, then run `keelstead backup verify "$ID"` for that exact UUID. Require a complete host archive. Reject a fallback, stale receipt, skipped member or warning. Transfer `/var/lib/keelstead/backups/$ID/archive.tar.age` to a unique protected workstation directory. On the workstation compare the file hash with the recorded value and verify the decrypted stream with the matching reviewed CLI. Keep the identity off-host.

```bash
set -o pipefail
shasum -a 256 "$COPY"
age --decrypt -i "$IDENTITY" "$COPY" | "$REVIEWED_CLI" backup verify "$ID" --stdin
```

At inventory 27, run A's database checks immediately before and after each full capture. Publishing a full archive writes `purge_coverage` rows for its captured retirements, changing the inventory file hash. Require the [schema 27 layout](milestones/v0.3.7-recovery.md#final-schema-27-layout), clean integrity and foreign keys, unchanged fingerprints for the other four purge tables and unchanged coverage for earlier archives. Match the new archive's rows to its verified captured entries. The snapshot inside the archive predates these rows. Use the ciphertext SHA-256 to verify the transferred file. Do not require equal raw inventory hashes across a capture.

With `set -o pipefail`, piping long output into `head` can send SIGPIPE to the producer and abort the script. Save the complete output for review. For a first-line display use `keelstead site retired | sed -n '1p'`, which drains the stream.

## C · Install first, then explicitly migrate

Use the reviewed package's verified release directory. Keep Docker, PostgreSQL and Caddy running. Follow the [previous service swap sequence](UPGRADE-v0.3.6.md#3-install-v036-while-keeping-schema-25) with the approved **v0.3.7** package only. Stop the password socket and agent, verify management and helper inactivity, install all three binaries and the matching five units (`keelstead-agent.service`, `keelstead-password.socket`, `keelstead-password@.service`, `keelstead-api.socket`, `keelstead-api.service`), compare installed bytes, reload systemd and restart only the previous services. Check all versions and the dashboard digest. Verify inventory **still 26**, queue **still 4**, paused dispatch, unchanged jobs, routes, containers and responses. Stop on any implicit migration.

Take another full backup using the newly installed CLI on schema 26. Verify it off-host and save a fresh matched control set. Require a current inventory fingerprint and matching server. Confirm five idle minutes with unchanged inventory, job fingerprint and service invocations. Any inventory write requires fresh capture and verification. After the operator approves this exact archive, set `PRE27` to its UUID. Run only the first command interactively. Check host, UUID, completion time and downgrade boundary before typing yes.

```bash
keelstead inventory upgrade --to=27 --backup="$PRE27"
```

Expect a single migration from 26 to 27. Repeat the checks in A. Run the following separately.

```bash
keelstead inventory upgrade --to=27
keelstead audit export --purge
keelstead site retired
keelstead doctor
```

Expect an already-current result without a prompt, one upgrade event, no pending purge, healthy original sites, queue 4 and unchanged job history. Save the list of prior retired UUIDs in the private evidence. Verify a new full schema 27 backup off-host. **Stop here until the reviewer accepts the upgrade.**

## D · Create the only eligible target

Obtain approval for a fresh, unused local `.test` hostname. Use a unique marker, a dedicated private parent and two separate source directories on the host. Confirm the name does not appear in active or retired inventory, DNS, Caddy or earlier evidence. Record the exact hostname in `SITE`. No PHP, database, uploads, workers, staging, scheduler or timer. Run each command separately and stop on error.

```bash
MARKER=$(cat /proc/sys/kernel/random/uuid)
SRC=$(mktemp -d /root/ks037-static.XXXXXXXX)
mkdir "$SRC/original" "$SRC/replacement"
printf 'retire-%s\n' "$MARKER" >"$SRC/original/index.html"
printf 'keep-%s\n' "$MARKER" >"$SRC/replacement/index.html"
keelstead site create "$SITE" --type=static
keelstead site deploy "$SITE" --dir="$SRC/original" --private --expected-revision=0
```

Set `CANDIDATE` to the printed candidate UUID. Activate on loopback only.

```bash
keelstead site activate "$SITE" --candidate="$CANDIDATE" --local --expected-revision=0
keelstead site status "$SITE"
curl -fsS --cacert /var/lib/caddy/.local/share/caddy/pki/authorities/local/root.crt \
  --resolve "$SITE:8443:127.0.0.1" "https://$SITE:8443/"
keelstead site delete "$SITE"
```

Record the original UUID as `TARGET`. Verify revision 1, the retire marker, static release digest and absence from the prior UUID list. Confirm only the printed retirement command after checking the preview. Run the read-only retirement query in E and record the returned job UUID before reusing the domain. Create the replacement with the same create, deploy, activate and probe sequence using `$SRC/replacement` and its **new** candidate. Do not repeat deletion. Require a distinct UUID, a distinct digest and the keep marker. Verify both original VPS sites and capture the new Caddyfile hash and replacement baseline.

## E · Authorize one permanent removal

Run `keelstead site purge "$TARGET" --check`. Require no blockers. Compare the original archived domain, application UUID, retirement job, retired UUID, replacement UUID, exact digest directory and retained history. Refuse any prior retirement, database, shared release, extra resource or unexpected dependency.

Cross-check the retirement job against the completed deletion record. After the sidecar and identity checks in A, run the following read-only query. Require exactly one row with that job and zero databases. Verify the replacement in `keelstead site status "$SITE"` separately.

```bash
python3 - "$TARGET" "$SITE" <<'PY'
import sqlite3, sys, uuid
target = str(uuid.UUID(sys.argv[1]))
with sqlite3.connect("file:/var/lib/keelstead/keelstead.db?mode=ro", uri=True) as db:
    db.execute("PRAGMA query_only=ON")
    rows = db.execute("""
      SELECT a.site_id, a.job_id, (SELECT count(*) FROM databases WHERE site_id=a.site_id)
      FROM archived_sites a JOIN sites s ON s.id=a.site_id
      JOIN jobs j ON j.id=a.job_id AND j.target=a.site_id
      WHERE a.site_id=? AND a.domain=? AND s.type='static'
      AND j.operation='site.delete' AND j.step='complete' AND j.finished_at IS NOT NULL""", (target, sys.argv[2])).fetchall()
    if len(rows) != 1 or rows[0][2] != 0:
        raise SystemExit("Stop. Expected one database-free retired static UUID")
    print(*rows[0])
PY
```

Take a new full schema 27 capture **after retirement and replacement**. Verify both copies as in B. Set `BEFORE` to this archive UUID. Require exactly one captured entry for the target and record its fingerprint and the coverage digest. [Run the private restore](BACKUP-RECOVERY.md#run-the-private-restore) on the matching guest prepared in B. Confirm both synthetic identities, the retired marker, the replacement and every survivor. Stop if the restore fails. Obtain separate approval for the exact server, target, replacement, archive and plan.

```bash
keelstead site purge "$TARGET" --check --backup="$BEFORE"
```

Match the terminal output against the verified workstation copy. Only the operator runs the fresh printed confirmation command in a private controlling terminal, types the archived domain and the verified ciphertext SHA-256. Keep tokens and prompts out of logs. Never authorize a waiver. A missing proof, insufficient time, refusal or changed plan stops the gate. No scripted retry.

## F · Prove preservation and close

Check status for the exact UUID and export the purge audit. Require one completed operation, the pinned archive ID in the events, no waiver, no pending steps, no target in active or retired inventory and no unexpected removal. Compare every prior retired UUID and the original sites, containers, jobs, timers, Caddyfile and replacement response against the pre-removal baseline. Only empty shared parent directories may remain for the target.

Verify another full archive off-host as in B and [restore it privately](BACKUP-RECOVERY.md#run-the-private-restore) on a second fresh matching guest with registry access. Require the target absent, every survivor intact, successful integrity and foreign key checks and preserved history. Verify the earlier archive still validates. Keep the replacement and evidence for review. Restore only previously running dispatch, producers and timers. Confirm management remains disabled and listener 9443 absent. Run doctor and final probes, summarize monitor failures and gaps, then stop the monitor. Record final versions, schemas, audit sequence, UTC times, recovery locations and any deviations privately.

## Stop and recovery rules

- Before migration, revert programs only after proving the inventory is still 26 and the original matched set is valid. An unknown commit outcome blocks rollback. After migration stay on a compatible build and repair forward. Never edit a schema version or overwrite newer state.
- If interrupted, freeze changes and preserve the holding tree, archive, logs and audit. Do not authorize another removal. Stop active producers and let writers settle. On v0.3.6 stop for review. The recovery command requires the reviewed v0.3.7 binary.
- For a persistent inventory or queue sidecar after a crash, obtain recovery approval and follow [SQLite recovery](CLI.md#recover-an-interrupted-sqlite-write). Run `keelstead inventory recover` as local root. Require successful reports for **both** databases. Never delete a sidecar or make an unrelated write. Stop on WAL, a missing queue, a failed check or a remaining sidecar. Retain the evidence even if one database succeeded.
- Repeat A's database checks and determine the committed version before any further action. Check the queue fingerprint, original sites and replacement. On 27 repeat `keelstead site purge "$TARGET" --status` and `keelstead audit export --purge` if the synthetic removal was interrupted. Confirm the operation UUID, archive, last checkpoint and held resources. Follow [interrupted removal](CLI.md#interrupted-removal) under fresh approval. Only a completely untouched intent can be abandoned. Any started operation requires a fresh check with the same verified archive and explicit operator confirmation. Full backups remain unavailable until settled.
- If ownership, service health or archive coverage is uncertain, stop. Reconcile against a private restore and account for intervening writes. No forced cleanup, automatic resume or live restore is authorized.
