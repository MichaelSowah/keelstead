# v0.3.14 VPS rehearsal

**Completed on v0.3.14-rc.4 · source `70952f1afb33f7654c14485cfbbb20181a35a31f` ·
[results](milestones/v0.3.14.md#vps-rehearsal-passed--23-december-2026).**
Gates A and B passed live with rc.3 on 23 December 2026. Gate C stopped at
block 17: rc.3 refused its own fresh backup, and nothing changed. The run went on at the
[continuation on rc.4](#continuation-on-rc4). No live permission is implied. Follow the
[proposed live gates](milestones/v0.3.14-plan.md#proposed-live-gates) and read the
[stop rules](#stop-and-recovery-rules) before starting. The
[lab check](#lab-check-of-this-guide) lists what was tried locally and what was not.

The reviewer is the sole executor on the host. The owner approves each gate
separately, including reads, enters every password and typed confirmation,
and verifies each off-host set. No other session uses the host. No push here.
Keep the reviewed checkout fixed. Record UTC and IDs privately throughout.

| Gate | Steps | Exit check |
| --- | --- | --- |
| A | 1–8 | Confirm the actual baseline, monitor both sites, protect `pre`, install tagged v0.3.13 paused |
| B | 9–15 | Install rc.3 on inventory 27, look at the locked folder control, return to v0.3.13, queue one backup, reinstall. **Last point with a simple return** |
| R | R0–R3 | Restore the shells, start new monitors, replace rc.3 with rc.4 on inventory 27. Still a simple return |
| C | 16–18 | Protect `schema28`, then the owner upgrades the inventory to 28. **One way** |
| D | 19–25 | Folders on one static, one PHP and one Node.js site: change on staging, promote, roll back, restart |
| E | 26–27 | Files before one private proxy: promote and roll back |
| F | 28–32 | Verify a backup that contains folders, retire the test sites, management off, monitor totals |

**Owner decisions before starting.** Plan about four hours, mostly waiting
for copies. A break is possible after A, after R, before C and before F.

1. The approval for C is separate and is asked for again right before it.
   Stopping after B leaves a working server on inventory 27.
2. Whether the reviewed commits may be pushed to public `dev` before B.
3. D5 and D6 with a public proxy. The last guides skipped them. This guide
   has no steps for them and they stay open.

**What this run leaves open.** Record each one in the result.

- Off-site transfer, D5 and D6. The proxy in E stays private.
- Damaged folders, kills, restores, load and other wrong paths are lab cases.
- F-1 gets reload counts, not a cause.
- The run starts and ends with the one disabled test timer of the last run.

Only fresh synthetic sites may change. Both hello sites and the replacement
`purge-ks037` are read-only witnesses. Protect all existing live and retired
sites, data and prior evidence. No reboot, clock change, destructive testing,
forced removal, queue export or cleanup. The only schema change is block 17.

Run one block at a time. Disable shell tracing and interactive history expansion
(`set +x; set +H`) before pasting commands. Stop on any failure, unexpected
output, lost shell or missing approval. Use one persistent root Bash on the
host and one `/bin/bash` at the repo root on the Mac. Keep helper definitions
for later steps. Set `H` privately to the approved SSH destination **without**
a username in each Mac shell using SSH. Require a known host key, no automatic
forwards, an encrypted Mac volume, tracing off and uninterrupted power. After
approval A, open the host shell with `ssh -t "root@$H" 'bash --noprofile --norc -i'`.
Use separate foreground terminals for the two monitors, the dashboard
forward, the registry, its reverse forward and the test origins. Only the owner runs
`verify_set`. In a separate owner shell set `M="$HOME/ks0314-live"`,
`set -euo pipefail` and `umask 077` at the same checkout. The owner may
instead run the reviewer's prepared copy of the same function.

The offline control tar contains secrets and stays root-only on the host.
Only its checksum goes off-host alongside encrypted archives and receipts.
A host backup by itself cannot recover the job queue.

## A · Establish final v0.3.13

**Owner approval A** covers baseline reads, monitors, the freeze, protected
copies and the final v0.3.13 install. Review the
[last live record](milestones/v0.3.13.md#rc4-live-check) first. The recovery
identity and previously confirmed [key export](INSTALLATION.md#4-download-and-confirm-recovery)
must be available to the owner. Verify the export decrypts privately before
any swap. Leave all previous sets intact.

### 1. Host · Reviewer, read only

Confirm the previous monitors, tunnels and registry have stopped. Inspect
the private output of `pgrep -fl 'bash .*monitor|ssh .*9443|relay.py|serve.py'` on both
machines (no match is normal). Check the Mac has no listener with
`lsof -nP -iTCP:9443 -iTCP:9444 -iTCP:5015 -sTCP:LISTEN`. A listener on another
address than 127.0.0.1:9443 or 127.0.0.1:5015 that belongs to a known local program can stay.
Do not kill unknown processes. The last rehearsal is a comparison point only.

```bash
set -euo pipefail
umask 077
export LC_ALL=C TZ=UTC
W=/root/ks0314
prev=/root/ks0313-rc4
D=/var/lib/keelstead
CA=/var/lib/caddy/.local/share/caddy/pki/authorities/local/root.crt
test "$(id -u)" = 0
test ! -e "$W" && test ! -L "$W" || exit 1
test "$(uname -m)" = x86_64
. /etc/os-release
test "$VERSION_ID" = 24.04
began=$(date -u "+%Y-%m-%d %H:%M:%S UTC")
date -u
df -h / /var/lib/keelstead /srv
free -m
room() {
  local big avail
  big=$(find "$D/backups" -name archive.tar.age -printf '%s\n' | sort -n | tail -n 1)
  avail=$(df -B1 --output=avail "$D" | tail -n 1)
  printf 'largest archive %s MiB, free %s MiB\n' "$(( ${big:-0} / 1048576 ))" "$(( avail / 1048576 ))"
  test "$avail" -gt "$(( ${big:-0} * 20 + 10 * 1024 ** 3 ))"
}
room
age --version
docker version --format '{{.Server.Version}}'
for b in keelstead keelstead-agent keelstead-api; do
  test "$(command -v "$b")" = "/usr/local/bin/$b"
  "$b" version
done
services() {
  for u in docker caddy postgresql keelstead-agent keelstead-password.socket; do
    systemctl is-active "$u"
  done
}
closed() {
  for u in keelstead-api.socket keelstead-api.service; do
    test "$(systemctl show -p ActiveState --value "$u")" = inactive
  done
  if test -e /etc/keelstead/api.state; then printf off | cmp - /etc/keelstead/api.state; fi
  local listeners
  listeners=$(ss -H -ltn 'sport = :9443')
  test -z "$listeners"
}
timers() {
  systemctl list-unit-files --type=timer --no-legend --no-pager |
    awk '$1~/^keelstead-backup-.*\.timer$/{print $1,$2}' | sort
}
idle() {
  local status
  status=$(keelstead agent status)
  printf '%s\n' "$status"
  python3 -c 'import json,sys
s=json.load(sys.stdin)["Status"]
if s["Paused"] != (sys.argv[1]=="paused") or any(s.get(k) for k in
 ("Active","Backup","Background","Queued","Incompatible","Holds","Stopping","BlockedID","BlockReason","Waits")):
    raise SystemExit("unexpected dispatch state")' "$1" <<<"$status"
}
services
for u in agent.service api.service api.socket password.socket password@check.service; do
  systemctl show "keelstead-$u" -p FragmentPath -p DropInPaths -p ActiveState -p UnitFileState
  test -z "$(systemctl show "keelstead-$u" -p DropInPaths --value)"
done
closed
idle running
timers | cmp "$prev/expected.timers" -
find /var/lib/systemd/timers -name '*keelstead*' -printf '%f %TY-%Tm-%Td\n' 2>/dev/null || true
test -z "$(systemctl list-units --state=active,activating,deactivating --plain --no-legend --no-pager 'keelstead-backup-*')"
keelstead recovery status
keelstead site list
keelstead backup history
keelstead doctor
sha256sum /etc/caddy/Caddyfile
docker ps -a --no-trunc --format '{{.ID}} {{.Names}} {{.State}}' | sort
```

`room` needs space for twenty copies of the largest archive plus 10 GiB. This
run keeps nine server sets. Stop if it fails. Never prune to make room.

Expect the three v0.3.13-rc.4 versions, dashboard `a700d83d…`, a healthy agent,
recovery confirmed, one disabled test timer and three active sites. Check public
`hello.keelstead.dev` r6, local `hello.keelstead.test` r10 and the exact
`purge-ks037` replacement hostname, ID, revision and marker. Stop for any
drift or another timer. Do not disable timers by pattern.

### 2. Host · Reviewer, read-only state witness

Define once. The witness hashes full rows, including the signed binding and
input fingerprints. It prints only IDs, states, counts and digests. Compare
privately. Running it on the paused host also checks for active sessions.
`schema` is the inventory version that the run expects. It changes in block 18.

```bash
schema=27
witness() {
  python3 - "$1" "$schema" <<'PY'
import hashlib, pathlib, sqlite3, stat, sys
def sha(data):
    return hashlib.sha256(data).hexdigest()
inventory={27:"64a73d42fbd5cd527525fbb98b17dcd63295ba1a3f5f88b8fc037eef314c8e4e",
           28:"bb715c9285a7e56b4397d7e8ef985e5f9d02c50ccde6cd3c18ccb2956ec89e0b"}
for name,version,expected in (
    ("keelstead",int(sys.argv[2]),inventory[int(sys.argv[2])]),
    ("queue",6,"bd5520f3b4c6f24c3cd1d48d6656207ceb32e420a076823926c05661eeaa18a8")):
    p=pathlib.Path("/var/lib/keelstead",name+".db")
    st=p.lstat()
    if st.st_uid or st.st_nlink!=1 or not stat.S_ISREG(st.st_mode) or stat.S_IMODE(st.st_mode)!=0o600:
        raise SystemExit("unsafe database")
    for ext in ("-wal","-shm","-journal"):
        f=pathlib.Path(str(p)+ext)
        if f.exists() or f.is_symlink(): raise SystemExit("sidecar present")
    db=sqlite3.connect(p.as_uri()+"?mode=ro",uri=True)
    db.execute("pragma query_only=on")
    db.execute("begin")
    if (db.execute("pragma user_version").fetchone()!=(version,) or
        db.execute("pragma integrity_check").fetchall()!=[("ok",)] or
        db.execute("pragma foreign_key_check").fetchone()):
        raise SystemExit("schema or integrity failure")
    layout=hashlib.sha256()
    for row in db.execute("""select type,name,tbl_name,coalesce(sql,'') from sqlite_schema
        where name not glob 'sqlite_stat*' order by type,name"""):
        for field in row: layout.update(field.encode()+bytes(1))
    if layout.hexdigest()!=expected: raise SystemExit("layout mismatch: "+name)
    print(name,version,expected)
    if name=="keelstead":
        print("server",db.execute("select id from server").fetchall())
        for key, in db.execute("select distinct archive_id from purge_coverage order by archive_id"):
            rows=db.execute("select * from purge_coverage where archive_id=? order by environment_id",(key,)).fetchall()
            print("coverage",key,len(rows),sha(repr(rows).encode()))
        tables=["sites","environments","route_changes","purge_intents","purge_resources",
                "purge_completions","purge_audit","purge_coverage"]
        if version==28: tables+=["release_folders","migration_folders"]
    else:
        if db.execute("select paused from control").fetchall()!=[(int(sys.argv[1]=="paused"),)]:
            raise SystemExit("pause mismatch")
        if sys.argv[1]=="paused" and db.execute("select count(*) from sessions").fetchone()!=(0,):
            raise SystemExit("session retained")
        print("operator",db.execute("select id,enabled,generation from operator").fetchall())
        print("audit sequence",db.execute("select seq from sqlite_sequence where name='audit'").fetchall())
        tables=["requests","api_actions","api_backups","acknowledgements","operator","audit"]
        for row in db.execute("select id,operation,state from requests order by id"): print("job",*row)
    for table in tables:
        rows=sorted(db.execute("select * from "+table),key=repr)
        print(table,len(rows),sha(repr(rows).encode()))
    db.close()
PY
}
witness running
```

Expect inventory 27, queue 6 and the counts of the last final state. Block 5
compares every line with it. Treat any unexplained difference as a stop.

### 3. Mac · Reviewer, verify the two existing program sets

Use the privately supplied SSH destination. Check the local release and candidate source
commits. The owner authorizes publication separately. No push is performed
by this guide.

```bash
set -euo pipefail
umask 077
export PYTHONDONTWRITEBYTECODE=1
: "${H:?set the approved SSH destination privately}"
M="$HOME/ks0314-live"
test ! -L "$M"
mkdir -m 700 "$M"
df -h "$M"
rev=8a239d27f5d89b35ce02f02452f99cfec207ab0f
git diff --exit-code "$rev" HEAD -- ':!docs' ':!README.md' ':!scripts/acceptance'
test -z "$(git status --porcelain)"
test "$(git rev-parse 'v0.3.13^{}')" = 0aa4e3bc91af96381805c4323cfc85bca6efd805
GOPROXY=off CGO_ENABLED=0 go build -trimpath -o "$M/keelstead-mac" ./cmd/keelstead
"$M/keelstead-mac" version
cat >"$M/packages" <<'LIST'
old v0.3.13-rc.4 a106d5f63c9f8ebfed1ee9b86e905783afa51f4f 22a9d092d448d7220a9f95ed6623a817269af16a5c6b7ba9733aaf50deda49b1 a700d83d5462ca6d5cb915f2ea684e0deb2f8dc7375e4f2f0932bab97fafcf34
base v0.3.13 0aa4e3bc91af96381805c4323cfc85bca6efd805 8d2bca906aa490b4c2af97b039b6959ad7a50f63ebbc8670bb7e90619ccf6ce3 e67147d09a7dfc13b3ce44dda5179ceaf8d69d17fb438630539c88c1ddfa643a
rc v0.3.14-rc.3 8a239d27f5d89b35ce02f02452f99cfec207ab0f c4a5f9457385a5d19137ac6bba74ffa7708c59ffe985058b67958d2e6dd4c91c e0f9c94e3359c48b470904be0f2193010b782bccf928881dcb1383ce3984589c
LIST
package() {
  local key v rev sum dash file
  read -r key v rev sum dash < <(awk -v k="$1" '$1==k' "$M/packages")
  file="bin/$v/keelstead-$v-linux-amd64.tar.gz"
  python3 scripts/package_release.py amd64 verify "$file" "$rev" "$sum"
  test "$(tar xOzf "$file" dashboard.json | shasum -a 256 | awk '{print $1}')" = "$dash"
  cp "$file" "$M/$key.tgz"
}
package old
package base
shasum -a 256 "$M/packages"
```

Compare the printed file hash out of band. The `keelstead-mac` program is
built from the reviewed checkout and verifies every recovery set in this
run. It never runs on the host.

### 4. Mac and host · Reviewer monitors

In a second Mac terminal start the public monitor. Leave it running in the
foreground. Stop only at F. Store the same script for the local monitor.
Keep the Mac on mains power with the lid open. `caffeinate` prevents idle
sleep, which would otherwise look like an outage in the log.

```bash
set -euo pipefail
umask 077
M="$HOME/ks0314-live"
cat >"$M/monitor" <<'SH'
set -eu
dest=$1
shift
test ! -e "$dest"
while :; do
  t=$(date -u +%s)
  if ! code=$(curl -sS --noproxy '*' --max-time 4 -o /dev/null -w '%{http_code}' "$@"); then code=ERR; fi
  printf '%s %s\n' "$t" "$code" | tee -a "$dest"
  sleep 5
done
SH
caffeinate -ims bash "$M/monitor" "$M/public.log" https://hello.keelstead.dev/
```

In the host shell create a fresh evidence directory, then in the primary Mac shell transfer the baseline files.

```bash
mkdir -m 700 "$W"
save_shell() {
  local v
  {
    declare -f
    for v in W D CA prev began schema static php node proxy newjob archive \
      phpPin nodePin phpRef nodeRef; do
      if test -n "${!v+x}"; then printf '%s=%q\n' "$v" "${!v}"; fi
    done
    if declare -p bins >/dev/null 2>&1; then declare -p bins; fi
  } >"$W/shell.new"
  mv "$W/shell.new" "$W/shell.sh"
}
PROMPT_COMMAND=save_shell
```

```bash
scp "$M"/{monitor,packages,old.tgz,base.tgz} "root@$H:/root/ks0314/"
```

Host shell, then open a dedicated second reviewer terminal for the host monitor.

```bash
sha256sum "$W/packages"
```

Check the hash against block 3 and inspect `monitor` before running it.
Start the second terminal from the Mac. Watch both logs continuously, even
during each program swap. Require 200s and investigate gaps over ten seconds.

```bash
ssh -t "root@$H" 'umask 077; cd /root/ks0314 && bash monitor local.log --cacert /var/lib/caddy/.local/share/caddy/pki/authorities/local/root.crt --resolve hello.keelstead.test:8443:127.0.0.1 https://hello.keelstead.test:8443/'
```

### 5. Host · Reviewer verifies payloads and survivors

`survivors` checks the three original sites, all other containers and the Caddy
file. Sites made by this run are listed in `targets` and checked on their own.
Run `caddy_ref` only after an approved route change.

```bash
bins=(keelstead keelstead-agent keelstead-api)
touch "$W/actions" "$W/targets"
payload() (
  local v rev sum dash b
  read -r key v rev sum dash < <(awk -v k="$1" '$1==k' "$W/packages")
  cd "$W"
  echo "$sum  $key.tgz" | sha256sum -c -
  mkdir -m 700 "$key"
  tar xzf "$key.tgz" -C "$key"
  cd "$key"
  printf '%s\ndashboard-sha256=%s\n' "$rev" "$dash" | cmp - REVISION
  echo "$dash  dashboard.json" | sha256sum -c -
  sha256sum --strict -c SHA256SUMS
  for b in *.socket *.service; do cmp "$b" "/etc/systemd/system/$b"; done
  cmp keelstead-api.sysusers /etc/sysusers.d/keelstead-api.conf
  cmp keelstead-api.tmpfiles /etc/tmpfiles.d/keelstead-api.conf
  test "$(./keelstead version)" = "keelstead $v"
  test "$(./keelstead-agent version)" = "keelstead-agent $v"
  test "$(./keelstead-api version)" = "keelstead-api $v dashboard-sha256=$dash"
)
installed() {
  local b
  for b in "${bins[@]}"; do
    cmp "$W/$1/$b" "/usr/local/bin/$b"
    "$b" version
  done
}
caddy_ref() { sha256sum /etc/caddy/Caddyfile >"$W/caddy.ref"; }
survivors() {
  local p="$W/$1" name rev mode
  keelstead site list >"$p.sites"
  awk 'FILENAME==ARGV[1]{mine[$1]=1;next} FNR>1 && !($1 in mine){print $1,$5,$6}' \
    "$W/targets" "$p.sites" | sort >"$p.routes"
  awk '$1=="hello.keelstead.dev" && $2==6 && $3=="public-active"{a++}
       $1=="hello.keelstead.test" && $2==10 && $3=="local-active"{b++}
       $1=="purge-ks037.keelstead.test" && $2==1 && $3=="local-active"{c++}
       END{exit !(NR==3 && a==1 && b==1 && c==1)}' "$p.routes"
  while read -r name rev mode; do
    keelstead site status "$name" | grep -E '^(Site|ID|Revision|Active deployment):'
    local port=443 opts=(--noproxy '*') code
    if test "$mode" = local-active; then port=8443; opts+=(--cacert "$CA"); fi
    code=$(curl -fsS --max-time 10 "${opts[@]}" --resolve "$name:$port:127.0.0.1" \
      -D "$p.$name.headers" -o "$p.$name.body" -w '%{http_code}' "https://$name:$port/")
    test "$code" = 200
    test "$(awk 'tolower($1)=="x-keelstead-revision:"{sub(/\r$/,"",$2);print $2}' "$p.$name.headers")" = "$rev"
    if test "$1" != initial; then cmp "$W/initial.$name.body" "$p.$name.body"; fi
  done <"$p.routes" >"$p.ids"
  docker ps -a --no-trunc --format '{{.ID}} {{.Names}} {{.State}} {{.Label "dev.keelstead.site"}}' |
    awk 'FILENAME==ARGV[1]{mine[$2]=1;next} !($4 in mine){print $1,$2,$3}' "$W/targets" - |
    sort >"$p.containers"
  if test "$1" = initial; then caddy_ref; fi
  sha256sum /etc/caddy/Caddyfile | tee "$p.caddy" | cmp "$W/caddy.ref" -
  if test "$1" != initial; then
    for f in routes ids containers; do cmp "$W/initial.$f" "$p.$f"; done
  fi
}
payload old
payload base
installed old
survivors initial
sleep 5
survivors recheck
cat "$W/initial.routes" "$W/initial.ids" "$W/initial.caddy"
cp "$prev/expected.timers" "$W/"
timers | cmp "$W/expected.timers" -
witness running >"$W/initial.state"
cmp "$prev/final.state" "$W/initial.state"
```

Expect all checksums and comparisons to pass. `recheck` proves the pages
stay the same between requests, before any software changes. The last line
proves that nothing changed since the last rehearsal. If it differs, stop and
explain the difference. Confirm the initial marker privately.
No units change in this procedure.

### 6. Host · Reviewer freezes and protects the running version

Freeze CI, direct commands, timer changes, queue submissions and dashboard
writers for the entire rehearsal except the listed actions. Wait for work
to finish before pausing. A pause alone still allows submissions. Do not
acknowledge a hold to pass the check. These reusable functions run only
on this host. For every capture inspect the output before continuing.
Refuse fallback archives, warnings, skipped members or an unverified receipt.

```bash
quiet() {
  local active
  timers | cmp "$W/expected.timers" -
  active=$(systemctl list-units --state=active,activating,deactivating --plain \
    --no-legend --no-pager 'keelstead-backup-*' 'keelstead-password@*.service')
  test -z "$active"
}
freeze() {
  date -u
  closed
  quiet
  idle running
  keelstead agent pause
  idle paused
}
coverage_delta() {
  local p="$1" id="$2"
  grep -E '^(purge_(intents|resources|completions|audit) |coverage )' "$p.before" >"$p.old"
  awk -v id="$id" '/^purge_(intents|resources|completions|audit) / || ($1=="coverage" && $2!=id)' \
    "$p.after" | cmp - "$p.old"
  python3 - "$id" <<'PY'
import sqlite3,sys
db=sqlite3.connect("file:/var/lib/keelstead/keelstead.db?mode=ro",uri=True)
for row in db.execute("""select environment_id,coverage_sha256,fingerprint from purge_coverage
                         where archive_id=? order by environment_id""", (sys.argv[1],)):
    print(*row)
PY
}
capture() {
  local p="$W/$1" id state=paused
  case "$1" in folders|final) state=running ;; esac
  mkdir -m 700 "$p"
  witness "$state" >"$p/coverage.before"
  keelstead backup create | tee "$p/capture"
  grep -Fx 'Scope: host' "$p/capture"
  id=$(awk '/^Backup: /{print $2}' "$p/capture")
  [[ "$id" =~ ^[a-f0-9-]{36}$ ]]
  printf '%s\n' "$id" >"$p/id"
  keelstead backup verify "$id" | tee "$p/verified"
  witness "$state" >"$p/coverage.after"
  coverage_delta "$p/coverage" "$id" | tee "$p/coverage.new"
  (cd "$D/backups/$id"; sha256sum archive.tar.age receipt.json) >"$p/SHA256SUMS"
  (cd "$p"; sha256sum id >>SHA256SUMS)
  cat "$p/SHA256SUMS"
}
offline() {
  local u
  closed
  quiet
  for u in keelstead-agent.service keelstead-password.socket; do
    test "$(systemctl show -p ActiveState --value "$u")" = inactive
  done
}
protect() (
  local p="$W/$1" f
  installed "$2"
  closed
  quiet
  idle paused
  capture "$1"
  keelstead audit export >"$p/audit.jsonl"
  idle paused
  systemctl stop keelstead-password.socket keelstead-agent.service
  offline
  witness paused >"$p/before"
  cd /
  files=(usr/local/bin/keelstead usr/local/bin/keelstead-agent usr/local/bin/keelstead-api
    etc/systemd/system/keelstead-* etc/keelstead etc/caddy
    etc/sysusers.d/keelstead-api.conf etc/tmpfiles.d/keelstead-api.conf
    var/lib/keelstead/backup-attempts var/lib/keelstead/keelstead.db
    var/lib/keelstead/queue.db "root/ks0314/$1/audit.jsonl")
  if test -f "$D/Caddyfile.previous"; then files+=(var/lib/keelstead/Caddyfile.previous); fi
  sha256sum "$D"/{queue,keelstead}.db /etc/caddy/Caddyfile >"$p/live.sha256"
  tar cf "$p/control.tar" "${files[@]}"
  test "$(stat -c '%u:%g:%a' "$p" "$p/control.tar" | paste -sd' ')" = '0:0:700 0:0:600'
  tar df "$p/control.tar" -C /
  tar tf "$p/control.tar" >"$p/members"
  for f in "${files[@]}"; do grep -Eq "^$f/?$" "$p/members"; done
  grep -E '^etc/keelstead/key-v[0-9]+$' "$p/members"
  sha256sum -c "$p/live.sha256"
  cd "$p"
  sha256sum control.tar >CONTROL.sha256
  cat SHA256SUMS CONTROL.sha256
  date -u
)
freeze
protect pre old
grep -E '^(requests|api_actions|audit |operator|server)' "$W/pre/before"
```

Compare the full job/action hashes with `initial.state`. For each full
capture require unchanged prior coverage and four other purge tables.
New receipts and coverage can change the inventory file hash. Keep services
stopped until off-host acceptance. The host archive alone cannot recover the
queue. The root-only control tar keeps both databases, key material, audit and
original file paths. The `tar df` comparison checks every member against the
stopped host. Never copy, print or open the tar elsewhere. It protects against
a failed swap, not the loss of the host.

### 7. Mac · Reviewer copies, owner verifies before every swap

A copy took from two to over five minutes last time. Run `fetch_set` again
after an interruption. It resumes at the last byte. From these sets only
encrypted archives, receipts and checksums leave the host.

```bash
fetch_set() (
  local p="$M/$1" src="/root/ks0314/$1" id files control=yes
  case "$1" in folders|final) control=no ;; esac
  mkdir -p -m 700 "$p"
  files=(id SHA256SUMS)
  if test $control = yes; then files+=(CONTROL.sha256); fi
  for f in "${files[@]}"; do scp "root@$H:$src/$f" "$p/"; done
  id=$(cat "$p/id")
  [[ "$id" =~ ^[a-f0-9-]{36}$ ]]
  for f in receipt.json archive.tar.age; do
    printf 'get -a %s %s\n' "/var/lib/keelstead/backups/$id/$f" "$p/$f"
  done | sftp -b - "root@$H"
  cd "$p"
  shasum -a 256 -c SHA256SUMS
  cat SHA256SUMS
  if test $control = yes; then cat CONTROL.sha256; fi
)
fetch_set pre
```

Compare the digests with the host. Then the **owner** runs this in the
owner shell and types the recovery identity path. No key material goes to
the reviewer. Decrypted data stays in the pipe. Inspect the member counts.
The control set stays on the host. Its checksum on the Mac is evidence only.

```bash
verify_set() (
  local p="$M/$1" id key
  id=$(cat "$p/id")
  (cd "$p"; shasum -a 256 -c SHA256SUMS)
  read -r -p 'Mac recovery identity path: ' key </dev/tty
  test -f "$key"
  age -d -i "$key" "$p/archive.tar.age" |
    "$M/keelstead-mac" backup verify "$id" --stdin | tee "$p/manifest"
  grep -F "Verified manifest $id " "$p/manifest"
  echo "PASSED: $1"
)
verify_set pre
```

### 8. Host · Reviewer installs final v0.3.13 after owner verification

```bash
swap() (
  local p="$W/$1" b n
  offline
  sha256sum -c "$p/live.sha256"
  (cd "$p"; sha256sum --strict -c CONTROL.sha256)
  cd "$W/$2"
  sha256sum --strict -c SHA256SUMS
  for b in "${bins[@]}"; do
    install -o root -g root -m 0755 "$b" "/usr/local/bin/$b"
  done
  installed "$2"
  systemctl start keelstead-password.socket keelstead-agent.service
  for n in {1..30}; do
    if timeout 3 keelstead agent status >/dev/null 2>&1; then break; fi
    sleep 1
  done
  services
  idle paused
  closed
  witness paused >"$p/after"
  cmp "$p/before" "$p/after"
  survivors "$1"
  keelstead doctor
  date -u
)
resume() {
  idle paused
  quiet
  keelstead agent resume
  idle running
  date -u
}
swap pre base
```

Expect three v0.3.13 versions, API dashboard `e67147d0…`, identical state
after the swap, healthy sites and management off. Leave dispatch paused
for B. If pausing the session here, obtain approval to `resume` on final
v0.3.13 and repeat the freeze before B.

## B · Install rc.3 and return once

**Owner approval B** covers the rc.3 install on inventory 27, one synthetic
static site, one look at the dashboard, the return to v0.3.13, one queued
backup and the reinstall. Confirm the separate owner-approved push of `dev`
has completed. Anonymous access to the exact dashboard source is required
before transferring the candidate. The reviewer does not publish anything.

### 9. Mac · Reviewer checks public source and package

```bash
rev=8a239d27f5d89b35ce02f02452f99cfec207ab0f
remote=$(git ls-remote --exit-code https://github.com/MichaelSowah/keelstead.git refs/heads/dev | awk '{print $1}')
git merge-base --is-ancestor "$rev" "$remote"
curl -qfsSL "https://github.com/MichaelSowah/keelstead/tree/$rev" -o /dev/null
package rc
python3 scripts/package_release.py arm64 verify \
  bin/v0.3.14-rc.3/keelstead-v0.3.14-rc.3-linux-arm64.tar.gz "$rev" \
  fd5fa7e2c9537a27ce3a19741db9a4f6df1d400f741dff6273cac7d891bb5701
scp "$M/rc.tgz" "root@$H:/root/ks0314/"
```

If the public tip is unknown locally, stop for source verification. Do not
alter the checkout to force a match.

### 10. Host · Reviewer, then Mac owner, then host reviewer

Run these blocks in order, handing off after each. Verify the new recovery
point made by final v0.3.13 independently of `pre`.

```bash
payload rc
protect baseline base
```

```bash
fetch_set baseline
```

```bash
verify_set baseline
```

```bash
swap baseline rc
resume
witness running >"$W/before-console"
```

Expect v0.3.14-rc.3, dashboard `e0f9c94e…`, both schemas unchanged and no job
replay. Keep other producers frozen.

### 11. Host · Reviewer adds one static site on inventory 27

All eight test names are checked first. The site has a normal page, a `dist`
folder and one file that only the whole bundle serves. A folder must be refused
here with the upgrade command, before anything changes.

```bash
static=static-ks0314.keelstead.test
php=php-ks0314.keelstead.test
node=node-ks0314.keelstead.test
proxy=proxy-ks0314.keelstead.test
copy_of() { printf '%s\n' "${1/-ks0314/-copy-ks0314}"; }
unused() {
  { keelstead site list && keelstead site retired && cat "$W/targets"; } |
    awk -v n="$1" 'tolower($1)==n || tolower($2)==n {bad=1} END{exit bad}'
}
siteid() {
  local id
  id=$(keelstead site status "$1" | awk '/^ID: /{print $2}') || return 1
  [[ "$id" =~ ^[a-f0-9-]{36}$ ]] || return 1
  printf '%s\n' "$id"
}
remember() {
  local id
  id=$(siteid "$1")
  awk -v id="$id" -v n="$1" '$1==n || $2==id {bad=1} END{exit bad}' "$W/targets"
  printf '%s %s\n' "$1" "$id" | tee -a "$W/targets"
}
rev() { keelstead site status "$1" | awk '/^Revision: /{print $2}'; }
ask() {
  [[ "$1" == *.test ]]
  curl -fsS --max-time 60 --noproxy '*' --cacert "$CA" \
    --resolve "$1:8443:127.0.0.1" "https://$1:8443$2"
}
page() {
  local got
  got=$(ask "$1" "${4:-/}")
  printf '%s r%s %s: %s\n' "$1" "$(rev "$1")" "${4:-/}" "$got"
  test "$(rev "$1")" = "$2"
  test "$got" = "$3"
}
hidden() {
  local got status
  got=$(curl -sS --max-time 60 --noproxy '*' --cacert "$CA" -w '\n%{http_code}' \
    --resolve "$1:8443:127.0.0.1" "https://$1:8443$2")
  status=${got##*$'\n'}
  got=${got%$'\n'*}
  got=${got%$'\n'}
  if grep -F "$3" <<<"$got"; then echo "EXPOSED: $1$2"; return 1; fi
  if test "$status" != "$4" || test "$got" != "$5"; then
    printf 'UNEXPECTED ANSWER: %s%s %s: %s\n' "$1" "$2" "$status" "$got"
    return 1
  fi
  echo "$1$2 is not served, status $status"
}
refuse() {
  local text=$1 out rc=0
  shift
  out=$(keelstead "$@" 2>&1) || rc=$?
  printf '%s\n' "$out"
  test "$rc" != 0
  grep -F "$text" <<<"$out" >/dev/null
}
go_live() {
  local id
  id=$(awk '/^Candidate: /{print $2}' "$2")
  [[ "$id" =~ ^[a-f0-9-]{36}$ ]]
  keelstead site activate "$1" --candidate="$id" --local --expected-revision="$(rev "$1")"
}
reloads() {
  journalctl -u caddy.service --since "$began" --utc --no-pager -o short-iso-precise >"$W/$1.caddy-log"
  awk '/systemd\[1\]: Reloaded /{print;n++} END{print "reloads",n+0}' "$W/$1.caddy-log"
}
for name in "$static" "$php" "$node" "$proxy"; do
  unused "$name"
  unused "$(copy_of "$name")"
done
keelstead site retired >"$W/retired.start"
T="$W/bundle"
mkdir -p "$T/dist"
echo 'ks0314-static whole' >"$T/index.html"
echo 'only in the whole bundle' >"$T/extra.txt"
echo 'ks0314-static dist' >"$T/dist/index.html"
chmod -R a+rX "$T"
reloads before-sites
keelstead site create "$static" --type=static
remember "$static"
keelstead site deploy "$static" --dir="$T" --private --expected-revision=0 | tee "$W/deploy"
go_live "$static" "$W/deploy"
page "$static" 1 'ks0314-static whole'
page "$static" 1 'only in the whole bundle' /extra.txt
refuse 'keelstead inventory upgrade --to=28' site root "$static" dist --private --expected-revision=1
page "$static" 1 'ks0314-static whole'
caddy_ref
survivors one-site
reloads one-site
```

Expect exactly one new reload, for the new hostname.

### 12. Mac and browser · Owner looks at the locked folder control

```bash
keelstead api enable
test "$(ss -H -ltn 'sport = :9443' | awk '{print $4}')" = '127.0.0.1:9443'
openssl x509 -in "$CA" -outform DER | sha256sum
keelstead doctor
```

Compare the CA fingerprint with the host **before** opening the tunnel.

```bash
scp "root@$H":/var/lib/caddy/.local/share/caddy/pki/authorities/local/root.crt "$M/review.crt"
openssl x509 -in "$M/review.crt" -outform DER | shasum -a 256
```

In a new Mac terminal with `H` set, hold the tunnel.

```bash
ssh -N -o ExitOnForwardFailure=yes -o ServerAliveInterval=30 \
  -L 127.0.0.1:9443:127.0.0.1:9443 "root@$H"
```

Use a dedicated Firefox profile with [profile-only trust](INSTALLATION.md#reach-the-probe-from-a-workstation).
Use the exact printed `https://ks-….localhost:9443` origin. Never trust this
root system-wide. The owner signs in manually. Do not record passwords, cookies,
headers, tokens or private destinations. The owner looks at these pages and saves nothing:

1. **Source** opens the reviewed commit. The original sites are listed.
2. `static-ks0314.keelstead.test` → **Settings** → **Domain settings**. **Public
   directory** is empty and cannot be edited. Below it stands *Serves files from
   the whole bundle*. The card says *Upgrade the saved data on the server to
   choose a folder.* and shows `keelstead inventory upgrade --to=28`. **Browse
   directory** and **Save changes** are visible and disabled.
3. The same card on `hello.keelstead.test`. Change nothing there.
4. Repeat step 2 in a narrow window. The text wraps inside the card.

Then sign out and check that the protected content clears. Stop the tunnel with Ctrl-C.

### 13. Host → Mac → host · Reviewer and owner return to final v0.3.13

The visit must have created no job.

```bash
jobs() {
  keelstead job list | python3 -c 'import json,sys
for j in json.load(sys.stdin)["Jobs"]: print(j["ID"],j["Operation"])' | sort
}
fresh() {
  jobs | awk 'FILENAME!="-"{for(i=1;i<=NF;i++) seen[$i]=1;next} !($1 in seen)' \
    "$W/before-console" "$W/actions" -
}
test -z "$(fresh)"
keelstead api disable
closed
survivors after-look
freeze
protect returned rc
```

```bash
fetch_set returned
```

```bash
verify_set returned
```

```bash
swap returned base
page "$static" 1 'ks0314-static whole'
keelstead recovery status
```

Expect final v0.3.13 with the site that rc.3 created, unchanged history and all
original sites unchanged.

### 14. Host · Reviewer submits one new full backup on v0.3.13

```bash
resume
witness running >"$W/queued.before"
newjob=$(cat /proc/sys/kernel/random/uuid)
printf '{"ID":"%s","Operation":"backup"}\n' "$newjob" | keelstead job submit
keelstead job status "$newjob"
```

Repeat only `keelstead job status "$newjob"` while queued, waiting or
running. Expect succeeded and one new archive. Check for any old job
starting again. Then freeze and protect the updated history.

```bash
archive=$(keelstead job status "$newjob" | python3 -c 'import json,sys
j=json.load(sys.stdin)["Job"]
if j["State"]!="succeeded" or j["ID"]!=sys.argv[1]: raise SystemExit("check backup")
print(j["Result"])' "$newjob")
[[ "$archive" =~ ^[a-f0-9-]{36}$ ]]
keelstead backup verify "$archive"
sha256sum "$D/backups/$archive/archive.tar.age"
witness running >"$W/queued.after"
coverage_delta "$W/queued" "$archive" | tee "$W/queued.new"
test "$(fresh)" = "$newjob backup"
freeze
protect reinstall base
```

### 15. Mac owner → host reviewer · Verify the new set, then reinstall rc.3

```bash
fetch_set reinstall
```

```bash
verify_set reinstall
```

```bash
swap reinstall rc
keelstead backup verify "$archive"
resume
printf '{"ID":"%s","Operation":"backup"}\n' "$newjob" | keelstead job submit
keelstead job status "$newjob"
idle running
test "$(fresh)" = "$newjob backup"
page "$static" 1 'ks0314-static whole'
date -u
```

The identical submission must return the original successful job and archive,
with no new work. **This is the last point with a simple return.** The owner
decides here whether to go on to C. To stop here, run the sites part of block 29 for the
one static site, then blocks 31 and 32 on inventory 27.

## Continuation on rc.4

**What happened.** On 23 December 2026 block 17 answered *inventory changed
since backup … was captured, take a new full backup*. A full backup on
inventory 27 records removal evidence for every fully covered retired site
after its own snapshot. rc.3 kept the earlier inventory digest in the receipt,
so it refused every backup of a server with such a site. The question was never
asked. Inventory 27, all tables and all sites stayed as they were, and the owner
approved resuming dispatch. The set `upgrade` of that attempt stays as evidence
and is not used again. [rc.4 fixes this](milestones/v0.3.14.md#fix-in-rc4).

**Owner approval R** covers new shells and monitors, the rc.4 transfer, one
protected set and the install on inventory 27. Confirm the separate owner-approved push of `dev`
first. Gate C needs a new approval afterwards. The return to v0.3.13 was
proven with rc.3 and is not repeated: rc.4 changes no stored format.

### R0. Mac and host · Reviewer restores the shells and starts new monitors

The Mac restarted after the stop. Its shells and the public monitor ended with
it. Do not repeat Gate A: it creates the evidence directories and refuses
existing ones. Use the same reviewed checkout and new terminals.

In a new `/bin/bash` at the repo root, with `H` set, restore the Mac helpers.
They are read from blocks 3 and 7 of this file. The three package files must
still match.

```bash
set -euo pipefail
umask 077
export PYTHONDONTWRITEBYTECODE=1
: "${H:?set the approved SSH destination privately}"
M="$HOME/ks0314-live"
test ! -L "$M"
test "$(stat -f '%u:%Lp' "$M")" = "$(id -u):700"
test -z "$(git status --porcelain)"
awk '/^(package|fetch_set|verify_set)\(\) [{(]$/{on=1} on{print} /^[)}]$/{on=0}' \
  docs/REHEARSAL-v0.3.14.md >"$M/mac.sh"
. "$M/mac.sh"
declare -F package fetch_set verify_set
for key in old base rc; do
  echo "$(awk -v k="$key" '$1==k{print $4}' "$M/packages")  $M/$key.tgz" | shasum -a 256 -c -
done
"$M/keelstead-mac" version
```

Expect three names, three times `OK` and v0.3.14-rc.3, the version that block 3
built. In a new owner shell the owner restores `verify_set`:

```bash
set -euo pipefail
umask 077
M="$HOME/ks0314-live"
. "$M/mac.sh"
declare -F verify_set
```

Open a new host shell as in the introduction. Reload the saved helpers and
check the state that the stopped attempt left. The block writes only its own
evidence files.

```bash
set -euo pipefail
umask 077
export LC_ALL=C TZ=UTC
test "$(stat -c '%u:%a' /root/ks0314/shell.sh)" = 0:600
. /root/ks0314/shell.sh
PROMPT_COMMAND=save_shell
declare -F witness survivors installed freeze protect swap resume page fresh reloads inventory_version
test "$W" = /root/ks0314
test "$schema" = 27
test "$(inventory_version)" = 27
installed rc
closed
quiet
idle running
witness running | cmp "$W/upgrade/after" -
survivors restored
page "$static" 1 'ks0314-static whole'
date -u
```

Expect v0.3.14-rc.3, dispatch running and no output from `cmp`. The comparison
covers every site, job and audit row. A difference is a stop.

Now stop every earlier monitor on both machines, with Ctrl-C or by the exact
process ID after reading its command. Nothing changes on the server until the new
ones answer. On the host confirm that none is left:

```bash
test -z "$(pgrep -f 'bash .*monitor ')"
test ! -e "$W/local-rc4.log"
sha256sum "$W/local.log"
```

In the primary Mac shell keep the earlier logs as they are. A public log from
between the restart and now belongs to them, for example `public-2.log`.

```bash
test -z "$(pgrep -f "bash $M/monitor ")"
test ! -e "$M/public-rc4.log"
test ! -e "$M/earlier.sha256"
scp "root@$H:/root/ks0314/local.log" "$M/local.log"
(cd "$M"; shasum -a 256 public*.log local.log) | tee "$M/earlier.sha256"
```

Compare the hash of `local.log` with the host. Then start the new public monitor
in its own Mac terminal.

```bash
set -euo pipefail
umask 077
M="$HOME/ks0314-live"
caffeinate -ims bash "$M/monitor" "$M/public-rc4.log" https://hello.keelstead.dev/
```

Start the new host monitor in another Mac terminal with `H` set.

```bash
ssh -t "root@$H" 'umask 077; cd /root/ks0314 && bash monitor local-rc4.log --cacert /var/lib/caddy/.local/share/caddy/pki/authorities/local/root.crt --resolve hello.keelstead.test:8443:127.0.0.1 https://hello.keelstead.test:8443/'
```

Wait 20 seconds. Both must answer before R1. First in the primary Mac shell, then
on the host:

```bash
tail -n 3 "$M/public-rc4.log" | awk -v now="$(date -u +%s)" '$2!=200{bad=1} {n++;t=$1}
  END{print n,"checks, last",now-t,"s ago"; exit !(n==3 && !bad && now-t<=15)}'
```

```bash
tail -n 3 "$W/local-rc4.log" | awk -v now="$(date -u +%s)" '$2!=200{bad=1} {n++;t=$1}
  END{print n,"checks, last",now-t,"s ago"; exit !(n==3 && !bad && now-t<=15)}'
```

Leave both running until block 32. The rules of block 4 apply.

### R1. Mac · Reviewer checks and sends rc.4

```bash
rev=70952f1afb33f7654c14485cfbbb20181a35a31f
git diff --exit-code "$rev" HEAD -- ':!docs' ':!README.md' ':!scripts/acceptance'
test -z "$(git status --porcelain)"
remote=$(git ls-remote --exit-code https://github.com/MichaelSowah/keelstead.git refs/heads/dev | awk '{print $1}')
git merge-base --is-ancestor "$rev" "$remote"
curl -qfsSL "https://github.com/MichaelSowah/keelstead/tree/$rev" -o /dev/null
if ! grep -q '^rc4 ' "$M/packages"; then cat >>"$M/packages" <<'LIST'
rc4 v0.3.14-rc.4 70952f1afb33f7654c14485cfbbb20181a35a31f 0cc4fb0cc5260c8aa18bff019743f0bb050d23e9026bb880eaca5eb44c7ba600 512d4935d826ba6e1053806ec7e6f9889acf1633cb3f3c550c3abf8e2c9d66c4
LIST
fi
package rc4
python3 scripts/package_release.py arm64 verify \
  bin/v0.3.14-rc.4/keelstead-v0.3.14-rc.4-linux-arm64.tar.gz "$rev" \
  3c7548cfcddb397d2dbf570e4b3f71e1eb51981ff1f9009326327642945a8db9
scp "$M/rc4.tgz" "$M/packages" "root@$H:/root/ks0314/"
```

### R2. Host → Mac · Reviewer protects, owner verifies the current state

Wait until the transfer of R1 has ended. The first lines keep the notes of the
stopped attempt, so that block 16 can write its own.

```bash
installed rc
schema=27
mkdir -m 700 "$W/first-try"
mv "$W"/before-upgrade.* "$W"/before.preview "$W"/tables.* "$W/containers.before" "$W/first-try/"
payload rc4
survivors before-rc4
page "$static" 1 'ks0314-static whole'
freeze
witness paused | cmp "$W/upgrade/after" -
protect candidate rc
```

The comparison proves that nothing changed since the stopped attempt.

```bash
fetch_set candidate
```

```bash
verify_set candidate
```

### R3. Host · Reviewer installs rc.4

```bash
swap candidate rc4
page "$static" 1 'ks0314-static whole'
resume
```

Expect v0.3.14-rc.4, dashboard `512d4935…`, identical state after the swap,
inventory 27 and no job replay. **This is still a point with a simple return.**

## C · Upgrade the inventory to 28

**Owner approval C, asked for separately.** Before asking, the reviewer reports
that A, B and R passed and says this in plain words: after this gate the server
cannot simply go back to v0.3.13. Going back needs an offline restore of the
`schema28` set, which loses all later work. The upgrade only adds two tables.
The approval covers the fresh protected set, the owner's own typed confirmation
and the checks after it.

### 16. Host → Mac → host · Reviewer protects, owner verifies the fresh set

The backup is made by v0.3.14 and must be less than 24 hours old when the
upgrade starts. Nothing may change the inventory after it. The sites keep
running. `swap` starts the services again with the same programs.

After `protect`, the upgrade command runs once **without a terminal**. It
checks this backup against the inventory and then stops, because only a person
at a terminal can confirm. This is where rc.3 failed. The block requires exactly
45 covered retired sites, as in the stopped attempt, and *inventory upgrade
requires an interactive terminal*. Anything else is a stop, before the long copy.

```bash
inventory_version() {
  python3 - <<'PY'
import os,sqlite3
name="/var/lib/keelstead/keelstead.db"
for ext in ("-wal","-shm","-journal"):
    if os.path.lexists(name+ext): raise SystemExit("journal left: "+name+ext)
db=sqlite3.connect("file:"+name+"?mode=ro",uri=True)
db.execute("pragma query_only=on")
version=db.execute("pragma user_version").fetchone()[0]
if version not in (27,28): raise SystemExit("unexpected inventory %s"%version)
print(version)
PY
}
tables() {
  python3 - <<'PY'
import hashlib,sqlite3
db=sqlite3.connect("file:/var/lib/keelstead/keelstead.db?mode=ro",uri=True)
db.execute("pragma query_only=on")
db.execute("begin")
for name, in db.execute("select name from sqlite_schema where type='table' order by name").fetchall():
    rows=sorted(db.execute('select * from "'+name+'"'),key=repr)
    print(name,len(rows),hashlib.sha256(repr(rows).encode()).hexdigest())
PY
}
preview() {
  local id rc=0
  id=$(awk '$1=="copy-ks0313.keelstead.test"{print $2}' /root/ks0313/targets)
  [[ "$id" =~ ^[a-f0-9-]{36}$ ]]
  keelstead site purge "$id" --check >"$W/$1.preview" || rc=$?
  test "$rc" = 0 || test "$rc" = 1
  grep -F 'Read-only preview.' "$W/$1.preview"
  echo "result $rc" >>"$W/$1.preview"
  grep -E '^(Blocked: |Recovery coverage|result )' "$W/$1.preview"
}
installed rc4
survivors before-upgrade
freeze
protect schema28 rc4
covered=$(grep -c . "$W/schema28/coverage.new")
echo "$covered covered retired sites"
test "$covered" = 45
out=$(setsid --wait keelstead inventory upgrade --to=28 --backup="$(cat "$W/schema28/id")" 2>&1 </dev/null) || true
printf '%s\n' "$out"
grep -Fx 'inventory upgrade requires an interactive terminal' <<<"$out"
test "$(inventory_version)" = 27
sha256sum -c "$W/schema28/live.sha256"
```

```bash
fetch_set schema28
```

```bash
verify_set schema28
```

```bash
swap schema28 rc4
preview before
tables >"$W/tables.before"
docker ps -a --no-trunc --format '{{.ID}} {{.Names}} {{.State}}' | sort >"$W/containers.before"
reloads before-upgrade
printf '\nkeelstead inventory upgrade --to=28 --backup=%s\n' "$(cat "$W/schema28/id")"
```

`preview` only reads. It shows what permanent removal of an earlier retired site
would mean. The same answer must come back after the upgrade. Expect 3 reloads:
the first site in block 11, and management on and off.

### 17. Owner's own terminal · The one-way upgrade

The owner opens a separate terminal and runs the exact printed command there.

```bash
ssh -t "root@$H"
```

The question must name this server, the backup ID of `schema28`, its time and
*from schema 27 to 28*. Compare them with block 16, then type `yes`. Any
other answer cancels and leaves 27. Expect
*Inventory upgraded from schema 27 to 28.* Close that terminal.

If the terminal is lost during the command, do not run it again yet. The
inventory is complete at 27 or complete at 28. The reviewer first reads which
one it is. `witness` still expects 27 at this point, so it gets the version
that was found. This block only reads.

```bash
if pgrep -x keelstead; then
  echo 'STOP: the command is still running. Wait, then run this block again.'
elif found=$(inventory_version); then
  schema=$found
  witness paused >"$W/interrupted.state"
  keelstead site list
  echo "The inventory is complete at $schema"
else
  echo 'STOP: the version is not known. Change nothing.'
fi
```

- **28:** the upgrade is done. Go on with block 18.
- **27:** nothing changed. The owner may run the same printed command again.
- **STOP, journal left:** preserve the files. Follow
  [Recover an interrupted SQLite write](CLI.md#recover-an-interrupted-sqlite-write)
  with the owner, then run this block again.
- **Any other stop:** do not go on. See the
  [upgrade guide](UPGRADE-v0.3.14.md#2-upgrade-the-inventory) and the
  [stop rules](#stop-and-recovery-rules).

### 18. Host · Reviewer proves that nothing else changed

```bash
schema=$(inventory_version)
test "$schema" = 28
witness paused >"$W/upgraded.state"
tables >"$W/tables.after"
python3 - "$W/tables.before" "$W/tables.after" <<'PY'
import sys
a,b=({k:(int(n),h) for k,n,h in map(str.split,open(p))} for p in sys.argv[1:])
new=set(b)-set(a)
changed={k for k in a if b.get(k)!=a[k]}
print("new tables",sorted(new),"changed",sorted(changed))
if new!={"release_folders","migration_folders"} or any(b[k][0] for k in new): raise SystemExit("new tables")
if changed!={"purge_audit"} or b["purge_audit"][0]!=a["purge_audit"][0]+1: raise SystemExit("changed rows")
PY
docker ps -a --no-trunc --format '{{.ID}} {{.Names}} {{.State}}' | sort | cmp "$W/containers.before" -
preview after
sed 's/inventory schema 27$/inventory schema 28/' "$W/before.preview" | cmp - "$W/after.preview"
survivors after-upgrade
page "$static" 1 'ks0314-static whole'
reloads after-upgrade
keelstead doctor
capture upgraded
resume
```

Expect two new empty tables, one more row in the removal audit for the
upgrade itself, the same containers, the same Caddy file, the same preview and
still 3 reloads.
`upgraded` is the first backup on 28. It stays on the host.

## D · Folders

**Owner approval D.** Use the Mac as a temporary read-only registry for two
small synthetic AMD64 images. No public publication, registry installation
on the host, daemon changes or additional hosting charge. Keep the Mac awake.
The owner may approve Mac-only preparation (blocks 19 and 20) in advance.
Start the registry listener only in D.

### 19. Mac · Reviewer builds the two images

Both images only add files to images that are already on this Mac. Nothing is
downloaded and no AMD64 code runs here. The PHP base is the one built from
the [PHP template](../templates/ci/php.Dockerfile) with the standard FrankenPHP
server. Every folder has its own page. `project.txt` must never be served.
Use a new Mac `/bin/bash`, the registry shell.

```bash
set -euo pipefail
umask 077
R="$HOME/ks0314-registry"
mkdir -m 700 "$R"
mkdir -p "$R/context"/{php/public,php/admin,node/web,node/api}
cd "$R/context"
phpBase=127.0.0.1:5015/keelstead/php84:test
nodeBase=docker.io/library/node@sha256:987aaf3d2df4ec9686fff519d7a4f88b30843b1eed8576c14a045db49fcced96
test "$(podman image inspect --format '{{.Digest}} {{.Architecture}}' "$phpBase")" = \
  'sha256:ab4e5f64a751867c1d838512c0db402bbae9a0b9355281c280a0c129736f26c9 amd64'
test "$(podman image inspect --format '{{.Architecture}}' "$nodeBase")" = amd64
```

Paste the next block after the first one has ended.

```bash
cat >php/public/index.php <<'PHP'
<?php
echo 'ks0314-php ', basename(__DIR__), ' ', PHP_MAJOR_VERSION, "\n";
PHP
cp php/public/index.php php/admin/index.php
echo 'project file' >php/project.txt
cat >node/server.js <<'JS'
const { basename } = require('node:path')
const server = require('node:http').createServer((q, r) =>
  r.end(q.url === '/health' ? 'ok' : `ks0314-node ${basename(__dirname)} ${process.cwd()}\n`))
server.listen(8080)
process.on('SIGTERM', () => server.close(() => process.exit(0)))
JS
cp node/server.js node/web/
cp node/server.js node/api/
chmod -R a+rX php node
printf 'FROM %s\nCOPY php/ /app/\n' "$phpBase" >php.Containerfile
cat >node.Containerfile <<DOCKER
FROM $nodeBase
COPY node/ /app/
WORKDIR /app
ENV NODE_ENV=production HOME=/tmp
USER 65532:65532
EXPOSE 8080
ENTRYPOINT []
CMD ["/usr/local/bin/node", "server.js"]
DOCKER
for name in php node; do
  tag="localhost/ks0314-$name:r1"
  if podman image exists "$tag"; then exit 1; else test "$?" = 1; fi
  podman build --pull=never --platform linux/amd64 -t "$tag" -f "$name.Containerfile" .
  podman image inspect --format '{{.Architecture}} {{.Config.User}} {{.Config.WorkingDir}} {{json .Config.Entrypoint}} {{json .Config.Cmd}}' "$tag"
  podman save --format oci-archive -o "$R/$name.tar" "$tag"
done
cd "$R"
shasum -a 256 php.tar node.tar >SHA256SUMS
ls -l php.tar node.tar
```

Expect `amd64`, user `65532:65532` and `/app` for both.

### 20. Mac · Reviewer verifies both archives and serves only their pinned bytes

From the registry shell, inspect the OCI descriptors and every content hash.
Reject a list, an ambiguous descriptor, extra volumes or a different
OS or architecture. Only the exact manifest and blob routes are served.
Keep this terminal open in the foreground through block 30.

```bash
cat >serve.py <<'PY'
from hashlib import sha256
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json, pathlib, re, socket, tarfile
repo = '/v2/ks0314/'
routes = {'/v2/': ('application/json', b'{}')}
pins = []
def require(ok):
    if not ok: raise SystemExit('invalid fixture')
def blob(desc, kind):
    key = desc['digest']
    require(re.fullmatch('sha256:[0-9a-f]{64}', key))
    data = tar.extractfile('blobs/sha256/'+key[7:]).read()
    require(len(data)==desc['size'] and sha256(data).hexdigest()==key[7:])
    routes[repo+name+'/'+kind+'/'+key] = (desc['mediaType'], data)
    return data
for name in ('php','node'):
    with tarfile.open(name+'.tar') as tar:
        [desc] = json.load(tar.extractfile('index.json'))['manifests']
        if 'platform' in desc:
            require((desc['platform']['os'],desc['platform']['architecture'])==('linux','amd64'))
        m = json.loads(blob(desc,'manifests'))
        require(m['schemaVersion']==2 and desc['mediaType']=='application/vnd.oci.image.manifest.v1+json')
        cfg = json.loads(blob(m['config'],'blobs'))
        require((cfg['os'],cfg['architecture'])==('linux','amd64'))
        require(not cfg['config'].get('Volumes') and cfg['config']['WorkingDir']=='/app')
        for layer in m['layers']: blob(layer,'blobs')
        pins.append(desc['digest'])
require(len(set(pins))==2)
data = ' '.join(pins)+'\n'
path = pathlib.Path('pins')
if path.exists(): require(path.read_text()==data)
else:
    with path.open('x') as f: f.write(data)
print('linux/amd64 php node',*pins,flush=True)
class ReadOnly(BaseHTTPRequestHandler):
    def handle(self):
        # Docker tries TLS first and falls back only on an HTTP status line.
        self.connection.settimeout(10)
        if self.rfile.peek(1)[:1]==b'\x16':
            self.wfile.write(b'HTTP/1.0 400 Bad Request\r\nContent-Length: 0\r\n\r\n')
            self.connection.shutdown(socket.SHUT_WR)
            while self.connection.recv(65536): pass
            return
        self.connection.settimeout(None)
        super().handle()

    def do_GET(self):
        if self.path not in routes:
            self.send_error(404)
            return
        media,data = routes[self.path]
        self.send_response(200)
        self.send_header('Docker-Distribution-API-Version','registry/2.0')
        self.send_header('Content-Type',media)
        self.send_header('Content-Length',str(len(data)))
        if self.path != '/v2/':
            self.send_header('Docker-Content-Digest',self.path.split('/')[-1])
        self.end_headers()
        if self.command=='GET': self.wfile.write(data)
    do_HEAD = do_GET
ThreadingHTTPServer(('127.0.0.1',5015),ReadOnly).serve_forever()
PY
shasum -a 256 serve.py >>SHA256SUMS
shasum -a 256 -c SHA256SUMS
python3 -I -B serve.py
```

In the primary Mac Bash run this block. Require one loopback listener
owned by the Python process above. The check fetches the two manifests
by digest and verifies their config blobs. Record both full digests and
SHA256SUMS in the owner's private record. Keep the files, script and pins intact.

```bash
R="$HOME/ks0314-registry"
test "$(lsof -nP -iTCP:5015 -sTCP:LISTEN -Fn | sed -n 's/^n//p')" = '127.0.0.1:5015'
cat >"$M/check.py" <<'PY'
import hashlib,json,re,sys,urllib.request
base='http://127.0.0.1:5015/v2/ks0314/'
opener=urllib.request.build_opener(urllib.request.ProxyHandler({}))
def get(name,kind,k):
    if not re.fullmatch('sha256:[0-9a-f]{64}',k): raise SystemExit('bad pin')
    url=base+name+'/'+kind+'/'+k
    req=urllib.request.Request(url,headers={'Accept':'application/vnd.oci.image.manifest.v1+json' if kind=='manifests' else '*/*'})
    with opener.open(req,timeout=6) as r:
        raw=r.read(1048576)
        if (r.status!=200 or r.url!=url or r.headers.get('Docker-Content-Digest')!=k or
            'sha256:'+hashlib.sha256(raw).hexdigest()!=k): raise SystemExit('registry mismatch')
        return json.loads(raw)
php,node=sys.argv[1:]
if php==node: raise SystemExit('same digest')
for name,k in (('php',php),('node',node)):
    m=get(name,'manifests',k)
    if m['schemaVersion']!=2 or not m['layers']: raise SystemExit('manifest')
    c=get(name,'blobs',m['config']['digest'])
    if (c['os'],c['architecture'])!=('linux','amd64'): raise SystemExit('wrong platform')
    print(name,k,'linux/amd64')
PY
read -r phpPin nodePin <"$R/pins"
python3 -I -B "$M/check.py" "$phpPin" "$nodePin"
{ cat "$R/pins" "$R/SHA256SUMS"; } >"$M/images.private"
shasum -a 256 "$R/pins" "$M/check.py"
scp "$R/pins" "$M/check.py" "root@$H:/root/ks0314/"
```

### 21. Host and Mac · Reviewer opens the registry tunnel

Host reviewer, before opening **or reopening** the reverse tunnel.
Compare both hashes with the Mac before executing the checker. The ports of
the registry and of the two test origins in E must be free, outside the
kernel's temporary range and not bound by any container.

```bash
sha256sum "$W/pins" "$W/check.py"
read -r phpPin nodePin <"$W/pins"
phpRef="127.0.0.1:5015/ks0314/php@$phpPin"
nodeRef="127.0.0.1:5015/ks0314/node@$nodePin"
free_ports() {
  local lo hi port listeners
  read -r lo hi </proc/sys/net/ipv4/ip_local_port_range
  printf 'Temporary range %s–%s\n' "$lo" "$hi"
  for port in "$@"; do
    (( port < lo || port > hi ))
    listeners=$(ss -H -ltn "sport = :$port")
    test -z "$listeners"
    python3 -I -B -c 'import socket,sys
with socket.socket() as s:
    s.setsockopt(socket.SOL_SOCKET,socket.SO_REUSEADDR,1)
    s.bind(("127.0.0.1",int(sys.argv[1])))' "$port"
  done
  docker ps -aq | while read -r id; do
    docker inspect -f '{{json .HostConfig.PortBindings}}' "$id"
  done | python3 -c 'import sys,json
for line in sys.stdin:
 for bindings in (json.loads(line) or {}).values():
  if any(b["HostPort"] in sys.argv[1:] for b in bindings or []): raise SystemExit("reserved")' "$@"
  echo "free: $*"
}
free_ports 5015 18141 18142
```

Keep the registry open. In another Mac Bash set `H`
privately, then run in the foreground. Require normal host key verification.
Stop if forwarding is refused or redirected. Never change sshd settings,
the Docker daemon or install a registry on the VPS.

```bash
ssh -NT -S none -o ExitOnForwardFailure=yes -o ServerAliveInterval=15 \
  -o ServerAliveCountMax=3 -R 127.0.0.1:5015:127.0.0.1:5015 "root@$H"
```

Host reviewer. Require the **only** TCP listener on 5015 to be IPv4
loopback, owned by this SSH session. If any other binding appears, stop
the new forward immediately with Ctrl-C, verify closure and stop the gate.
Docker then pulls both images. The checker alone cannot prove that Docker
negotiates HTTP after its initial TLS probe.

```bash
registry_ok() {
  local sockets
  sockets=$(ss -H -ltnp 'sport = :5015')
  test "$(printf '%s\n' "$sockets" | awk '{print $4}')" = '127.0.0.1:5015'
  grep -F 'sshd' <<<"$sockets"
  python3 -I -B "$W/check.py" "$phpPin" "$nodePin"
}
registry_ok
for ref in "$phpRef" "$nodeRef"; do
  date -u
  docker pull "$ref"
  test "$(docker image inspect --format '{{.Os}}/{{.Architecture}}' "$ref")" = linux/amd64
done
date -u
```

**Mandatory before every action on the PHP and Node.js sites** that starts,
replaces or stops a container, run `registry_ok` in the host shell. Never rely
on cached layers. Launch, restart and rollback pull by digest. See
[tunnel loss](#tunnel-loss) before any retry. Keep the same tunnel open
until block 30.

### 22. Host · Reviewer prepares the sites from the command line

This creates the PHP and Node.js sites and the private copies of the static and
PHP sites. The owner then only does the parts under test. The Node.js site gets
its first release from the owner in block 25.

```bash
stage() {
  local copy base
  copy=$(copy_of "$1")
  keelstead site clone "$1" "$copy" --prepare --expected-revision="$(rev "$1")" | tee "$W/prepare"
  base=$(awk '/^Baseline: /{print $2}' "$W/prepare")
  keelstead site clone "$1" "$copy" --allocate="$base" | tee "$W/allocate"
  remember "$copy"
  if test -n "${2:-}"; then
    keelstead site authorize "$copy" --repository="${2%@*}"
    keelstead site clone "$1" "$copy" --launch="$base" | tee "$W/allocate"
  fi
  if test "$1" != "$proxy"; then go_live "$copy" "$W/allocate"; fi
}
registry_ok
idle running
free -m
df -h /var/lib/docker /srv
stage "$static"
page "$(copy_of "$static")" 1 'ks0314-static whole'
keelstead site create "$php" --type=php --port=8080 --health=/
remember "$php"
keelstead site authorize "$php" --repository="${phpRef%@*}"
keelstead site deploy "$php" --image="$phpRef" --private --expected-revision=0 | tee "$W/deploy"
go_live "$php" "$W/deploy"
page "$php" 1 'ks0314-php public 8'
hidden "$php" /project.txt 'project file' 200 'ks0314-php public 8'
test "$(keelstead site run "$php" -- pwd | tail -n 1)" = /app
registry_ok
stage "$php" "$phpRef"
page "$(copy_of "$php")" 1 'ks0314-php public 8'
keelstead site create "$node" --type=node --port=8080 --health=/health
remember "$node"
keelstead site authorize "$node" --repository="${nodeRef%@*}"
reloads after-setup
```

`hidden` checks the status and the whole answer, not only that the private text
is absent. A redirect or a server error stops the gate. The PHP server gives every
unknown path to `index.php`, so the expected answer for `/project.txt` is status
200 with the text of the front page. A static site answers 404.

Expect 6 reloads, one more for each new hostname. The Node.js site has no route yet.

```bash
keelstead api enable
openssl x509 -in "$CA" -outform DER | sha256sum
note() {
  local want=${2:-succeeded} row id op state n
  row=$(fresh)
  if test -z "$row"; then echo 'NOT RECORDED: no new job yet. Run note again.'; return 0; fi
  test "$(wc -l <<<"$row")" = 1
  read -r id op <<<"$row"
  echo "$id $op"
  test "$op" = "$1"
  for n in {1..60}; do
    keelstead job status "$id" >"$W/job.now"
    state=$(python3 -c 'import json,sys
print(json.load(open(sys.argv[1]))["Job"]["State"])' "$W/job.now")
    case "$state" in queued|waiting|running|background) sleep 2 ;; *) break ;; esac
  done
  case "$state" in queued|waiting|running|background)
    echo "NOT RECORDED: still $state. Run note again."
    return 0 ;;
  esac
  python3 -c 'import json,sys
j=json.load(open(sys.argv[1]))["Job"]
print(j["State"],j["Started"],j["Finished"],j["Result"])' "$W/job.now"
  test "$state" = "$want"
  mv "$W/job.now" "$W/job-$id"
  printf '%s %s\n' "$id" "$state" >>"$W/actions"
  date -u
}
```

Turning management on reloads Caddy once more.

`fresh` also lists the queued backup of block 14 until it is recorded. Do that
once now, then open the same tunnel and Firefox profile as in block 12. The
owner signs in.

```bash
note backup
```

**After every confirmed dialog** the reviewer runs `note` with the operation in
the tables below. It finds the one new job, waits for it and checks its name
and result. If it prints **NOT RECORDED**, run it again. A review, a refusal
before confirmation or a cancelled dialog must create no job. Stop if a result is uncertain.
Never resubmit in a new dialog.

### 23. Browser and host · The static site

The owner opens `static-copy-ks0314.keelstead.test` → **Settings** → **Domain
settings**.

While a page loads, this card can briefly say *Could not read the folder. Refresh
to try again.* Wait a few seconds. Stop only if it stays after one refresh.

1. Type `missing` in **Public directory** and choose **Save changes**. The dialog
   **Staging · Change folder** checks the folder by itself. It must say *This
   release has no folder with that name.* Choose **Cancel**. No job.
2. Type `dist` and choose **Save changes**. **Folder** shows *Whole bundle → dist*
   and a warning says *First folder for this site*. Type the site name and choose
   **Staging · Change folder**. Wait for *The private candidate is ready*, then
   choose **Done**.
3. **Candidate saved** now offers **Test in staging**. Choose it, then **Review**.
   Type the name and choose **Staging · Activate locally**.
4. Open `static-ks0314.keelstead.test` → **Settings**. The folder is locked and
   **Change on staging** is offered. Then **Staging** → **Run checks**. The checks
   run by themselves and the dialog says *Ready to promote*. Choose **Review
   promotion**. **Folder** shows *Whole bundle → dist* with the same warning. Type
   the name, enter the password and choose **Promote release**.
5. **Overview** → **Roll back**. **Folder** shows *dist → Whole bundle*. Type the
   name and choose **Confirm rollback**.

| Step | `note` | Host check after it |
| --- | --- | --- |
| 2 | `stage-root` | |
| 3 | `stage-activate` | first check block |
| 4 | `stage-promote` | second check block |
| 5 | `rollback` | third check block |

```bash
test "$(awk 'END{print NR}' "$W/actions")" = 3
page "$(copy_of "$static")" 2 'ks0314-static dist'
hidden "$(copy_of "$static")" /extra.txt 'only in the whole bundle' 404 ''
page "$static" 1 'ks0314-static whole'
page "$static" 1 'only in the whole bundle' /extra.txt
reloads static-copy
```

```bash
page "$static" 2 'ks0314-static dist'
hidden "$static" /extra.txt 'only in the whole bundle' 404 ''
reloads static-live
```

```bash
page "$static" 3 'ks0314-static whole'
page "$static" 3 'only in the whole bundle' /extra.txt
keelstead site rollback "$static" --expected-revision=3
page "$static" 4 'ks0314-static dist'
reloads static-back
```

Expect 8 reloads after the copy, 9 after production and still 9 at the end: one
for the first folder of each site. Both rollbacks reload nothing. The reviewer's second rollback
returns to `dist`, so the backup in F contains it.

### 24. Browser and host · The PHP site

Run `registry_ok` before each action. The owner opens
`php-copy-ks0314.keelstead.test` → **Settings**. The field is called **Root directory**.

1. `missing` → **Save changes**. The folder of an image is only checked by the
   job, so type the name and confirm. The job must fail with *This release has no
   folder with that name.* The copy keeps running.
2. `admin` → **Save changes**, review *Set by the image → admin*, confirm. There is
   no Caddy warning. Wait for *The private candidate is ready*.
3. **Test in staging**, **Review**, confirm.
4. Production `php-ks0314.keelstead.test`: **Staging** → **Run checks**, **Review
   promotion**. Tick the unchanged database schema, type the name, enter the
   password and choose **Promote release**.
5. **Deployments** → **Restart site**. The folder must survive.

| Step | `note` | Host check after it |
| --- | --- | --- |
| 1 | `stage-root failed` | `page "$(copy_of "$php")" 1 'ks0314-php public 8'` |
| 2 | `stage-root` | |
| 3 | `stage-activate` | `page "$(copy_of "$php")" 2 'ks0314-php admin 8'` |
| 4 | `stage-promote` | `page "$php" 2 'ks0314-php admin 8'` |
| 5 | `restart` | the block below |

```bash
page "$php" 3 'ks0314-php admin 8'
hidden "$php" /project.txt 'project file' 200 'ks0314-php admin 8'
test "$(keelstead site run "$php" -- pwd | tail -n 1)" = /app
test -z "$(docker ps -aq --filter label=dev.keelstead.role=folder-check)"
reloads php
```

The visitor's folder moved to `admin`. Commands still start in `/app`, so
Artisan and workers would keep working. Still 9 reloads.

### 25. Browser and host · The Node.js site

Run `registry_ok` before each action. The owner opens `node-ks0314.keelstead.test`
→ **Deployments**.

1. **Deploy privately**. Enter the Node.js digest from `pins` in **Image digest**
   and `web` in **Folder**. **Review** shows *Set by the image → web*. Choose
   **Deploy privately**.
2. **Activate release**, set **Visibility** to **Local only**, **Review**, type the
   name and choose **Activate release**.

| Step | `note` |
| --- | --- |
| 1 | `launch` |
| 2 | `activate` |

```bash
page "$node" 1 'ks0314-node web /app/web'
test "$(keelstead site run "$node" -- pwd | tail -n 1)" = /app/web
registry_ok
stage "$node" "$nodeRef"
page "$(copy_of "$node")" 1 'ks0314-node web /app/web'
reloads node-start
```

The copy repeats the folder of production. Expect 11 reloads, one more for each hostname.
The owner opens `node-copy-ks0314.keelstead.test` → **Settings**. The field is
called **Application directory** and shows *Starts in /app/web*.

3. `api` → **Save changes**, review *web → api*, confirm.
4. **Test in staging**, **Review**, confirm.
5. Production `node-ks0314.keelstead.test`: run the checks and promote as in block 24.
6. **Deployments** → **Restart site**.
7. **Overview** → **Roll back**. **Folder** shows *api → web*.

| Step | `note` | Host check after it |
| --- | --- | --- |
| 3 | `stage-root` | |
| 4 | `stage-activate` | `page "$(copy_of "$node")" 2 'ks0314-node api /app/api'` |
| 5 | `stage-promote` | `page "$node" 2 'ks0314-node api /app/api'` |
| 6 | `restart` | `page "$node" 3 'ks0314-node api /app/api'` |
| 7 | `rollback` | the block below |

```bash
page "$node" 4 'ks0314-node web /app/web'
test "$(keelstead site run "$node" -- pwd | tail -n 1)" = /app/web
test -z "$(fresh)"
awk 'END{print NR,"recorded"}' "$W/actions"
caddy_ref
survivors after-folders
idle running
reloads node
```

Expect 17 recorded jobs, one of them the backup of block 14, and still 11 reloads.

## E · Files before one private proxy

**Owner approval E** covers two harmless test origins on the host's loopback
address, one private proxy and its private copy. No public hostname. Nothing
here reaches the internet.

### 26. Host · Reviewer starts the origins and prepares the proxy

In a separate host terminal run both origins in the foreground. They only
answer with their own name, the method and the path. Keep it open through block 30.

```bash
free_ports 18141 18142
```

```bash
python3 -I -B - <<'PY'
import http.server,threading
class Origin(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        name={18141:'live',18142:'test'}[self.server.server_port]
        body=('origin %s %s %s\n'%(name,self.command,self.path)).encode()
        self.send_response(200)
        self.send_header('Content-Length',str(len(body)))
        self.end_headers()
        if self.command!='HEAD': self.wfile.write(body)
    do_HEAD=do_GET
ports=[http.server.ThreadingHTTPServer(('127.0.0.1',p),Origin) for p in (18141,18142)]
threading.Thread(target=ports[0].serve_forever,daemon=True).start()
print('origins ready',flush=True)
ports[1].serve_forever()
PY
```

In the reviewer's host shell:

```bash
live=http://127.0.0.1:18141
test=http://127.0.0.1:18142
F="$W/files"
mkdir -p "$F/assets/new"
echo 'top file' >"$F/top.txt"
echo 'old script' >"$F/assets/app.js"
echo 'new script' >"$F/assets/new/app.js"
chmod -R a+rX "$F"
keelstead site create "$proxy" --type=proxy --health=/ready
remember "$proxy"
keelstead site authorize "$proxy" --upstream="$live"
keelstead site deploy "$proxy" --upstream="$live" --private --expected-revision=0 | tee "$W/deploy"
go_live "$proxy" "$W/deploy"
page "$proxy" 1 'origin live GET /app.js' /app.js
stage "$proxy"
keelstead site authorize "$(copy_of "$proxy")" --test-upstream="$test"
keelstead site deploy "$(copy_of "$proxy")" --upstream="$test" --files="$F" --root=assets --dry-run
keelstead site deploy "$(copy_of "$proxy")" --upstream="$test" --files="$F" --root=assets \
  --private --expected-revision=0 | tee "$W/deploy"
page "$proxy" 1 'origin live GET /app.js' /app.js
reloads proxy-setup
```

The dry run finds 2 files in `assets`. Expect 12 reloads, one more for the
production hostname. The copy is not live yet.

### 27. Browser and host · Owner reviews, changes the folder, promotes and rolls back

The owner opens `proxy-copy-ks0314.keelstead.test` → **Deployments**.

1. **Test in staging** → **Review**. **Files served first** shows two files. A warning
   says *2 files · … skip the application’s sign-in*. Type the name and confirm.
2. **Settings** → **Files directory**: `assets/new` → **Save changes**, review
   *assets → assets/new* and one file, confirm.
3. **Test in staging**, **Review**, confirm.
4. Production `proxy-ks0314.keelstead.test`: **Staging** → **Run checks**. Set
   **Approved origin** to `http://127.0.0.1:18141`, choose **Run checks**, then
   **Review promotion**. It shows the same sign-in warning and *First folder for
   this site*. Type the name, enter the password and choose **Promote release**.
5. **Overview** → **Roll back**. A warning says *This removes 1 file · … from
   production*.

| Step | `note` | Host check after it |
| --- | --- | --- |
| 1 | `stage-activate` | `page "$(copy_of "$proxy")" 1 'old script' /app.js` |
| 2 | `stage-root` | |
| 3 | `stage-activate` | `page "$(copy_of "$proxy")" 2 'new script' /app.js` |
| 4 | `stage-promote` | first check block |
| 5 | `rollback` | second check block |

```bash
page "$proxy" 2 'new script' /app.js
page "$proxy" 2 'origin live GET /' /
page "$proxy" 2 'origin live GET /top.txt' /top.txt
page "$(copy_of "$proxy")" 2 'origin test GET /' /
reloads proxy-live
```

```bash
page "$proxy" 3 'origin live GET /app.js' /app.js
page "$proxy" 3 'origin live GET /' /
test -z "$(fresh)"
awk 'END{print NR,"recorded"}' "$W/actions"
idle running
reloads proxy-back
```

Expect 22 recorded jobs. Production and the copy use different origins, and
promotion moved only the files and their folder. The rollback removes the files
again. Expect 14 reloads, one more for the copy and one for the first files in
production. The rollback adds none.

## F · Verified backup and close

**Owner approval F** covers one full backup with all test sites active, the
retirement of the listed test sites, management off and the final checks. No
purge and no cleanup.

### 28. Host → Mac owner · A full backup that contains folders

The owner checks Activity for the recorded actions, signs out and checks that the
protected content clears. Stop the dashboard tunnel. Keep the registry, the
origins and both monitors running.

```bash
keelstead api disable
closed
caddy_ref
survivors before-close
idle running
active() { keelstead site status "$1" | grep -F "$2"; }
active "$static" 'Active folder: dist'
active "$php" 'Active folder: admin'
active "$node" 'Active folder: web'
active "$(copy_of "$proxy")" 'from folder assets/new'
capture folders
```

```bash
fetch_set folders
```

```bash
verify_set folders
```

This set holds a folder of every kind: the static, PHP and Node.js production
sites and the files of the proxy copy. The owner's check proves that the encrypted archive with these releases opens and
matches its manifest. A restore is proven in the lab only.

### 29. Owner and host · Retire only the listed test sites

The owner approves the exact printed list. It must contain only names that end in
`-ks0314.keelstead.test`, eight in a full run. Copies go first.

```bash
sort -t- -k2,2 "$W/targets" | awk '$1~/-copy-/{print;next}{rest=rest $0 "\n"} END{printf "%s",rest}' >"$W/retire.list"
awk '$1!~/^(static|php|node|proxy)(-copy)?-ks0314\.keelstead\.test$/{exit 1}' "$W/retire.list"
while read -r name id; do test "$(siteid "$name")" = "$id"; echo "$name $id"; done <"$W/retire.list"
```

```bash
retired_id() {
  local id
  id=$(awk -v n="$1" '$1==n{print $2}' "$W/targets")
  [[ "$id" =~ ^[a-f0-9-]{36}$ ]]
  keelstead site retired | awk -v n="$1" -v id="$id" '$1==id && $2==n{hits++} END{exit hits!=1}'
  keelstead site list | awk -v n="$1" '$1==n{bad=1} END{exit bad}'
}
retire() {
  local confirm
  test "$(siteid "$1")" = "$2"
  case "$1" in php-*|node-*) registry_ok ;; esac
  keelstead site delete "$1" >"$W/delete.plan"
  sed 's/--confirm=[^ ]*/--confirm=(masked)/' "$W/delete.plan"
  confirm=$(grep -oE -- '--confirm=[^ ]+' "$W/delete.plan" | head -n 1)
  keelstead site delete "$1" "$confirm"
  rm "$W/delete.plan"
  retired_id "$1"
  test -z "$(docker ps -aq --filter "label=dev.keelstead.site=$2")"
}
while read -r name id <&3; do
  if siteid "$name" >/dev/null 2>&1; then retire "$name" "$id"; else retired_id "$name"; fi
done 3<"$W/retire.list"
keelstead site retired >"$W/retired.end"
{ awk 'NR>1{print $1,$2}' "$W/retired.start"; awk '{print $2,$1}' "$W/targets"; } | sort >"$W/expected"
awk 'NR>1{print $1,$2}' "$W/retired.end" | sort | cmp - "$W/expected"
idle running
reloads after-retirement
```

`registry_ok` runs before each of the four PHP and Node.js sites, as block 21
requires. If it fails, that site and the ones after it stay as they are. Follow
[tunnel loss](#tunnel-loss), then run only this second block again. It checks the
sites that are already retired and goes on with the rest.

Expect 23 reloads: management off and one for each of the eight hostnames.
Files, history and backups of the retired sites stay on the host.

### 30. Mac and host · Close the registry, the origins and the ledger

Ctrl-C the registry forward of block 21 and the origins of block 26. Then stop the
registry on the Mac with Ctrl-C and check the retained files.

```bash
if lsof -nP -iTCP:5015 -sTCP:LISTEN; then exit 1; fi
(cd "$HOME/ks0314-registry"; shasum -a 256 -c SHA256SUMS; cat pins)
```

```bash
free_ports 5015 18141 18142
ledger() {
  python3 - "$W" <<'PY'
import collections,json,pathlib,sqlite3,sys
root=pathlib.Path(sys.argv[1])
def require(ok,why):
    if not ok: raise SystemExit(why)
def lines(name): return (root/name).read_text().splitlines()
before=lines("before-console")
base={s.split()[1] for s in before if s.startswith("job ")}
counts={s.split()[0]:int(s.split()[1]) for s in before
        if s.startswith(("requests ","api_actions ","api_backups "))}
actions=dict(s.split() for s in lines("actions"))
targets={s.split()[1] for s in lines("targets")}
require(len(base)==counts["requests"] and len(actions)==len(lines("actions")) and not base&set(actions),"action list")
q=sqlite3.connect("file:/var/lib/keelstead/queue.db?mode=ro",uri=True)
q.execute("pragma query_only=on")
q.execute("begin")
require(q.execute("select count(*) from requests where finished='' or payload is not null").fetchone()==(0,),"unsettled or retained payload")
require({r[0] for r in q.execute("select id from requests")}==base|set(actions),"job set changed")
old={r[0] for r in q.execute("select job from api_actions")}
require(len(old&base)==counts["api_actions"] and
        q.execute("select count(*) from api_backups").fetchone()==(counts["api_backups"],),"earlier action set changed")
total=collections.Counter()
for key,want in actions.items():
    [(op,state,actor,binding)]=q.execute("select operation,state,actor,binding from requests where id=?",(key,)).fetchall()
    require(state==want,key+" state")
    total[op,state]+=1
    if key not in old:
        require((op,actor)==("backup","local-root"),key+" is not a browser action")
        continue
    [(env,who,done)]=q.execute("select environment,actor,state from api_actions where job=?",(key,)).fetchall()
    require(env in targets and who==actor and done==state and json.loads(binding).get("Action"),key+" target")
    events=q.execute("select event,outcome from audit where job=? and request=? and actor=?",(key,key,actor)).fetchall()
    require(sum(e==op+".accepted" for e,_ in events)==1 and events.count((op+".transition",state))==1,key+" audit")
for (op,state),n in sorted(total.items()): print(op,state,n)
print("actions",len(actions))
PY
}
ledger | tee "$W/ledger.txt"
```

Expect `backup` 1, `launch` 1, `activate` 1, `restart` 2, `rollback` 3, `stage-activate` 5,
`stage-promote` 4, `stage-root` 4 succeeded and 1 failed, 22 in total. Command line changes create no
job. A dialog that was opened and closed creates none either.

### 31. Host reviewer → Mac owner · Final checks and verified backup

```bash
services
closed
quiet
installed rc4
cp "$W/initial.caddy" "$W/caddy.ref"
survivors final-state
keelstead recovery status
keelstead doctor
capture final
keelstead backup history
idle running
witness running >"$W/final.state"
grep -E '^(requests|api_actions|audit |operator|server|keelstead |queue )' "$W/final.state"
keelstead audit export >"$W/final.audit"
date -u
```

```bash
fetch_set final
```

```bash
verify_set final
```

Expect v0.3.14-rc.4 and dashboard `512d4935…`, inventory 28, queue 6,
22 new requests, no replay or lost jobs, clean doctor, dispatch running,
management off, 9443 closed, only the one disabled test timer and all original
sites, routes, containers and the Caddy file as in block 5.
The final set contains a full backup and receipt only.

### 32. Mac · Reviewer closes monitoring and reports

Wait 15 seconds after the final owner verification. Then stop both monitors with
Ctrl-C and confirm that none remains on the host. In the primary Mac shell run
both blocks and review both the raw logs and the summary.

```bash
scp "root@$H:/root/ks0314/local-rc4.log" "$M/local-rc4.log"
(cd "$M"; shasum -a 256 -c earlier.sha256)
```

Paste the report only after the first block has ended. While a command runs, a Mac
terminal keeps about 1,000 typed characters and drops the rest.

```bash
python3 - "$M" <<'PY'
import datetime,pathlib,sys
M=pathlib.Path(sys.argv[1])
def utc(t): return datetime.datetime.fromtimestamp(t,datetime.timezone.utc).isoformat()
def report(window,name):
    data=[line.split() for line in (M/name).read_text().splitlines()]
    times=[int(t) for t,_ in data]
    gaps=[b-a for a,b in zip(times,times[1:])]
    bad=[(utc(int(t)),code) for t,code in data if code!="200"]
    print(window,name,utc(times[0]),utc(times[-1]),len(data),"checks",len(bad),"failures",
          max(gaps),"s max gap",bad)
    return times[0],times[-1],min(gaps)>0 and max(gaps)<=10 and not bad
swap=(M/"candidate/manifest").stat().st_mtime
end=(M/"final/manifest").stat().st_mtime
earlier=[line.split()[1] for line in (M/"earlier.sha256").read_text().splitlines()]
stop=[]
for kind in ("public","local"):
    old=sorted(report("EARLIER",name) for name in earlier if name.startswith(kind))
    first,last,clean=report("RC4",kind+"-rc4.log")
    windows=old+[(first,last,clean)]
    for a,b in zip(windows,windows[1:]):
        print("NOT MONITORED",kind,utc(a[1]),utc(b[0]),b[0]-a[1],"s")
    if not clean: stop.append(kind+": failure or gap since rc.4")
    if first>swap: stop.append(kind+": started after the check before the rc.4 swap")
    if last<end-10: stop.append(kind+": ended before the final verification")
    if kind=="local" and not all(w[2] for w in old): stop.append("local: failure or gap before rc.4")
if stop: raise SystemExit("investigate monitor: "+"; ".join(stop))
PY
```

The two windows are separate results and are never added up. `RC4` must be
without a failure and must reach from before the swap to after the final
verification. `EARLIER` covers A, B and the stopped attempt. Its public
failures and gaps do not stop this block, because the owner decided on them
during those gates. Compare each one with the private record. A failure that is
not in the record is a stop. Nothing is known about public availability in a
`NOT MONITORED` interval.

Keep all original logs untouched. Record owner decisions and skipped coverage,
handoffs, UTC gate and pause times, job and audit deltas, every reload count,
the counts, failures and gaps of both windows, the unmonitored intervals, site
revisions, all backup IDs, ciphertext hashes and verification locations. List retained
test data, images and recovery sets. Keep private evidence and
keys under owner control until separate cleanup approval. Report observed
availability only. Sampling cannot exclude a shorter interruption.

## Stop and recovery rules

- At the first discrepancy, stop new actions. Keep the monitors and known
  working services running. Record UTC, the gate, exact IDs, status and
  journal. Freeze producers. If dispatch is running and must be contained,
  use `keelstead agent pause` and inspect `keelstead agent status`. Wait
  for in-flight changes to settle. Never force-stop, auto-acknowledge,
  purge or repeat a switch to clear a hold.
- If a swap fails, keep management closed and dispatch paused. Verify the
  installed bytes and databases first. With explicit recovery approval,
  if services are stopped and `live.sha256` still matches, use `swap`
  with the **same** protected label and its **original** payload
  (`pre old`, `baseline base`, `returned rc`, `reinstall base`,
  `candidate rc` or `schema28 rc4`).
  Recheck every witness before resuming. Never start mixed versions.
- **Before block 17** a return to v0.3.13 needs a newly drained, protected
  current pair as in block 13. Do not rewind to an earlier queue.
- **After block 17 never install v0.3.13.** It cannot open inventory 28. Prefer
  forward repair. Going back means an offline restore of `schema28` with its
  control set, which loses all later jobs, audit and data. That needs a
  separate owner-approved recovery plan. Never edit schema versions or repair
  rows by hand.
- If a folder change fails after confirmation, the live release stays. Record
  the job and its result code. Do not try other names to get past it.
- If a promotion or activation is interrupted, preserve the evidence and
  inspect the [job recovery guide](JOBS.md#stop-cancel-and-recover) with
  the owner. Do not disturb the protected sites or their data.
- If an origin of E stops, the test proxy answers 502. That is no product
  failure. Start the same program again, then repeat the last read-only check.

### A lost host shell

A failed check closes the host shell. That is a stop. The running sites and
jobs continue. After the owner agrees to go on, open a new host shell as in
the introduction and reload the saved helpers. The file holds functions, paths and IDs only.
Then repeat only read-only checks before choosing the next block. If the
shell was lost inside a swap, use the swap rule above instead.

```bash
set -euo pipefail
umask 077
export LC_ALL=C TZ=UTC
test "$(stat -c '%u:%a' /root/ks0314/shell.sh)" = 0:600
. /root/ks0314/shell.sh
PROMPT_COMMAND=save_shell
keelstead agent status
```

### A lost Mac shell

From R0 on, run the first block of R0 again in a new `/bin/bash`. It changes
nothing but `mac.sh`. If a monitor was lost too, stop. A third window needs new
log names and a changed block 32, agreed with the owner.

### A lost dashboard tunnel

The dashboard shows a connection error. Host jobs continue. Do not repeat a
click. Restart the same tunnel from block 12 and sign in again if asked. Find the last action
in Activity and with `fresh` on the host before doing anything else. If the
dialog is still open and offers **Retry same request**, use only that.

### Tunnel loss

Existing containers keep running if the registry tunnel drops. Stop
the gate. Record UTC, the last known good checks, job IDs, candidates and
listener state. Do not classify a transport failure as a product failure without
evidence. Do not restart containers or resubmit. If the
registry itself stopped, restart it in a foreground Mac shell from the
**same** immutable files after checking the recorded hashes and pins.

```bash
cd "$HOME/ks0314-registry"
shasum -a 256 -c SHA256SUMS
cat pins
python3 -I -B serve.py
```

On the host require `free_ports 5015` before opening the tunnel of block 21 again, then
`registry_ok`. Stop on any refusal, unfamiliar listener or changed range. If
state is uncertain, preserve it for review. Never reuse a different digest,
publish the registry, or rely on a cached local image for recovery.

### Image dependencies and separate cleanup decision

- `pre`, `baseline`, `returned`, `reinstall`, `upgrade`, `candidate`, `schema28` and
  `upgraded` contain no
  site that needs a test image. `final` follows retirement.
- `folders` and the promotion safety archives of D contain live sites that need
  one of the two images, and the proxy archives need its origins. Record their
  IDs with both pins. Backups do not contain image layers.
- Every archive from block 18 on needs v0.3.14 or later to restore.
- Keep both image archives, the registry directory, pins, checksums and
  evidence on the Mac. Keep the retired sites' files, every recovery set and both
  images on the VPS. No prune, purge or evidence deletion. Present the owner
  with IDs, coverage, dependencies and space before any separate cleanup
  decision.

## Lab check of this guide

The finished guide was run in order on 23 December 2026 in a fresh disposable
Ubuntu 24.04 guest on ARM64, except for the parts in the table below. It ran
with real Docker, Caddy, systemd and the ARM64 packages of the same
revisions. A real browser made every dashboard change of blocks 23–27 in the
packaged dashboard. The guest began on v0.3.13-rc.4 with inventory 27 and queue
6, two original sites, one retired site and one disabled timer. The reload
totals and the 22 jobs in this guide come from that run. The monitor of the
local site saw no failure. The run paused once in block 25, because the lab's
click script did not wait for a running job. It went on from the same step.

These parts were different in the lab:

| Part | In the lab | On the VPS |
| --- | --- | --- |
| Architecture | ARM64 | AMD64. Package, hash and platform checks use the AMD64 values |
| Original sites | Two, with other revisions | Three, as named in block 5 |
| PHP image | A stand-in program with the standard server file and command | The real FrankenPHP image of block 19 |
| SSH, the three tunnels and the public monitor | Replaced by local copies and a second local registry | Real |
| GitHub check in block 9 | Left out, `dev` was not pushed | Real |
| Recovery key and terminal prompts | A throwaway key, answers typed by a script | The owner |

The two AMD64 images were built on the Mac from the text of block 19 and passed
the content checks of block 20, but were not started there. The folder change of
a real PHP image was proven in the [native AMD64
run](milestones/v0.3.14.md#second-native-amd64-run).

Extra checks: *no* at the upgrade question left inventory 27 unchanged. The
lost-shell block restored every helper. The registry restarted from the same
files. The recovery swaps and a restore of `upgrade` were not tried with this
guide.

The guide was run again for rc.4 on the same day in a fresh guest, now with one
fully covered retired site. Blocks 16 and 17 of the earlier guide came first:
rc.3 refused the upgrade with the message seen on the VPS, block 17 reported
inventory 27 and dispatch was resumed. Then gate R and every later block ran in
order with rc.4 and reached 28. The reload totals were the same. Both monitors
made 170 checks without a failure.

That run stopped four times and went on from the same step. None was a fault in
Keelstead or in a block. Block R1 refused a checkout with an uncommitted file. A
lab image was missing in block 19. The registry started too slowly for the lab
script before block 20. The click script stopped watching a promotion in block 24
that had succeeded. Block 3 ran without its checkout comparison, because the
checkout is now at rc.4.

After the first review the interrupted-upgrade check, `hidden` and the retirement
loop were corrected and the whole guide was run again in a fresh guest. The lab's
click script stopped twice in block 25 and went on from the same step: once the
page was still loading, once a status read failed after the job was accepted. That
job had succeeded. The corrected checks were also given bad cases:

| Check | Refused | Accepted |
| --- | --- | --- |
| Interrupted upgrade, block 17 | A command still running, a journal left, inventory 26 | Complete at 27 and complete at 28 |
| `hidden` | The private text with 200 or 500, a redirect, 500, 502, a wrong 200, 404 where 200 is expected | The exact expected 200 and 404 |
| Retirement, block 29 | No registry: nothing retired. Registry lost after one site: the other seven stayed | The second run finished the rest |

The lab's PHP program is a stand-in. The 200 from `index.php` for an unknown path
follows the [documented](https://frankenphp.dev/docs/config/) `php_server` rule and
is first seen on the real image in block 22.

After the review of rc.4 the continuation was run from fresh terminals. A new
guest with 45 covered retired sites went through blocks 1–16 of the earlier guide
with rc.3 up to the refused upgrade. Then every shell and the public monitor were
closed. R0–R3, 16–18, a last full backup, the fetch and check of that set and
block 32 followed in new interactive shells, pasted as text. Nothing of Gate A was
repeated. D, E and the retirement were not part of this run. Without R0 the first
command of R1 failed with *command not found*, as the reviewer saw. The new
checks were also given bad cases:

| Check | Refused | Accepted |
| --- | --- | --- |
| Earlier monitor stopped, R0 | The earlier host monitor still running | None running |
| Covered retired sites, block 16 | 0, 1, 44 and 46 | 45 |
| Monitor report, block 32 | A new log missing or empty, started after the swap or stopped before the final check. No final set. A failure or gap since rc.4. An earlier failure on the host | Two clean new logs, with an earlier public failure listed |

The first tries stopped in the lab's own typing script, which answered the key
prompt too early and could not type and read at the same time. One stop was a fault
of the guide: a Mac terminal drops text pasted while a command runs, and the long
report of block 32 arrived damaged. Blocks 19 and 32 are now in two parts. The
two parts of block 32 passed a paste at full speed, and the undivided block failed
again. The second part of block 19 was not run again.

The lab found and fixed these mistakes in the text: the preview comparison did
not allow for the new schema number, the port check refused recently closed
ports, a lost shell lost one name, a database query used a wrong column, and
several dialog steps and reload totals were wrong.
