# Upgrade Keelstead from v0.3.5 to v0.3.6

**Installing v0.3.6 and upgrading the inventory are separate decisions.** You can run v0.3.6 on inventory 25 indefinitely with existing application types. Schema 26 allows Node.js sites and prevents older programs from opening the inventory. The queue stays at schema 4 throughout.

Start from the tagged **v0.3.5** release. If you run v0.3.4, first follow the [v0.3.5 package guide](UPGRADE-v0.3.5.md) and install [the final v0.3.5 release](milestones/v0.3.5.md#release-notes). Use the final tag and hashes in place of the guide's candidate examples. Check the intermediate version, sites and jobs before continuing. The [two-stage VPS runbook](REHEARSAL-v0.3.6.md) gives exact commands for the designated test host with management disabled. Its site names and approvals are specific to that host.

## 1. Verify both release packages before transfer

On a trusted build machine use the [v0.3.6 source](https://github.com/MichaelSowah/keelstead/tree/v0.3.6), Python 3.9 or later, Go 1.26.12 and the two [release archives](milestones/v0.3.6.md#release-notes) in `bin/v0.3.6/`. If building locally, use a clean checkout of the tagged commit and the [dashboard and package build sequence](UPGRADE-v0.3.5.md#build-from-a-clean-source-revision). The hosting server needs neither Node.js nor Go.

Run this block in Bash from the repository root. Check the annotated tag against the published release record independently of the downloaded files. Stop if the tag, revision, archive, architecture, internal files or embedded dashboard differ.

```bash
bash -euo pipefail <<'EOF'
rev=9dbbc70135b6087a03f76a2ee4d9062faa512c62
dash=81b3328befcbddf0f9dcf4f26177d115cfc67deaaaaf0d642c430c3b27f7c95d
test "$(git cat-file -t refs/tags/v0.3.6)" = tag
test "$(git rev-parse 'refs/tags/v0.3.6^{commit}')" = "$rev"
note=$(git tag -l v0.3.6 --format='%(contents)')
grep -Fx "dashboard.json $dash" <<<"$note"
for arch in amd64 arm64; do
  case "$arch" in
    amd64) sum=d4f1a5ffcc162ade58f43114493bb77d3fc74b307bdb2a42a9bd52494ed84137 ;;
    arm64) sum=b9b019eb9c86d7bac8173d6db4070c011d100c9151c93475394fa68abf9237f8 ;;
  esac
  grep -Fx "linux-$arch $sum" <<<"$note"
  file="bin/v0.3.6/keelstead-v0.3.6-linux-$arch.tar.gz"
  result=$(python3 scripts/package_release.py "$arch" verify "$file" "$rev" "$sum")
  test "$result" = "${file##*/} $sum $rev dashboard-sha256=$dash"
  echo "$result"
done
EOF
```

Expect both filenames and the same dashboard fingerprint. Transfer only the archive matching the host's `dpkg --print-architecture` to a new root-only staging directory. The remaining commands use root Bash on the host. Run each block separately and stop on any failure.

## 2. Check the host and prepare recovery

In that staging directory, verify the transferred package before running any of its programs. Use a standard installation with matching units under `/etc/systemd/system`. Review overrides and custom installations separately.

```bash
bash -euo pipefail <<'EOF'
arch=$(dpkg --print-architecture)
case "$arch" in
  amd64) sum=d4f1a5ffcc162ade58f43114493bb77d3fc74b307bdb2a42a9bd52494ed84137 ;;
  arm64) sum=b9b019eb9c86d7bac8173d6db4070c011d100c9151c93475394fa68abf9237f8 ;;
  *) exit 1 ;;
esac
file=keelstead-v0.3.6-linux-$arch.tar.gz
echo "$sum  $file" | sha256sum -c -
mkdir -m 700 release
tar xzf "$file" -C release
cd release
sha256sum --check --strict SHA256SUMS
dash=81b3328befcbddf0f9dcf4f26177d115cfc67deaaaaf0d642c430c3b27f7c95d
echo "$dash  dashboard.json" | sha256sum -c -
printf '%s\ndashboard-sha256=%s\n' 9dbbc70135b6087a03f76a2ee4d9062faa512c62 "$dash" | cmp - REVISION
for b in keelstead keelstead-agent; do
  test "$("./$b" version)" = "$b v0.3.6"
  test "$("$b" version)" = "$b v0.3.5"
done
test "$(./keelstead-api version)" = "keelstead-api v0.3.6 dashboard-sha256=$dash"
test "$(keelstead-api version)" = 'keelstead-api v0.3.5 dashboard-sha256=b59eae46f667c7cfa7332ad1a4a68d89776732514ccca7c8800b5ad4bb049e60'
for f in sysusers tmpfiles; do cmp "keelstead-api.$f" "/etc/$f.d/keelstead-api.conf"; done
keelstead doctor
keelstead site list
keelstead agent status
EOF
```

1. Record the original dispatch and management states, site revisions and responses, route configuration, all job IDs and outcomes, active and enabled backup timers and free space. Use read-only SQLite checks for both schemas and integrity. The [runbook checks](REHEARSAL-v0.3.6.md#6-host--save-the-checks-and-recovery-helpers) include examples. This procedure assumes inventory 25 and queue 4. For older inventories, review the [worker upgrade](CLI.md#worker-inventory-upgrade) first.
2. Hold CI, direct changes and new submissions. Stop only the previously active backup timers. If management is enabled, use the installed v0.3.5 CLI to run `keelstead api disable`, verify the socket and service are inactive and confirm port 9443 is closed. Record the customer Caddyfile hash with management off. Keep an existing operator account.
3. Let work finish. Resolve any holds, interrupted operations, queued jobs and running captures. Run `keelstead agent pause` if dispatch was running. Confirm `Paused` is true with no active, waiting, incompatible or blocked work. A pause alone still accepts submissions.
4. Take and verify a [full host backup](BACKUP-RECOVERY.md#encrypted-backups). Save a matching, encrypted recovery set off-host including the verified v0.3.5 programs, units, settings, Caddy configuration, audit export, inventory, queue and application data. Use consistent SQLite snapshots. A host archive alone excludes the job queue. Verify the [decrypted manifest off-host](BACKUP-RECOVERY.md#check-a-downloaded-archive) and retain the recovery identity separately. Ensure you can account for application writes after each recovery point.

## 3. Install v0.3.6 while keeping schema 25

Stay in the staging directory containing `release/`. Check that no password helper, direct operation or backup service remains active. Keep management disabled and submissions frozen. This swaps all three programs and their units, leaving Docker, PostgreSQL and Caddy running.

```bash
bash -euo pipefail <<'EOF'
cd release
sha256sum -c --strict SHA256SUMS
systemctl stop keelstead-password.socket keelstead-agent.service
for unit in agent.service password.socket api.service api.socket; do
  test "$(systemctl show -p ActiveState --value "keelstead-$unit")" = inactive
done
for b in keelstead keelstead-agent keelstead-api; do
  install -m 755 "$b" "/usr/local/bin/$b"
  cmp "$b" "/usr/local/bin/$b"
done
install -m 644 *.service *.socket /etc/systemd/system/
systemctl daemon-reload
systemctl start keelstead-password.socket keelstead-agent.service
for i in {1..30}; do
  if timeout 3 keelstead agent status; then break; fi
  sleep 1
done
keelstead agent status
for b in keelstead keelstead-agent keelstead-api; do
  test "$("$b" version)" = "$("./$b" version)"
  "$b" version
done
keelstead site list
keelstead doctor
EOF
```

Expect v0.3.6 on all three programs and the verified dashboard hash. Confirm dispatch is still paused, inventory is 25, queue is 4, both pass integrity and foreign key checks, and job IDs, outcomes, routes, containers, revisions and site responses match. If keeping 25, skip to step 5.

## 4. Optional inventory upgrade to schema 26

Keep the agent running and idle. Keep timers, producers and dispatch paused. Take a **new** full backup with the installed v0.3.6 CLI. The earlier v0.3.5 receipt lacks the [inventory fingerprint](BACKUP-RECOVERY.md#inventory-freshness-for-schema-26).

```bash
keelstead backup create
```

Require a successful `Scope: host` result. Immediately record `sha256sum /var/lib/keelstead/keelstead.db`. Set `ID` to the printed backup UUID in your root shell and run `keelstead backup verify "$ID"`. Preserve this **pre-26** recovery point off-host as in step 2, including the schema 25 inventory, matching queue, settings, application data and both verified software versions. Verify the decrypted manifest.

For the idle check, wait at least five minutes after verification and compare the file hash again. The CLI also checks the committed pages, including any changes in the write-ahead log. Investigate any drift before proceeding.

```bash
keelstead inventory upgrade --to=26 --backup="${ID:?Set the fresh full backup UUID}"
```

Check the server ID, backup ID, completion time and downgrade warning at the terminal. Type `yes` only if they match the verified recovery point. Expect `Inventory upgraded from schema 25 to 26.` A repeat on schema 26 returns `Inventory already at schema 26.` without a prompt. If the inventory changed, identify the writer and take a fresh recovery point. Never substitute a partial, stale or site-only backup.

## 5. Return to service

Check the chosen inventory version, queue 4, integrity, site responses, revisions, routes, job history and `keelstead doctor` again. Verify a new full backup with v0.3.6. Resume dispatch with `keelstead agent resume` only if originally running. Restore only previously active timers, preserve enablement and reopen approved producers. If management was originally on, re-enable it with the matching CLI, verify its loopback binding and use the SSH tunnel. Otherwise leave it off.

Node.js remains optional after migration. See the [Node.js site commands](milestones/v0.3.6.md#nodejs-site-commands) when ready. No host runtime installation is required.

## Recovery boundary

- **Before schema 26 commits**, stop work and check inventory 25 and queue 4. With matching management disabled and services stopped as in step 3, reinstall the complete verified v0.3.5 programs and units, reload systemd and restart paused. Keep current data. Compare job history, site health and routes before restoring the original operating state.
- **After schema 26 commits**, prefer forward repair with v0.3.6. A v0.3.5 binary refuses schema 26 even with no Node.js sites. A binary downgrade requires an approved offline restore of the complete pre-26 set, including reconciling all later jobs, uploads and database writes. Verify on an isolated host before returning traffic. Never edit `user_version`, mix program versions or overwrite a live queue with an earlier copy.
- **If interrupted**, keep producers frozen and establish which schema committed with the matching v0.3.6 tools. Follow the [interruption procedure](CLI.md#inventory-schema-26). If integrity or ownership is unclear, stop for recovery review.
