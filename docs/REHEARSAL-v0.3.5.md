# v0.3.5-rc.1 reviewer runbook

**Pending publication and live approvals.** The [plan](milestones/v0.3.5-rehearsal.md) defines the scope. This is a round trip from v0.3.4-rc.1 to v0.3.5-rc.1 and back. Use only on the two owner-operated test sites. Keep both ks034 recovery directories. Never restore the dev.9 queue.

The **reviewer session** coordinates the live steps and runs Mac blocks 2, 16 and 19. The **operator** runs Mac block 4 with the private identity path, block 9 on both days with the recovery passphrase, and block 20 in their own overnight browser. The author session stays off the VPS. Ask the operator at each gate, including before the first read. Run one numbered block at a time. Use root Bash for Host blocks and the reviewed checkout for Mac blocks. The operator enters private paths and passwords directly. Keep all output with site identifiers and audit data private. Use separate SSH and provider console access for recovery.

**Stop at the first error or unexpected result.** Check the [recovery instructions](#recovery-and-stop-rules) before proceeding. A block can partially complete. Do not paste all blocks at once.

## Gate A · Publication and read-only review

Get explicit approval for the exact repository, branch and outgoing commit range including author email addresses. After the approved push, verify the public `dev` branch contains `5249829db67d0bee5d51542b56779d07d95ba860` and open [Source](https://github.com/MichaelSowah/keelstead/tree/5249829db67d0bee5d51542b56779d07d95ba860) signed out. Stop on a mismatch or 404. Use the [package checks](UPGRADE-v0.3.5.md) before transfer. Get approval for read-only baseline checks next.

### 1. Host · Inspect the starting point

```bash
bash -euo pipefail <<'EOF'
test "$(id -u)" = 0
for t in age python3 ss curl docker tar sha256sum timeout; do command -v "$t"; done
dpkg --print-architecture
df -h /root /var/lib/keelstead
for name in keelstead keelstead-agent keelstead-api; do
  test "$("$name" version)" = "$name v0.3.4-rc.1"
done
for u in agent.service api.service api.socket password.socket password@check.service; do
  systemctl show "keelstead-$u" -p FragmentPath -p DropInPaths
done
systemctl list-timers --all 'keelstead-backup-*' --no-pager
keelstead agent status
keelstead site list
keelstead doctor
ss -H -ltn 'sport = :9443'
test ! -e /root/ks035
EOF
```

Expect amd64 on the VPS, standard units under `/etc/systemd/system` with no overrides, healthy sites, clean doctor, dispatch running and no 9443 listener. Compare the [prior baseline](milestones/v0.3.5.md#vps-starting-state). Investigate any drift. Confirm room for two full backups and two encrypted recovery sets on both machines.

## Gate B · Day 1 monitoring and staging

Get approval to start external checks and stage files on this host. Start monitoring in its own Mac terminal and leave it running through rollback. Copy each active domain and its exact state from block 1 into a space-separated list. For example, set `export KS_DOMAINS='public.example.com=public-active staging.test=local-active'` with the actual values. Without the variable, enter the same list at the prompt.

Only `public-active` sites receive external requests. The monitor lists `local-active` sites as host-only. The host snapshots check those sites on loopback port 8443. If there are no public sites, stop and review monitoring coverage before proceeding.

### 2. Mac · Reviewer monitors public HTTPS

```bash
bash -euo pipefail <<'EOF'
umask 077
domains=${KS_DOMAINS:-}
if [[ -z "$domains" ]]; then
  read -r -p 'Active sites (domain=state, space-separated): ' domains </dev/tty
fi
read -r -a sites <<<"$domains"
public=()
for site in "${sites[@]}"; do
  host=${site%=*}
  [[ "$host" =~ ^[A-Za-z0-9.-]+$ ]] || { echo 'Invalid domain' >&2; exit 1; }
  case "$site" in
    *=public-active) public+=("$host") ;;
    *=local-active) echo "$host checked on host only (8443)" ;;
    *) echo "Expected domain=public-active or domain=local-active" >&2; exit 1 ;;
  esac
done
(( ${#public[@]} > 0 )) || { echo 'No public-active sites' >&2; exit 1; }
log=$(mktemp "$HOME/ks035-https.XXXXXX")
echo "$log"
while :; do
  for host in "${public[@]}"; do
    code=$(curl --noproxy '*' -s --max-time 5 -o /dev/null -w '%{http_code}' "https://$host/") || code=error
    printf '%s %s %s\n' "$(date -u +%FT%TZ)" "$host" "$code" >>"$log"
  done
  sleep 5
done
EOF
```

Check that each public domain returns 200 and that the log contains no local-only domains before continuing. Record UTC boundaries of each phase. Keep the Mac on power and awake overnight. Stop this loop with Ctrl-C only after final verification.

### 3. Host · Reserve private staging

```bash
bash -euo pipefail <<'EOF'
umask 077
mkdir -m 700 /root/ks035
EOF
```

An existing path stops the run. Never reuse or overwrite an old set.

### 4. Mac · Verify and stage both packages

```bash
bash -euo pipefail <<'EOF'
umask 077
M="$HOME/ks035-review"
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

arch=$(ssh -n "root@$host" dpkg --print-architecture)
case "$arch" in amd64|arm64) ;; *) exit 1 ;; esac
go run ./cmd/keelstead version
for v in 4 5; do
  file=bin/v0.3.$v-rc.1/keelstead-v0.3.$v-rc.1-linux-$arch.tar.gz
  case "$v-$arch" in
    4-amd64) sum=d039fc9aa40e111c2c2934b4544b302ffc6e6bb5ccd804990ba748e513dedae0 ;;
    4-arm64) sum=73e03c51f350e9c1c45eb948f4ade38030162736811deea8bfb1353838af96a2 ;;
    5-amd64) sum=0a8c498dee09e3fbecc89586f26faa9990beaca7c03a27ee047de530475fca98 ;;
    5-arm64) sum=6519646e439a17dcc5074322fc146a60e8ce1919b604a73d37acf163ff855db2 ;;
  esac
  echo "$sum  $file" | shasum -a 256 -c -
  scp "$file" "root@$host:/root/ks035/"
done
scp "$M/recipient" "root@$host:/root/ks035/"
EOF
```

Use the approved SSH alias. Enter the existing backup identity path on the Mac. Expect two OK checks. The separate classic rollback key may produce an age compatibility warning. Only its public recipient goes to the host. Keep the private directory on encrypted storage.

### 5. Host · Verify and compare before stopping services

```bash
bash -euo pipefail <<'EOF'
cd /root/ks035
umask 077
age -R recipient </dev/null >/dev/null
arch=$(dpkg --print-architecture)
for v in 4 5; do
  case "$v-$arch" in
    4-amd64) sum=d039fc9aa40e111c2c2934b4544b302ffc6e6bb5ccd804990ba748e513dedae0 ;;
    4-arm64) sum=73e03c51f350e9c1c45eb948f4ade38030162736811deea8bfb1353838af96a2 ;;
    5-amd64) sum=0a8c498dee09e3fbecc89586f26faa9990beaca7c03a27ee047de530475fca98 ;;
    5-arm64) sum=6519646e439a17dcc5074322fc146a60e8ce1919b604a73d37acf163ff855db2 ;;
    *) exit 1 ;;
  esac
  pkg=keelstead-v0.3.$v-rc.1-linux-$arch.tar.gz
  echo "$sum  $pkg" | sha256sum -c -
  mkdir "$v"
  tar xzf "$pkg" -C "$v"
  (cd "$v"; sha256sum -c --strict SHA256SUMS)
  for b in keelstead keelstead-agent; do
    test "$("$v/$b" version)" = "$b v0.3.$v-rc.1"
  done
done
echo 4d8cbcf2058aa31f676af57045b17510a2e89215 | cmp - 4/REVISION
test "$(4/keelstead-api version)" = "keelstead-api v0.3.4-rc.1"
hash=0e4d14367d101e91fab9858f016048c191ff7dfe3737788df5b1e0f9b9584395
echo "$hash  5/dashboard.json" | sha256sum -c -
printf '%s\ndashboard-sha256=%s\n' 5249829db67d0bee5d51542b56779d07d95ba860 "$hash" | cmp - 5/REVISION
test "$(5/keelstead-api version)" = "keelstead-api v0.3.5-rc.1 dashboard-sha256=$hash"
for b in keelstead keelstead-agent keelstead-api; do cmp "4/$b" "/usr/local/bin/$b"; done
for f in 4/*.service 4/*.socket; do cmp "$f" "/etc/systemd/system/${f##*/}"; done
for f in sysusers tmpfiles; do
  cmp "4/keelstead-api.$f" "/etc/$f.d/keelstead-api.conf"
  cmp "4/keelstead-api.$f" "5/keelstead-api.$f"
done
echo 'Both packages verified and baseline matched'
EOF
```

Expect all files OK and the final match message. Stop on any local modification.

### 6. Host · Save checks for both directions

```bash
bash -euo pipefail <<'EOF'
umask 077
cat >/root/ks035/checks <<'CHECKS'
umask 077
export LC_ALL=C
W=/root/ks035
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
capture_set() {
  local phase=$1 out="$W/$1" id
  frozen
  idle paused
  mkdir -m 700 "$out"
  keelstead audit export >"$out/audit.jsonl"
  chmod 0600 "$out/audit.jsonl"
  keelstead backup create | tee "$out/capture"
  grep -qx 'Scope: host' "$out/capture"
  id=$(awk '/^Backup: /{print $2}' "$out/capture")
  keelstead backup verify "$id"
  printf '%s\n' "$id" >"$out/id"
  systemctl stop keelstead-password.socket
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
  files+=(usr/local/bin/keelstead-api etc/{sysusers,tmpfiles}.d/keelstead-api.conf
            "root/ks035/$phase/audit.jsonl")
  tar cf - "${files[@]}" | age -R "$W/recipient" -o "$out/control.age"
  (cd "$D/backups/$id" && sha256sum archive.tar.age receipt.json) >"$out/SHA256SUMS"
  cd "$out"
  sha256sum control.age id >>SHA256SUMS
  cat SHA256SUMS
}
resume_work() {
  keelstead agent resume
  idle running
  while read -r t; do systemctl start "$t"; done <"$W/timers"
  timers >"$W/resumed"
  cmp "$W/resumed" "$W/timers"
}
swap_set() {
  local v=$1
  frozen
  closed
  for unit in agent.service password.socket; do
    test "$(systemctl show -p ActiveState --value "keelstead-$unit")" = inactive
  done
  cd "$W/$v"
  sha256sum -c --strict SHA256SUMS
  for f in keelstead keelstead-agent keelstead-api; do
    install -m 755 "$f" "/usr/local/bin/$f"
  done
  install -m 644 *.service *.socket "$U/"
  systemctl daemon-reload
  systemctl start keelstead-password.socket keelstead-agent.service
  idle paused
  closed
  for f in keelstead keelstead-agent keelstead-api; do
    test "$("$f" version)" = "$("./$f" version)"
  done
  keelstead doctor
}
CHECKS
bash -n /root/ks035/checks
EOF
```

Expect silent syntax success. The helper writes private snapshots, checks readiness, queue 4 and inventory 25, saves both recovery sets and swaps only software. The companion sockets and agent must be stopped for the swap.

## Gate C · Drain and preserve the baseline

Obtain permission to freeze automated and direct writers and pause jobs. Hold CI and operator submissions at their sources. Resolve holds and wait for running jobs or captures before continuing. Note timer activation and enablement separately. The live baseline has none.

### 7. Host · Record timers, then freeze

```bash
bash -euo pipefail <<'EOF'
source /root/ks035/checks

closed
idle running
snapshot before 4
sha256sum /etc/caddy/Caddyfile >"$W/customer.sha256"
test ! -e "$W/timers"
timers >"$W/timers"
systemctl list-unit-files --no-legend --no-pager 'keelstead-backup-*.timer' |
  awk '$2=="enabled"{print $1}' | sort >"$W/enabled"
comm -23 "$W/enabled" "$W/timers" >"$W/dormant"
while read -r t; do systemctl stop "$t"; done <"$W/timers"
frozen
keelstead backup history
EOF
```

Check both HTTPS responses, saved job IDs and states, containers, revisions and health. Inspect `dormant` before reboot. If a running capture remains, let it finish before the next block. Never recreate the original timer lists.

### 8. Host · Save the pre-upgrade recovery set

```bash
bash -euo pipefail <<'EOF'
source /root/ks035/checks

frozen
idle running
keelstead agent pause
idle paused
snapshot drained 4
cmp "$W/before.jobs" "$W/drained.jobs"
cmp "$W/before.sites" "$W/drained.sites"
capture_set old
EOF
```

Expect a verified host capture, then four checksums. The agent is stopped. Sites should continue serving. Do not replace any programs until block 9 passes.

### 9. Mac · Operator verifies the off-host copies for either direction

```bash
bash -euo pipefail <<'EOF'
umask 077
M="$HOME/ks035-review"
host=$(cat "$M/host")
read -r -p 'Recovery set (old or rc): ' phase </dev/tty
case "$phase" in old|rc) ;; *) exit 1 ;; esac
p="$M/$phase"
mkdir -m 700 "$p"
src="root@$host:/root/ks035/$phase"
for f in control.age id SHA256SUMS; do scp "$src/$f" "$p/"; done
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

grep -Fx "root/ks035/$phase/audit.jsonl" "$p/members"
for b in keelstead keelstead-agent keelstead-api; do
  grep -Fx "usr/local/bin/$b" "$p/members"
done
EOF
```

Enter `old` on Day 1 or `rc` on Day 2. Compare the checksum list to the console. Expect all OK, a verified manifest for the matching ID and all requested members. Inspect the private listing for units, settings and database sidecars. Keep both encrypted sets and keys separate. Use the matching verified package for software rollback.

## Gate D · Install the candidate

Obtain approval after both copies pass. Keep direct changes and CI frozen until the comparison passes. Queue and inventory formats must stay unchanged.

### 10. Host · Install and compare before resuming

```bash
bash -euo pipefail <<'EOF'
source /root/ks035/checks

swap_set 5
snapshot upgraded 4
cmp "$W/drained.jobs" "$W/upgraded.jobs"
cmp "$W/drained.sites" "$W/upgraded.sites"
sha256sum -c "$W/customer.sha256"
EOF
```

Expect all three candidate versions, the expected API fingerprint, paused dispatch, both site responses unchanged, matching jobs and sites, and 9443 closed. Backup records change the inventory hash.

### 11. Host · Restore dispatch and active timers

```bash
bash -euo pipefail <<'EOF'
source /root/ks035/checks

resume_work
keelstead doctor
EOF
```

Expect running dispatch and the same active timers. Resume ordinary producers only as agreed. Keep unrelated site changes out of the rehearsal.

## Gate E · Operator and management

Obtain approval to initialize the operator if needed and enable management. First creation persists after rollback. The operator must enter the password directly in a private interactive terminal. Skip creation on a lab guest with an existing operator. Never reset it as part of this procedure.

### 12. Host · Operator only, first creation

```bash
keelstead operator create
```

Expect two hidden prompts and success. Stop on an unexpected existing account.

### 13. Host · Enable the loopback dashboard

```bash
bash -euo pipefail <<'EOF'
source /root/ks035/checks

keelstead api enable | tee "$W/probe"
since=$(date -u +%FT%T.%NZ)
keelstead api enable
journalctl -u caddy.service --since "$since" --no-pager
test "$(ss -H -ltn 'sport = :9443' | awk '{print $4}')" = '127.0.0.1:9443'
systemctl is-enabled keelstead-api.socket keelstead-agent.service keelstead-password.socket
keelstead doctor
EOF
```

Expect identical URLs and fingerprint, no second reload, the sockets and agent enabled, healthy sites and a clean doctor. Verify the external HTTPS monitor.

## Gate F · One planned reboot

The operator must open the hosting provider console and approve downtime first. Confirm the package and backup copies remain available. Review `dormant` and ensure no unplanned timer will run after boot. This procedure temporarily disables only enabled-but-stopped timers and re-enables them without starting them in block 15.

### 14. Host · Reboot once

```bash
bash -euo pipefail <<'EOF'
source /root/ks035/checks

idle running
timers >"$W/preboot"
cmp "$W/preboot" "$W/timers"
cat /proc/sys/kernel/random/boot_id >"$W/boot"
while read -r t; do systemctl disable "$t"; done <"$W/dormant"
date -u
systemctl reboot
EOF
```

SSH disconnects. Never repeat on a lost connection. Watch the console. Record the outage. If boot fails, stop testing and recover through the console.

### 15. Host · After reconnect, prove a new boot

```bash
bash -euo pipefail <<'EOF'
source /root/ks035/checks

test "$(cat /proc/sys/kernel/random/boot_id)" != "$(cat "$W/boot")"
systemctl is-active docker postgresql@16-main caddy keelstead-agent keelstead-password.socket keelstead-api.socket
idle running
timers >"$W/boot.timers"
cmp "$W/timers" "$W/boot.timers"
while read -r t; do systemctl enable "$t"; done <"$W/dormant"
snapshot booted 4
cmp "$W/drained.jobs" "$W/booted.jobs"
cmp "$W/drained.sites" "$W/booted.sites"
test "$(ss -H -ltn 'sport = :9443' | awk '{print $4}')" = '127.0.0.1:9443'
keelstead doctor
cat "$W/probe"
EOF
```

Expect six active units, changed boot ID, original timer states, same jobs and both releases healthy. Compare worker groups, scheduler, container bindings and site responses. The API starts on demand. An unexpected job or timer requires investigation.

## Gate G · Tunnel and one real backup

Obtain approval for operator access, the selected domain and one site backup. Set `export KS_HOST=keelstead-vps` if that is the SSH alias approved and saved in block 4. Otherwise supply the approved alias. Without the variable, the prompt defaults to the saved alias. The reviewer needs a known host key and working noninteractive SSH access. Do not forward any public interface.

### 16. Mac · Reviewer verifies the profile CA and holds open the tunnel

```bash
bash -euo pipefail <<'EOF'
M="$HOME/ks035-review"
approved=$(cat "$M/host")
host=${KS_HOST:-}
if [[ -z "$host" ]]; then
  read -r -p "Approved SSH alias [$approved]: " host </dev/tty
  host=${host:-$approved}
fi
[[ -n "$host" && "$host" == "$approved" ]] || { echo 'SSH alias differs from block 4' >&2; exit 1; }
scp -o BatchMode=yes "root@$host:/var/lib/caddy/.local/share/caddy/pki/authorities/local/root.crt" "$M/review.crt"
openssl x509 -in "$M/review.crt" -outform DER | shasum -a 256
ssh -N -o BatchMode=yes -o ExitOnForwardFailure=yes -o ServerAliveInterval=30 \
  -L 127.0.0.1:9443:127.0.0.1:9443 "root@$host"
EOF
```

Expect the exact fingerprint from block 15. On mismatch close the tunnel. Keep this terminal open. Follow the [profile-only trust instructions](INSTALLATION.md#reach-the-probe-from-a-workstation). Never trust the CA system-wide. Use the exact printed Dashboard origin. The operator signs in manually. Confirm the two sites, refresh a deep link and return to the selected Overview.

### 17. Host · Capture a quiet comparison window

```bash
bash -euo pipefail <<'EOF'
source /root/ks035/checks

idle running
test ! -e "$W/browser.before"
keelstead job list >"$W/browser.before"
keelstead audit export >"$W/audit.before"
keelstead backup history | tee "$W/history.before"
find "$D/backups" -mindepth 1 -maxdepth 1 -type d -printf '%f\n' | sort >"$W/files.before"
EOF
```

Check for an active limit or competing backup. Choose a quiet period outside timers. Preserve the boot snapshot as the reference. Only the single approved backup may add a queue entry during this comparison. Compare domain, UUID and revision. Cancel once, then confirm there is no new request. Open Back up again. **The operator double-clicks Start backup once by hand.** Do not script the click, suppress a response or repeat the action. Wait for success. Record the displayed job UUID privately. If uncertain stop and inspect history.

### 18. Host · Match one accepted job to one verified archive

```bash
bash -euo pipefail <<'EOF'
source /root/ks035/checks

idle running
keelstead job list >"$W/browser.after"
keelstead audit export >"$W/audit.after"
keelstead backup history >"$W/history.after"
find "$D/backups" -mindepth 1 -maxdepth 1 -type d -printf '%f\n' | sort >"$W/files.after"
cd "$W"
python3 - <<'PY'
import json,re,sqlite3
from pathlib import Path
def lines(name):
    return Path(name).read_text().splitlines()
def jobs(phase):
    return {r["ID"]:r for r in json.loads(Path("browser."+phase).read_text())["Jobs"]}
old,new=jobs("before"),jobs("after")
# The CLI shows only 50 recent jobs. Compare the complete queue separately.
job,=new.keys()-old.keys()
prior=dict(line.split() for line in lines("booted.jobs"))
with sqlite3.connect("file:/var/lib/keelstead/queue.db?mode=ro",uri=True) as db:
    current=dict(db.execute("select id,state from requests"))
if job in prior or current!={**prior,job:"succeeded"}:
    raise SystemExit("The queue changed beyond the single expected backup. Inspect before continuing.")
row=new[job]
if (row["Operation"],row["State"])!=("backup","succeeded"): raise SystemExit("Unexpected outcome")
events=[json.loads(x) for x in lines("audit.after") if x.strip()]
mine=[x for x in events if x.get("jobId")==job]
accepted,=[e for e in mine if e["event"]=="backup.accepted"]
done,=[e for e in mine if e["event"]=="backup.transition" and e["outcome"]=="succeeded"]
archive,=set(lines("files.after"))-set(lines("files.before"))
if archive!=row["Result"] or not re.fullmatch("[0-9a-f-]{36}",archive): raise SystemExit("Archive mismatch")
entry,=set(lines("history.after"))-set(lines("history.before"))
if archive not in entry or "complete" not in entry: raise SystemExit("History mismatch")
print("Job",job,"domain",row["Domain"],"revision",row["ExpectedRevision"],"archive",archive)
print(entry)
Path("browser.archive").write_text(archive+chr(10))
PY
keelstead backup verify "$(cat browser.archive)"
EOF
```

Expect the exact dashboard job, domain, revision and one matching successful site archive. Inspect the refreshed timestamp. The archive UUID differs from the job UUID. Sign out and check protected data clears.

## Gate H · Two real session deadlines

Get approval for two fresh browser profiles and the overnight window. **Before running block 19, get explicit approval to download Playwright’s Firefox build (about 100 MB)** along with Playwright Core and any supporting browser files. The operator enters each password personally. No saved passwords, browser sync, traces, network exports or shared profiles. Keep cookies, proofs and all other session data inside each profile.

**Day 1, idle first.** In a new dedicated Firefox profile trust only the verified CA from block 16. Sign in by hand and leave Sites visible for 30 minutes. No extra tab or session checks. At the displayed server deadline the page should lock. The operator checks that a refresh requires login and a protected read such as `/api/v1/environments` returns 401 in that profile. Record UTC times and status only. Close the profile.

**Schedule the active test so the operator is awake at the 12-hour mark.** For example, sign in at 20:00 local time on Day 1 and check expiry at 08:00 on Day 2. Allow time for the manual idle test first. Keep the Mac plugged in with the lid open overnight, even when using `caffeinate`.

**Active test.** Prepare the following isolated runner on the Mac before starting the clock. Use Node 24.16.0, npm 11.17.0 and the same pinned Playwright Core archive as the lab. Run in a local terminal with debug logging and tracing off.

### 19. Mac · Prepare the dedicated headed browser

```bash
bash -euo pipefail <<'EOF'
umask 077
cd "$HOME/ks035-review"
mkdir active
cd active
npm pack playwright-core@1.66.0 --ignore-scripts --silent
test "$(openssl dgst -sha512 -binary playwright-core-1.66.0.tgz | openssl base64 -A)" = 'VjAtmvoI0E5oNYeas7l4sVNybr2Q0fW67YLQGdXQgYvG4YV2DivtSDRaKnVuJuRYhqE6lBs/Mbq7B0FELupSjA=='
tar xzf playwright-core-1.66.0.tgz
node package/cli.js install firefox
cat >active.cjs <<'JS'
const {firefox}=require('./package')
const {setTimeout:sleep}=require('node:timers/promises')
const fs=require('node:fs')
async function monitor(){
  const ctx=await firefox.launchPersistentContext('night-profile',{
    headless:false, acceptDownloads:false, firefoxUserPrefs:{
      'signon.rememberSignons':false, 'browser.sessionstore.resume_from_crash':false
    }
  })
  const page=ctx.pages()[0]
  page.setDefaultTimeout(15000)
  let start=0
  const approved=/^https:\/\/ks-[0-9a-f-]{36}\.localhost:9443$/
  const stamp=r=>fs.appendFileSync('times',new Date().toISOString()+' '+r.status()+'\n')
  const belongs=(r,path)=>approved.test(new URL(r.url()).origin)&&new URL(r.url()).pathname===path
  console.log('Import the approved CA in this window only. Open Dashboard and sign in manually.')
  const login=await page.waitForResponse(r=>belongs(r,'/api/v1/login')&&r.status()===200,{timeout:0})
  start=Date.now()
  stamp(login)
  const origin=new URL(login.url()).origin
  await page.locator('a.domain').first().waitFor()
  for(let n=1;n<=71;n++){
    const due=start+n*600000
    await sleep(Math.max(0,due-Date.now()))
    if(Date.now()-due>60000||new URL(page.url()).origin!==origin||ctx.pages().length!==1) throw Error()
    const list=n%2===0
    const target=list?page.locator('a.nav'):page.locator('a.domain').first()
    const [response]=await Promise.all([
      page.waitForResponse(r=>{
        const u=new URL(r.url())
        return u.origin===origin&&(list?u.pathname==='/api/v1/environments':
          /^\/api\/v1\/environments\/[0-9a-f-]{36}$/.test(u.pathname))
      }),
      target.click()
    ])
    stamp(response)
    if(response.status()!==200) throw Error()
  }
  await sleep(Math.max(0,start+43200000-Date.now()))
  console.log('Check expiry manually. Keep the window open for the operator.')
}
monitor().catch(()=>{console.error('Measurement interrupted. Stop and review. Do not retry automatically.')})
JS
node --check active.cjs
EOF
```

Expect the pinned Firefox installation and no syntax errors. No profile from the idle test is reused.

### 20. Mac · Operator runs the overnight browser in the foreground

```bash
bash -euo pipefail <<'EOF'
cd "$HOME/ks035-review/active"
test ! -e night-profile && test ! -e times || exit 1
unset DEBUG PWDEBUG NODE_DEBUG
caffeinate -i node active.cjs
EOF
```

Keep this terminal and the dedicated window open. Use the same tab to trust the verified CA, open the exact Dashboard URL and sign in by hand. Return to Sites, close any settings tabs and leave the window alone. No automatic sign-in. The runner clicks only a site link and Sites alternately every ten minutes. A successful HTTP status from a protected read, rather than a session challenge, proves continuing access.

**Overnight.** Keep block 2 and the tunnel running. No unattended remediation. An outage on these owner-only sites fails the test and is handled at the next operator check. Do not enable this overnight exception for customer workloads.

**Day 2.** Expect 72 timestamp/status lines in the private `times` file, one login and 71 successful reads through 11 h 50 min. Inspect for gaps and non-200 results. At the 12-hour deadline confirm the protected page clears despite recent use. The operator checks a protected read for 401 and a fresh login prompt manually. Close Firefox. A dropped tunnel, sleep, missed read or new login invalidates this measurement. Log only times and status. Do not extend an approved overnight window automatically.

## Gate I · Day 2 return to v0.3.4-rc.1

Get rollback approval, freeze producers again, settle all work and compare jobs before pausing. If the server is unhealthy follow the recovery rules immediately.

### 21. Host · Freeze and disable with the candidate CLI

```bash
bash -euo pipefail <<'EOF'
source /root/ks035/checks

idle running
timers >"$W/day2.timers"
cmp "$W/timers" "$W/day2.timers"
while read -r t; do systemctl stop "$t"; done <"$W/timers"
frozen
idle running
keelstead agent pause
idle paused
keelstead api disable
closed
since=$(date -u +%FT%T.%NZ)
keelstead api disable
journalctl -u caddy.service --since "$since" --no-pager
closed
sha256sum -c "$W/customer.sha256"
snapshot current 4
cmp "$W/before.sites" "$W/current.sites"
EOF
```

Expect no listener, no reload for the repeated disable, exact original customer routes, matching releases and the new backup job still present. Close the SSH tunnel. Stop on mismatch.

### 22. Host · Preserve the current recovery set

```bash
bash -euo pipefail <<'EOF'
source /root/ks035/checks
capture_set rc
EOF
```

Expect the verified full backup and encrypted set. **Repeat Mac block 9 with rc.** Verify both copies before block 23. Keep current job, audit and archive records.

### 23. Host · Reinstall only original programs and units

```bash
bash -euo pipefail <<'EOF'
source /root/ks035/checks

swap_set 4
snapshot rollback 4
cmp "$W/current.jobs" "$W/rollback.jobs"
cmp "$W/current.sites" "$W/rollback.sites"
sha256sum -c "$W/customer.sha256"
keelstead backup verify "$(cat "$W/browser.archive")"
keelstead backup verify "$(cat "$W/rc/id")"
keelstead audit export >"$W/audit.final"
EOF
```

Require original software versions, queue 4, inventory 25, both archives verified, exact current jobs and customer sites, API off. Do not overwrite queue.db or inventory with a pre-upgrade copy. Never remove the operator account by editing SQLite.

### 24. Host · Resume and compare final state

```bash
bash -euo pipefail <<'EOF'
source /root/ks035/checks

resume_work
closed
snapshot final 4
cmp "$W/rollback.jobs" "$W/final.jobs"
cmp "$W/current.sites" "$W/final.sites"
sha256sum -c "$W/customer.sha256"
keelstead doctor
systemctl list-unit-files --no-legend --no-pager 'keelstead-backup-*.timer' |
  awk '$2=="enabled"{print $1}' | sort >"$W/final.enabled"
cmp "$W/enabled" "$W/final.enabled"
date -u
EOF
```

Expect no replay, healthy sites and original timer states. Resume approved CI and direct submissions. Stop monitoring. Report UTC times, requests and failures by phase, outage duration, dispatch pauses and final health. Leave the operator account, backup records and recovery sets intact. Review before closure.

## Recovery and stop rules

- On an unexpected listener, customer failure, mismatched identity, damaged data or lost or duplicated work, stop the rehearsal. Preserve logs privately. The overnight exception only changes the time of operator response. Never try another backup to resolve uncertainty.
- If the original software is intact and a freeze fails, resolve outstanding work and check timer state. Before resuming, restart the original password socket and agent if stopped, verify health and use the saved active timer list. If block 14 was interrupted, check `dormant` and restore its original enablement without starting those timers.
- On a partial swap, do not start a mixed set. Preserve both databases and stop producers. With management already closed, all work settled, agent and management units stopped and both packages verified, use `swap_set 4` from the saved checks to reinstall the original set. If management may be enabled, first complete the matching candidate installation and use its CLI to disable it. Never start v0.3.4 under the new overlay.
- If identities, schema checks or state integrity fail, leave dispatch paused. Escalate for data recovery before restoring any archive. Never import an old queue to fix a program failure. A failed session or backup test leaves acceptance open even after successful software rollback.
