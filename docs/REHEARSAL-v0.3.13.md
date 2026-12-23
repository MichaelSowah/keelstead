# v0.3.13 VPS rehearsal

**Completed on v0.3.13-rc.3 · source `b2dfae073667ad6675267b105a8eeecbfc5ee673` ·
[results](milestones/v0.3.13.md#v0313-rc3--vps-rehearsal-passed--23-december-2026).**
Corrected after the run in the saved shell helpers and steps 16, 20, 23 and 25.
The run itself used `5e82cf1`. [Gate G](#g--short-check-of-rc4) was added for v0.3.13-rc.4
and [passed](milestones/v0.3.13.md#rc4-live-check).
No live permission is implied. Follow the [proposed live gates](milestones/v0.3.13-plan.md#proposed-live-gates).
Read the [stop rules](#stop-and-recovery-rules) before starting.
The reviewer is the sole executor on the host. The owner approves each gate
separately, including reads, enters every password and typed confirmation,
and verifies each off-host set. No other session uses the host, except the
owner's one private file in optional block 26. No push here.
Keep the reviewed checkout fixed. Record UTC and IDs privately throughout.

| Gate | Steps | Exit check |
| --- | --- | --- |
| A | 1–8 | Confirm the actual baseline, monitor both sites, protect `pre`, install tagged v0.3.12 paused |
| B | 9–11 | Verify the published source, protect `baseline`, install rc.3, open the private console |
| C | 12–18 | Private registry, database, settings, uploads, processes, one lost reply, power and rollback |
| D | 19–28 | Backups, a real daily run, private copy, uploads, cancellation, promotion, audit download, retirement |
| E | none | D5 and D6 skipped unless the owner asks for them |
| F | 29–34 | Protect `returned`, run v0.3.12 with current data, queue one backup, protect `reinstall`, return to rc.3, verify `final` |
| G | 35–39 | Install rc.4, look at the fixed pages and cancel one waiting job |

**Owner decisions before starting.** Plan about four hours, mostly waiting
for copies and drains. Gates can be on different days only between A and B
or before F.

1. Off-site transfer in block 26, or skip it and leave that gap open.
2. D5 and D6 in Gate E, or skip them and leave that gap open.
3. Whether the reviewed commits may be pushed to public `dev` before B.

**What this run leaves open.** Record each one in the result.

- Off-site transfer unless block 26 runs, and D5 and D6 unless Gate E runs.
- The test site's own archive is checked as ciphertext on the host. The
  owner decrypts the whole-server sets only.
- A server schedule is a lab case. Its first save can start a server backup.
- The run starts with no timer files and ends with one disabled test timer
  and its stamp. The plan's *restore prior timer states* is met only in
  that nothing is scheduled.
- F-1 gets reload counts, not a cause.

Only fresh synthetic sites may change. Both hello sites and the replacement
`purge-ks037` are read-only witnesses. Protect all existing live and retired
sites, data and prior evidence. No reboot, clock change, destructive testing,
forced removal, schema change, queue export or cleanup. Never edit a timer
file or its stamp. An elapsed staging deadline, a crash during a job, a full
disk and a reboot during a schedule change are lab cases only.

Run one block at a time. Disable shell tracing and interactive history expansion
(`set +x; set +H`) before pasting commands. Stop on any failure, unexpected
output, lost shell or missing approval. Use one persistent root Bash on the
host and one `/bin/bash` at the repo root on the Mac. Keep helper definitions
for later steps. Set `H` privately to the approved SSH destination **without**
a username in each Mac shell using SSH. Require a known host key, no automatic
forwards, an encrypted Mac volume, tracing off and uninterrupted power. After
approval A, open the host shell with `ssh -t "root@$H" 'bash --noprofile --norc -i'`.
Use separate foreground terminals for the two monitors, the dashboard
forward, the relay, the registry and its reverse forward. Only the owner runs
`verify_set`. In a separate owner shell set `M="$HOME/ks0313-live"`,
`set -euo pipefail` and `umask 077` at the same checkout. The owner may
instead run the reviewer's prepared copy of the same function.

The offline control tar contains secrets and stays root-only on the host.
Only its checksum goes off-host alongside encrypted archives and receipts.
A host backup by itself cannot recover the job queue.

## A · Establish final v0.3.12

**Owner approval A** covers baseline reads, monitors, the freeze, protected
copies and the final v0.3.12 install. Review the [last live record](milestones/v0.3.12.md)
first. The recovery identity and previously confirmed [key export](INSTALLATION.md#4-download-and-confirm-recovery)
must be available to the owner. Verify the export decrypts privately before
any swap. Leave all previous sets intact.

### 1. Host · Reviewer, read only

Confirm the previous public monitor and dashboard tunnel have stopped on
the Mac and the previous local monitor has stopped on the host. Inspect
the private output of `pgrep -fl 'bash .*monitor|ssh .*9443|relay.py'` on both
machines (no match is normal). Check the Mac has no listener on 9443 or 5015 with
`lsof -nP -iTCP:9443 -iTCP:9444 -iTCP:5015 -sTCP:LISTEN` before starting either service.
Do not kill unknown processes. Check the actual service and dispatch state.
The last rehearsal is a comparison point only.

```bash
set -euo pipefail
umask 077
export LC_ALL=C TZ=UTC
W=/root/ks0313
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
test -z "$(timers)"
find /var/lib/systemd/timers -name '*keelstead*' -printf '%f %TY-%Tm-%Td\n' 2>/dev/null || true
test -z "$(systemctl list-units --all --plain --no-legend --no-pager 'keelstead-backup-*')"
keelstead recovery status
keelstead site list
keelstead backup history
keelstead doctor
sha256sum /etc/caddy/Caddyfile
docker ps -a --no-trunc --format '{{.ID}} {{.Names}} {{.State}}' | sort
```

`room` needs space for twenty copies of the largest archive plus 10 GiB. This
run keeps seven server sets and up to six site sets. Stop if it fails. Never
prune to make room.

Expect the three v0.3.12-rc.4 versions, dashboard `39d0ddf3…`, a healthy agent,
recovery confirmed, no timers and three active sites. Check public
`hello.keelstead.dev` r6, local `hello.keelstead.test` r10 and the exact
`purge-ks037` replacement hostname, ID, revision and marker. Stop for any
drift. This run expects **zero** timers. If any exist, stop for an amended
freeze and restoration procedure. Do not disable them by pattern.

### 2. Host · Reviewer, read-only state witness

Define once. The witness hashes full rows, including the signed binding and
input fingerprints. It prints only IDs, states, counts and digests. Compare
privately. Running it on the paused host also checks for active sessions.

```bash
witness() {
  python3 - "$1" <<'PY'
import hashlib, pathlib, sqlite3, stat, sys
def sha(data):
    return hashlib.sha256(data).hexdigest()
for name,version,expected in (
    ("keelstead",27,"64a73d42fbd5cd527525fbb98b17dcd63295ba1a3f5f88b8fc037eef314c8e4e"),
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

Expect inventory 27, queue 6, 418 requests, 125 actions, one browser backup
and 617 audit rows. Compare with the last rehearsal before accepting any
different counts. Check the audit
sequence and stable operator identity. Treat any unexpected difference as a stop.

### 3. Mac · Reviewer, verify the two existing program sets

Use the privately supplied SSH destination. Check the local release and candidate source
commits. The owner authorizes publication separately. No push is performed
by this guide.

```bash
set -euo pipefail
umask 077
export PYTHONDONTWRITEBYTECODE=1
: "${H:?set the approved SSH destination privately}"
M="$HOME/ks0313-live"
test ! -L "$M"
mkdir -m 700 "$M"
df -h "$M"
rev=b2dfae073667ad6675267b105a8eeecbfc5ee673
git diff --exit-code "$rev" HEAD -- ':!docs' ':!README.md' ':!scripts/acceptance'
test -z "$(git status --porcelain)"
test "$(git rev-parse 'v0.3.12^{}')" = c1790129c89521ebc2709610aabd98e7d4731085
GOPROXY=off CGO_ENABLED=0 go build -trimpath -o "$M/keelstead-mac" ./cmd/keelstead
"$M/keelstead-mac" version
cat >"$M/packages" <<'LIST'
old v0.3.12-rc.4 cccfbf4654b5d4cc2369d2100f5ed0b08647eee8 48c76ce9d81300fdf4134d19dc3e7005b7f3e5058b920cd361cd7fd1982f0e6a 39d0ddf3936a82c1973c19ba52f39f3217d9971e2b568a1472ef4d131aa20473
base v0.3.12 c1790129c89521ebc2709610aabd98e7d4731085 fc4c202547fe12a53946db3e0320bd81ebc26f5cea94165ffc17a92f986a8259 f705a3d01c2ade6dde4422134b74fcb14a7c9ab120f366c2f246df275531cfa5
rc v0.3.13-rc.3 b2dfae073667ad6675267b105a8eeecbfc5ee673 668d22bdd2b0654bc1fa3e9564ae0a45db6ce2f84d01e11109311e9339b12bfe 5d6ad1ae0d20418c9fd4f9acf753d2d594456676e0bb9e38a609275cda709075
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
M="$HOME/ks0313-live"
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
    for v in W D CA began app copy pid sid up stUp server unit T repo first second \
      lost newjob archive probeID; do
      if test -n "${!v+x}"; then printf '%s=%q\n' "$v" "${!v}"; fi
    done
    if declare -p bins >/dev/null 2>&1; then declare -p bins; fi
  } >"$W/shell.new"
  mv "$W/shell.new" "$W/shell.sh"
}
PROMPT_COMMAND=save_shell
```

```bash
scp "$M"/{monitor,packages,old.tgz,base.tgz} "root@$H:/root/ks0313/"
```

Host shell, then open a dedicated second reviewer terminal for the host monitor.

```bash
sha256sum "$W/packages"
```

Check the hash against block 3 and inspect `monitor` before running it.
Start the second terminal from the Mac. Watch both logs continuously, even
during each program swap. Require 200s and investigate gaps over ten seconds.

```bash
ssh -t "root@$H" 'umask 077; cd /root/ks0313 && bash monitor local.log --cacert /var/lib/caddy/.local/share/caddy/pki/authorities/local/root.crt --resolve hello.keelstead.test:8443:127.0.0.1 https://hello.keelstead.test:8443/'
```

### 5. Host · Reviewer verifies payloads and survivors

```bash
bins=(keelstead keelstead-agent keelstead-api)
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
localget() {
  [[ "$1" == *.test ]]
  curl -fsS --max-time 10 --noproxy '*' --cacert "$CA" \
    --resolve "$1:8443:127.0.0.1" "https://$1:8443/"
}
survivors() {
  local p="$W/$1" name rev mode
  keelstead site list >"$p.sites"
  awk 'NR>1{print $1,$5,$6}' "$p.sites" | sort >"$p.routes"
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
  docker ps -a --no-trunc --format '{{.ID}} {{.Names}} {{.State}}' | sort >"$p.containers"
  sha256sum /etc/caddy/Caddyfile >"$p.caddy"
  if test "$1" != initial; then
    for f in routes ids containers caddy; do cmp "$W/initial.$f" "$p.$f"; done
  fi
}
payload old
payload base
installed old
survivors initial
sleep 5
survivors recheck
cat "$W/initial.routes" "$W/initial.ids" "$W/initial.caddy"
timers >"$W/expected.timers"
test ! -s "$W/expected.timers"
witness running >"$W/initial.state"
```

Expect all checksums and comparisons to pass. `recheck` proves the pages
stay the same between requests, before any software changes. If a body
differs here, stop and agree on another comparison. Confirm the initial marker
privately. If the replacement's name or route differs, stop and review it.
No units change in this procedure.

### 6. Host · Reviewer freezes and protects the running version

Freeze CI, direct commands, timer changes, queue submissions and dashboard
writers for the entire rehearsal except the listed actions. Wait for work
to finish before pausing. A pause alone still allows submissions. Do not
acknowledge a hold to pass the check. These reusable functions run only
on this host. For every capture inspect the output before continuing.
Refuse fallback archives, warnings, skipped members or an unverified receipt.
`expected.timers` is empty until Gate D. Its test schedule leaves one
**disabled** timer file behind, which `quiet` then expects exactly.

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
  if test "$1" = final; then state=running; fi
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
    var/lib/keelstead/queue.db "root/ks0313/$1/audit.jsonl")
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
Compare `coverage.new` with the off-host manifest's captured IDs, digest
and fingerprints. Incomplete targets, including protected databases, must
never acquire coverage. New receipts and coverage can change the inventory
file hash. Keep services stopped until off-host
acceptance. The host archive alone cannot recover the queue. The root-only
control tar keeps both databases, key material, audit and original file paths,
including the two distinct `keelstead-api.conf` files. The `tar df` comparison
checks every member against the stopped host. Never copy, print or open the
tar elsewhere. It protects against a failed swap, not the loss of the host.

### 7. Mac · Reviewer copies, owner verifies before every swap

The copy took from two to over five minutes last time. Run `fetch_set` again
after an interruption. It resumes at the last byte. From these sets only
encrypted archives, receipts and checksums leave the host.

```bash
fetch_set() (
  local p="$M/$1" src="${from:-/root/ks0313}/$1" id files
  mkdir -p -m 700 "$p"
  files=(id SHA256SUMS)
  if test "$1" != final; then files+=(CONTROL.sha256); fi
  for f in "${files[@]}"; do scp "root@$H:$src/$f" "$p/"; done
  id=$(cat "$p/id")
  [[ "$id" =~ ^[a-f0-9-]{36}$ ]]
  for f in receipt.json archive.tar.age; do
    printf 'get -a %s %s\n' "/var/lib/keelstead/backups/$id/$f" "$p/$f"
  done | sftp -b - "root@$H"
  cd "$p"
  shasum -a 256 -c SHA256SUMS
  cat SHA256SUMS
  if test "$1" != final; then cat CONTROL.sha256; fi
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

### 8. Host · Reviewer installs final v0.3.12 after owner verification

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

Expect three v0.3.12 versions, API dashboard `f705a3d0…`, identical state
after the swap, healthy sites and management off. Leave dispatch paused
for B. If pausing the session here, obtain approval to `resume` on final
v0.3.12 and repeat the freeze before B.

## B · Install rc.3

**Owner approval B.** Confirm the separate owner-approved push of `dev`
has completed. Anonymous access to the exact dashboard source is required
before transferring the candidate. The reviewer does not publish anything.

### 9. Mac · Reviewer checks public source and package

```bash
rev=b2dfae073667ad6675267b105a8eeecbfc5ee673
remote=$(git ls-remote --exit-code https://github.com/MichaelSowah/keelstead.git refs/heads/dev | awk '{print $1}')
git merge-base --is-ancestor "$rev" "$remote"
curl -qfsSL "https://github.com/MichaelSowah/keelstead/tree/$rev" -o /dev/null
package rc
python3 scripts/package_release.py arm64 verify \
  bin/v0.3.13-rc.3/keelstead-v0.3.13-rc.3-linux-arm64.tar.gz "$rev" \
  fc1179846970f811508e469ca0907a9dad84db1801e714b87f01693eb2a523e6
scp "$M/rc.tgz" "root@$H:/root/ks0313/"
```

If the public tip is unknown locally, stop for source verification. Do not
alter the checkout to force a match.

### 10. Host · Reviewer, then Mac owner, then host reviewer

Run these blocks in order, handing off after each. Verify the new recovery
point made by final v0.3.12 independently of `pre`.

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
keelstead api enable
test "$(ss -H -ltn 'sport = :9443' | awk '{print $4}')" = '127.0.0.1:9443'
openssl x509 -in "$CA" -outform DER | sha256sum
keelstead doctor
```

Expect v0.3.13-rc.3, dashboard `5d6ad1ae…`, unchanged schemas and no job replay.
Only the management block may now differ in Caddy. Keep other producers frozen.

### 11. Mac · Reviewer holds the tunnel, owner signs in

Compare the CA fingerprint with block 10 **before** opening the tunnel.

```bash
scp "root@$H":/var/lib/caddy/.local/share/caddy/pki/authorities/local/root.crt "$M/review.crt"
openssl x509 -in "$M/review.crt" -outform DER | shasum -a 256
```

In a new Mac terminal with `H` set, hold the tunnel on 9444.

```bash
ssh -N -o ExitOnForwardFailure=yes -o ServerAliveInterval=30 \
  -L 127.0.0.1:9444:127.0.0.1:9443 "root@$H"
```

A small relay on 9443 passes the encrypted bytes through unchanged. Block 18
uses it to lose one reply. It cannot read the traffic and never answers
for the server. While `drop` exists it discards replies, then closes that
connection. Run it in its own Mac terminal and leave it in the foreground.

```bash
set -euo pipefail
M="$HOME/ks0313-live"
cat >"$M/relay.py" <<'PY'
import asyncio,pathlib,sys
drop=pathlib.Path(sys.argv[1])
async def pump(r,w,replies):
    while data:=await r.read(65536):
        if replies and drop.exists():
            await asyncio.sleep(5)
            return
        w.write(data)
        await w.drain()
async def serve(r,w):
    try: ur,uw=await asyncio.open_connection('127.0.0.1',9444)
    except OSError:
        w.close()
        return
    tasks=[asyncio.create_task(pump(r,uw,False)),asyncio.create_task(pump(ur,w,True))]
    await asyncio.wait(tasks,return_when=asyncio.FIRST_COMPLETED)
    for t in tasks: t.cancel()
    await asyncio.gather(*tasks,return_exceptions=True)
    for x in (w,uw): x.close()
async def main():
    async with await asyncio.start_server(serve,'127.0.0.1',9443) as s: await s.serve_forever()
if drop.exists(): raise SystemExit('remove the drop file first')
asyncio.run(main())
PY
python3 -I -B "$M/relay.py" "$M/drop"
```

Use a dedicated Firefox profile with [profile-only trust](INSTALLATION.md#reach-the-probe-from-a-workstation).
Use the exact printed `https://ks-….localhost:9443` origin. Never trust this
root system-wide. The owner signs in manually. Check **Source** opens the
reviewed commit and the original sites and activity match. Open a site tab
by its full address, reload it and check the same page returns signed in.
Navigation must create no job. Sign out once, check protected content
clears and the site tab's address now shows sign-in, then sign in again. Do not record passwords, cookies, headers,
tokens, request payloads or private destinations.

Check that unfinished controls stay visible and disabled. During C and D
open each review at desktop width and at 390 px. Check keyboard access to the
confirmation fields, a visible result and a refreshed starting page after
each action. Screenshots must exclude credentials and values.

## C · Application, database and processes

**Owner approval C.** Use the Mac as a temporary read-only registry for two
small synthetic AMD64 releases. No public publication, registry installation
on the host, daemon changes or additional hosting charge. Keep the Mac awake.
The owner may approve Mac-only preparation (block 12 and the archive checks)
in advance. Start the registry listener only in C.

### 12. Mac · Reviewer builds the fixture

One small Go program in an empty image replaces the Laravel fixture.
Laravel passed live in v0.3.12. This run needs a database client, writable
uploads and a worker that takes a known time to stop. Cross-compile on
the Mac. No AMD64 code runs there. The image has no shell, credentials
or operating system files. Review the source before building. Use a new
Mac `/bin/bash`, the registry shell.

```bash
set -euo pipefail
umask 077
R="$HOME/ks0313-registry"
mkdir -m 700 "$R"
mkdir -p "$R/context/web" "$R/context/task"
cd "$R/context"
cat >go.mod <<'MOD'
module ks0313
go 1.26
MOD
cat >web/main.go <<'GO'
package main

import (
  "context"
  "fmt"
  "io"
  "net/http"
  "os"
  "os/signal"
  "path/filepath"
  "regexp"
  "sort"
  "strings"
  "syscall"
  "time"

  "github.com/jackc/pgx/v5"
)

var release string
var name = regexp.MustCompile(`^[a-z0-9-]{1,40}$`)

func database(w http.ResponseWriter, r *http.Request) {
  if os.Getenv("PGHOST") == "" {
    fmt.Fprintln(w, "no-database")
    return
  }
  ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
  defer cancel()
  db, err := pgx.Connect(ctx, "")
  if err != nil {
    http.Error(w, "connection failed", 503)
    return
  }
  defer db.Close(ctx)
  var base, role string
  if err = db.QueryRow(ctx, "select current_database(),current_user").Scan(&base, &role); err != nil {
    http.Error(w, "query failed", 503)
    return
  }
  fmt.Fprintln(w, base, role)
}

// Names only. Never return a value.
func names(w http.ResponseWriter, _ *http.Request) {
  var found []string
  for _, v := range os.Environ() {
    if k, _, _ := strings.Cut(v, "="); strings.HasPrefix(k, "KS_") {
      found = append(found, k)
    }
  }
  sort.Strings(found)
  fmt.Fprintln(w, strings.Join(found, " "))
}

func file(w http.ResponseWriter, r *http.Request) {
  n := r.PathValue("name")
  if !name.MatchString(n) {
    http.Error(w, "bad name", 400)
    return
  }
  path := filepath.Join("/uploads", n)
  if r.Method == http.MethodGet {
    b, err := os.ReadFile(path)
    if err != nil {
      http.Error(w, "missing", 404)
      return
    }
    w.Write(b)
    return
  }
  b, err := io.ReadAll(io.LimitReader(r.Body, 1024))
  if err == nil {
    err = os.WriteFile(path, b, 0o600)
  }
  if err != nil {
    http.Error(w, "write failed", 500)
  }
}

// Many tiny files make a copy take long enough to observe.
func fill(w http.ResponseWriter, _ *http.Request) {
  for i := range 8000 {
    dir := fmt.Sprintf("/uploads/many/%02d", i%80)
    err := os.MkdirAll(dir, 0o700)
    if err == nil {
      err = os.WriteFile(fmt.Sprintf("%s/%04d", dir, i), fmt.Appendf(nil, "file %d\n", i), 0o600)
    }
    if err != nil {
      http.Error(w, "write failed", 500)
      return
    }
  }
}

func main() {
  http.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) { fmt.Fprintln(w, "ks0313-"+release) })
  http.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) { fmt.Fprintln(w, "ok") })
  http.HandleFunc("GET /db", database)
  http.HandleFunc("GET /names", names)
  http.HandleFunc("GET /files/{name}", file)
  http.HandleFunc("PUT /files/{name}", file)
  http.HandleFunc("PUT /fill", fill)
  s := &http.Server{Addr: ":8080"}
  stop, done := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
  defer done()
  go func() {
    <-stop.Done()
    ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
    defer cancel()
    s.Shutdown(ctx)
  }()
  if err := s.ListenAndServe(); err != http.ErrServerClosed {
    panic(err)
  }
  time.Sleep(100 * time.Millisecond)
}
GO
cat >task/main.go <<'GO'
package main

import (
  "fmt"
  "os"
  "os/signal"
  "syscall"
  "time"
)

// A worker or the scheduler. Group "slow" needs 40 seconds to finish its
// current work after a stop request, within its 60 second drain limit.
func main() {
  stop := make(chan os.Signal, 1)
  signal.Notify(stop, syscall.SIGTERM, os.Interrupt)
  fmt.Println("started", os.Args)
  <-stop
  if len(os.Args) > 1 && os.Args[1] == "slow" {
    time.Sleep(40 * time.Second)
  }
  fmt.Println("finished", os.Args)
}
GO
cat >Containerfile <<'DOCKER'
FROM scratch
COPY root/ /
WORKDIR /app
USER 65532:65532
ENTRYPOINT []
CMD ["/app/bin/web"]
DOCKER
go get github.com/jackc/pgx/v5@v5.11.0
go mod tidy
go mod verify
export CGO_ENABLED=0 GOOS=linux GOARCH=amd64
for v in 1 2; do
  rm -rf root
  mkdir -p root/app/bin
  go build -trimpath -ldflags "-s -w -X main.release=$v" -o root/app/bin/web ./web
  go build -trimpath -ldflags '-s -w' -o root/app/bin/worker ./task
  cp root/app/bin/worker root/app/bin/scheduler
  chmod -R a+rX root
  tag="localhost/ks0313-marker:r$v"
  if podman image exists "$tag"; then exit 1; else test "$?" = 1; fi
  podman build --platform "linux/$GOARCH" -t "$tag" .
  podman save --format oci-archive -o "$R/r$v.tar" "$tag"
done
cd "$R"
shasum -a 256 context/go.sum r1.tar r2.tar >SHA256SUMS
ls -l r1.tar r2.tar
```

### 13. Mac · Reviewer verifies both archives and serves only their pinned bytes

From the registry shell, inspect the OCI descriptors and every content hash.
A single-platform image manifest identifies its platform through its config
blob. Reject a list, an ambiguous descriptor, extra volumes or a different
OS or architecture. Only the exact manifest and blob routes are served.
Keep this terminal open in the foreground through block 28.

```bash
cat >serve.py <<'PY'
from hashlib import sha256
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json, pathlib, re, socket, tarfile
repo = '/v2/ks0313/marker/'
routes = {'/v2/': ('application/json', b'{}')}
pins = []
def require(ok):
    if not ok: raise SystemExit('invalid fixture')
def blob(desc, kind):
    key = desc['digest']
    require(re.fullmatch('sha256:[0-9a-f]{64}', key))
    data = tar.extractfile('blobs/sha256/'+key[7:]).read()
    require(len(data)==desc['size'] and sha256(data).hexdigest()==key[7:])
    routes[repo+kind+'/'+key] = (desc['mediaType'], data)
    return data
for n in (1,2):
    with tarfile.open('r%d.tar'%n) as tar:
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
print('linux/amd64 r1 r2',*pins,flush=True)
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

### 14. Mac and host · Verify the registry before forwarding

In the primary Mac Bash run this block. Require one loopback listener
owned by the block 13 Python process. The check fetches the two manifests
by digest and verifies their config blobs. Record repository, release
order, both full digests and SHA256SUMS in the owner's private record.
The following block saves the pins separately from the registry directory.
Keep the OCI files, script and pin file intact for future recovery.

```bash
R="$HOME/ks0313-registry"
lsof -nP -iTCP:5015 -sTCP:LISTEN
test "$(lsof -nP -iTCP:5015 -sTCP:LISTEN -Fn | sed -n 's/^n//p')" = '127.0.0.1:5015'
cat >"$M/check.py" <<'PY'
import hashlib,json,re,sys,urllib.request
base='http://127.0.0.1:5015/v2/ks0313/marker/'
opener=urllib.request.build_opener(urllib.request.ProxyHandler({}))
def get(kind,k):
    if not re.fullmatch('sha256:[0-9a-f]{64}',k): raise SystemExit('bad pin')
    url=base+kind+'/'+k
    req=urllib.request.Request(url,headers={'Accept':'application/vnd.oci.image.manifest.v1+json' if kind=='manifests' else '*/*'})
    with opener.open(req,timeout=6) as r:
        raw=r.read(1048576)
        if (r.status!=200 or r.url!=url or r.headers.get('Docker-Content-Digest')!=k or
            'sha256:'+hashlib.sha256(raw).hexdigest()!=k): raise SystemExit('registry mismatch')
        return json.loads(raw)
first,second=sys.argv[1:]
if first==second: raise SystemExit('same digest')
for k in (first,second):
    m=get('manifests',k)
    if m['schemaVersion']!=2 or not m['layers']: raise SystemExit('manifest')
    c=get('blobs',m['config']['digest'])
    if (c['os'],c['architecture'])!=('linux','amd64'): raise SystemExit('wrong platform')
    print(k,'linux/amd64')
PY
read -r first second <"$R/pins"
python3 -I -B "$M/check.py" "$first" "$second"
printf '127.0.0.1:5015/ks0313/marker r1=%s r2=%s\n' "$first" "$second" >"$M/images.private"
cat "$R/SHA256SUMS" >>"$M/images.private"
shasum -a 256 "$R/pins" "$M/check.py"
scp "$R/pins" "$M/check.py" "root@$H:/root/ks0313/"
```

Host reviewer, before opening **or reopening** the reverse tunnel.
Compare both hashes with the Mac before executing the checker.
Keelstead allocates temporary container ports from the kernel range.
Exclude that whole range and the local-service range. Inspect all
bindings, including stopped containers. Stop for any conflict.

```bash
sha256sum "$W/pins" "$W/check.py"
read -r first second <"$W/pins"
repo=127.0.0.1:5015/ks0313/marker
free_port() {
  local lo hi listeners
  read -r lo hi </proc/sys/net/ipv4/ip_local_port_range
  printf 'Temporary range %s–%s\n' "$lo" "$hi"
  (( 5015 < lo || 5015 > hi ))
  listeners=$(ss -H -ltn 'sport = :5015')
  test -z "$listeners"
  python3 -I -B -c 'import socket
with socket.socket() as s:
    s.bind(("127.0.0.1",5015))'
  docker ps -a --format '{{.ID}} {{.Ports}}'
  docker ps -aq | while read -r id; do
    docker inspect -f '{{json .HostConfig.PortBindings}}' "$id"
  done | python3 -c 'import sys,json
for line in sys.stdin:
 for bindings in (json.loads(line) or {}).values():
  if any(b["HostPort"]=="5015" for b in bindings or []): raise SystemExit("reserved")'
}
free_port
```

### 15. Mac · Reviewer opens a separate registry tunnel

Keep the registry and dashboard terminals open. In another Mac Bash set `H`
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

```bash
registry_ok() {
  local sockets
  sockets=$(ss -H -ltnp 'sport = :5015')
  test "$(printf '%s\n' "$sockets" | awk '{print $4}')" = '127.0.0.1:5015'
  grep -F 'sshd' <<<"$sockets"
  python3 -I -B "$W/check.py" "$first" "$second"
}
registry_ok
```

Before registering the site, have Docker pull both releases on the host.
The checker alone cannot prove Docker can negotiate HTTP after its initial
TLS probe. Stop before registration on any failure.

```bash
pull_fixture() {
  local ref="$repo@$1" start elapsed platform
  registry_ok
  start=$(date +%s%3N)
  docker pull "$ref"
  elapsed=$(( $(date +%s%3N) - start ))
  platform=$(docker image inspect --format '{{.Os}}/{{.Architecture}}' "$ref")
  printf '%s %s %s %s ms\n' "$(date -u +%FT%TZ)" "$ref" "$platform" "$elapsed" |
    tee -a "$W/registry-pulls"
  test "$platform" = linux/amd64
}
pull_fixture "$first"
pull_fixture "$second"
```

**Mandatory before every action on the two test sites** in C and D that
starts, replaces or stops a container, run `registry_ok` in the host shell. Require both
original private pins and platforms. Check the listener and tunnel again
after each switch. Never rely on cached layers. Launch, restart, rollback
and active-site restore pull by digest. See [tunnel loss](#tunnel-loss)
before any retry. Keep the same tunnel open until both IDs are retired.

### 16. Host and browser · Register one application with a database

Define the checks below once. Each browser action is a separate step.
After each result run `note JOB_UUID` once with the ID from the dialog. It
waits up to two minutes for the job to finish and compares its state. If it
prints **NOT RECORDED**, run it again. A preview or a cancelled dialog must create no
job. Stop if a result is uncertain. Never resubmit with a fresh key.

Run `unnoted` at the end of every block from here to 27. It must print no
**MISSING** line. Record a missed job at once with `note`. Expected totals:

| After block | 16 | 17 | 18 | 19 | 20 | 21 | 22 | 23 | 24 | 27 |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| Recorded | 5 | 9 | 19 | 23 | 27 | 31 | 34 | 41 | 42 | 46 |

Block 26 adds two. Any fallback action named in a block adds its own.

```bash
app=data-ks0313.keelstead.test
copy=copy-ks0313.keelstead.test
keelstead site retired >"$W/retired.start"
touch "$W/actions" "$W/cancelled" "$W/targets"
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
note() {
  local id=$1 want=${2:-succeeded} state n
  [[ "$id" =~ ^[a-f0-9-]{36}$ ]]
  test ! -e "$W/job-$id"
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
  test "$state" = "$want"
  mv "$W/job.now" "$W/job-$id"
  python3 -c 'import json,sys
j=json.load(open(sys.argv[1]))["Job"]
print(j["ID"],j["Operation"],j["State"],j["Started"],j["Finished"])' "$W/job-$id"
  printf '%s\n' "$id" >>"$W/actions"
  if test "$want" = cancelled; then printf '%s\n' "$id" >>"$W/cancelled"; fi
  date -u
}
unnoted() {
  jobs | awk '{print $1}' | sort |
    comm -23 - <({ awk '$1=="job"{print $2}' "$W/before-console"; cat "$W/actions"; } | sort) |
    sed 's/^/MISSING note: /'
  echo "$(wc -l <"$W/actions") recorded"
}
jobs() {
  keelstead job list | python3 -c 'import json,sys
for j in json.load(sys.stdin)["Jobs"]: print(j["ID"],j["Operation"])' | sort
}
review_id() {
  local id
  id=$(siteid "$1")
  grep -Fx "$1 $id" "$W/targets"
  keelstead site status "$1"
}
retired_id() {
  local id
  id=$(awk -v n="$1" '$1==n{print $2}' "$W/targets")
  [[ "$id" =~ ^[a-f0-9-]{36}$ ]]
  keelstead site retired | awk -v n="$1" -v id="$id" '$1==id && $2==n{hits++} END{exit hits!=1}'
  keelstead site list | awk -v n="$1" '$1==n{bad=1} END{exit bad}'
}
reloads() {
  journalctl -u caddy.service --since "$began" --utc --no-pager -o short-iso-precise >"$W/$1.caddy-log"
  awk '/systemd\[1\]: Reloaded /{print;n++} END{print "reloads",n+0}' "$W/$1.caddy-log"
}
ask() {
  [[ "$1" == *.test ]]
  curl -fsS --max-time 60 --noproxy '*' --cacert "$CA" \
    --resolve "$1:8443:127.0.0.1" "${@:3}" "https://$1:8443$2"
}
release_ok() {
  local domain=$1 n=$2 digest=$3 rev=$4
  registry_ok
  keelstead site status "$domain" >"$W/current-site"
  grep -Fx "Revision: $rev" "$W/current-site"
  grep -Fx "Active image: $repo@$digest" "$W/current-site"
  test "$(ask "$domain" /)" = "ks0313-$n"
  docker image inspect "$repo@$digest" --format '{{.Os}}/{{.Architecture}}' | grep -Fx linux/amd64
}
unused "$app"
unused "$copy"
registry_ok
idle running
free -m
df -h /var/lib/docker /srv
reloads before-tests
```

Open **Sites → Add site**, choose **Docker** and enter
`data-ks0313.keelstead.test`, port **8080**, health path `/health`.
Then **Register application**. The owner checks every confirmation from here on.
Run the next block right after registration and before any other action. It
expects revision 0, so it fails and closes the shell once a release is active.

```bash
remember "$app"
pid=$(siteid "$app")
keelstead site status "$app" | tee "$W/registration"
for line in "Site: $app" 'Type: docker' 'Port: 8080' 'Health: /health' 'Revision: 0' \
  "Application: $pid Environment: production"; do grep -Fx "$line" "$W/registration"; done
up="/srv/keelstead/sites/$pid/$pid/uploads"
```

On the site's own tabs take these actions in order. The site page must
stay open and refresh after each result.

| Tab | Action | Result |
| --- | --- | --- |
| Database | **New database**, name `orders` | Private database ready, no restart |
| Deployments | **Approve repository** `127.0.0.1:5015/ks0313/marker` | Permanent binding |
| Deployments | **Deploy privately** with the **first** digest | Ready, not live |
| Deployments | **Activate release**, **Local only** | Revision 1 |

```bash
release_ok "$app" 1 "$first" 1
keelstead database status "$app" orders
ask "$app" /db | tee "$W/production.db"
grep -E '^[a-z0-9_]+ [a-z0-9_]+$' "$W/production.db"
test "$(ask "$app" /names)" = ''
reloads after-activation
```

The database name and role come from the running application, over the
private socket. Expect exactly one reload more than in `before-tests`, for
the new hostname.

### 17. Browser and host · Apply settings and uploads

In **Settings** take three actions, then **Restart site** on Deployments.

1. **Enable persistent uploads**. This cannot be undone.
2. **Add variable** `KS_PLAIN`, type **Setting**, with a harmless value.
3. **Add variable** `KS_SECRET`, type **Secret**, with a different dummy value.

Before the restart the saved changes must not reach the running site.

```bash
keelstead site env list "$app" | tee "$W/pending"
grep -F 'Pending: true' "$W/pending"
test "$(ask "$app" /names)" = ''
```

After the restart run the following. The page shows names only.

```bash
release_ok "$app" 1 "$first" 2
test "$(ask "$app" /names)" = 'KS_PLAIN KS_SECRET'
ask "$app" /db | cmp - "$W/production.db"
test -d "$up" && test ! -L "$up"
test "$(stat -c '%u:%a' "$up")" = 65532:700
ask "$app" /files/note -X PUT --data-binary 'from production'
ask "$app" /fill -X PUT
test "$(find "$up" -type f | wc -l)" = 8001
du -sh "$up"
reloads after-settings
```

Require zero reloads from the saves and the restart.

### 18. Browser and host · Processes, one lost reply, power and rollback

In **Workers & Cron** take one action per row and compare the host after
each. **Scale** needs the site name but no password.

```bash
workers() {
  keelstead site worker "$app" --list | tee "$W/current.groups"
}
containers() {
  docker ps -aq --no-trunc --filter "label=dev.keelstead.site=$pid" \
    --filter "label=dev.keelstead.role=$1"
}
scheduler() {
  keelstead site scheduler "$app" --status
}
```

| Action | Settled result |
| --- | --- |
| **New group** `mail`, **Generic worker**, 1 replica, 30 s | mail 1 |
| **New group** `slow`, **Generic worker**, 1 replica, 60 s | mail 1, slow 1 |
| Scheduler tab, **Enable**, **Generic scheduler**, 30 s | One running scheduler |

**Lost reply.** This uses **Scale**, which has no password step, so the
only reply lost is the one for the change itself.

1. Owner opens **Scale** on `mail`, sets 2, chooses **Review** and types
   the site name. Do not press the last button yet.
2. Reviewer records the job count, then creates the drop file on the Mac.

```bash
jobs >"$W/jobs.before-loss"
```

```bash
touch "$M/drop"
```

3. Owner presses **Scale workers** once. Within about 20 seconds the dialog
   must say *This may have been accepted. Retry safely with the same request
   or check Activity.* Leave it open.
4. Reviewer finds the job on the host **before** the retry. Expect `1`. If it
   prints `0`, the request itself was lost. Record that and continue. Use the
   scale back to 1 after step 5 to repeat the exercise.

```bash
jobs >"$W/jobs.after-loss"
comm -13 "$W/jobs.before-loss" "$W/jobs.after-loss"
lost=$(comm -13 "$W/jobs.before-loss" "$W/jobs.after-loss" | wc -l)
echo "$lost"
```

```bash
rm "$M/drop"
```

5. Owner presses **Retry same request**. The result must show the **same**
   job ID that the host listed. There must be exactly one new job in either
   case. Then run `note` once.

```bash
jobs >"$W/jobs.after-retry"
test "$(comm -13 "$W/jobs.before-loss" "$W/jobs.after-retry" | wc -l)" = 1
if test "$lost" = 1; then cmp "$W/jobs.after-loss" "$W/jobs.after-retry"; fi
workers
grep -Fx 'mail desired=2 running=2 draining=0' "$W/current.groups"
```

Scale `mail` back to 1 and wait for no draining slots.

**Power.** On Deployments use **Stop site**. The site must answer 503 with
no running container, worker or scheduler. Then **Start site**. The same
release returns with both workers and the scheduler. From here on a stop,
activation or rollback takes at least 40 seconds, because `slow` drains.

```bash
code=$(curl -sS -o /dev/null -w '%{http_code}' --max-time 10 --noproxy '*' --cacert "$CA" \
  --resolve "$app:8443:127.0.0.1" "https://$app:8443/")
test "$code" = 503
test -z "$(docker ps -q --filter "label=dev.keelstead.site=$pid")"
```

```bash
release_ok "$app" 1 "$first" 2
workers
scheduler
```

**Rollback.** Deploy the **second** digest privately and activate it. Then
on Overview use **Roll back** once. It must return to the first release
with the same settings, database and files.

```bash
release_ok "$app" 2 "$second" 3
```

```bash
release_ok "$app" 1 "$first" 4
ask "$app" /db | cmp - "$W/production.db"
test "$(ask "$app" /names)" = 'KS_PLAIN KS_SECRET'
test "$(ask "$app" /files/note)" = 'from production'
workers
scheduler
reloads after-rollback
idle running
```

Require zero reloads since activation and exactly one web container, two
workers and one scheduler. Keep the registry and tunnels open for D.

## D · Data and backups

**Owner approval D** covers the backups, the schedule on the test site, the
private copy, stopping the test site, promotion, both retirements and the
audit download. Block 26 needs its own approval. Keep both monitors running.
Allow about 90 minutes. Do block 19 first. A second dashboard backup of the
same target is refused for 15 minutes. Scheduled runs, promotion and the
host command are not affected. No server schedule is saved here.

### 19. Browser and host · Back up the site and the server

Define the checks first. They read receipts only. No archive is opened.

```bash
server=$(python3 -c 'import sqlite3
db=sqlite3.connect("file:/var/lib/keelstead/keelstead.db?mode=ro",uri=True)
print(db.execute("select id from server").fetchone()[0])')
[[ "$server" =~ ^[a-f0-9-]{36}$ ]]
sets() { find "$D/backups" -mindepth 1 -maxdepth 1 -type d -name '*-*' -printf '%f\n' | sort; }
newset() {
  local added
  added=$(sets | comm -13 "$W/$1.sets" -)
  [[ "$added" =~ ^[a-f0-9-]{36}$ ]]
  keelstead backup verify "$added"
  python3 -c 'import json,sys
r=json.load(open(sys.argv[1]))
print(json.dumps({k:v for k,v in r.items() if not isinstance(v,(list,dict))},indent=1))' \
    "$D/backups/$added/receipt.json"
}
room
sets >"$W/site.sets"
```

1. On the site press **Back up**, then **Start backup**. Wait for the
   Backups tab to show the finished capture.
2. Under **Backups → Recovery points → Archives and attempts** open the new
   archive and choose **Verify ciphertext**.

Run `note` for both jobs. Expect one new set scoped to this site only.

```bash
newset site
sets >"$W/server.sets"
```

3. Open **Server → Storage & backups → Server recovery points** and choose
   **Back up server**. The owner types `SERVER` and the password.
4. Choose **Verify ciphertext** on the new full archive.

```bash
newset server
keelstead backup history | sed -n 1,6p
idle running
```

Expect one **host** set, no fallback sets and no skipped sites. This
archive includes every site and stays on the server.

### 20. Browser and host · A real daily run and its edits

The timer runs outside the job queue. A saved time that has passed since
the last run starts a missed backup at once. That is intended and must
not leave the change waiting for review.

```bash
unit="keelstead-backup-$pid"
plan() {
  systemctl show "$unit.timer" -p ActiveState -p UnitFileState -p LastTriggerUSec -p NextElapseUSecRealtime
  systemctl show "$unit.service" -p ActiveState -p Result -p ExecMainStartTimestamp -p ExecMainStatus
}
runs() { journalctl -u "$unit.service" --since "$began" --utc --no-pager -o short-iso | grep -c 'Finished ' || true; }
finished() {
  local n
  for n in {1..90}; do
    if test "$(runs)" = "$1" &&
      test "$(systemctl show -p ActiveState --value "$unit.service")" = inactive; then
      echo "$1 finished"
      return
    fi
    sleep 5
  done
  echo "NOT YET: $(runs) finished, expected $1"
}
at_once() {
  local saved started
  saved=$(python3 -c 'import datetime,json,sys
t=json.load(open(sys.argv[1]))["Job"]["Started"][:19]
print(int(datetime.datetime.fromisoformat(t+"+00:00").timestamp()))' "$W/job-$(tail -n 1 "$W/actions")")
  started=$(journalctl -u "$unit.service" --since "$began" --no-pager -o short-unix |
    awk '/ Starting /{t=int($1)} END{print t+0}')
  echo "backup started $(( started - saved )) s after the save"
  test "$started" -ge "$(( saved - 1 ))"
  test "$started" -le "$(( saved + 30 ))"
}
sets >"$W/daily.sets"
date -u -d '+5 minutes' +%H:%M
```

Do not run this block within 30 minutes of 00:00 UTC. All times are UTC.
If that would mean waiting, run steps 21–25 first. They do not depend on it.
The job totals after each step then shift by the jobs of this step.

Every save and removal needs the typed site name and the password. On rc.3 the
time field starts at 03:30, so set the hour as well as the minutes. From rc.4
it starts empty and the review also shows **Next daily run**. Before each save
check that the review says **After confirmation** with the intended time and
**UTC**.

1. **Backups → Schedules → New schedule**. Enter the printed time and leave
   off-site unticked. Choose **Review**, then **Save site schedule**.
   Finish at least one minute before that time. Run `note` and `plan`.
2. Expect `1 finished`. This waits up to seven minutes. If it prints **NOT
   YET** because the save came too late, nothing is wrong. Choose **Edit**, enter a
   time five minutes ahead, save, run `note` and wait again. This adds one job.

```bash
finished 1
```

```bash
plan
newset daily
```

3. Set `T` to the time that ran. This waits until three minutes after it and
   prints a time two minutes after it, which has then passed without a run.

```bash
T=${T:?set the first run time as HH:MM}
sets >"$W/missed.sets"
while test "$(date -u +%s)" -lt "$(date -u -d "$T 3 minutes" +%s)"; do sleep 5; done
test "$(runs)" = 1
date -u -d "$T 2 minutes" +%H:%M
date -u
```

4. Choose **Edit** on the schedule and enter the printed time. Read the
   warning about a missed backup, then **Review** and **Save site schedule**.
   The job must **succeed**, not wait for review, and exactly one catch-up
   backup must start at once. Run `note`, then `finished 2`. Go on only
   after `2 finished`. `at_once` fails if the backup waited for its minute.

```bash
finished 2
```

```bash
at_once
plan
newset missed
idle running
```

5. Edit it again to a time at least three hours ahead. Nothing may start.
   Run `note`, wait a minute, then check.

```bash
test "$(runs)" = 2
plan
idle running
```

6. Choose **Remove**, review and confirm **Remove site schedule**. Run `note`.

```bash
test "$(systemctl show -p ActiveState --value "$unit.timer")" = inactive
test "$(systemctl show -p UnitFileState --value "$unit.timer")" = disabled
ls -l "/etc/systemd/system/$unit".{timer,service}
keelstead agent status
```

Record what remains. Do not save a server schedule.

```bash
timers | tee "$W/timers.now"
printf 'keelstead-backup-%s.timer disabled\n' "$pid" | cmp - "$W/timers.now"
mv "$W/timers.now" "$W/expected.timers"
test "$(runs)" = 2
quiet
```

### 21. Browser and host · Private copy and its expiry

Open **Staging** on the site and choose **Clone to staging**. Enter
`copy-ks0313.keelstead.test`. This is a job of its own. Run `note` for it.
Then choose **Start empty** and **Create private copy**. Keep **Uploads** at *Empty directory* and **Expiry** at
*Manual* in the review.

```bash
remember "$copy"
sid=$(siteid "$copy")
test "$sid" != "$pid"
keelstead site status "$copy" | grep -Fx "Application: $pid Environment: staging"
stUp="/srv/keelstead/sites/$pid/$sid/uploads"
test -d "$stUp" && test ! -L "$stUp" && test ! "$stUp" -ef "$up"
test -z "$(find "$stUp" -mindepth 1 -print -quit)"
keelstead site env list "$copy" >"$W/copy.names"
if grep -Eq '^KS_' "$W/copy.names"; then exit 1; fi
```

Under **Staging expiry** choose **7 days** and **Set expiry**. The review must
show *If accepted now* as a UTC time seven days ahead and say that turning
the dashboard off stops the timer. After it succeeds the page shows the
deadline. Then choose **Switch to manual** and check the page shows
**Manual**. Run `note` for the copy and both expiry jobs. The elapsed deadline is a lab test only.

### 22. Browser and host · Copy uploads with production stopped

**Stop site** on the production test site. Prove everything drained.

```bash
test -z "$(docker ps -q --filter "label=dev.keelstead.site=$pid")"
workers
scheduler
tree() { (cd "$1" && find . -type f -print0 | sort -z | xargs -0 sha256sum); }
tree "$up" >"$W/uploads.source"
wc -l <"$W/uploads.source"
```

To observe the block on starting, open a second browser window beside the
first in the same profile. Open the production **Deployments** tab there,
choose **Start site** and stop before the last button. Do this before opening
the copy's review. A session keeps one password review at a time.

In the first tab open **Staging → Private uploads → Copy private uploads**.
Read the warning, tick the consent, type the copy's name and enter the
password. Press **Copy private uploads**. As soon as that dialog shows its
job ID, press **Start site** in the other window. Never press it earlier, or
production starts first and the copy is refused. The copy lasts only a few
seconds.

- **Refused** with a request to wait is the expected result. Cancel that
  dialog. Production must stay stopped.
- If the copy had already finished, the start is accepted and correct.
  Record its job and note that the block was not observed live. The lab
  covers it.

```bash
tree "$stUp" | cmp - "$W/uploads.source"
test "$(find "$stUp" ! -uid 65532 | wc -l)" = 0
test "$(stat -c '%u:%a' "$stUp")" = 65532:700
```

If production is still stopped, check it stayed stopped, then **Start site**
as its own action. Change production only and prove the copy is separate.

```bash
release_ok "$app" 1 "$first" 4
ask "$app" /files/note -X PUT --data-binary 'changed later'
tree "$stUp" | cmp - "$W/uploads.source"
workers
scheduler
```

### 23. Browser and host · Release to the copy and cancel one waiting job

On the copy choose **Approve repository** with the same repository. Choose
**Update staging** with the filled-in first digest, then **Test in staging**.
Repeat both with the **second** digest.

```bash
release_ok "$copy" 2 "$second" 2
ask "$copy" /db | tee "$W/copy.db"
grep -E '^[a-z0-9_]+ [a-z0-9_]+$' "$W/copy.db"
reloads after-staging
python3 - "$W/production.db" "$W/copy.db" <<'PY'
import sys
a,b=(open(p).read().split() for p in sys.argv[1:])
if set(a)&set(b): raise SystemExit('shared database or role')
PY
test "$(ask "$copy" /names)" = ''
test "$(ask "$copy" /files/note)" = 'from production'
ask "$copy" /files/note -X PUT --data-binary 'only on the copy'
test "$(ask "$app" /files/note)" = 'changed later'
test "$(docker ps -q --filter "label=dev.keelstead.site=$sid" | wc -l)" = 1
```

Expect exactly two reloads more than in `before-tests`, one per new hostname.

**Cancel a waiting job.** The `slow` worker takes 40 seconds to stop within
its 60 second limit. That is a normal drain. An unrelated registration has
to wait behind it, which leaves time to cancel. A change to the copy would
be refused instead, because the copy and its production site count as one.

1. Second window: **Sites → Add site**, **Docker**, domain
   `cancel-ks0313.keelstead.test`, port **8080**, health path `/health`.
   Choose **Review application**. Do not register yet.
2. First window, production **Workers & Cron**: **Disable** on `slow`, type
   the name, enter the password and press **Disable worker group**.
3. Second window, within 20 seconds: **Register application**. While the job
   waits, choose **Cancel job** and **Confirm cancellation**. From rc.4 the
   button is in the same dialog. On rc.3 choose **View job** first.

Expect *Cancelled* and no new site. The wait reason reads *Another backup is
running* although a worker change holds the queue. That wording is a [known
display fault](ROADMAP.md#wait-reason-for-a-queued-change) shared with v0.3.12. Record it, do not stop for it.

Run `note ID cancelled` for the registration and `note ID` for the worker.
If the registration ran before it was cancelled, use `note` normally, run
`remember cancel-ks0313.keelstead.test`, record the gap and retire that
unused registration in block 27 with its own approval. Do not repeat it.

```bash
unused cancel-ks0313.keelstead.test
workers
grep -Fx 'mail desired=1 running=1 draining=0' "$W/current.groups"
if grep -q '^slow ' "$W/current.groups"; then exit 1; fi
test "$(containers worker | wc -l)" = 1
release_ok "$copy" 2 "$second" 2
idle running
```

### 24. Browser and host · Promote the tested release

On production **Staging** choose **Run checks**, then **Review promotion**.
The comparison must show the second release and list only `KS_PLAIN` and
`KS_SECRET` as production-only names, with no values. Tick the unchanged
schema statement, type the production name and enter the password. Promote
once. The review expires after two minutes. If it does, run the checks again.
Skip the 390 px check for this dialog.

```bash
release_ok "$app" 2 "$second" 5
ask "$app" /db | cmp - "$W/production.db"
test "$(ask "$app" /names)" = 'KS_PLAIN KS_SECRET'
test "$(ask "$app" /files/note)" = 'changed later'
safety() {
  local id
  id=$(python3 - "$(siteid "$1")" <<'PY'
import sqlite3,sys
db=sqlite3.connect("file:/var/lib/keelstead/keelstead.db?mode=ro",uri=True)
[(key,)]=db.execute("select backup_id from promotions where stage_id=?", (sys.argv[1],)).fetchall()
print(key)
PY
)
  [[ "$id" =~ ^[a-f0-9-]{36}$ ]]
  echo "$id"
  keelstead backup verify "$id"
  sha256sum "$D/backups/$id/archive.tar.age"
}
safety "$copy"
workers
scheduler
reloads after-promotion
```

### 25. Browser and host · Retention preview and audit download

Open **Server → Storage & backups → Server recovery points**. Set **Keep per
scope** to 2 and choose **Preview retention**. From rc.4 both are under **Local
backup clean-up**. On rc.3 they are further down, under **Archives and
attempts**. Neither appears on the site's own page. Compare its total and listed
IDs with the read-only command. Nothing is deleted by either.

```bash
sets >"$W/preview.sets"
keelstead backup prune --keep=2 --check | sed 's/^Confirmation: .*/Confirmation: (masked)/' | tee "$W/prune.check"
sets | cmp - "$W/preview.sets"
```

Open **Server → Activity → Audit trail** and choose **Export**. The owner
enters the password and chooses **Download JSONL**. The file holds operator,
request and job IDs. Keep it private. Do not open it in a shared screen.
The owner moves it to `~/ks0313-live/dashboard.jsonl`. Close the dialog,
then compare it with the host's own export. No page, email or issue may
receive this file.

```bash
keelstead audit export >"$W/host.audit"
wc -l <"$W/host.audit"
```

```bash
chmod 600 "$M/dashboard.jsonl"
scp "root@$H:/root/ks0313/host.audit" "$M/"
python3 -I -B - "$M/dashboard.jsonl" "$M/host.audit" <<'PY'
import collections,json,sys
def load(p):
    rows=[json.loads(s) for s in open(p)]
    events=[r for r in rows if r['event']!='denial']
    return [json.dumps(r,sort_keys=True) for r in events],{tuple(sorted(r)) for r in rows}
(browser,keys),(host,hostkeys)=load(sys.argv[1]),load(sys.argv[2])
if not browser or not keys<=hostkeys: raise SystemExit('different fields')
if collections.Counter(browser)-collections.Counter(host): raise SystemExit('browser event missing on host')
i=host.index(browser[0])
if host[i:i+len(browser)]!=browser: raise SystemExit('gap or different order')
print(len(browser),'browser events match,',i,'older and',len(host)-i-len(browser),'newer events on the host')
PY
```

Older events are allowed only beyond the 90 day window, so expect none.
Newer events are those written after the download began.

### 26. Optional · Off-site transfer, separate owner approval

Needs an HTTPS collection outside this server that accepts [conditional
uploads](BACKUP-RECOVERY.md), with a scoped credential. This can cost money
and stores an encrypted test archive and a readable receipt with a third
party. If the owner has none, skip it and record an open live gap. The lab
covers sending and read-back. Only the test site's archive may be sent.
Never choose a server archive or enable an off-site schedule.

1. Reviewer lists the directory, then leaves the host idle.

```bash
ls -A /etc/keelstead >"$W/etc.before"
```

   The **owner** opens a separate private terminal with
   `ssh -t "root@$H" 'bash --noprofile --norc -i'` and runs the two lines below,
   without an editor. Paste the [settings](BACKUP-RECOVERY.md#off-site-storage) and press Ctrl-D. The reviewer never sees the content. Then close that
   terminal and clear its scrollback.

```bash
umask 077
cat >/etc/keelstead/offsite.json
```

2. On the test site choose **Backups → Recovery points → Send off-site** for
   the archive from block 19. After success choose **Back up and send
   off-site** once. Run `note` for both and check *Off-site copy verified*.
3. The owner confirms both objects at the provider and downloads one
   archive to compare its SHA-256 with the host.
4. The owner deletes that one file with
   `rm /etc/keelstead/offsite.json` in the same way. The page must show the
   destination as missing. Provider-side cleanup is a later decision.

```bash
test ! -e /etc/keelstead/offsite.json
ls -A /etc/keelstead | cmp - "$W/etc.before"
idle running
```

### 27. Browser and host · Normal shutdown and retirement

Disable the scheduler and `mail` in Workers & Cron. Wait for both drains.

```bash
workers
scheduler | tee "$W/disabled"
grep -F 'enabled=false draining=false' "$W/disabled"
test -z "$(containers scheduler)"
test -z "$(containers worker)"
quiet
tree "$up" >"$W/uploads.end"
tree "$stUp" >"$W/copy.end"
review_id "$copy"
```

The owner approves the copy's exact ID, then uses **Remove staging**. Run
`retired_id "$copy"` and `review_id "$app"`. The owner separately approves
the production test ID and uses **Settings → Retire site**. No purge.

```bash
retired_id "$app"
retired_id "$copy"
for target in "$pid" "$sid"; do
  test -z "$(docker ps -aq --filter "label=dev.keelstead.site=$target")"
done
tree "$up" | cmp - "$W/uploads.end"
tree "$stUp" | cmp - "$W/copy.end"
quiet
idle running
keelstead audit export >"$W/retired.audit"
reloads after-retirement
```

Search the audit exports, job records and agent journal privately for the
dummy values. Expect none. Reloads must match only added and removed
hostnames.

### 28. Mac and host · Reviewer closes only the registry forward

Run this after both retirements, even if block 26 was skipped. Ctrl-C the
SSH command from block 15. Keep the console and monitors open.

```bash
registry_closed() {
  local listeners
  listeners=$(ss -H -ltnp 'sport = :5015')
  test -z "$listeners"
}
registry_closed
date -u
```

Stop the registry on the Mac with Ctrl-C, then check the retained files.

```bash
if lsof -nP -iTCP:5015 -sTCP:LISTEN; then exit 1; fi
(cd "$R"; shasum -a 256 -c SHA256SUMS; cat pins)
```

Record both pins privately and leave the files intact.

## E · Optional public proxy, previously D5–D6

Nothing in v0.3.13 changes this path. D5 and D6 have been skipped in every
rehearsal so far and stay open as public evidence gaps. If the owner wants
them now, stop here. The reviewer first adapts [blocks 23 and 24 of the last
guide](REHEARSAL-v0.3.12.md#e--optional-public-proxy-previously-d5d6) to this
run's paths and `note` helper and has that change reviewed. Otherwise record
both as skipped and continue to F with approval.

## F · Current-history return and close

**Owner approval F** starts on rc.3 and covers both swaps, the single queued backup and final
checks. Resolve any missing evidence first. No destructive work while on
the older reader. Never substitute the earlier `baseline` databases.

### 29. Browser, Mac and host · Owner signs out, reviewer reconciles

Confirm Activity and both histories for the recorded actions before
sign-out. Verify protected content clears. Stop the SSH tunnel with Ctrl-C
and close the dedicated profile. Keep both monitors running. On the host
disable management, check the three original sites and pause. The staging
expiry must be **Manual** or retired and the test schedule disabled.

```bash
registry_closed
installed rc
keelstead api disable
closed
survivors after-tests
for name in "$app" "$copy"; do retired_id "$name"; done
keelstead site retired >"$W/retired.end"
{ awk 'NR>1{print $1,$2}' "$W/retired.start"; awk '{print $2,$1}' "$W/targets"; } | sort >"$W/expected"
awk 'NR>1{print $1,$2}' "$W/retired.end" | sort | cmp - "$W/expected"
test ! -e /etc/keelstead/offsite.json
reloads before-return
freeze
keelstead audit export >"$W/after-tests.audit"
```

Do not return to v0.3.12 unless both fixtures are retired, the test timer
is disabled, the registry port is closed and all history is settled. The
v0.3.12 agent refuses to open a queue holding an unfinished long job. If
that happens, reinstall rc.3 with the same queue and settle it there. Compare the audit and recorded IDs privately. Check
one acceptance and one successful final transition for each job, the
expected password verifications and no secrets or raw destinations.
Require unchanged prior retired identities and original routes.

```bash
ledger() {
  python3 - "$W" "$server" "${1:-}" <<'PY'
import hashlib,json,pathlib,sqlite3,sys
root,server,extra=pathlib.Path(sys.argv[1]),sys.argv[2],sys.argv[3]
def require(ok,why):
    if not ok: raise SystemExit(why)
def lines(name): return (root/name).read_text().splitlines()
before=lines("before-console")
base={s.split()[1] for s in before if s.startswith("job ")}
counts={s.split()[0]:int(s.split()[1]) for s in before
        if s.startswith(("requests ","api_actions ","api_backups "))}
ids,cancelled=lines("actions"),set(lines("cancelled"))
entries=[s.split() for s in lines("targets")]
targets={env for name,env in entries}
require(len(base)==counts["requests"] and extra not in base.union(ids),"baseline or backup ID")
require(len(targets)==len(entries)==len({name for name,env in entries}),"target ledger")
require(ids and len(set(ids))==len(ids) and not base.intersection(ids),"action ledger")
q=sqlite3.connect("file:/var/lib/keelstead/queue.db?mode=ro",uri=True)
q.execute("pragma query_only=on")
q.execute("begin")
require(q.execute("select count(*) from requests where finished='' or payload is not null").fetchone()==(0,),"unsettled or retained payload")
jobs={r[0] for r in q.execute("select id from requests")}
require(jobs==base.union(ids).union([extra] if extra else []),"job set changed")
sets={t:{r[0] for r in q.execute("select job from "+t)} for t in ("api_actions","api_backups")}
new=[sets[t]-base for t in sets]
require(new[0]|new[1]==set(ids) and not new[0]&new[1],"action set changed")
require(all(len(sets[t]&base)==counts[t] for t in sets),"earlier action set changed")
if extra:
    require(q.execute("select operation,actor,state from requests where id=?",(extra,)).fetchall()
            ==[("backup","local-root","succeeded")],"unexpected return job")
for key in ids:
    table="api_backups" if key in sets["api_backups"] else "api_actions"
    [(op,state,actor,env,binding,finished)]=q.execute("select r.operation,r.state,r.actor,a.environment,r.binding,r.finished"
      " from requests r join "+table+" a on a.job=r.id where r.id=? and a.actor=r.actor and a.state=r.state",(key,)).fetchall()
    b=json.loads(binding)
    require(state==("cancelled" if key in cancelled else "succeeded") and finished,key+" state")
    if op=="register" and key in cancelled: require(not env,key+" target")
    else: require(env==server if op.startswith("host-") else env in targets,key+" target")
    require(bool(b.get("Action"))==(table=="api_actions"),key+" binding")
    events=q.execute("select event,outcome from audit where job=? and request=? and actor=?",(key,key,actor)).fetchall()
    require(sum(e==op+".accepted" for e,_ in events)==1 and events.count((op+".transition",state))==1,key+" audit")
    pair,source=b.get("Pair"),b.get("Source")
    print(key,op,state,env,pair["Baseline"] if pair else "-","source" if source else "-")
for table,col in (("requests","id"),("api_actions","job"),("api_backups","job"),("audit","job")):
    rows=sorted(q.execute("select * from "+table+" where ?='' or "+col+"<>?",(extra,extra)),key=repr)
    print(table,len(rows),hashlib.sha256(repr(rows).encode()).hexdigest())
PY
}
```

```bash
ledger >"$W/settled"
cat "$W/settled"
```

Reconcile every verb with the approvals in C–E. Expect the exact
`before-console` sets plus one row in requests for each distinct ID in
`actions`, with one matching row in api_actions, or in api_backups for a
local site backup. A preview, a closed dialog, the lost reply's retry, a
scheduled run or a direct CLI backup adds no job. The cancelled job stays
listed as cancelled. Only the queued backup in block 31
adds one further request. Exclude just that ID from later comparison
hashes. Inspect the operator, audit sequence and coverage separately
using `witness`. Check every signature and paired association survives.

### 30. Host → Mac → host · Reviewer and owner return to final v0.3.12

Use the same handoffs as blocks 6–8. Stop between blocks until the owner
confirms the manifest and the control checksum matches the host.

```bash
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
ledger | cmp - "$W/settled"
keelstead recovery status
keelstead site retired
keelstead job list >"$W/old.list"
while read -r id; do keelstead job status "$id" >"$W/old.$id"; done <"$W/actions"
probeID=$(awk -v n="$copy" '$1==n{print $2}' "$W/targets")
[[ "$probeID" =~ ^[a-f0-9-]{36}$ ]]
retired_id "$copy"
keelstead site retired | awk -v id="$probeID" '$1==id && $3=="staging" && $4=="docker"{ok=1} END{exit !ok}'
preview() {
  local rc=0
  keelstead site purge "$probeID" --check >"$W/$1.preview" || rc=$?
  test "$rc" = 1
  grep -F 'Read-only preview.' "$W/$1.preview"
  grep -E '^Blocked: .*promotion' "$W/$1.preview"
  grep -F 'Retain: queue jobs=' "$W/$1.preview"
}
preview base
```

Check the retired copy from D. Require that exact ID and its
promotion blocker. A different blocker alone is insufficient. Keep
management closed. Confirm all prior terminal jobs are unchanged.
v0.3.12 may show new operations as **Other** and lists the finished upload
copy under staging only. That is expected. It must not execute any of them. Compare old and current status for each recorded action. Use
only the read-only purge preview, never confirmation.

### 31. Host · Reviewer submits one new full backup on v0.3.12

```bash
resume
witness running >"$W/queued.before"
newjob=$(cat /proc/sys/kernel/random/uuid)
printf '%s\n' "$newjob" >"$W/return.job"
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
freeze
ledger "$newjob" | cmp - "$W/settled"
protect reinstall base
```

### 32. Mac owner → host reviewer · Verify the new set, then reinstall rc.3

```bash
fetch_set reinstall
```

```bash
verify_set reinstall
```

```bash
swap reinstall rc
installed rc
ledger "$newjob" | cmp - "$W/settled"
preview rc
count_refs() { awk -F= '/^Retain: queue jobs=/{print $2}' "$W/$1.preview"; }
test "$(count_refs rc)" -eq "$(count_refs base)"
keelstead job status "$newjob"
keelstead backup verify "$archive"
resume
printf '{"ID":"%s","Operation":"backup"}\n' "$newjob" | keelstead job submit
keelstead job status "$newjob"
idle running
ledger "$newjob" | cmp - "$W/settled"
```

Require both sides of each pair again, unchanged signatures and audit
sequence across each swap, the same stage history count and
the same promotion dependency. The identical CLI submission must return
the original successful job and archive, with no new work. Browser replay
across the two readers is covered by the [return lab](milestones/v0.3.13.md).
Do not extract browser keys or resubmit retired actions.

### 33. Host reviewer → Mac owner · Final checks and verified backup

```bash
services
closed
quiet
installed rc
survivors final-state
keelstead recovery status
keelstead doctor
registry_closed
capture final
keelstead backup history
idle running
witness running >"$W/final.state"
ledger "$newjob" | cmp - "$W/settled"
grep -E '^(requests|api_actions|audit |operator|server|keelstead |queue )' "$W/final.state"
date -u
```

```bash
fetch_set final
```

```bash
verify_set final
```

Expect v0.3.13-rc.3 and dashboard `5d6ad1ae…`, inventory 27, queue 6,
exactly the recorded action delta plus one
queued backup, no replay or lost jobs, clean doctor, dispatch running,
management off, 9443 closed, only the one disabled test timer and all original sites unchanged.
The final set contains a full backup and receipt only.

### 34. Mac · Reviewer closes monitoring and reports

After final owner verification stop both foreground monitors with Ctrl-C.
Confirm no monitor remains on the host. In the primary Mac shell run the
following and review both the raw logs and summary.

```bash
scp "root@$H:/root/ks0313/local.log" "$M/local.log"
python3 - "$M" <<'PY'
import datetime,pathlib,sys
def utc(t): return datetime.datetime.fromtimestamp(t,datetime.timezone.utc).isoformat()
for name in ("public","local"):
    data=[line.split() for line in (pathlib.Path(sys.argv[1])/(name+".log")).read_text().splitlines()]
    times=[int(t) for t,_ in data]
    gaps=[b-a for a,b in zip(times,times[1:])]
    bad=[(utc(int(t)),code) for t,code in data if code!="200"]
    print(name,utc(times[0]),utc(times[-1]),len(data),"checks",len(bad),"failures",
          max(gaps),"s max gap",bad)
    if min(gaps)<=0 or max(gaps)>10 or bad: raise SystemExit("investigate monitor")
PY
```

Keep the original logs untouched. Record owner decisions and skipped coverage, handoffs, UTC gate and pause
times, job and audit deltas, both monitor counts and gaps, site revisions,
all backup IDs, ciphertext hashes and verification locations. List retained
test data, databases, images and recovery sets. Keep private evidence and
keys under owner control until separate cleanup approval. Report observed
availability only. Sampling cannot exclude a shorter interruption.

## G · Short check of rc.4

**Owner approval G** covers baseline reads, monitors, one freeze, two server
backups, the rc.4 install, one temporary test site and one cancelled
registration. Plan about 45 minutes, mostly for copying two sets.

rc.4 changes the dashboard and the version only. Queue 6, inventory 27 and
all service files stay the same. The gate therefore repeats neither C and D
nor the return to v0.3.12. It answers what rc.3 left open: can the owner
cancel a waiting job from the dialog that submitted it?

The host must still hold `/root/ks0313` and its saved helpers from A–F. All
new evidence goes to `/root/ks0313-rc4` and `~/ks0313-rc4`. Nothing in the old
directories changes. The [stop rules](#stop-and-recovery-rules) apply. Load
`/root/ks0313-rc4/shell.sh` after a lost shell. After a failed swap use
label `pre` with payload `rc`.

### 35. Host and Mac · Reviewer checks the baseline and freezes

Confirm that no earlier monitor, tunnel, relay or registry is running, as in
block 1. Then open the host shell.

```bash
set -euo pipefail
umask 077
export LC_ALL=C TZ=UTC
prev=/root/ks0313
test "$(stat -c '%u:%a' "$prev/shell.sh")" = 0:600
. "$prev/shell.sh"
unset copy pid sid up stUp T lost newjob archive probeID
W=/root/ks0313-rc4
test ! -e "$W" && test ! -L "$W" || exit 1
mkdir -m 700 "$W"
bins=(keelstead keelstead-agent keelstead-api)
eval "$(declare -f protect | sed 's#root/ks0313/#root/ks0313-rc4/#')"
declare -f protect | grep -F 'root/ks0313-rc4/$1/audit.jsonl'
began=$(date -u "+%Y-%m-%d %H:%M:%S UTC")
app=hold-rc4.keelstead.test
PROMPT_COMMAND=save_shell
cp "$prev"/{pins,check.py,expected.timers} "$W/"
touch "$W/actions" "$W/cancelled" "$W/targets"
date -u
room
services
closed
quiet
idle running
keelstead recovery status
keelstead doctor
```

Mac, at the reviewed checkout with `H` set.

```bash
set -euo pipefail
umask 077
export PYTHONDONTWRITEBYTECODE=1
: "${H:?set the approved SSH destination privately}"
old="$HOME/ks0313-live"
M="$HOME/ks0313-rc4"
from=/root/ks0313-rc4
test ! -L "$M"
mkdir -m 700 "$M"
rev=a106d5f63c9f8ebfed1ee9b86e905783afa51f4f
git diff --exit-code "$rev" HEAD -- ':!docs' ':!README.md' ':!scripts/acceptance'
remote=$(git ls-remote --exit-code https://github.com/MichaelSowah/keelstead.git refs/heads/dev | awk '{print $1}')
git merge-base --is-ancestor "$rev" "$remote"
curl -qfsSL "https://github.com/MichaelSowah/keelstead/tree/$rev" -o /dev/null
cat >"$M/packages" <<'LIST'
rc v0.3.13-rc.3 b2dfae073667ad6675267b105a8eeecbfc5ee673 668d22bdd2b0654bc1fa3e9564ae0a45db6ce2f84d01e11109311e9339b12bfe 5d6ad1ae0d20418c9fd4f9acf753d2d594456676e0bb9e38a609275cda709075
next v0.3.13-rc.4 a106d5f63c9f8ebfed1ee9b86e905783afa51f4f 22a9d092d448d7220a9f95ed6623a817269af16a5c6b7ba9733aaf50deda49b1 a700d83d5462ca6d5cb915f2ea684e0deb2f8dc7375e4f2f0932bab97fafcf34
LIST
next=bin/v0.3.13-rc.4/keelstead-v0.3.13-rc.4-linux-amd64.tar.gz
python3 scripts/package_release.py amd64 verify "$next" "$rev" \
  22a9d092d448d7220a9f95ed6623a817269af16a5c6b7ba9733aaf50deda49b1
cp "$next" "$M/next.tgz"
cp "$old/rc.tgz" "$old/monitor" "$old/review.crt" "$old/relay.py" "$M/"
GOPROXY=off CGO_ENABLED=0 go build -trimpath -o "$M/keelstead-mac" ./cmd/keelstead
"$M/keelstead-mac" version
shasum -a 256 "$M/packages"
scp "$M"/{monitor,packages,rc.tgz,next.tgz} "root@$H:$from/"
```

Compare the packages hash on both sides. Start both monitors as in block 4,
with this gate's `M` on the Mac and `/root/ks0313-rc4` on the host.

```bash
sha256sum "$W/packages"
payload rc
payload next
installed rc
survivors initial
sleep 5
survivors recheck
for f in "$prev"/initial.*.body "$prev"/initial.{routes,ids,containers,caddy}; do
  cmp "$f" "$W/${f##*/}"
done
witness running >"$W/initial.state"
cmp "$prev/final.state" "$W/initial.state"
```

The last comparison proves that nothing changed since the end of F. If it
differs, stop and explain the difference before the freeze.

```bash
freeze
protect pre rc
```

### 36. Mac owner → host reviewer · Verify the set, then install rc.4

Define `fetch_set` and `verify_set` from block 7 in this gate's Mac shells.
Set `from` as in block 35 and `M` to `~/ks0313-rc4` in both. Compare the
digests with the host before the swap.

```bash
fetch_set pre
```

```bash
verify_set pre
```

```bash
swap pre next
resume
witness running >"$W/before-console"
keelstead api enable
test "$(ss -H -ltn 'sport = :9443' | awk '{print $4}')" = '127.0.0.1:9443'
openssl x509 -in "$CA" -outform DER | sha256sum
keelstead doctor
```

Expect v0.3.13-rc.4, dashboard `a700d83d…`, identical state and no job replay.

### 37. Browser · Owner looks at the fixed pages

Open the tunnel, relay and dedicated Firefox profile as in block 11, after
comparing the certificate fingerprint. Look before signing in:

- The sign-in card is centred, the page does not scroll and nothing says
  *Reading…*. Repeat in a narrow window.
- In dark mode a page that scrolls has a dark scrollbar.

Sign in, then open these without saving anything:

- **Server → Storage & backups → Server recovery points**. **Local backup
  clean-up** comes before **Archives and attempts**. Set **Keep per scope** to 2
  and choose **Preview retention**. Nothing is deleted.
- Reload once. The same page returns signed in, and the session check screen
  is centred.

These must create no job.

```bash
jobs >"$W/jobs.looked"
awk '{print $1}' "$W/jobs.looked" | sort |
  comm -23 - <(awk '$1=="job"{print $2}' "$W/before-console" | sort) >"$W/jobs.extra"
test ! -s "$W/jobs.extra"
```

### 38. Host and browser · Cancel one waiting job

The reviewer sets up a small site from the command line, so the owner only
does the part under test. It reuses the pinned r1 image from C. On the Mac
start the registry with the unchanged files, check it, then open the tunnel
of block 15.

```bash
cd "$HOME/ks0313-registry"
shasum -a 256 -c SHA256SUMS
python3 -I -B serve.py
```

Run `free_port` on the host **before** opening the tunnel.

```bash
free_port
```

```bash
registry_ok
unused "$app"
unused cancel-rc4.keelstead.test
keelstead site create "$app" --type=docker --port=8080 --health=/health
remember "$app"
pid=$(siteid "$app")
keelstead site authorize "$app" --repository="$repo"
keelstead site deploy "$app" --image="$repo@$first" --private --expected-revision=0 | tee "$W/deploy"
candidate=$(awk '/^Candidate: /{print $2}' "$W/deploy")
keelstead site activate "$app" --candidate="$candidate" --local --expected-revision=0
keelstead site worker "$app" --group=slow --enable --drain-timeout=60 -- /app/bin/worker slow
release_ok "$app" 1 "$first" 1
workers
grep -Fx 'slow desired=1 running=1 draining=0' "$W/current.groups"
idle running
```

The owner opens the new site and looks at two dialogs without saving:

- **Backups → Schedules → New schedule** starts with an empty time. Enter any
  time and choose **Review**. It shows **Next daily run**. Close it.
- **Settings → Add variable**. **Save an empty value** has clear space above it. Close it.

Then the test. The `slow` worker needs 40 seconds to stop. A registration
has to wait behind it.

1. Second window: **Sites → Add site**, **Docker**, domain
   `cancel-rc4.keelstead.test`, port **8080**, health path `/health`. Choose
   **Review application**. Do not register yet.
2. First window: **Workers & Cron** on `hold-rc4.keelstead.test`. **Disable** on
   `slow`, type the name, enter the password and press **Disable worker group**.
3. Second window, at once: **Register application**. The same dialog shows that
   the job is waiting and offers **Cancel job**. Choose it, then **Confirm
   cancellation**. It must say *Job cancelled before execution.*

Run `note ID` for the worker and `note ID cancelled` for the registration.
If the registration ran first, use `note` normally, `remember` it and retire it
in block 39. Enable `slow` again and repeat once with the owner's agreement.

```bash
unused cancel-rc4.keelstead.test
python3 -c 'import json,sys
j=json.load(open(sys.argv[1]))["Job"]
if j["State"]!="cancelled" or j["Started"] or j["Result"]!="cancelled before execution": raise SystemExit("it ran")
print("never started")' "$W/job-$(tail -n 1 "$W/cancelled")"
jobs | awk '{print $1}' | sort | comm -13 <(awk '{print $1}' "$W/jobs.looked" | sort) - |
  cmp - <(sort "$W/actions")
wc -l <"$W/actions"
workers
if grep -q '^slow ' "$W/current.groups"; then exit 1; fi
test -z "$(containers worker)"
release_ok "$app" 1 "$first" 1
idle running
```

Expect exactly two new jobs, one succeeded and one cancelled.

### 39. Host → Mac owner · Retire the test site and close

The owner approves the exact ID of `hold-rc4.keelstead.test`.

```bash
review_id "$app"
keelstead site delete "$app" >"$W/delete.plan"
sed 's/--confirm=[^ ]*/--confirm=(masked)/' "$W/delete.plan"
```

```bash
confirm=$(grep -oE -- '--confirm=[^ ]+' "$W/delete.plan" | head -n 1)
keelstead site delete "$app" "$confirm"
unset confirm
retired_id "$app"
test -z "$(docker ps -aq --filter "label=dev.keelstead.site=$pid")"
idle running
```

Stop the registry tunnel and the registry on the Mac. The owner signs out.
Stop the relay and dashboard tunnel.

```bash
registry_closed
keelstead api disable
services
closed
quiet
installed next
survivors final-state
keelstead recovery status
keelstead doctor
capture final
idle running
witness running >"$W/final.state"
grep -E '^(requests|api_actions|audit |operator|server|keelstead |queue )' "$W/final.state"
date -u
```

```bash
fetch_set final
```

```bash
verify_set final
```

Expect rc.4, two more requests and two more actions than at the start, no
replayed job, a clean doctor, dispatch running, management off and all
original sites unchanged. Close the monitors as in block 34 with this gate's
paths. Record the result with the retained site ID, its image pin, both sets
and the monitor counts. No purge or cleanup.

## Stop and recovery rules

- At the first discrepancy, stop new actions. Keep the monitors and known
  working services running. Record UTC, the gate, exact IDs, status and
  journal. Freeze producers. If dispatch is running and must be contained,
  use `keelstead agent pause` and inspect `keelstead agent status`. Wait
  for in-flight changes to settle. Never force-stop, auto-acknowledge,
  purge, rerun a seed or repeat a switch to clear a hold.
- If a swap fails, keep management closed and dispatch paused. Verify the
  installed bytes and databases first. With explicit recovery approval,
  if services are stopped and `live.sha256` still matches, use block 8
  with the **same** protected label and its **original** payload
  (`pre old`, `baseline base`, `returned rc` or `reinstall base`).
  Recheck every witness before resuming. Never start mixed versions.
- If a service already started or data changed, preserve current state.
  Prefer forward repair. A return requires a newly drained, protected
  current pair as in F. Do not rewind to an earlier queue or silently
  lose newer jobs, audit or data. Any offline restoration requires a
  separate owner-approved recovery plan and explicit accounting for newer
  writes. Never edit schema versions, repair rows by hand or downgrade
  with unsettled work.
- On interrupted allocation, mask, promotion or retirement, preserve
  scratch evidence, keep uncertain databases private and inspect the
  [staging contract](milestones/v0.3.11-staging.md) and [job recovery
  guide](JOBS.md#stop-cancel-and-recover) with the owner. For an exposed
  test proxy, isolate the public route with owner approval before stopping
  its responder. Do not disturb the protected sites or their data.

- If a schedule change ends in **Needs review**, do not acknowledge it, edit
  the unit files or restart the timer. Record `systemctl show` for both
  units, the job and its times, then stop. A reboot during a schedule
  change is a [known open case](ROADMAP.md#schedule-recovery-after-a-reboot) and is never tested here.
- If an upload copy is interrupted, keep production stopped and both sites
  untouched. Follow [the job controls](JOBS.md#which-control-to-use) with
  the owner. Never repeat the copy or delete its private directory by hand.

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
test "$(stat -c '%u:%a' /root/ks0313/shell.sh)" = 0:600
. /root/ks0313/shell.sh
PROMPT_COMMAND=save_shell
keelstead agent status
```

### A lost dashboard tunnel or relay

The dashboard shows a connection error. Host jobs continue. Do not repeat a
click. Check `$M/drop` does not exist, then restart the same tunnel and relay
commands from block 11. Sign in again if asked. Find the last action
in Activity and with `jobs` on the host before doing anything else. If the
dialog is still open and offers **Retry same request**, use only that.

### Tunnel loss

Existing containers keep running if the registry tunnel drops. Stop
the gate. Record UTC, the last known good checks, job IDs, active and
candidate deployments, process ownership and listener state. Do not classify
a transport failure as a product failure without evidence. Do not restart
containers or resubmit. Confirm both processes on the Mac. If the
registry itself stopped, restart it in a foreground Mac shell from the
**same** immutable files after checking the recorded hashes and pins.

```bash
cd "$HOME/ks0313-registry"
shasum -a 256 -c SHA256SUMS
cat pins
python3 -I -B serve.py
```

Repeat only the listener and digest checks from block 14 on the Mac
with the existing checker and original pins. Do not overwrite evidence.
On the host require `free_port` before repeating block 15. Stop on any
refusal, unfamiliar listener or changed range. Never edit sshd settings.
Compare both original digests, platform, bindings and job status. Verify
the live marker, process ownership, candidates and dispatch health before
an owner-approved continuation. If state is uncertain, preserve it for
review and follow the stop rules. Never reuse a different digest, publish
the registry, or rely on a cached local image for recovery.

### Image dependencies and separate cleanup decision

- `pre` and `baseline` precede the new sites. Neither relies on these images.
- The site, scheduled, server and promotion safety archives from D contain
  a live site that needs one of the two test images. Record their IDs with
  both pins. Backups do not contain image layers. Before restoring any of
  them, serve the same files on the same loopback address, check
  `registry_ok` and verify the exact digests.
- `returned`, the queued archive, `reinstall` and `final` follow retirement.
  No live site in them needs a pull.
- Keep both image archives, the registry directory, pins, checksums and
  evidence on the Mac. Keep the retired sites' files and databases, the
  promotion link, the disabled timer file and its stamp, every recovery set and both
  images on the VPS. No prune, purge or evidence deletion. Present the owner
  with IDs, coverage, dependencies and space before any separate cleanup
  decision. A blocker always stands.
