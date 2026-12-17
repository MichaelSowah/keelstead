# Upgrade and rollback rehearsal for v0.3.4-rc.1

**Accepted · 17 December 2026.** The [ARM64 lab and AMD64 VPS rehearsals](milestones/v0.3.4-step-e.md#independent-runbook-acceptance) used all 17 blocks at `3389897`. The VPS returned to dev.9 as planned. This guide covers one Ubuntu 24.04 host running dev.9 with the packaged agent, queue 2, inventory 25 and standard paths. Allow for brief Caddy reloads during API toggles. Keep a second root console available.

Use a normal interactive shell. Each block starts its own Bash process. **Stop at the first error** and inspect the output. Strict mode ends that block without enabling `errexit` in your SSH shell. A failed block does not undo earlier commands. Do not paste multiple blocks together. Run **Host** blocks as root and **Mac** blocks from the Keelstead checkout.

[Prerequisites](#1-prepare-the-package-and-recovery-keys) · [Snapshot helper](#2-save-the-same-checks-at-every-transition) · [Freeze](#3-freeze-submissions-and-save-the-baseline) · [Recovery sets](#4-capture-both-recovery-sets) · [Install](#5-install-with-dispatch-paused) · [Rollback](#6-return-to-dev9) · [Timers](#7-restore-the-original-timer-schedule)

| Checkpoint | What to expect |
|---|---|
| Before | dev.9, queue 2, original job history and working sites |
| After upgrade | rc.1, queue 4, dispatch paused, management off |
| After rollback | dev.9, original paused queue 2, **current** inventory 25, customer routes and application data |
| Last step | Resume dispatch, verify one new job, then restore only previously active timers |

## 1. Prepare the package and recovery keys

**Host.** Check `command -v age` first. If missing, install it with `apt-get update && apt-get install -y age`. Check disk space for both complete backups, both recovery sets and staging. Use a new workspace for each rehearsal. These blocks deliberately refuse to overwrite an old one.

```bash
bash -euo pipefail <<'EOF'
command -v age
for tool in python3 ss curl docker tar sha256sum timeout; do command -v "$tool"; done
test "$(id -u)" = 0
dpkg --print-architecture
df -h /root /var/lib/keelstead
systemctl show keelstead-agent.service -p FragmentPath -p DropInPaths
keelstead version
keelstead-agent version
keelstead doctor
umask 077
mkdir -m 700 /root/ks034
EOF
```

The VPS requires **linux/amd64**. Its archive SHA-256 is `d039fc9aa40e111c2c2934b4544b302ffc6e6bb5ccd804990ba748e513dedae0`. Expect `v0.3.3-dev.9` twice, the agent unit under `/etc/systemd/system`, no overrides and a clean doctor. For custom paths, drop-ins or pre-existing API resources, stop and adapt the preservation and removal steps before proceeding.

**Mac.** Use a configured SSH alias for this host. Supply the path to the existing age identity that decrypts Keelstead backups. Keep that identity on the Mac. Generate a separate rollback identity on the Mac and keep it with the recovery materials. Only its **public recipient** goes to the host. The host checks that its installed age accepts the recipient before stopping anything. If the recipient check fails, resolve it on the Mac and repeat the check before freezing work. Use an encrypted local disk. The commands below assume an age key file and the accepted source checkout for [manifest verification](BACKUP-RECOVERY.md#encrypted-backups). The first `go run` may need network access to download the Go toolchain and modules. Before freezing the host, run `go run ./cmd/keelstead version` from the accepted checkout to populate the cache. The separate rollback key uses the classic age format for compatibility with Ubuntu's packaged age.

```bash
bash -euo pipefail <<'EOF'
umask 077
M="$HOME/ks034-review"
mkdir -m 700 "$M"
read -r -p 'SSH alias for the approved host: ' host </dev/tty
read -r -p 'Absolute path to the Mac age identity: ' key </dev/tty
test -n "$host" && test -f "$key" || exit 1
printf '%s\n' "$host" > "$M/host"
printf '%s\n' "$key" > "$M/key-path"
if age-keygen -h 2>&1 | grep -q -- '-pq=false'; then
  age-keygen -pq=false -o "$M/rollback.key"
else
  age-keygen -o "$M/rollback.key"
fi
age-keygen -y "$M/rollback.key" > "$M/recipient"
pkg=keelstead-v0.3.4-rc.1-linux-amd64.tar.gz
cd bin/v0.3.4-rc.1
echo "d039fc9aa40e111c2c2934b4544b302ffc6e6bb5ccd804990ba748e513dedae0  $pkg" | shasum -a 256 -c -
scp "$pkg" "$M/recipient" "root@$host:/root/ks034/"
EOF
```

The Mac block copies the AMD64 package only. For a local ARM64 rehearsal, also copy `keelstead-v0.3.4-rc.1-linux-arm64.tar.gz` from the same directory to `/root/ks034/` on the lab host. The next block selects the archive by host architecture.

**Host.** Verify the package before stopping anything. The ARM64 case is for a local rehearsal only.

```bash
bash -euo pipefail <<'EOF'
umask 077
cd /root/ks034
arch=$(dpkg --print-architecture)
case "$arch" in
  amd64) sum=d039fc9aa40e111c2c2934b4544b302ffc6e6bb5ccd804990ba748e513dedae0 ;;
  arm64) sum=73e03c51f350e9c1c45eb948f4ade38030162736811deea8bfb1353838af96a2 ;;
  *) exit 1 ;;
esac
pkg=keelstead-v0.3.4-rc.1-linux-$arch.tar.gz
echo "$sum  $pkg" | sha256sum -c -
mkdir package
tar xzf "$pkg" -C package
cd package
sha256sum -c SHA256SUMS
test "$(cat REVISION)" = 4d8cbcf2058aa31f676af57045b17510a2e89215
for bin in keelstead keelstead-agent keelstead-api; do
  test "$(./"$bin" version)" = "$bin v0.3.4-rc.1"
done
age -R ../recipient </dev/null >/dev/null
EOF
```

## 2. Save the same checks at every transition

**Host.** Save these helper functions once. They keep private output under `/root/ks034`. Files named `before.txt`, `drained.txt`, `upgraded.txt`, `current.txt`, `rollback.txt` and `fresh.txt` record successive checkpoints. The readiness check allows up to 30 attempts, with three seconds per call and a one-second delay. It stops the block if none succeed. SQLite checks run only after the agent answers. HTTPS checks probe active production routes on loopback with the correct hostname and certificate. Expect 200 on the hello sites. Confirm every expected hostname appears in the output. Compare any application-specific redirects with the baseline. With active timers, expect `NEXT` and `LEFT` to change between snapshots. Compare timer names and activation states separately from the countdown.

```bash
bash -euo pipefail <<'EOF'
umask 077
cat >/root/ks034/checks <<'CHECKS'
umask 077
export LC_ALL=C
W=/root/ks034
D=/var/lib/keelstead
U=/etc/systemd/system
ready() {
  for i in {1..30}; do
    if timeout 3 keelstead agent status >"$W/status.json" 2>"$W/status.err"; then
      cat "$W/status.json"
      return 0
    fi
    sleep 1
  done
  cat "$W/status.err" >&2
  echo 'Agent did not answer. Check journalctl -u keelstead-agent.service.' >&2
  return 1
}
idle() {
  ready
  python3 - "$W/status.json" "$1" <<'PY'
import json,sys
s=json.load(open(sys.argv[1]))["Status"]
if s["Paused"] != (sys.argv[2]=="paused") or any(s.get(k) for k in
    ("Active","Backup","Queued","Incompatible","Holds","Stopping","BlockedID","BlockReason")):
    sys.exit("Unexpected pause state or outstanding work. Stop and inspect agent status.")
PY
}
closed() {
  for unit in keelstead-api.socket keelstead-api.service; do
    test "$(systemctl show -p ActiveState --value "$unit")" = inactive
  done
  listeners=$(ss -H -ltn 'sport = :9443')
  test -z "$listeners"
  echo 'Management units inactive and 9443 closed'
}
timers() {
  systemctl list-units --state=active --plain --no-legend --no-pager 'keelstead-backup-*.timer' |
    awk '{print $1}' | sort
}
frozen() {
  timers >"$W/active.now"
  test ! -s "$W/active.now"
  systemctl list-units --state=active,activating,deactivating --plain --no-legend --no-pager \
    'keelstead-backup-*.service' 'keelstead-password@*.service' >"$W/helpers.now"
  if test -s "$W/helpers.now"; then cat "$W/helpers.now"; return 1; fi
}
snapshot() {
  local tag=$1 schema=$2
  ready
  {
    hostname
    dpkg --print-architecture
    keelstead version
    keelstead-agent version
    if test -x /usr/local/bin/keelstead-api; then keelstead-api version; fi
    keelstead site list | tee "$W/$tag.sites"
    python3 - "$D" "$schema" "$W/$tag" <<'PY'
import sqlite3,sys
d,v,p=sys.argv[1:]
def checked(name,version):
    db=sqlite3.connect(f"file:{d}/{name}.db?mode=ro", uri=True)
    actual=db.execute("pragma user_version").fetchone()[0]
    if actual!=version or db.execute("pragma integrity_check").fetchall()!=[("ok",)] or db.execute("pragma foreign_key_check").fetchone():
        sys.exit(f"{name}: unexpected schema {actual} or failed integrity check")
    print(name,actual,"ok")
    return db
q=checked("queue",int(v))
s=checked("keelstead",25)
with open(p+".identity","w") as f:
    print(s.execute("select id from server").fetchone()[0],
          s.execute("select id from jobs where operation in ('init','host.restore') order by rowid desc limit 1").fetchone()[0],file=f)
with open(p+".jobs","w") as f:
    for row in q.execute("select id,state from requests order by id"):
        print(*row,file=f)
PY
    cat "$W/$tag.identity" "$W/$tag.jobs"
    docker ps -a --no-trunc --format '{{.Names}} {{.ID}} {{.State}}' | sort
    sha256sum /etc/caddy/Caddyfile "$D/keelstead.db"
    systemctl list-timers --all --no-pager 'keelstead-backup-*'
    getent passwd keelstead-api || echo 'user absent'
    getent group keelstead-api || echo 'group absent'
    awk '$6=="public-active" || $6=="local-active" {print $1,$6}' "$W/$tag.sites" >"$W/$tag.routes"
    test -s "$W/$tag.routes"
    while read -r domain mode; do
      port=443
      opts=()
      if test "$mode" = local-active; then
        port=8443
        opts=(--cacert /var/lib/caddy/.local/share/caddy/pki/authorities/local/root.crt)
      fi
      curl -fsS --noproxy '*' --max-time 10 "${opts[@]}" --resolve "$domain:$port:127.0.0.1" \
        -o /dev/null -w "$domain HTTPS %{http_code}\\n" "https://$domain:$port/"
    done <"$W/$tag.routes"
  } >"$W/$tag.txt"
  cat "$W/$tag.txt"
  if test "$tag" != before; then
    diff -u "$W/before.txt" "$W/$tag.txt" || test "$?" = 1
    cmp "$W/before.identity" "$W/$tag.identity"
  fi
}
CHECKS
bash -n /root/ks034/checks
EOF
```

## 3. Freeze submissions and save the baseline

**Host.** Stop new direct operations and CI at their source. Record the worker and scheduler bindings, a known database row and an upload for comparison later. Let accepted jobs finish before saving the baseline. Save the active timer list **before** stopping timers. These persistent timers run `keelstead backup run` directly, outside the agent. Stopping a timer leaves an existing capture running. Let it finish.

```bash
bash -euo pipefail <<'EOF'
source /root/ks034/checks
test ! -e "$W/timers"
test "$(keelstead version)" = 'keelstead v0.3.3-dev.9'
test "$(keelstead-agent version)" = 'keelstead-agent v0.3.3-dev.9'
snapshot before 2
for kind in passwd group; do
  getent "$kind" keelstead-api >"$W/before.$kind" || test "$?" = 2
  test ! -s "$W/before.$kind"
done
for path in /usr/local/bin/keelstead-api /etc/keelstead/api.state \
  /run/keelstead-{control,http} /etc/{sysusers,tmpfiles}.d/keelstead-api.conf \
  "$U"/keelstead-{api.service,api.socket,password.socket,password@.service}; do
  test ! -e "$path" && test ! -L "$path" || { echo "Already exists: $path"; exit 1; }
done
systemctl list-timers --all 'keelstead-backup-*' --no-pager
timers >"$W/timers"
while read -r timer; do systemctl stop "$timer"; done <"$W/timers"
frozen
keelstead agent status
keelstead backup history
EOF
```

If work was already running, wait for it to finish and review the differences from the first snapshot. Resolve holds and interrupted operations before continuing. Do not discard requests. Keep the original timer list even if a block fails. Avoid reboots during the freeze. A restart can rearm enabled timers. If that happens, stop them again, inspect any catch-up jobs and repeat the idle checks.

## 4. Capture both recovery sets

**Host.** Save this helper once. Run it first with `old` and again with `rc` in the rollback section. Each run saves a complete host backup plus a separate encrypted copy of the stopped control plane. The host backup excludes the queue. The rc copy includes the private audit export and all candidate units. Start with a running agent and a paused, drained queue. The helper checks for active captures and password helpers, then stops the agent before archiving the control files.

```bash
bash -euo pipefail <<'EOF'
cat >>/root/ks034/checks <<'CHECKS'
capture_set() {
  local phase=$1 out="$W/$1" id
  frozen
  idle paused
  mkdir -m 700 "$out"
  if test "$phase" = rc; then
    keelstead audit export >"$out/audit.jsonl"
    chmod 0600 "$out/audit.jsonl"
  fi
  keelstead backup create | tee "$out/capture"
  grep -qx 'Scope: host' "$out/capture"
  id=$(awk '/^Backup: /{print $2}' "$out/capture")
  keelstead backup verify "$id"
  printf '%s\n' "$id" >"$out/id"
  if test "$phase" = rc; then systemctl stop keelstead-password.socket; fi
  frozen
  idle paused
  systemctl stop keelstead-agent.service
  test "$(systemctl show -p ActiveState --value keelstead-agent.service)" = inactive
  cd /
  files=(usr/local/bin/keelstead usr/local/bin/keelstead-agent
    etc/systemd/system/keelstead-* etc/keelstead etc/caddy
    var/lib/keelstead/queue.db* var/lib/keelstead/keelstead.db*
    var/lib/keelstead/backup-attempts)
  if test -f "$D/Caddyfile.previous"; then files+=(var/lib/keelstead/Caddyfile.previous); fi
  if test "$phase" = rc; then
    files+=(usr/local/bin/keelstead-api etc/{sysusers,tmpfiles}.d/keelstead-api.conf
            root/ks034/rc/audit.jsonl)
  fi
  tar cf - "${files[@]}" | age -R "$W/recipient" -o "$out/control.age"
  # Only these originals will be returned to the host for rollback.
  sha256sum usr/local/bin/keelstead{,-agent} etc/systemd/system/keelstead-agent.service \
    var/lib/keelstead/queue.db* >"$out/originals.sha256"
  (cd "$D/backups/$id" && sha256sum archive.tar.age receipt.json) >"$out/SHA256SUMS"
  cd "$out"
  sha256sum control.age id originals.sha256 >>SHA256SUMS
  cat SHA256SUMS
}
CHECKS
source /root/ks034/checks
frozen
idle running
keelstead agent pause
idle paused
snapshot drained 2
diff -u "$W/before.jobs" "$W/drained.jobs" || test "$?" = 1
capture_set old
EOF
```

Require `Paused=true`, no active job or backup, queue and incompatible counts zero, no hold or dispatch block. Compare the drained output with the baseline. If job history changed while draining, account for every difference before proceeding. Use `drained.jobs` as the authoritative list saved with the original queue. If a capture fails, inspect history and retained files before retrying. Never overwrite a valid set.

During control archive decryption, age 1.4 may warn about a future quantum computer because the rollback key uses the classic format. Still require successful decryption, matching checksums and a verified backup manifest.

**Mac.** Run the following block twice, once at each checkpoint. Enter `old` now and `rc` before restoring dev.9. Compare the displayed hashes with the host output. The Mac verifies the decrypted full manifest, checks the control archive and extracts only the original queue, binaries and unit to private staging. Never copy the private identity or the complete decrypted archive to the VPS.

```bash
bash -euo pipefail <<'EOF'
umask 077
M="$HOME/ks034-review"
host=$(cat "$M/host")
read -r -p 'Recovery set (old or rc): ' phase </dev/tty
case "$phase" in old|rc) ;; *) exit 1 ;; esac
p="$M/$phase"
mkdir -m 700 "$p"
src="root@$host:/root/ks034/$phase"
for f in control.age id originals.sha256 SHA256SUMS; do scp "$src/$f" "$p/"; done
id=$(cat "$p/id")
[[ "$id" =~ ^[a-f0-9-]{36}$ ]]
for f in archive.tar.age receipt.json; do
  scp "root@$host:/var/lib/keelstead/backups/$id/$f" "$p/"
done
(cd "$p" && cat SHA256SUMS && shasum -a 256 -c SHA256SUMS)
age -d -i "$(cat "$M/key-path")" "$p/archive.tar.age" |
  go run ./cmd/keelstead backup verify "$id" --stdin
age -d -i "$M/rollback.key" "$p/control.age" | tar tf - >"$p/members"
grep -Fx var/lib/keelstead/keelstead.db "$p/members"
grep -Fx var/lib/keelstead/queue.db "$p/members"
if test "$phase" = old; then
  mkdir -m 700 "$p/restore"
  cd "$p/restore"
  age -d -i "$M/rollback.key" ../control.age | tar xf - \
    usr/local/bin/keelstead usr/local/bin/keelstead-agent \
    etc/systemd/system/keelstead-agent.service var/lib/keelstead/queue.db
  shasum -a 256 -c ../originals.sha256
else
  grep -Fx root/ks034/rc/audit.jsonl "$p/members"
  grep -Fx usr/local/bin/keelstead-api "$p/members"
fi
EOF
```

Expect every hash to pass, `Verified manifest` for the correct UUID, and the listed database paths. Inspect `members` for settings, units and attempt history. If a saved queue has journal or WAL sidecars, **stop**. The check against `originals.sha256` rejects incomplete staging. Recover a consistent standalone SQLite copy under separate review before continuing. Keep the host frozen until the Mac verification succeeds.

## 5. Install with dispatch paused

**Host.** Proceed only after verifying the old set off-host. Do not rerun the worker upgrade. Starting the candidate agent migrates the queue.

```bash
bash -euo pipefail <<'EOF'
source /root/ks034/checks
frozen
test "$(systemctl show -p ActiveState --value keelstead-agent.service)" = inactive
cd "$W/package"
sha256sum -c SHA256SUMS
install -m 0755 keelstead keelstead-agent keelstead-api /usr/local/bin/
install -D -m 0644 keelstead-api.sysusers /etc/sysusers.d/keelstead-api.conf
install -D -m 0644 keelstead-api.tmpfiles /etc/tmpfiles.d/keelstead-api.conf
systemd-sysusers /etc/sysusers.d/keelstead-api.conf
systemd-tmpfiles --create /etc/tmpfiles.d/keelstead-api.conf
getent passwd keelstead-api >"$W/created.passwd"
getent group keelstead-api >"$W/created.group"
install -m 0644 keelstead-agent.service keelstead-api.service keelstead-api.socket \
  keelstead-password.socket keelstead-password@.service "$U/"
systemctl daemon-reload
systemctl enable --now keelstead-password.socket
systemctl start keelstead-agent.service
idle paused
snapshot upgraded 4
cmp "$W/drained.jobs" "$W/upgraded.jobs"
closed
keelstead doctor
EOF
```

Expect three rc.1 versions, `queue 4 ok`, `keelstead 25 ok`, unchanged jobs, site revisions, containers and hashes, inactive API and a clean doctor. The new account and stopped timers are expected differences. If readiness times out, keep producers frozen and check `journalctl -u keelstead-agent.service`. If repeated starts hit the systemd limit, correct the cause, run `systemctl reset-failed keelstead-agent.service` and start it once. Repeat the checks from `idle paused` without reinstalling. Do not inspect SQLite mid-migration. Once stopped, schema 2 requires the old pair to drain and schema 4 requires the candidate. Never lower the version marker or delete the queue.

**Host.** Resume only the approved test work.

```bash
bash -euo pipefail <<'EOF'
source /root/ks034/checks
idle paused
keelstead agent resume
idle running
EOF
```

Use [interactive operator setup and SSH forwarding](INSTALLATION.md#optional-management-probe). Type `keelstead operator create` at the root terminal, then `keelstead api enable`. Trust the verified CA in a separate browser profile only. Check login, list, worker detail, one backup, the same-key retry, completion and logout against the [request contract](milestones/v0.3.4-step-d.md#request-contract). Keep the test job and archive IDs. Check customer responses and application data again. If keeping rc.1, go to section 7. For a downgrade continue below. A reboot requires a separate approved outage window.

## 6. Return to dev.9

**Preserve the newer state first.** Dev.9 refuses queue 4. Its active job list will return to the saved queue 2 history. Newer jobs, browser attribution, retries and audit remain in the encrypted rc set. Do not replay those jobs. Keep the current schema 25 inventory, Caddyfile, database contents, settings, uploads and archives in place.

### Close management and preserve the candidate

**Host.** Keep external producers frozen. Disable revokes sessions and cancels unstarted API requests. Let started work finish. Inspect any hold or uncertain request before pausing.

```bash
bash -euo pipefail <<'EOF'
source /root/ks034/checks
frozen
keelstead api disable
closed
keelstead agent status
keelstead backup history
EOF
```

Expect both API units inactive and no TCP listener on 9443. If disable is interrupted, repeat it with rc.1 until this check passes. Once the queue is settled, run the next block.

```bash
bash -euo pipefail <<'EOF'
source /root/ks034/checks
frozen
keelstead agent pause
idle paused
snapshot current 4
closed
keelstead doctor
capture_set rc
stat -c '%a %n' "$W/rc/audit.jsonl"
sha256sum "$D/keelstead.db" /etc/caddy/Caddyfile >"$W/keep.sha256"
EOF
```

Expect `600` for the audit export and a verified complete host backup. Review the diff. Stop if server or inventory identity changed, jobs are unresolved, or newer state needs features absent in dev.9. Account for all new writes and deployments. If checks fail, recover with the matching rc.1 services.

**Mac.** Repeat the Mac verification block in [section 4](#4-capture-both-recovery-sets) with `rc`. Keep both recovery sets. Then stage only the four verified dev.9 originals over SSH. Only the selected decrypted originals go back. Keep the private keys on the Mac.

```bash
bash -euo pipefail <<'EOF'
umask 077
M="$HOME/ks034-review"
host=$(cat "$M/host")
cd "$M/old/restore"
shasum -a 256 -c ../originals.sha256
ssh -n "root@$host" 'umask 077; mkdir -m 700 /root/ks034/restore'
scp -r usr etc var "root@$host:/root/ks034/restore/"
EOF
```

### Restore the original queue and programs

**Host.** Check the saved queue before moving any file. Require version 2, paused, no runnable requests, and the exact original IDs and states. The check rejects a missing or inconsistent rollback set. This sequence is for the same host only.

```bash
bash -euo pipefail <<'EOF'
source /root/ks034/checks
frozen
closed
test "$(systemctl show -p ActiveState --value keelstead-agent.service)" = inactive
cmp "$W/before.identity" "$W/current.identity"
sha256sum -c "$W/keep.sha256"
cd "$W/restore"
sha256sum -c "$W/old/originals.sha256"
python3 - "$W/drained.jobs" <<'PY'
import sqlite3,sys
q=sqlite3.connect("file:var/lib/keelstead/queue.db?mode=ro",uri=True)
if (q.execute("pragma user_version").fetchone()!=(2,) or
    q.execute("pragma integrity_check").fetchall()!=[("ok",)] or
    q.execute("pragma foreign_key_check").fetchone() or
    q.execute("select paused from control").fetchall()!=[(1,)] or
    q.execute("select 1 from requests where state in ('queued','waiting','running')").fetchone()):
    sys.exit("Unsafe rollback queue")
rows="".join(f"{i} {s}\n" for i,s in q.execute("select id,state from requests order by id"))
if rows!=open(sys.argv[1]).read(): sys.exit("Original job history mismatch")
print("Original queue 2 paused and verified")
PY
systemctl disable --now keelstead-api.socket keelstead-password.socket
systemctl stop keelstead-api.service
closed
if test -e /etc/keelstead/api.state; then test "$(cat /etc/keelstead/api.state)" = off; fi
mkdir -m 700 "$W/retired"
mv "$D"/queue.db* "$W/retired/"
if test -e /etc/keelstead/api.state; then mv /etc/keelstead/api.state "$W/retired/"; fi
install -m 0600 var/lib/keelstead/queue.db "$D/queue.db"
install -m 0755 usr/local/bin/keelstead{,-agent} /usr/local/bin/
install -m 0644 etc/systemd/system/keelstead-agent.service "$U/"
cd /
sha256sum -c "$W/old/originals.sha256"
sha256sum -c "$W/keep.sha256"
EOF
```

Expect all checksums OK. If interrupted after moving the queue, keep services stopped and compare the staged originals with the installed files. Do not rerun the move, start a mixed pair or let an agent create a fresh queue.

### Retire candidate-only resources

**Host.** Move the files out of service to private storage. These paths were absent at baseline. Do not remove the root agent directory or any backup, network or customer unit. A nonempty runtime directory needs inspection.

```bash
bash -euo pipefail <<'EOF'
source /root/ks034/checks
cd /
for f in usr/local/bin/keelstead-api etc/{sysusers,tmpfiles}.d/keelstead-api.conf \
  etc/systemd/system/keelstead-{api.service,api.socket,password.socket,password@.service}; do
  mkdir -p "$W/retired/$(dirname "$f")"
  mv "$f" "$W/retired/$f"
done
for dir in /run/keelstead-control /run/keelstead-http; do
  if test -d "$dir"; then rmdir "$dir"; fi
done
systemctl daemon-reload
for kind in passwd group; do
  test -f "$W/before.$kind"
  test ! -s "$W/before.$kind"
  getent "$kind" keelstead-api | cmp - "$W/created.$kind"
done
uid=$(cut -d: -f3 "$W/created.passwd")
gid=$(cut -d: -f3 "$W/created.group")
test "$(cut -d: -f4 "$W/created.group")" = ""
getent passwd | awk -F: -v g="$gid" '$4==g && $1!="keelstead-api" {print; bad=1} END{exit bad}'
ps -eo uid=,gid=,pid= | awk -v u="$uid" -v g="$gid" '$1==u || $2==g {print; bad=1} END{exit bad}'
find / \( -path /proc -o -path /sys \) -prune -o \
  \( -uid "$uid" -o -gid "$gid" \) -print >"$W/owned"
if test -s "$W/owned"; then cat "$W/owned"; exit 1; fi
grep -rIlw keelstead-api /etc/systemd/system /usr/lib/systemd/system >"$W/references" || test "$?" = 1
if test -s "$W/references"; then cat "$W/references"; exit 1; fi
echo 'No remaining owners or unit references found'
EOF
```

Inspect any reported references, mounts or processes. Never reassign customer files just to clear the check. Only after this check passes and you confirm the account has no other users or dependencies, remove the newly created identity. Ubuntu may remove its private group automatically.

```bash
bash -euo pipefail <<'EOF'
source /root/ks034/checks
for kind in passwd group; do
  test -f "$W/before.$kind"
  test ! -s "$W/before.$kind"
  getent "$kind" keelstead-api | cmp - "$W/created.$kind"
done
test -f "$W/owned" && test ! -s "$W/owned" || exit 1
test -f "$W/references" && test ! -s "$W/references" || exit 1
userdel keelstead-api
if getent group keelstead-api >/dev/null; then groupdel keelstead-api; fi
systemctl start keelstead-agent.service
idle paused
test "$(keelstead version)" = 'keelstead v0.3.3-dev.9'
test "$(keelstead-agent version)" = 'keelstead-agent v0.3.3-dev.9'
snapshot rollback 2
cmp "$W/drained.jobs" "$W/rollback.jobs"
cmp "$W/current.sites" "$W/rollback.sites"
sha256sum -c "$W/keep.sha256"
listeners=$(ss -H -ltn 'sport = :9443')
test -z "$listeners"
keelstead doctor
keelstead backup verify "$(cat "$W/rc/id")"
EOF
```

Expect dev.9 paused, the original job list, current site list including any newly added site, unchanged customer configuration, working HTTPS and the new host archive verified. Check the application rows, uploads and scheduler ownership. Use `keelstead backup history` to identify the browser-created archive and verify it with `keelstead backup verify UUID`. The archive UUID differs from the job ID. New backup records can change the inventory hash relative to `before.txt`. The hash must still match `keep.sha256` across the actual rollback. Investigate a mismatch there before resuming dispatch.

### Prove that only a fresh job runs

**Host.** Pick a reviewed active site from the current list. Enter its domain at the prompt. This submits one site backup. Keep the generated ID. If waiting times out, inspect that ID without submitting again.

```bash
bash -euo pipefail <<'EOF'
source /root/ks034/checks
frozen
idle paused
test ! -e "$W/fresh.id"
read -r -p 'Site for one fresh backup: ' domain </dev/tty
rev=$(keelstead site status "$domain" | awk '/^Revision:/{print $2}')
[[ "$rev" =~ ^[0-9]+$ ]]
id=$(cat /proc/sys/kernel/random/uuid)
echo "$id" | tee "$W/fresh.id"
keelstead agent resume
python3 -c 'import json,sys; print(json.dumps(dict(ID=sys.argv[1],Operation="backup",Domain=sys.argv[2],ExpectedRevision=int(sys.argv[3]))))' \
  "$id" "$domain" "$rev" | keelstead job submit
for i in {1..60}; do
  keelstead job status "$id" >"$W/fresh.json"
  state=$(python3 -c 'import json,sys; print(json.load(sys.stdin)["Job"]["State"])' <"$W/fresh.json")
  case "$state" in queued|waiting|running) sleep 1 ;; *) break ;; esac
done
cat "$W/fresh.json"
test "$state" = succeeded
idle running
snapshot fresh 2
{ cat "$W/drained.jobs"; echo "$id succeeded"; } | sort | cmp - "$W/fresh.jobs"
EOF
```

Expect one additional `succeeded` row and unchanged states for every original ID. Keep the encrypted rc set for audit. Do not put that queue back into service on a subsequent upgrade. Start any later upgrade from the then-current drained queue.

## 7. Restore the original timer schedule

**Host.** Use this last block on the chosen version after site, job, archive and doctor checks pass. Start only the timers recorded as active in section 3. Leave disabled and previously inactive schedules alone. Persistent timers may immediately run a missed capture.

```bash
bash -euo pipefail <<'EOF'
source /root/ks034/checks
idle running
keelstead doctor
while read -r timer; do systemctl start "$timer"; done <"$W/timers"
timers | cmp - "$W/timers"
systemctl list-timers --all 'keelstead-backup-*' --no-pager
keelstead backup history
EOF
```

Expect the saved timer names and next runs. Check that any catch-up capture finishes, then release CI and direct operators. Keep encrypted copies and the private audit export according to the recovery policy. Remove temporary plaintext staging only after validating the retained sets and agreeing the rollback window has ended.
