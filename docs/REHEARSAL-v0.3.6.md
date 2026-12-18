# v0.3.6 VPS upgrade runbook

**[Completed on 18 December 2026](milestones/v0.3.6.md#vps-upgrade-complete) · Original plan for one 60–90 minute session.** Upgrade the test VPS from `v0.3.4-rc.1` through the tagged `v0.3.5` to the tagged `v0.3.6`. Finish on v0.3.6 with inventory 26 and queue 4. This is a one-way upgrade. No planned rollback, reboot, dashboard activation, operator change, site change or Node.js deployment. Leave Docker, PostgreSQL and Caddy running.

The [public guide](UPGRADE-v0.3.6.md) covers the second hop. Follow this runbook on the designated host. It does not grant access. **Get explicit operator approval at each gate, including the first read.** Stop at the first error, unexpected output or unexplained traffic failure. See [recovery and stop rules](#recovery-and-stop-rules). Do not paste several blocks together.

**Keep the shared Mac checkout unchanged from Gate A until the reviewer accepts block 18.** Leave `dev` checked out. No edits, commits, checkouts or version bumps. Blocks 4, 9 and 13 use `go run` from this checkout and require `keelstead v0.3.6`. Defer v0.3.7 implementation until the VPS upgrade is recorded.

- **Reviewer** coordinates VPS access, runs every Host block except 15, runs the Mac monitor and package checks, and records UTC times. The reviewer waits during block 15 and reviews its output with the operator before starting block 16. The author session stays off the VPS.
- **Operator** runs Mac blocks 9 and 13 with the recovery identity and passphrase. The operator personally runs Host block 15 in their own interactive SSH terminal and types `yes` after checking the prompt. No secrets in chat, environment variables or logs. Keep independent provider console access available. On the Mac use the reviewed repository root, the approved SSH alias `keelstead-vps`, encrypted storage, Go 1.26.12, Python 3.9+, Git, age and the reviewed release archives. Have the operator confirm the alias before use.
- Use **only** new private evidence directories `/root/ks036` and `~/ks036-review`. Never read, overwrite or delete the ks034 or ks035 recovery sets. Keep evidence private, including job IDs, site snapshots and audit output. Report only redacted results. Keep all evidence after this session.

| Gate | Budget | Required evidence before proceeding |
| --- | --- | --- |
| A | 5 min | Baseline matches the end of the v0.3.5 rehearsal |
| B | 10–15 min | External monitor running, packages and original installation verified |
| C | 10–15 min | Producers frozen, dispatch settled and paused, `pre` verified off-host |
| D | 5–10 min | v0.3.5 verified at inventory 25 |
| E | 5–10 min | v0.3.6 verified at inventory 25 |
| F | 15–20 min | `pre26` verified off-host, five idle minutes, approved migration and refusal check |
| G | 10–15 min | Service restored, final backup verified, monitor stopped |

## Gate A · Read-only baseline

Obtain approval for read-only checks. Compare with the [18 December rollback result](milestones/v0.3.5-rehearsal.md#live-rehearsal-passed--18-december-2026) and the [prior installation](milestones/v0.3.5.md#vps-starting-state). Record the current UTC time, job count and fingerprint in the private review log for comparison at Gate C. No staging yet.

### 1. Host · Check the starting state

```bash
bash -euo pipefail <<'EOF'
date -u +%FT%TZ
test "$(id -u)" = 0
test "$(dpkg --print-architecture)" = amd64
uname -m
test ! -e /root/ks036
test ! -L /root/ks036
for t in age python3 ss curl docker tar sha256sum timeout; do command -v "$t"; done
df -h /root /var/lib/keelstead /var/lib/keelstead/backups /run
for b in keelstead keelstead-agent keelstead-api; do
  test "$(command -v "$b")" = "/usr/local/bin/$b"
  test "$("$b" version)" = "$b v0.3.4-rc.1"
  "$b" version
done
for u in agent.service api.service api.socket password.socket password@check.service; do
  systemctl show "keelstead-$u" -p FragmentPath -p DropInPaths -p ActiveState -p UnitFileState
done
for u in docker caddy postgresql keelstead-agent keelstead-password.socket; do
  systemctl is-active "$u"
done
for u in keelstead-api.socket keelstead-api.service; do
  test "$(systemctl show "$u" -p ActiveState --value)" = inactive
done
listeners=$(ss -H -ltn 'sport = :9443')
test -z "$listeners"
keelstead doctor
keelstead agent status
keelstead site list
sha256sum /etc/caddy/Caddyfile
docker ps --no-trunc --format '{{.Names}} {{.ID}} {{.State}}' | sort
systemctl list-unit-files --type=timer --no-legend --no-pager |
  awk '$1 ~ /^keelstead-backup-.*\.timer$/ {print $1,$2}' | sort
systemctl list-timers --all --no-pager 'keelstead-backup-*'
python3 - <<'PY'
import hashlib, sqlite3
for name, expected in [('keelstead',25), ('queue',4)]:
    db=sqlite3.connect(f'file:/var/lib/keelstead/{name}.db?mode=ro',uri=True)
    version=db.execute('pragma user_version').fetchone()[0]
    if version!=expected: raise SystemExit(f'{name}: unexpected schema {version}')
    print(name, version)
rows=list(db.execute('select id,state,started,finished from requests order by id'))
if not any(i=='3eef8d9e-6952-42bd-bc51-ed2e9719e344' and s=='succeeded' for i,s,*_ in rows):
    raise SystemExit('Missing prior dashboard job or unexpected state')
for i,s,*_ in rows: print(i,s)
print('Jobs',len(rows),'SHA256',hashlib.sha256(repr(rows).encode()).hexdigest())
PY
EOF
```

Expect AMD64, standard units in `/etc/systemd/system` without overrides, all three v0.3.4-rc.1 programs, dispatch running, a healthy agent, inventory 25, queue 4, management off, no 9443 listener, clean doctor and no scheduled backups at the prior close. Expect two Docker sites at revisions 6 and 10. Confirm `hello.keelstead.dev` is public-active and `hello.keelstead.test` local-active. Explain any drift before proceeding. Budget for three [full captures and scratch space](BACKUP-RECOVERY.md#capture-space-and-receipt-checks), two control sets, temporary SQLite copies in `/run`, the packages and off-host copies. Do not prune to make room.

## Gate B · Monitor and stage

Obtain approval to monitor public HTTPS, create the evidence directories, verify packages and transfer files. Check free Mac space first. Keep the Mac awake. Use two Mac terminals and leave block 2 running until block 18.

### 2. Mac · Reviewer starts the external monitor

```bash
bash -euo pipefail <<'EOF'
umask 077
M="$HOME/ks036-review"
df -h "$HOME"
mkdir -m 700 "$M"
log="$M/https.log"
echo "$log"
echo 'hello.keelstead.test is checked on the host only (8443)'
while :; do
  now=$(date -u +%FT%TZ)
  code=$(curl --noproxy '*' -s --max-time 5 -o /dev/null -w '%{http_code}' \
    https://hello.keelstead.dev/) || code=error
  echo "$now hello.keelstead.dev $code" >>"$log"
  if test "$code" != 200; then echo "$now ALERT $code"; fi
  sleep 5
done
EOF
```

Check `tail ~/ks036-review/https.log` for consecutive 200s. No local-only hostname may appear. Record each gate's UTC boundaries. Do not run the monitor over a tunnel.

### 3. Host · Reserve the private staging directory

```bash
bash -euo pipefail <<'EOF'
umask 077
mkdir -m 700 /root/ks036
date -u +%FT%TZ
EOF
```

An existing path stops the run. Never reuse a previous session's files.

### 4. Mac · Verify all inputs before the first transfer

Use the local annotated tags [v0.3.5](milestones/v0.3.5.md#release-notes) and [v0.3.6](milestones/v0.3.6.md#release-notes). Include the original AMD64 rc.1 package to verify the installed baseline and retain a known recovery path. The classic age recipient works with the older host age. Only its public part goes to the host.

```bash
bash -euo pipefail <<'EOF'
umask 077
M="$HOME/ks036-review"
host=keelstead-vps
test -s "$M/https.log"
test ! -e "$M/host"
printf '%s\n' "$host" >"$M/host"
test "$(go run ./cmd/keelstead version)" = 'keelstead v0.3.6'
for v in 5 6; do
  case "$v" in
    5) rev=4821b917d6b19cfee8c8a7add90ec6f7133644be
       dash=b59eae46f667c7cfa7332ad1a4a68d89776732514ccca7c8800b5ad4bb049e60
       amd=dbcf7e3d8b02a2d19a345794166d6cc60f785cd6e83985009c27f1713465e575
       arm=4f6762252e9cad74d2fe7c8d14d0b152a79dc5af82f633cf50bd32b5dfb6d8ec ;;
    6) rev=9dbbc70135b6087a03f76a2ee4d9062faa512c62
       dash=81b3328befcbddf0f9dcf4f26177d115cfc67deaaaaf0d642c430c3b27f7c95d
       amd=d4f1a5ffcc162ade58f43114493bb77d3fc74b307bdb2a42a9bd52494ed84137
       arm=b9b019eb9c86d7bac8173d6db4070c011d100c9151c93475394fa68abf9237f8 ;;
  esac
  tag=v0.3.$v
  test "$(git cat-file -t "refs/tags/$tag")" = tag
  test "$(git rev-parse "refs/tags/$tag^{commit}")" = "$rev"
  note=$(git tag -l "$tag" --format='%(contents)')
  grep -Fx "dashboard.json $dash" <<<"$note"
  for arch in amd64 arm64; do
    sum=$amd
    if test "$arch" = arm64; then sum=$arm; fi
    grep -Fx "linux-$arch $sum" <<<"$note"
    file="bin/$tag/keelstead-$tag-linux-$arch.tar.gz"
    result=$(python3 scripts/package_release.py "$arch" verify "$file" "$rev" "$sum")
    test "$result" = "${file##*/} $sum $rev dashboard-sha256=$dash"
    echo "$result"
  done
done
old=bin/v0.3.4-rc.1/keelstead-v0.3.4-rc.1-linux-amd64.tar.gz
python3 scripts/package_release.py amd64 verify "$old" \
  4d8cbcf2058aa31f676af57045b17510a2e89215 d039fc9aa40e111c2c2934b4544b302ffc6e6bb5ccd804990ba748e513dedae0
if age-keygen -h 2>&1 | grep -q -- '-pq=false'; then
  age-keygen -pq=false -o "$M/control.key"
else
  age-keygen -o "$M/control.key"
fi
age-keygen -y "$M/control.key" >"$M/recipient"
scp "$old" bin/v0.3.5/keelstead-v0.3.5-linux-amd64.tar.gz \
  bin/v0.3.6/keelstead-v0.3.6-linux-amd64.tar.gz "$M/recipient" "root@$host:/root/ks036/"
EOF
```

Expect five verified packages. The first `go run` may need network access for toolchain or modules. A classic-key quantum warning from newer age is expected. Retain `control.key` securely off-host, separately from the recovery copies. It cannot open the Keelstead application archives.

### 5. Host · Verify the three AMD64 packages and the installed originals

```bash
bash -euo pipefail <<'EOF'
umask 077
cd /root/ks036
test "$(dpkg --print-architecture)" = amd64
age -R recipient </dev/null >/dev/null
for v in 4 5 6; do
  ver=v0.3.$v
  case "$v" in
    4) ver=v0.3.4-rc.1
       sum=d039fc9aa40e111c2c2934b4544b302ffc6e6bb5ccd804990ba748e513dedae0
       rev=4d8cbcf2058aa31f676af57045b17510a2e89215 ;;
    5) sum=dbcf7e3d8b02a2d19a345794166d6cc60f785cd6e83985009c27f1713465e575
       rev=4821b917d6b19cfee8c8a7add90ec6f7133644be
       dash=b59eae46f667c7cfa7332ad1a4a68d89776732514ccca7c8800b5ad4bb049e60 ;;
    6) sum=d4f1a5ffcc162ade58f43114493bb77d3fc74b307bdb2a42a9bd52494ed84137
       rev=9dbbc70135b6087a03f76a2ee4d9062faa512c62
       dash=81b3328befcbddf0f9dcf4f26177d115cfc67deaaaaf0d642c430c3b27f7c95d ;;
  esac
  pkg=keelstead-$ver-linux-amd64.tar.gz
  echo "$sum  $pkg" | sha256sum -c -
  mkdir "$v"
  tar xzf "$pkg" -C "$v"
  (cd "$v"; sha256sum -c --strict SHA256SUMS)
  for b in keelstead keelstead-agent; do test "$("$v/$b" version)" = "$b $ver"; done
  if test "$v" = 4; then
    echo "$rev" | cmp - "$v/REVISION"
    test ! -e "$v/dashboard.json"
    test "$("$v/keelstead-api" version)" = "keelstead-api $ver"
  else
    echo "$dash  $v/dashboard.json" | sha256sum -c -
    printf '%s\ndashboard-sha256=%s\n' "$rev" "$dash" | cmp - "$v/REVISION"
    test "$("$v/keelstead-api" version)" = "keelstead-api $ver dashboard-sha256=$dash"
  fi
  for f in sysusers tmpfiles; do cmp "$v/keelstead-api.$f" "/etc/$f.d/keelstead-api.conf"; done
done
for b in keelstead keelstead-agent keelstead-api; do cmp "4/$b" "/usr/local/bin/$b"; done
for f in 4/*.service 4/*.socket; do cmp "$f" "/etc/systemd/system/${f##*/}"; done
echo 'All packages verified. Original installation matched.'
EOF
```

Stop on any difference. Directories `4`, `5` and `6` must remain intact. In particular `/root/ks036/5/keelstead` is the saved v0.3.5 CLI.

### 6. Host · Save the checks and recovery helpers

This block defines functions only. `snapshot` compares both sites and their live revision headers, containers, Caddyfile, server and operator identity, every queue request and its execution timestamps. `save_set` uses SQLite online backups under a producer freeze so the agent can remain running. It encrypts those copies with the programs, settings, units and audit export. Only temporary database copies under a fresh private directory in `/run` are removed when capture exits. The separate host archive covers application data. No live database files are replaced.

```bash
bash -euo pipefail <<'EOF'
umask 077
set -C
cat >/root/ks036/checks <<'CHECKS'
umask 077
export LC_ALL=C
W=/root/ks036
D=/var/lib/keelstead
U=/etc/systemd/system
stamp() { date -u "+%FT%TZ $1" | tee -a "$W/events"; }
idle() {
  local i
  for i in {1..30}; do
    if timeout 3 keelstead agent status >"$W/status.json" 2>"$W/status.err"; then break; fi
    if test "$i" = 30; then cat "$W/status.err" >&2; return 1; fi
    sleep 1
  done
  cat "$W/status.json"
  python3 - "$W/status.json" "$1" <<'PY'
import json,sys
s=json.load(open(sys.argv[1]))['Status']
if s['Paused'] != (sys.argv[2]=='paused') or any(s.get(k) for k in
    ('Active','Backup','Queued','Incompatible','Holds','Stopping','BlockedID','BlockReason','Waits')):
    raise SystemExit('Unexpected pause state or unsettled work')
PY
}
closed() {
  local u sockets
  for u in keelstead-api.socket keelstead-api.service; do
    test "$(systemctl show -p ActiveState --value "$u")" = inactive
  done
  if test -e /etc/keelstead/api.state; then printf off | cmp - /etc/keelstead/api.state; fi
  sockets=$(ss -H -ltn 'sport = :9443')
  test -z "$sockets"
  echo 'Management off and 9443 closed'
}
active_timers() {
  systemctl list-units --state=active --plain --no-legend --no-pager 'keelstead-backup-*.timer' |
    awk '{print $1}' | sort
}
enabled_timers() {
  systemctl list-unit-files --type=timer --no-legend --no-pager |
    awk '$1 ~ /^keelstead-backup-.*\.timer$/ && $2=="enabled"{print $1}' | sort
}
frozen() {
  active_timers >"$W/active.now"
  test ! -s "$W/active.now"
  systemctl list-units --state=active,activating,deactivating --plain --no-legend --no-pager \
    'keelstead-backup-*.service' 'keelstead-password@*.service' >"$W/helpers.now"
  if test -s "$W/helpers.now"; then cat "$W/helpers.now"; return 1; fi
}
state() {
  python3 - "$D" "$1" "$2" <<'PY'
import hashlib, json, sqlite3, sys
root, prefix, schema=sys.argv[1:]
def checked(name,expected):
    db=sqlite3.connect(f'file:{root}/{name}.db?mode=ro',uri=True)
    actual=db.execute('pragma user_version').fetchone()[0]
    if actual!=expected or db.execute('pragma integrity_check').fetchall()!=[('ok',)] or db.execute('pragma foreign_key_check').fetchone():
        raise SystemExit(f'{name}: unexpected schema {actual} or failed integrity check')
    print(name,actual,'ok')
    return db
s=checked('keelstead',int(schema))
q=checked('queue',4)
ids=s.execute('select id from server').fetchall()
op=q.execute('select id,enabled,generation from operator').fetchall()
if len(ids)!=1 or len(op)!=1: raise SystemExit('Unexpected server or operator count')
print('Server',ids[0][0])
with open(prefix+'.identity','x') as out: json.dump([ids,op],out)
jobs=list(q.execute('select id,state,started,finished from requests order by id'))
with open(prefix+'.jobs','x') as out: json.dump(jobs,out)
print('Jobs',len(jobs),'SHA256',hashlib.sha256(repr(jobs).encode()).hexdigest())
PY
}
snapshot() {
  local p="$W/$1" b u domain mode rev port code got f
  local -a opts
  stamp "$1"
  idle "$4"
  closed
  for u in docker caddy postgresql keelstead-agent keelstead-password.socket; do
    systemctl is-active "$u"
  done
  test ! -e "$p.versions"
  for b in keelstead keelstead-agent keelstead-api; do
    cmp "$W/$2/$b" "/usr/local/bin/$b"
    test "$("$b" version)" = "$("$W/$2/$b" version)"
    "$b" version >>"$p.versions"
  done
  cat "$p.versions"
  state "$p" "$3"
  keelstead site list | tee "$p.sites"
  awk 'NR>1{print $1,$6,$5}' "$p.sites" | sort >"$p.routes"
  awk 'NR==1 && $1=="hello.keelstead.dev" && $2=="public-active"{a=1}
       NR==2 && $1=="hello.keelstead.test" && $2=="local-active"{b=1}
       END{exit !(NR==2 && a && b)}' "$p.routes"
  while read -r domain mode rev; do
    port=443
    opts=(--noproxy '*')
    if test "$mode" = local-active; then
      port=8443
      opts+=(--cacert /var/lib/caddy/.local/share/caddy/pki/authorities/local/root.crt)
    fi
    code=$(curl -fsS --max-time 10 "${opts[@]}" --resolve "$domain:$port:127.0.0.1" \
      -D - -o /dev/null -w '%{http_code}\n' "https://$domain:$port/")
    test "$(tail -1 <<<"$code")" = 200
    got=$(awk 'tolower($1)=="x-keelstead-revision:" {gsub(/\r/,"",$2);print $2}' <<<"$code")
    test "$got" = "$rev"
    echo "$domain HTTPS 200 revision $rev"
  done <"$p.routes"
  docker ps -a --no-trunc --format '{{.Names}} {{.ID}} {{.State}}' | sort >"$p.containers"
  sha256sum /etc/caddy/Caddyfile | tee "$p.caddy"
  if test "$1" != before; then
    for f in jobs identity sites routes containers caddy; do cmp "$W/before.$f" "$p.$f"; done
  fi
  keelstead doctor
}
capture() {
  local out="$W/$1" id
  mkdir -m 700 "$out"
  keelstead backup create | tee "$out/capture"
  grep -qx 'Scope: host' "$out/capture"
  id=$(awk '/^Backup: /{print $2}' "$out/capture")
  [[ "$id" =~ ^[a-f0-9-]{36}$ ]]
  keelstead backup verify "$id" | tee "$out/verify"
  echo "$id" >"$out/id"
}
save_set() (
  local out="$W/$1" id tmp
  frozen
  idle paused
  closed
  capture "$1"
  id=$(cat "$out/id")
  sha256sum "$D/keelstead.db" >"$out/inventory.sha256"
  keelstead audit export >"$out/audit.jsonl"
  chmod 600 "$out/audit.jsonl"
  tmp=$(mktemp -d /run/ks036.XXXXXXXX)
  trap 'rm -f "$tmp"/{keelstead,queue}.db{,-shm,-wal,-journal}; rmdir "$tmp"' EXIT
  python3 - "$D" "$tmp" <<'PY'
import sqlite3,sys
for name,version in [('keelstead',25),('queue',4)]:
    src=sqlite3.connect(f'file:{sys.argv[1]}/{name}.db?mode=ro',uri=True)
    dest=sqlite3.connect(f'{sys.argv[2]}/{name}.db')
    src.backup(dest)
    src.close()
    if dest.execute('pragma journal_mode=delete').fetchone()!=('delete',):
        raise SystemExit('Recovery copy still needs a WAL')
    if dest.execute('pragma user_version').fetchone()[0]!=version or dest.execute('pragma integrity_check').fetchall()!=[('ok',)] or dest.execute('pragma foreign_key_check').fetchone():
        raise SystemExit('Invalid recovery database')
    dest.close()
PY
  cd /
  files=(usr/local/bin/keelstead usr/local/bin/keelstead-agent usr/local/bin/keelstead-api
    etc/systemd/system/keelstead-* etc/keelstead etc/caddy
    etc/{sysusers,tmpfiles}.d/keelstead-api.conf var/lib/keelstead/backup-attempts
    "root/ks036/$1/audit.jsonl")
  if test -f "$D/Caddyfile.previous"; then files+=(var/lib/keelstead/Caddyfile.previous); fi
  tar cf - "${files[@]}" -C "$tmp" keelstead.db queue.db | age -R "$W/recipient" -o "$out/control.age"
  (cd "$D/backups/$id"; sha256sum archive.tar.age receipt.json) >"$out/SHA256SUMS"
  cd "$out"
  sha256sum control.age id >>SHA256SUMS
  sha256sum -c inventory.sha256
  frozen
  idle paused
  cat SHA256SUMS
)
swap_set() (
  local v=$1 u b
  frozen
  closed
  for u in agent.service password.socket; do
    test "$(systemctl show -p ActiveState --value "keelstead-$u")" = inactive
  done
  cd "$W/$v"
  sha256sum --check --strict SHA256SUMS
  for b in keelstead keelstead-agent keelstead-api; do
    install -m 755 "$b" "/usr/local/bin/$b"
    cmp "$b" "/usr/local/bin/$b"
  done
  install -m 644 *.service *.socket "$U/"
  systemctl daemon-reload
  systemctl start keelstead-password.socket keelstead-agent.service
  idle paused
  closed
)
install_hop() {
  frozen
  idle paused
  closed
  state "$W/enter-$1" 25
  cmp "$W/before.jobs" "$W/enter-$1.jobs"
  cmp "$W/before.identity" "$W/enter-$1.identity"
  systemctl stop keelstead-password.socket keelstead-agent.service
  swap_set "$1"
  snapshot "installed-$1" "$1" 25 paused
}
resume_work() {
  local t
  idle paused
  frozen
  keelstead agent resume
  stamp dispatch-resumed
  idle running
  while read -r t; do systemctl start "$t"; done <"$W/timers"
  active_timers >"$W/resumed"
  enabled_timers >"$W/resumed.enabled"
  cmp "$W/timers" "$W/resumed"
  cmp "$W/enabled" "$W/resumed.enabled"
}
CHECKS
bash -n /root/ks036/checks
EOF
```

Expect silent syntax success. The timer filter is the [systemd 255 correction](milestones/v0.3.5-rehearsal.md#live-rehearsal-passed--18-december-2026) from `f93cfce`. Listing all timer unit files before filtering handles an empty set under `pipefail`.

## Gate C · Freeze and save pre

Obtain approval to freeze CI, direct commands, automated producers and application writes, stop active backup timers, pause dispatch and create the encrypted `pre` set. Leave HTTPS serving. Wait for accepted work and any active timer captures to settle. Resolve reviews and holds before proceeding. An operator pause alone does not prevent new submissions.

### 7. Host · Preserve timer states and check the drained queue

```bash
bash -euo pipefail <<'EOF'
source /root/ks036/checks
test ! -e "$W/timers"
active_timers >"$W/timers"
enabled_timers >"$W/enabled"
cat "$W/timers" "$W/enabled"
while read -r t; do systemctl stop "$t"; done <"$W/timers"
frozen
snapshot before 4 25 running
keelstead backup history
EOF
```

Compare job count and SHA-256 with block 1. Confirm the two revisions, responses, containers and Caddyfile match. Do not recreate the saved timer lists.

### 8. Host · Pause dispatch and capture the original state

```bash
bash -euo pipefail <<'EOF'
source /root/ks036/checks
frozen
idle running
keelstead agent pause
stamp dispatch-paused
snapshot drained 4 25 paused
save_set pre
EOF
```

Expect the full host backup UUID, verified ciphertext and four checksums. Keep dispatch paused through both software changes and schema confirmation. Record the checksums independently for the operator.

### 9. Mac · Operator verifies the pre set

Run from the reviewed checkout. Enter the Mac recovery identity path and its passphrase locally. The temporary control key opens only the control archive. The two database copies in that archive are at its root. Preserve the private listing and compare the four checksums with the host before accepting the result.

```bash
bash -euo pipefail <<'EOF'
umask 077
M="$HOME/ks036-review"
test ! -e "$M/verify-set"
cat >"$M/verify-set" <<'VERIFY'
set -euo pipefail
umask 077
M="$HOME/ks036-review"
host=$(cat "$M/host")
phase=$1
case "$phase" in pre|pre26) ;; *) exit 1 ;; esac
p="$M/$phase"
mkdir -m 700 "$p"
src="root@$host:/root/ks036/$phase"
for f in control.age id SHA256SUMS; do scp "$src/$f" "$p/"; done
id=$(cat "$p/id")
[[ "$id" =~ ^[a-f0-9-]{36}$ ]]
for f in archive.tar.age receipt.json; do
  scp "root@$host:/var/lib/keelstead/backups/$id/$f" "$p/"
done
(cd "$p" && cat SHA256SUMS && shasum -a 256 -c SHA256SUMS)
read -r -p 'Mac recovery identity path: ' key </dev/tty
test -f "$key"
age -d -i "$key" "$p/archive.tar.age" |
  go run ./cmd/keelstead backup verify "$id" --stdin | tee "$p/manifest-check"
grep -F "Verified manifest $id " "$p/manifest-check"
age -d -i "$M/control.key" "$p/control.age" | tar tf - >"$p/members"
for f in keelstead.db queue.db "root/ks036/$phase/audit.jsonl" etc/caddy/Caddyfile \
  etc/systemd/system/keelstead-agent.service etc/systemd/system/keelstead-password.socket \
  usr/local/bin/keelstead usr/local/bin/keelstead-agent usr/local/bin/keelstead-api; do
  grep -Fx "$f" "$p/members"
done
grep -q '^etc/keelstead/' "$p/members"
echo "$phase verified for $id"
VERIFY
bash "$M/verify-set" pre
EOF
```

Require four OKs, a verified manifest for the exact UUID, the control members and `pre verified`. Keep the Mac identity and control key available independently. Stop before replacing any program if either archive fails.

## Gate D · Install the tagged v0.3.5

Obtain approval for this hop only. Use the [v0.3.5 package format](UPGRADE-v0.3.5.md#read-both-package-formats) with the final `4821b91` package checked in blocks 4–5. Keep management disabled. Do not run operator creation or a toggle.

### 10. Host · Verify v0.3.5 while paused

```bash
bash -euo pipefail <<'EOF'
source /root/ks036/checks
install_hop 5
cmp "$W/5/keelstead" /usr/local/bin/keelstead
EOF
```

Expect v0.3.5 on all three programs, dashboard `b59eae46…9e60`, queue 4 and inventory 25 OK. Expect both HTTPS 200s with matching revisions, unchanged routes, Caddyfile, operator identity, jobs and container IDs, clean doctor and 9443 closed. Review external traffic before the next gate.

## Gate E · Install v0.3.6 programs

Obtain approval for software only. The saved v0.3.5 CLI stays at `/root/ks036/5/keelstead`. Do not run the inventory upgrade yet.

### 11. Host · Verify v0.3.6 on inventory 25

```bash
bash -euo pipefail <<'EOF'
source /root/ks036/checks
install_hop 6
test "$("$W/5/keelstead" version)" = 'keelstead v0.3.5'
EOF
```

Expect the same checks as block 10 with v0.3.6, dashboard `81b3328b…c95d`, inventory **25** and queue 4. A schema change here is a stop condition.

## Gate F · Verify the idle host and upgrade to schema 26

Obtain approval for a new recovery set and the idle check. **Pause again for the operator's explicit migration approval at block 15.** Keep the agent, Docker, PostgreSQL and Caddy running. No management, direct changes, other backups, dispatch or application writes. The original `pre` receipt predates the inventory fingerprint and cannot authorize this migration.

### 12. Host · Capture pre26 with v0.3.6

```bash
bash -euo pipefail <<'EOF'
source /root/ks036/checks
snapshot precapture 6 25 paused
save_set pre26
id=$(cat "$W/pre26/id")
test "$(cat "$W/pre/id")" != "$id"
python3 - "$D/backups/$id/receipt.json" <<'PYRECEIPT'
import json,re,sys
if not re.fullmatch('[0-9a-f]{64}',json.load(open(sys.argv[1])).get('InventorySHA256','')):
    raise SystemExit('Missing schema upgrade fingerprint')
PYRECEIPT
cat "$W/pre26/inventory.sha256"
EOF
```

Record the new UUID, timestamp and four checksums. The inventory file hash is a drift check. The CLI separately verifies the receipt's [occupied-page digest](BACKUP-RECOVERY.md#inventory-freshness-for-schema-26) including committed SQLite changes.

### 13. Mac · Operator verifies pre26

```bash
bash "$HOME/ks036-review/verify-set" pre26
```

Compare with block 12. Require four OKs, the matching decrypted manifest, both SQLite copies, control files and `pre26 verified`. Keep both releases and both recovery sets available off-host. If either check fails, stop here.

### 14. Host · Wait at least five minutes after off-host verification

```bash
bash -euo pipefail <<'EOF'
source /root/ks036/checks
frozen
idle paused
sha256sum -c "$W/pre26/inventory.sha256"
for u in keelstead-agent docker postgresql caddy; do
  systemctl is-active "$u"
  systemctl show "$u" -p InvocationID
done >"$W/idle.start"
stamp idle-start
sleep 301
stamp idle-end
for u in keelstead-agent docker postgresql caddy; do
  systemctl is-active "$u"
  systemctl show "$u" -p InvocationID
done >"$W/idle.end"
cmp "$W/idle.start" "$W/idle.end"
frozen
snapshot rested 6 25 paused
sha256sum -c "$W/pre26/inventory.sha256"
cat "$W/pre26/capture"
EOF
```

Require unchanged service invocations, jobs and inventory hash, idle dispatch and healthy sites. If anything wrote to the inventory, stop. Identify the writer from job history, backup attempts, timers and journals. Report the cause or mark it unknown. Do not silently refresh the hash or substitute another backup.

### 15. Host · Operator runs and confirms the one-way change

Review both off-host results and obtain explicit approval for the recorded `pre26` UUID. The reviewer's tools have no controlling terminal. The CLI reads confirmation directly from `/dev/tty`.

**Operator only.** Open your own Mac Terminal and run `ssh -t root@keelstead-vps` using the approved alias. Confirm you are at the intended host's root shell, then paste the entire block below. Compare the server ID, backup UUID, UTC completion time and downgrade warning with the verified recovery point. Type `yes` yourself only if everything matches. Otherwise decline and stop. Never pipe the answer.

```bash
bash -euo pipefail <<'EOF'
source /root/ks036/checks
test -t 1
frozen
idle paused
closed
id=$(cat "$W/pre26/id")
sha256sum -c "$W/pre26/inventory.sha256"
keelstead inventory upgrade --to=26 --backup="$id" | tee "$W/migration"
grep -Fx 'Inventory upgraded from schema 25 to 26.' "$W/migration"
stamp schema-26
EOF
```

Review the output privately with the reviewer before block 16. The successful commit is the recovery boundary, even if the connection drops before the message appears. Stop if the result is uncertain.

### 16. Host · Verify idempotence and the old reader's refusal

```bash
bash -euo pipefail <<'EOF'
source /root/ks036/checks
snapshot migrated 6 26 paused
sha256sum "$D/keelstead.db" >"$W/migrated.sha256"
id=$(cat "$W/pre26/id")
test "$(keelstead inventory upgrade --to=26 --backup="$id")" = 'Inventory already at schema 26.'
echo 'Inventory already at schema 26.'
(cd "$W/5"; sha256sum -c --strict SHA256SUMS)
if "$W/5/keelstead" site list >"$W/old.out" 2>"$W/old.err"; then
  echo 'Unexpected schema 26 access by v0.3.5' >&2
  exit 1
else
  rc=$?
fi
test "$rc" = 1
test ! -s "$W/old.out"
grep -Fx 'Site: unsupported inventory schema 26 (this build supports up to 25)' "$W/old.err"
sha256sum -c "$W/migrated.sha256"
EOF
```

The repeat must require no input. If a prompt appears, decline. The expected read-only failure is the sole exception to the stop rule. A generic error or different exit code fails the check. Never start the older agent or install the old CLI over v0.3.6.

## Gate G · Resume and record the final state

Obtain approval to resume dispatch, restore the original timer states and verify one new full backup. Keep other producers frozen through the final comparison. Leave management disabled. Do not change either site.

### 17. Host · Resume, verify the final archive and compare

```bash
bash -euo pipefail <<'EOF'
source /root/ks036/checks
snapshot ready 6 26 paused
resume_work
snapshot resumed 6 26 running
capture final
test "$(cat "$W/final/id")" != "$(cat "$W/pre26/id")"
snapshot final 6 26 running
active_timers >"$W/final.active"
enabled_timers >"$W/final.enabled"
cmp "$W/timers" "$W/final.active"
cmp "$W/enabled" "$W/final.enabled"
stamp complete
cat "$W/events" "$W/final.versions" "$W/final.routes" "$W/final/verify"
EOF
```

Require v0.3.6, inventory 26, queue 4, clean doctor, no replay, both revision headers unchanged, both sites healthy, original containers, unchanged Caddyfile, management off and the new full backup verified. An originally stopped timer stays stopped. Restore CI and other approved producers only after these comparisons. Record the UTC pause and resume times from `events`.

### 18. Mac · Stop the monitor and summarize

After final host acceptance, check the log is still advancing. Stop **only the monitor** with Ctrl-C in its original terminal. In the second terminal run the following.

```bash
bash -euo pipefail <<'EOF'
umask 077
M="$HOME/ks036-review"
python3 - "$M/https.log" <<'PY' | tee "$M/summary"
from datetime import datetime
import sys
checks=[]
for line in open(sys.argv[1]):
    t,h,code=line.split()
    if h!='hello.keelstead.dev': raise SystemExit('Unexpected monitor target')
    checks.append((datetime.strptime(t,'%Y-%m-%dT%H:%M:%SZ'),code))
if len(checks)<2: raise SystemExit('Missing monitoring evidence')
bad=[str(t)+' UTC '+c for t,c in checks if c!='200']
gaps=[(a,b) for (a,_),(b,_) in zip(checks,checks[1:]) if not 0<(b-a).total_seconds()<=12]
print('UTC',checks[0][0],'to',checks[-1][0])
print(len(checks),'checks,',len(checks)-len(bad),'HTTP 200,',len(bad),'failures')
for row in bad: print(row)
for a,b in gaps: print('Review monitoring gap UTC',a,b)
if bad or gaps: raise SystemExit('Review availability before acceptance')
PY
EOF
```

Check the sample interval covers both installations, the migration and the final comparison. Record the source versions and fingerprints, UTC start/end, pause duration, timer sets, job count and comparison, backup verification results and HTTP totals by phase. For continuous 200s report **no observed downtime** at the sampling interval. For failures report first failure, last prior 200 and first recovered 200. Bound any outage using those samples and flag gaps as unknown. Keep both evidence directories for review. The intended resting state is v0.3.6, management off, no new sites and no reboot.

## Recovery and stop rules

- **Stop at the first unexpected result.** Preserve the exact failure, timestamps and private logs. Check both customer routes first. Keep the monitor going during recovery. Freeze producers and keep dispatch paused if safe. Do not retry an uncertain backup, run a deployment, delete data, restart Caddy, reboot or continue to the next gate. Obtain explicit approval for recovery actions.
- **Before the migration commits**, verify inventory 25 and queue 4 independently, settle work, and check the current programs. If the original set is healthy and unchanged, restore only the state actually frozen. If a hop failed, return to the last verified set. Use directory `4` for a failed v0.3.5 hop or `5` for a failed v0.3.6 hop. Recheck the package hash and `SHA256SUMS` from block 5. With management closed, no helper active, timers stopped and dispatch paused, stop the password socket and agent. Source `/root/ks036/checks` in root Bash with `set -euo pipefail` and run `swap_set 4` or `swap_set 5` as approved. Do not start a mixed installation. Run `snapshot recovered 4 25 paused` or `snapshot recovered 5 25 paused` respectively, then `resume_work` and check doctor, timers, traffic and job history. Preserve the current queue and inventory. If the pause or timer snapshot never completed, use the recorded starting state instead of assuming the helper can resume.
- **Unknown migration outcome** means no downgrade. Keep the matching v0.3.6 programs. Inspect the schema and integrity using the read-only checks in block 6. Review any hot journal or failed read before using the [v0.3.6 recovery procedure](CLI.md#inventory-schema-26) under renewed approval. A repeat on a recovered 25 may prompt to migrate again. Never auto-confirm. If the schema is 26, follow the next rule.
- **After 26 commits**, prefer forward repair with v0.3.6. Older binaries cannot read the inventory. Only an explicitly approved **offline** recovery from the verified `pre26` set can support a binary downgrade. Preserve the current state first. Rehearse in isolation and reconcile subsequent jobs, database writes and uploads. Restore the matching schema 25 inventory and queue snapshots, settings, keys, units, routes, releases and application data together. The control set contains v0.3.6 programs from before migration. For a downgrade use the separately verified v0.3.5 software set on the recovered 25 inventory. Never edit `user_version`, overlay a live database, replay an old queue or start an older agent against 26.
- A failed gate stays open even if service is restored. Record actual versions, management state, traffic, dispatch and timer state, and any unresolved data risk. Do not discard evidence or older recovery sets.
