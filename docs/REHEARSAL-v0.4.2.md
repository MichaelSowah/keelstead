# v0.4.2 VPS rehearsal

**Completed on v0.4.2-rc.1 · source `711e97bf90c990b4f68511dd9847bc1cb33908be` ·
[results](milestones/v0.4.2.md#vps-rehearsal-passed--27-december-2026).** The steps below are
unchanged. Read the [corrections for the next guide](milestones/v0.4.2.md#found-during-the-rehearsal)
before reusing them. They need new live permission. Follow the
[gates of the plan](milestones/v0.4.2-plan.md#proposed-live-gates) and read the
[stop rules](#stop-and-recovery-rules) before starting. The
[lab check](#lab-check-of-this-guide) lists what was tried locally and what was not.

The reviewer is the sole executor on the host. The owner gives
[three approvals](#three-approvals), enters every password and typed confirmation
and verifies each off-host set. No other session uses the host. No
push here. Keep the reviewed checkout fixed. Record UTC and IDs privately throughout.

### Three approvals

| Approval | Covers |
| --- | --- |
| 1 | The baseline, A and B: installation, variables, deployments and the return to v0.4.1 |
| 2 | C: the one-way upgrade to inventory 30 |
| 3 | D to G: a second PostgreSQL database, MySQL, the staging copy, the backup and closing. **MySQL stays installed** |

All seven gates and their checks stay. Within one approval the reviewer reports each finished gate in one
line and goes on. Every stop rule still applies: a stop ends the approval until the owner decides. The
owner still types each confirmation and verifies each off-host set. No approval covers a push, the PHP
image, a repeated or recovery action or [closing early](#closing-early).

### The seven gates

| Gate | Steps | Exit check |
| --- | --- | --- |
| Baseline | 1–8 | Confirm the actual state, monitor both sites, protect `pre`, install tagged v0.4.1 paused |
| A · Install, variables and return | 9–20 | Install rc.1 on inventory 29 and apply the network setting. Create one private Laravel site, change its variables, update it and roll it back. Return to v0.4.1, check, reinstall |
| B · Failure and overlap | 21–23 | A wrong value leaves the site running. A change saved during a deployment waits. An update under steady requests loses none. **Last point with a simple return** |
| C · Upgrade to 30 | 24–26 | Protect `schema30`, then the owner upgrades the inventory. **One way, approval 2** |
| D · Second database and desktop | 27–29 | A second PostgreSQL database, a read-only user and a connection from the owner's Mac |
| E · MySQL | 30–32 | Install MySQL once, then a private Laravel site with it, a queue worker and an update |
| F · Staging copy | 33–34 | A copy with its own database that refuses the production password |
| G · Close | 35–39 | Verified backup, retire the copy and both test sites, management off, monitor totals |

**Owner decisions before starting.** Plan about four to five hours, mostly waiting
for copies. A break is possible after every gate.

1. Approval 2 is asked for right before C, and approval 3 only after C has passed.
   Stopping after B leaves a working server on inventory 29. To end the run after any gate
   from A on, use [closing early](#closing-early).
2. Whether the reviewed commits may be pushed to public `dev` before A. The
   dashboard links to its own source, so that commit must be readable.
3. **The network setting of block 10 stays.** It applies to every program on the server. Read
   [its two limits](INSTALLATION.md#upgrading-to-v042) first.
4. **MySQL stays installed after E.** It uses about 160 MB of memory while idle and
   comes from Ubuntu's own packages. Keelstead has no command that removes it.

**What this run leaves open.** Record each one in the result.

- **F-1 for HTTP/1.1.** The network setting keeps HTTP/2 visitors at a Caddy reload. A new HTTP/1.1
  connection can still be dropped. The monitors use HTTP/2, so they do not show this.
- A public domain and its certificate. v0.4.1 proved them on this server.
- Masked copies, restores, removal of a database, `migration` users, Laravel 10, other
  site types, kills, damaged data and load are lab cases.
- The run starts and ends with the one disabled test timer of earlier runs.

Only fresh synthetic sites may change. Both hello sites and the replacement
`purge-ks037` are read-only witnesses. Protect all existing live and retired
sites, data and prior evidence. No reboot, clock change, fault injection, load
test, forced removal, queue export or cleanup. The only schema change is block 25.
The failure in B comes from a variable of the test application. Nothing
on the server is broken for it.

Run one block at a time. Disable shell tracing and interactive history expansion
(`set +x; set +H`) before pasting commands. Stop on any failure, unexpected
output, lost shell or missing approval. Use one persistent root Bash on the
host and one `/bin/bash` at the repo root on the Mac. Keep helper definitions
for later steps. Set `H` privately to the approved SSH destination **without**
a username in each Mac shell using SSH. Require a known host key, no automatic
forwards, an encrypted Mac volume, tracing off and uninterrupted power. After
approval 1, open the host shell with `ssh -t "root@$H" 'bash --noprofile --norc -i'`.
Use separate foreground terminals for the three monitors, the dashboard
forward, the registry and its reverse forward. Only the owner runs
`verify_set`. In a separate owner shell set `M="$HOME/ks042-live"`,
`set -euo pipefail` and `umask 077` at the same checkout. The owner may
instead run the reviewer's prepared copy of the same function.

The offline control tar contains secrets and stays root-only on the host.
Only its checksum goes off-host alongside encrypted archives and receipts.
A host backup by itself cannot recover the job queue.

## Baseline · Establish final v0.4.1

**Owner approval 1** covers this baseline and gates A and B. Here that is reads, monitors, the freeze, protected
copies and the final v0.4.1 install. The server runs v0.4.1-rc.1 since the last run. Review the
[last live record](milestones/v0.4.1.md#vps-rehearsal-passed--25-december-2026) first. The recovery
identity and previously confirmed [key export](INSTALLATION.md#4-download-and-confirm-recovery)
must be available to the owner. Verify the export decrypts privately before
any swap. Leave all previous sets intact.

### 1. Host · Reviewer, read only

Confirm the previous monitors, tunnels and registry have stopped. Inspect
the private output of `pgrep -fl 'bash .*monitor|ssh .*9443|serve.py'` on both
machines (no match is normal). Check the Mac has no listener with
`lsof -nP -iTCP:9443 -iTCP:5015 -iTCP:15432 -sTCP:LISTEN`. A listener on another
address that belongs to a known local program can stay.
Do not kill unknown processes. The last rehearsal is a comparison point only.

```bash
set -euo pipefail
umask 077
export LC_ALL=C TZ=UTC
W=/root/ks042
prev=/root/ks041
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
caddy version
services() {
  local list=(docker caddy postgresql keelstead-agent keelstead-password.socket)
  if test -e "$W/mysql"; then list+=(mysql); fi
  for u in "${list[@]}"; do systemctl is-active "$u"; done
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
# health [PATTERN]: doctor must be clean. With PATTERN, a warning that matches it may show.
health() {
  local out rc=0
  out=$(keelstead doctor 2>&1) || rc=$?
  printf '%s\n' "$out"
  if test "$rc" = 0; then return 0; fi
  if test "$rc" != 3 || test -z "${1:-}"; then echo "STOP: doctor ended with $rc"; return 1; fi
  if grep -vE "^OK |^WARN +$1|^Recovery export recorded" <<<"$out"; then echo 'STOP: another warning'; return 1; fi
  echo 'only the expected warning'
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
health 'backup attention required'
sha256sum /etc/caddy/Caddyfile
docker ps -a --no-trunc --format '{{.ID}} {{.Names}} {{.State}}' | sort
```

`room` needs space for twenty copies of the largest archive plus 10 GiB. This
run keeps eight server sets. Stop if it fails. Never prune to make room.

Expect the three v0.4.1-rc.1 versions, dashboard `1d053baf…`, a healthy agent,
recovery confirmed, one disabled test timer and three active sites. `health` accepts
one warning here: the last server backup is older than 36 hours. Block 6 takes a new
one, and every later check must be clean. Check public
`hello.keelstead.dev` r6, local `hello.keelstead.test` r10 and the exact
`purge-ks037` replacement hostname, ID, revision and marker. Stop for any
drift or another timer. Do not disable timers by pattern.

**Caddy version.** Private previews are tested with 2.11.9, and gate A already needs
one. Stop if this server runs an older version. Do not upgrade Caddy inside this run.

### 2. Host · Reviewer, read-only state witness

Define once. The witness hashes full rows, including the signed binding and
input fingerprints. It prints only IDs, states, counts and digests. Compare
privately. Running it on the paused host also checks for active sessions.
`schema` is the inventory version that the run expects. It changes in block 26.

```bash
schema=29
witness() {
  python3 - "$1" "$schema" <<'PY'
import hashlib, pathlib, sqlite3, stat, sys
def sha(data):
    return hashlib.sha256(data).hexdigest()
inventory={29:"721247a3c39c1beb212e5205a42591c873888ca7fbfcc48c87f103d2a835f732",
           30:"b50ebd96f104c95b05ecd41da92bf72e55d2a07d0126aec9917ee9ca71db04e3"}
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
                "purge_completions","purge_audit","purge_coverage","release_folders","migration_folders",
                "release_details","private_sites","address_changes","planned_changes","planned_stages"]
        if version==30: tables+=["further_databases","database_names","database_accounts","visible_settings"]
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

Expect inventory 29, queue 6 and the counts of the last final state. Block 5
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
M="$HOME/ks042-live"
test ! -L "$M"
mkdir -m 700 "$M"
df -h "$M"
rev=711e97bf90c990b4f68511dd9847bc1cb33908be
git diff --exit-code "$rev" HEAD -- ':!docs' ':!README.md' ':!scripts/acceptance'
test -z "$(git status --porcelain)"
test "$(git rev-parse 'v0.4.1^{}')" = 7f22cfafd130888fc88e5731176761afd77d7906
GOPROXY=off CGO_ENABLED=0 go build -trimpath -o "$M/keelstead-mac" ./cmd/keelstead
"$M/keelstead-mac" version
cat >"$M/packages" <<'LIST'
old v0.4.1-rc.1 1edab8aa06319628da8db5eecd4d3c3e2635b4e4 cfc3225b65fdfee2d9611e020cc6eff5accb7dc8c0e7c4d4cfbd19fa3043bdbf 1d053baf17db529a707b290dd151b0affa0070916681d8e0943e3b68dbc4a98d
base v0.4.1 7f22cfafd130888fc88e5731176761afd77d7906 2779ab0bc560e7dc4e809a043f5348feb89eb2279cb59e4dab544aef92730aec 8900dc7b0375ee15302959550d4af45816c83606bb03a13bd6d396bb453f75ef
rc v0.4.2-rc.1 711e97bf90c990b4f68511dd9847bc1cb33908be 0d1d4a1982bf844a73501844145f52f252f34d779777228581062fdb61d08ee8 cd51866d01b2cec885f6bfb3d69c97a9a95827c37a72ff3e8d69a5b8c4ece83c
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

Three monitors run from here to the end, also during every program swap:

| Log | Runs on | Asks |
| --- | --- | --- |
| `public.log` | Mac | `hello.keelstead.dev` over the internet |
| `edge.log` | Host | The same public site, straight at Caddy on the server |
| `local.log` | Host | `hello.keelstead.test` at Caddy on the server |

A failure in `public.log` alone points at the network between. A failure in a host
log points at the server. All three ask over HTTP/2, as browsers do. The last run used
HTTP/1.1, where a visitor can still be dropped at a reload (F-1).

In a second Mac terminal start the public monitor. Leave it running in the
foreground. Stop only at G. Keep the Mac on mains power with the lid open.
`caffeinate` prevents idle sleep, which would otherwise look like an outage.

```bash
set -euo pipefail
umask 077
M="$HOME/ks042-live"
cat >"$M/monitor" <<'SH'
set -eu
dest=$1
shift
test ! -e "$dest"
while :; do
  t=$(date -u +%s)
  if ! code=$(curl -sS --http2 --noproxy '*' --max-time 4 -o /dev/null -w '%{http_code}/%{http_version}' "$@"); then code=ERR; fi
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
    for v in W D CA prev began schema app shop copy newjob archive long \
      onePin twoPin threePin oneRef twoRef threeRef; do
      if test -n "${!v+x}"; then printf '%s=%q\n' "$v" "${!v}"; fi
    done
    if declare -p bins >/dev/null 2>&1; then declare -p bins; fi
  } >"$W/shell.new"
  mv "$W/shell.new" "$W/shell.sh"
}
PROMPT_COMMAND=save_shell
```

```bash
skew=$(( $(date -u +%s) - $(ssh -n "root@$H" date -u +%s) ))
echo "clock difference $skew s"
test "${skew#-}" -le 2
scp "$M"/{monitor,packages,old.tgz,base.tgz} "root@$H:/root/ks042/"
```

```bash
sha256sum "$W/packages"
```

Check the hash against block 3 and inspect `monitor` before running it.
Start both host monitors from two new Mac terminals with `H` set. Watch all logs
continuously. Require `200/2` every time and investigate gaps over ten seconds.

```bash
ssh -t "root@$H" 'umask 077; cd /root/ks042 && bash monitor local.log --cacert /var/lib/caddy/.local/share/caddy/pki/authorities/local/root.crt --resolve hello.keelstead.test:8443:127.0.0.1 https://hello.keelstead.test:8443/'
```

```bash
ssh -t "root@$H" 'umask 077; cd /root/ks042 && bash monitor edge.log --resolve hello.keelstead.dev:443:127.0.0.1 https://hello.keelstead.dev/'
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
  case "$1" in active|final) state=running ;; esac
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
    var/lib/keelstead/queue.db "root/ks042/$1/audit.jsonl")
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

The copy is slowed down on purpose. In the last run, full-speed copies filled the
Mac's connection and the public monitor failed. Expect about four minutes for each
set. Run `fetch_set` again after an interruption. It resumes at the last byte. From
these sets only encrypted archives, receipts and checksums leave the host.

```bash
fetch_set() (
  local p="$M/$1" src="/root/ks042/$1" id files control=yes
  case "$1" in active|final) control=no ;; esac
  mkdir -p -m 700 "$p"
  files=(id SHA256SUMS)
  if test $control = yes; then files+=(CONTROL.sha256); fi
  for f in "${files[@]}"; do scp "root@$H:$src/$f" "$p/"; done
  id=$(cat "$p/id")
  [[ "$id" =~ ^[a-f0-9-]{36}$ ]] || exit 1
  for f in receipt.json archive.tar.age; do
    printf 'get -a %s %s\n' "/var/lib/keelstead/backups/$id/$f" "$p/$f"
  done | sftp -l 5600 -b - "root@$H"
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

### 8. Host · Reviewer installs final v0.4.1 after owner verification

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
  # Until block 10 applies the setting, v0.4.2 warns about it.
  if test "$2" = rc && test ! -e /etc/sysctl.d/60-keelstead.conf; then
    health 'visitors who connect during a route change'
  else
    health
  fi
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

Expect three v0.4.1 versions, API dashboard `8900dc7b…`, identical state
after the swap, healthy sites and management off. Leave dispatch paused
for A. If pausing the session here, obtain approval to `resume` on final
v0.4.1 and repeat the freeze before A.

## A · Install rc.1, change variables and return once

**Part of approval 1.** Gate A covers the candidate transfer and install on inventory 29, the
[network setting](INSTALLATION.md#upgrading-to-v042) in block 10, three synthetic images served
from the Mac, one private Laravel site with its PostgreSQL database, its variables, one
update and one rollback, the return to v0.4.1, one restart there, one queued backup and the
reinstall. Confirm the separate owner-approved push of `dev`
has completed. Anonymous access to the exact dashboard source is required
before transferring the candidate. The reviewer does not publish anything.

### 9. Mac · Reviewer checks public source and package

```bash
rev=711e97bf90c990b4f68511dd9847bc1cb33908be
remote=$(git ls-remote --exit-code https://github.com/MichaelSowah/keelstead.git refs/heads/dev | awk '{print $1}')
git merge-base --is-ancestor "$rev" "$remote"
curl -qfsSL "https://github.com/MichaelSowah/keelstead/tree/$rev" -o /dev/null
package rc
python3 scripts/package_release.py arm64 verify \
  bin/v0.4.2-rc.1/keelstead-v0.4.2-rc.1-linux-arm64.tar.gz "$rev" \
  f6ea929252cb5d4bcf5849cdc71437cad4be8f2917b649b9b652db944a4ec0f9
scp "$M/rc.tgz" "root@$H:/root/ks042/"
```

If the public tip is unknown locally, stop for source verification. Do not
alter the checkout to force a match.

### 10. Host · Reviewer, then Mac owner, then host reviewer

Run these blocks in order, handing off after each. Verify the new recovery
point made by final v0.4.1 independently of `pre`.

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
keelstead network protect
keelstead network protect --apply
test "$(sysctl -n net.ipv4.tcp_migrate_req)" = 1
health
resume
witness running >"$W/before-console"
```

Expect v0.4.2-rc.1, both schemas unchanged and no job replay. `swap` accepts
one warning, about visitors at a route change, because the setting is still off. `network protect`
first shows the change and `--apply` writes `/etc/sysctl.d/60-keelstead.conf`. Nothing
restarts. From here every check must be clean. Keep other producers frozen.

### 11. Mac · Reviewer builds the three images

Use the Mac as a temporary read-only registry for three small synthetic AMD64
images. No public publication, registry installation on the host, daemon changes or
additional hosting charge. The owner may approve blocks 11 and 12 in
advance. Start the registry listener only in A.

**Prerequisite, built on 27 December 2026** ([record](milestones/v0.4.2.md#native-amd64)): one AMD64 image from the
[PHP template](../templates/ci/php.Dockerfile)'s runtime with the extensions `pdo_pgsql`, `pdo_mysql` and
`pcntl`, user `65532:65532` and folder `/app`. The Mac cannot build it. If the Mac has lost it, load `~/ks042-release/php84-amd64.tar` and tag it again. The earlier test image has
no MySQL driver and no `pcntl`, which a queue worker needs.

All three images only add files to that one. Nothing is
downloaded and nothing runs here. They hold an unchanged new Laravel 13 application from
`bin/v0.4.1-rc.1/laravel-13.tar.gz` plus the files below. Its configuration files are
not edited.

| Image | Adds |
| --- | --- |
| `laravel:1` | The table `ticks` |
| `laravel:2` | A migration with one more column |
| `laravel:3` | A migration that takes a minute, so that gate B can save a change while it runs |

The front page shows the release, the database, two variables that are no secrets, a counter and its own
address. It shows no key or password. Of the long value it shows only the length and a
checksum. **`KS042_COLOR` decides the health check:** none, `blue` and `green` are healthy, and anything
else answers 500. `/steady` asks the front page twice a second and counts the answers. Use a new Mac
`/bin/bash`, the registry shell.

```bash
set -euo pipefail
umask 077
app="$PWD/bin/v0.4.1-rc.1/laravel-13.tar.gz"
echo "0f6dec641e196055a13f4895dc2beea9997b3d17d44992f51fcb2c3acfbf1b10  $app" | shasum -a 256 -c -
R="$HOME/ks042-registry"
mkdir -m 700 "$R"
mkdir -p "$R/context"/laravel
cd "$R/context"
tar xzf "$app" -C laravel
test ! -e laravel/.env
test -f laravel/bootstrap/cache/packages.php
phpBase=127.0.0.1:5015/keelstead/php84:full
test "$(podman image inspect --format '{{.Digest}} {{.Architecture}}' "$phpBase")" = \
  'sha256:c29b692ddf8d10d2d75b0cdba11f0a7dfb9781721939f076b9a138db03954ffa amd64'
```

Paste each of the next blocks after the one before it has ended.

```bash
cat >laravel/bootstrap/app.php <<'PHP'
<?php
use Illuminate\Foundation\Application;
use Illuminate\Foundation\Configuration\Exceptions;
use Illuminate\Foundation\Configuration\Middleware;

return Application::configure(basePath: dirname(__DIR__))
    ->withRouting(
        web: __DIR__.'/../routes/web.php',
        commands: __DIR__.'/../routes/console.php',
        health: '/up',
    )
    ->withMiddleware(fn (Middleware $middleware) => $middleware->trustProxies(at: '*'))
    ->withExceptions(fn (Exceptions $exceptions) => null)
    ->create();
PHP
cat >laravel/routes/web.php <<'PHP'
<?php
use Illuminate\Foundation\Events\DiagnosingHealth;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Event;
use Illuminate\Support\Facades\Route;
use Illuminate\Support\Facades\Schema;

Event::listen(DiagnosingHealth::class, function () {
    if (! in_array(getenv('KS042_COLOR') ?: 'none', ['none', 'blue', 'green'], true)) {
        throw new RuntimeException('ks042 refuses this color');
    }
});
$second = function () {
    if (! getenv('KS042_REPORTS_DB_DATABASE')) {
        return 'none';
    }
    $names = ['host' => 'HOST', 'port' => 'PORT', 'database' => 'DATABASE', 'username' => 'USERNAME', 'password' => 'PASSWORD'];
    $own = array_map(fn ($name) => getenv('KS042_REPORTS_DB_'.$name), $names);
    $row = DB::build($own + ['driver' => 'pgsql', 'charset' => 'utf8'])
        ->selectOne('select current_database() as d, current_user as u');

    return $row->d.' as '.$row->u;
};
Route::get('/', fn () => response()->json([
    'test' => 'ks042-laravel',
    'release' => trim(file_get_contents(base_path('release.txt'))),
    'database' => DB::connection()->getDriverName(),
    'extra' => Schema::hasColumn('ticks', 'extra') ? 'yes' : 'no',
    'ticks' => DB::table('ticks')->where('kind', 'tick')->count(),
    'worked' => DB::table('ticks')->where('kind', 'worked')->count(),
    'color' => getenv('KS042_COLOR') ?: 'none',
    'note' => getenv('KS042_NOTE') ?: 'none',
    'long' => ($v = getenv('KS042_LONG')) ? strlen($v).' '.substr(hash('sha256', $v), 0, 12) : 'none',
    'second' => $second(),
    'app_url' => config('app.url'),
    'link' => url('/steady'),
])->header('X-Robots-Tag', 'noindex'));
Route::get('/steady', fn () => response(file_get_contents(resource_path('steady.html')))
    ->header('X-Robots-Tag', 'noindex'));
PHP
```

```bash
cat >laravel/routes/console.php <<'PHP'
<?php
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Schedule;

Schedule::call(function () {
    DB::table('ticks')->insert(['kind' => 'tick']);
    if (DB::connection()->getDriverName() === 'mysql') {
        dispatch(fn () => DB::table('ticks')->insert(['kind' => 'worked']));
    }
})->everyMinute();
PHP
```

```bash
cat >laravel/resources/steady.html <<'HTML'
<!doctype html><meta charset="utf-8"><title>ks042 steady</title>
<h1>ks042 steady</h1><pre id="out">starting</pre>
<script>
let ok = 0, bad = 0
const seen = {}, failed = []
async function ask() {
  const began = Date.now()
  try {
    const r = await fetch('/?t=' + began, { cache: 'no-store', signal: AbortSignal.timeout(5000) })
    if (r.status !== 200) throw new Error('status ' + r.status)
    const key = 'r' + r.headers.get('X-Keelstead-Revision') + ' release ' + (await r.json()).release
    seen[key] = (seen[key] || 0) + 1
    ok++
  } catch (e) {
    bad++
    failed.push(new Date().toISOString() + ' ' + e.message)
  }
  document.getElementById('out').textContent = [new Date().toISOString(), 'answered ' + ok, 'failed ' + bad,
    ...Object.entries(seen).map(x => x.join(': ')), ...failed].join('\n')
  setTimeout(ask, Math.max(0, 500 - (Date.now() - began)))
}
ask()
</script>
HTML
migration() {
  cat >"laravel/database/migrations/$1.php" <<PHP
<?php
use Illuminate\Database\Migrations\Migration;
use Illuminate\Database\Schema\Blueprint;
use Illuminate\Support\Facades\Schema;

return new class extends Migration
{
    public function up(): void
    {
        $2
    }
};
PHP
}
migration 2026_01_01_000000_ticks \
  "Schema::create('ticks', function (Blueprint \$t) { \$t->id(); \$t->string('kind'); });"
image() {
  local tag="localhost/ks042-$1:$2"
  if podman image exists "$tag"; then exit 1; else test "$?" = 1; fi
  chmod -R a+rX laravel
  printf 'FROM %s\nCOPY %s/ /app/\n' "$phpBase" "$1" >Containerfile
  podman build --pull=never --platform linux/amd64 -t "$tag" -f Containerfile .
  podman image inspect --format '{{.Architecture}} {{.Config.User}} {{.Config.WorkingDir}} {{json .Config.Entrypoint}} {{json .Config.Cmd}}' "$tag"
  podman save --format oci-archive -o "$R/$1-$2.tar" "$tag"
}
```

```bash
echo 1 >laravel/release.txt
image laravel 1
echo 2 >laravel/release.txt
migration 2026_01_02_000000_extra \
  "Schema::table('ticks', fn (Blueprint \$t) => \$t->string('extra')->nullable());"
image laravel 2
echo 3 >laravel/release.txt
migration 2026_01_03_000000_slow \
  "sleep(60); Schema::table('ticks', fn (Blueprint \$t) => \$t->string('later')->nullable());"
image laravel 3
cd "$R"
shasum -a 256 laravel-1.tar laravel-2.tar laravel-3.tar >SHA256SUMS
ls -l ./*.tar
```

Expect `amd64`, user `65532:65532` and `/app` three times.

### 12. Mac · Reviewer verifies the archives and serves only their pinned bytes

From the registry shell, inspect the OCI descriptors and every content hash.
Reject a list, an ambiguous descriptor, extra volumes or a different
OS or architecture. Only the exact manifest and blob routes and the three tags are served.
Large layers are sent at about 700 KB per second in total, so that a pull does not
fill the Mac's connection and disturb the public monitor.
Keep this terminal open in the foreground through block 37.

```bash
cat >serve.py <<'PY'
from hashlib import sha256
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json, pathlib, re, socket, tarfile, threading, time
images = [('laravel','1'),('laravel','2'),('laravel','3')]
routes = {'/v2/': ('application/json', b'{}', '')}
pins = []
pace = threading.Lock()
def require(ok):
    if not ok: raise SystemExit('invalid fixture')
def blob(desc, kind):
    key = desc['digest']
    require(re.fullmatch('sha256:[0-9a-f]{64}', key))
    data = tar.extractfile('blobs/sha256/'+key[7:]).read()
    require(len(data)==desc['size'] and sha256(data).hexdigest()==key[7:])
    routes[repo+kind+'/'+key] = (desc['mediaType'], data, key)
    return data
for name,tag in images:
    repo = '/v2/ks042/'+name+'/'
    with tarfile.open(name+'-'+tag+'.tar') as tar:
        [desc] = json.load(tar.extractfile('index.json'))['manifests']
        if 'platform' in desc:
            require((desc['platform']['os'],desc['platform']['architecture'])==('linux','amd64'))
        m = json.loads(blob(desc,'manifests'))
        require(m['schemaVersion']==2 and desc['mediaType']=='application/vnd.oci.image.manifest.v1+json')
        cfg = json.loads(blob(m['config'],'blobs'))
        require((cfg['os'],cfg['architecture'])==('linux','amd64'))
        require(not cfg['config'].get('Volumes') and cfg['config']['WorkingDir']=='/app')
        for layer in m['layers']: blob(layer,'blobs')
        routes[repo+'manifests/'+tag] = routes[repo+'manifests/'+desc['digest']]
        pins.append(desc['digest'])
require(len(set(pins))==3)
data = ' '.join(pins)+'\n'
path = pathlib.Path('pins')
if path.exists(): require(path.read_text()==data)
else:
    with path.open('x') as f: f.write(data)
print('linux/amd64 laravel:1 laravel:2 laravel:3',*pins,flush=True)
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
        media,data,key = routes[self.path]
        self.send_response(200)
        self.send_header('Docker-Distribution-API-Version','registry/2.0')
        self.send_header('Content-Type',media)
        self.send_header('Content-Length',str(len(data)))
        if key: self.send_header('Docker-Content-Digest',key)
        self.end_headers()
        if self.command!='GET': return
        for i in range(0,len(data),65536):
            with pace:
                self.wfile.write(data[i:i+65536])
                if len(data)>1048576: time.sleep(65536/700000)
    do_HEAD = do_GET
ThreadingHTTPServer(('127.0.0.1',5015),ReadOnly).serve_forever()
PY
shasum -a 256 serve.py >>SHA256SUMS
shasum -a 256 -c SHA256SUMS
python3 -I -B serve.py
```

In the primary Mac Bash run this block. Require one loopback listener
owned by the Python process above. The check fetches each manifest by digest and by
tag and verifies its config blob. Record the three full digests and
SHA256SUMS in the owner's private record. Keep the files, script and pins intact.

```bash
R="$HOME/ks042-registry"
test "$(lsof -nP -iTCP:5015 -sTCP:LISTEN -Fn | sed -n 's/^n//p')" = '127.0.0.1:5015'
cat >"$M/check.py" <<'PY'
import hashlib,json,re,sys,urllib.request
base='http://127.0.0.1:5015/v2/ks042/'
opener=urllib.request.build_opener(urllib.request.ProxyHandler({}))
def get(name,kind,k,at=None):
    if not re.fullmatch('sha256:[0-9a-f]{64}',k): raise SystemExit('bad pin')
    url=base+name+'/'+kind+'/'+(at or k)
    req=urllib.request.Request(url,headers={'Accept':'application/vnd.oci.image.manifest.v1+json' if kind=='manifests' else '*/*'})
    with opener.open(req,timeout=6) as r:
        raw=r.read(1048576)
        if (r.status!=200 or r.url!=url or r.headers.get('Docker-Content-Digest')!=k or
            'sha256:'+hashlib.sha256(raw).hexdigest()!=k): raise SystemExit('registry mismatch')
        return json.loads(raw)
pins=sys.argv[1:]
if len(pins)!=3 or len(set(pins))!=3: raise SystemExit('need three digests')
for (name,tag),k in zip((('laravel','1'),('laravel','2'),('laravel','3')),pins):
    m=get(name,'manifests',k)
    if m!=get(name,'manifests',k,tag) or m['schemaVersion']!=2 or not m['layers']: raise SystemExit('manifest')
    c=get(name,'blobs',m['config']['digest'])
    if (c['os'],c['architecture'])!=('linux','amd64'): raise SystemExit('wrong platform')
    print(name+':'+tag,k,'linux/amd64')
PY
read -r onePin twoPin threePin <"$R/pins"
python3 -I -B "$M/check.py" "$onePin" "$twoPin" "$threePin"
{ cat "$R/pins" "$R/SHA256SUMS"; } >"$M/images.private"
shasum -a 256 "$R/pins" "$M/check.py"
scp "$R/pins" "$M/check.py" "root@$H:/root/ks042/"
```

### 13. Host and Mac · Reviewer opens the registry tunnel

Host reviewer, before opening **or reopening** the reverse tunnel.
Compare both hashes with the Mac before executing the checker. The registry
port must be free, outside the kernel's temporary range and not bound by any container.

```bash
sha256sum "$W/pins" "$W/check.py"
read -r onePin twoPin threePin <"$W/pins"
oneRef="127.0.0.1:5015/ks042/laravel@$onePin"
twoRef="127.0.0.1:5015/ks042/laravel@$twoPin"
threeRef="127.0.0.1:5015/ks042/laravel@$threePin"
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
free_ports 5015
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
Docker then pulls all three images, so that no later step waits for a large
layer. The new PHP layers are not on the server yet. Expect about five minutes for them.

```bash
registry_ok() {
  local sockets
  sockets=$(ss -H -ltnp 'sport = :5015')
  test "$(printf '%s\n' "$sockets" | awk '{print $4}')" = '127.0.0.1:5015'
  grep -F 'sshd' <<<"$sockets"
  python3 -I -B "$W/check.py" "$onePin" "$twoPin" "$threePin"
}
registry_ok
for ref in "$oneRef" "$twoRef" "$threeRef"; do
  date -u
  docker pull "$ref"
  test "$(docker image inspect --format '{{.Os}}/{{.Architecture}}' "$ref")" = linux/amd64
done
date -u
```

**Mandatory before every action** that starts, replaces or stops a container of a
test site, run `registry_ok` in the host shell. This is a precaution for the
rehearsal. Restart and rollback can reuse an image that is still on the server, after
checking it. They pull it only when it is missing. Never rely on that here. See
[tunnel loss](#tunnel-loss) before any retry. Keep the same tunnel open
until block 37.

### 14. Host · Reviewer defines the site helpers

```bash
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
reloads() {
  journalctl -u caddy.service --since "$began" --utc --no-pager -o short-iso-precise >"$W/$1.caddy-log"
  awk '/systemd\[1\]: Reloaded /{print;n++} END{print "reloads",n+0}' "$W/$1.caddy-log"
}
jobs() {
  keelstead job list | python3 -c 'import json,sys
for j in json.load(sys.stdin)["Jobs"]: print(j["ID"],j["Operation"])' | sort
}
fresh() {
  jobs | awk 'FILENAME!="-"{for(i=1;i<=NF;i++) seen[$i]=1;next} !($1 in seen)' \
    "$W/before-console" "$W/actions" -
}
# note ACTION[=STATE]...: exactly these new jobs, each ended as expected
note() {
  local want rows='' id op state item expected n
  want=$(printf '%s\n' "${@%%=*}" | sort)
  for n in {1..60}; do
    rows=$(fresh) || return 1
    if test "$(awk 'NF' <<<"$rows" | wc -l)" -ge "$#"; then break; fi
    sleep 2
  done
  echo "$rows"
  if test "$(awk 'NF{print $2}' <<<"$rows" | sort)" != "$want"; then echo "STOP: expected exactly: $*"; return 1; fi
  : >"$W/note.new"
  while read -r id op; do
    for n in {1..150}; do
      keelstead job status "$id" >"$W/job.now" </dev/null || return 1
      state=$(python3 -c 'import json,sys
print(json.load(open(sys.argv[1]))["Job"]["State"])' "$W/job.now") || return 1
      case "$state" in queued|waiting|running|background) sleep 2 ;; *) break ;; esac
    done
    python3 -c 'import json,sys
j=json.load(open(sys.argv[1]))["Job"]
print(j["Operation"],j["State"],j["Started"],j["Finished"],j["Result"])' "$W/job.now" || return 1
    expected=succeeded
    for item in "$@"; do if [[ "$item" == "$op="* ]]; then expected=${item#*=}; fi; done
    if test "$state" != "$expected"; then echo "STOP: $op $state, expected $expected. Nothing recorded."; return 1; fi
    mv "$W/job.now" "$W/job-$id" || return 1
    printf '%s %s\n' "$id" "$state" >>"$W/note.new" || return 1
  done <<<"$rows"
  if test "$(fresh)" != "$rows"; then echo 'STOP: another new job'; fresh; return 1; fi
  cat "$W/note.new" >>"$W/actions" || return 1
  echo "RECORDED $(wc -l <"$W/note.new")"
  date -u
}
keelstead site retired >"$W/retired.start"
registry_ok
reloads before-site
```

`note` records the finished jobs of one step. It waits up to two minutes for all of them to appear and
five for each to end. A missing job, another job, another result or a job that
is still running closes the host shell, so nothing after it runs. See
[a lost host shell](#a-lost-host-shell).

```bash
long="16384 $(python3 -c 'import hashlib; print(hashlib.sha256(b"k"*16384).hexdigest()[:12])')"
# made: the one new private site that is not recorded yet
made() {
  keelstead site list | awk 'FILENAME==ARGV[1]{mine[$1]=1;next}
    $1~/^site-[0-9a-f]+\.localhost$/ && !($1 in mine){print $1;n++} END{exit n!=1}' "$W/targets" -
}
backend() {
  local file
  file=$(find "/etc/caddy/keelstead/$1" -maxdepth 1 -name '*.live' -printf '%f\n')
  [[ "$file" =~ ^([0-9]+)-([0-9]+)\.live$ ]]
  test "${BASH_REMATCH[2]}" = "$(rev "$1")"
  printf '%s\n' "${BASH_REMATCH[1]}"
}
# app_is SITE REVISION KEY=VALUE...: what the application itself answers
app_is() {
  local port site=$1 want=$2
  shift 2
  test "$(rev "$site")" = "$want"
  port=$(backend "$site")
  curl -fsS --max-time 20 --noproxy '*' -H "Host: $site:9443" -H 'X-Forwarded-Proto: https' \
    "http://127.0.0.1:$port/" >"$W/app.json"
  python3 - "$W/app.json" "https://$site:9443" "$@" <<'PY'
import json,sys
got=json.load(open(sys.argv[1])); address=sys.argv[2]
print(got)
want={"test":"ks042-laravel","app_url":address,"link":address+"/steady"}
want.update(a.split("=",1) for a in sys.argv[3:])
if {k:got.get(k) for k in want}!=want: raise SystemExit("unexpected answer")
PY
}
count() { python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))[sys.argv[2]])' "$W/app.json" "$1"; }
# Nobody without the owner's browser gets the application.
shut() {
  local got
  got=$(curl -sS --max-time 20 --noproxy '*' --cacert "$CA" -w '\n%{http_code}' \
    --resolve "$1:9443:127.0.0.1" "https://$1:9443$2")
  test "${got##*$'\n'}" = 401
  grep -F 'This private preview is closed.' <<<"$got" >/dev/null
  if grep -F 'ks042' <<<"$got"; then echo EXPOSED; return 1; fi
  echo "$1$2 is closed without the browser's access"
}
```

### 15. Host, Mac and browser · Owner creates the private Laravel site

```bash
keelstead api enable
test "$(ss -H -ltn 'sport = :9443' | awk '{print $4}')" = '127.0.0.1:9443'
openssl x509 -in "$CA" -outform DER | sha256sum
health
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
headers, tokens or private destinations. **Source** must open the reviewed commit, and the original
sites are listed. Then:

1. **Add site** → **PHP**. **Build preset**: *Laravel*. Then **Docker image** and **Release image**:
   `127.0.0.1:5015/ks042/laravel:1`. Below it appears *Found · sha256:…*. Compare it with the
   first digest of block 12.
2. *Who can open this site?* **Only me for now**. Record the *Temporary address*.
3. *Create a private PostgreSQL database* and *Run database migrations* stay on.
4. **Advanced settings**: **Queue workers** `0`. Turn **on** *Run the Laravel
   scheduler*. Turn **off** *Back up daily at 02:00 UTC*, which is on by default and
   would add a timer. Leave the rest.
5. **Stop before the button.** The owner reads the four choices of steps 3 and 4 aloud and the
   reviewer confirms each one. In the last run the scheduler was missed here.
6. Host: `registry_ok`. Then **Create private preview**. Leave the page open until it says *Your private
   preview is ready.*

```bash
note setup
app=$(made)
remember "$app"
app_is "$app" 1 release=1 database=pgsql extra=no color=none long=none second=none
shut "$app" /
shut "$app" /steady
keelstead site scheduler "$app" --status | tee "$W/scheduler"
grep -Eq 'enabled=true' "$W/scheduler"
timers | cmp "$W/expected.timers" -
caddy_ref
survivors private-site
reloads private-site
```

The database, its tables and the application key were all made by the setup. The
timer list is unchanged. Expect 2 reloads: management on and the new private address.

Wait two minutes, then prove that the scheduler writes to the database:

```bash
app_is "$app" 1 release=1
test "$(count ticks)" -ge 1
```

### 16. Browser and host · Owner saves two variables and restarts in one step

The owner opens the site, then **Settings** → **Environment variables** → **Add variable**:

1. **Name** `KS042_COLOR`, **Type** `Setting`, **Value** `blue`, **Operator password**.
   Host: `registry_ok`. Then **Save and restart**. It ends with *Restart complete. All saved
   variables are in use.* The row says *In use* and *Hidden · Save again to display*. Keelstead
   remembers which values are settings only from inventory 30 on.

```bash
note env-set
app_is "$app" 2 release=1 color=blue
```

2. In the owner shell on the Mac, put a value of exactly 16 KiB on the clipboard. It holds the
   letter k and no secret.

```bash
python3 -c "print('k'*16384, end='')" | pbcopy
```

3. **Add variable** again: **Name** `KS042_LONG`, **Type** `Secret`, paste the **Value**, **Operator password**.
   Host: `registry_ok`. Then **Save and restart**. The row shows dots and never the value.

```bash
note env-set
app_is "$app" 3 release=1 color=blue "long=$long"
reloads variables
```

Expect revision 3, the full length and still 2 reloads. A restart never reloads Caddy.

### 17. Browser and host · Owner deploys release 2 with its migration

Host: `registry_ok`. Then the owner:

1. **Overview** → **Deploy**. **Release label**: `ks042 second`. **Release image**:
   `127.0.0.1:5015/ks042/laravel:2`. *Found* shows the second digest of block 12.
2. Turn on *Run Laravel database migrations*. Below it stands *Back up before
   updating · Required for migrations*.
3. Type the operator password and choose **Deploy update**. It ends with
   *Revision r4 is ready in your private preview.*

```bash
note update
app_is "$app" 4 release=2 extra=yes color=blue "long=$long"
survivors updated
```

### 18. Browser and host · Owner changes a variable, then rolls back

1. **Settings** → **Environment variables** → **Edit** on `KS042_COLOR`. **Value** `green`,
   **Operator password**. Host: `registry_ok`. Then **Save and restart**.

```bash
note env-set
app_is "$app" 5 release=2 color=green "long=$long"
```

2. Host: `registry_ok`. The owner chooses **Roll back** on **Overview**. The dialog *Roll back release*
   shows *Current* r5 and *Restore* r3. **Variables changed since then** names `KS042_COLOR` and
   nothing else. The text says that the site keeps the variables it is using now. Choose
   **Confirm rollback**. v0.4.1 refused this.

```bash
note rollback
app_is "$app" 6 release=1 extra=yes color=green "long=$long"
test "$(count ticks)" -ge 1
survivors rolled-back
reloads rolled-back
```

Expect release 1 as revision 6 with the **new** color, the new column and the rows: the code went back, while the
variables and the data stayed. Still 2 reloads.

Then the owner signs out and checks that the protected content clears. Stop the
dashboard tunnel with Ctrl-C. Keep the registry tunnel.

### 19. Host → Mac → host · Reviewer and owner return to final v0.4.1

```bash
test -z "$(fresh)"
keelstead api disable
closed
caddy_ref
survivors after-variables
reloads after-variables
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
registry_ok
swap returned base
app_is "$app" 6 release=1 extra=yes color=green "long=$long"
keelstead site restart "$app"
app_is "$app" 7 release=1 extra=yes color=green "long=$long"
survivors restarted
keelstead recovery status
test -z "$(fresh)"
```

Expect final v0.4.1 with the site that v0.4.2 changed. It answers as before, and v0.4.1 can restart it with the
16 KiB value, which is longer than it would accept itself. The network setting stays and v0.4.1 does not
complain about it. History and all original sites are unchanged. `keelstead site restart` is a direct
command and creates no job. Expect 3 reloads.

If `swap` stops because the agent does not start, or `offline` finds a journal, follow
[an unfinished write](#stop-and-recovery-rules). Then submit one new full backup on v0.4.1.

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

### 20. Mac owner → host reviewer · Verify the new set, then reinstall rc.1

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
app_is "$app" 7 release=1 extra=yes color=green "long=$long"
note backup
```

The identical submission must return the original successful job and archive,
with no new work.

## B · A wrong value and a change during a deployment

**Part of approval 1.** Gate B covers three variable changes, one deployment and one restart of the same test site.

### 21. Browser and host · A wrong value leaves the site running

```bash
registry_ok
keelstead api enable
caddy_ref
survivors before-failure
reloads before-failure
```

Open the dashboard tunnel and the Firefox profile of block 15. The owner signs in and opens
**Settings** → **Environment variables** → **Edit** on `KS042_COLOR`. **Value** `red`, **Operator password**,
**Save and restart**. The application refuses this value, so its health check fails. Expect *The change was
saved, but the restart failed. The current version is still online with the previous
variables.* `KS042_COLOR` shows *Pending*.

```bash
note env-set=failed
app_is "$app" 7 release=1 color=green "long=$long"
```

Then correct it: **Edit** on `KS042_COLOR`, **Value** `blue`, **Operator password**. Host: `registry_ok`. **Save and restart**.

```bash
note env-set
app_is "$app" 8 release=1 color=blue "long=$long"
```

### 22. Browser and host · Update under steady requests, with a change saved meanwhile

Read all steps first. The deployment takes a little over a minute, and step 4 must happen in that time.

1. **Open preview** on the site. Copy its address into a **private window** of the same Firefox profile. It must
   say *This private preview is closed. Open it again from Keelstead.* Close that window.
2. In the preview tab open `/steady`. *answered* counts up and *failed* stays 0. **Load it now, before the
   deployment.** In the last run it was opened too late.
3. In the dashboard tab **Overview** → **Deploy**. **Release label** `ks042 third`, **Release image**
   `127.0.0.1:5015/ks042/laravel:3`, *Run Laravel database migrations* on, operator password. Host:
   `registry_ok`. Then **Deploy update**.
4. **While it runs**, open **Settings** → **Environment variables** → **Add variable**. **Name** `KS042_NOTE`,
   **Type** `Setting`, **Value** `kept`, **Operator password**. The dialog says that a deployment is running.
   **Save and restart** is disabled. Choose **Save for later**.
5. Both end. The deployment says *Revision r9 is ready in your private preview.* `KS042_NOTE` shows *Pending*,
   and the page says *Restart required*. `/steady` counts *r8 release 1*, then *r9 release 3*, and *failed 0*.

```bash
note update env-set
python3 - "$W" <<'PY'
import json,pathlib,sys
rows=[l.split()[0] for l in (pathlib.Path(sys.argv[1])/"actions").read_text().splitlines()][-2:]
got={j["Operation"]:j for j in (json.load(open("%s/job-%s"%(sys.argv[1],r)))["Job"] for r in rows)}
# Without the final Z these times sort as text.
at=lambda op,what: got[op][what].rstrip("Z")
if not at("update","Started")<at("env-set","Submitted")<at("update","Finished"):
    raise SystemExit("not tested: the change was not saved during the deployment")
if at("env-set","Started")<at("update","Finished"): raise SystemExit("STOP: the change did not wait")
print("the change waited for the deployment")
PY
app_is "$app" 9 release=3 color=blue note=none "long=$long"
shut "$app" /
```

The check needs both: the change was saved while the deployment ran, and it began after the deployment had ended.
*not tested* means that it was saved too early or too late. That is no defect, but the gate did not test the wait. Record
it and tell the owner. *STOP: the change did not wait* is a defect.

### 23. Browser and host · Restart with the saved change

The owner leaves `/steady` open. Host: `registry_ok`. Then **Restart now** beside *Restart required*. That line disappears, and the
page says *Restarted. Revision r10 is ready in your private preview.* Wait 20 seconds and read out all lines of `/steady`.

```bash
note restart
app_is "$app" 10 release=3 color=blue note=kept "long=$long"
survivors overlap
reloads overlap
```

Expect *failed 0* for the whole time, with r8, r9 and r10, and 4 reloads: one more for management on. A browser reuses its connection,
so this does not test new connections.

The owner signs out. Within 60 seconds *failed* counts up, and after a reload the tab says *This private preview is closed. Open it
again from Keelstead.* These failures are the expected result. Stop the dashboard tunnel.

```bash
keelstead api disable
closed
caddy_ref
survivors after-overlap
idle running
test -z "$(fresh)"
```

**This is the last point with a simple return.** The owner decides here whether to go on to C.

## C · Upgrade the inventory to 30

**Owner approval 2, asked for separately.** Before asking, the reviewer reports
that A and B passed and says this in plain words: after this gate the server
cannot simply go back to v0.4.1. Going back needs an offline restore of the
`schema30` set, which loses all later work. The upgrade only adds four empty
tables. Approval 1 does not include it.
The approval covers the fresh protected set, the owner's own typed confirmation
and the checks after it.

### 24. Host → Mac → host · Reviewer protects, owner verifies the fresh set

The backup is made by v0.4.2-rc.1 and must be less than 24 hours old when the
upgrade starts. Nothing may change the inventory after it. The sites keep
running. `swap` starts the services again with the same programs.

After `protect`, the upgrade command runs once **without a terminal**. It
checks this backup against the inventory and then stops, because only a person
at a terminal can confirm. The block requires exactly
54 covered retired sites, the number after the last run, and *inventory upgrade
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
if version not in (29,30): raise SystemExit("unexpected inventory %s"%version)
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
installed rc
caddy_ref
survivors before-upgrade
freeze
protect schema30 rc
covered=$(grep -c . "$W/schema30/coverage.new")
echo "$covered covered retired sites"
test "$covered" = 54
out=$(setsid --wait keelstead inventory upgrade --to=30 --backup="$(cat "$W/schema30/id")" 2>&1 </dev/null) || true
printf '%s\n' "$out"
grep -Fx 'inventory upgrade requires an interactive terminal' <<<"$out"
test "$(inventory_version)" = 29
sha256sum -c "$W/schema30/live.sha256"
```

```bash
fetch_set schema30
```

```bash
verify_set schema30
```

```bash
swap schema30 rc
preview before
tables >"$W/tables.before"
docker ps -a --no-trunc --format '{{.ID}} {{.Names}} {{.State}}' | sort >"$W/containers.before"
reloads before-upgrade
printf '\nkeelstead inventory upgrade --to=30 --backup=%s\n' "$(cat "$W/schema30/id")"
```

`preview` only reads. It shows what permanent removal of an earlier retired site
would mean. The same answer must come back after the upgrade. Expect 5 reloads:
the private address in block 15, and management on and off twice.

### 25. Owner's own terminal · The one-way upgrade

The owner opens a separate terminal and runs the exact printed command there.

```bash
ssh -t "root@$H"
```

The question must name this server, the backup ID of `schema30`, its time and
*from schema 29 to 30*. Compare them with block 24, then type `yes`. Any
other answer cancels and leaves 29. Expect
*Inventory upgraded from schema 29 to 30.* Close that terminal.

If the terminal is lost during the command, do not run it again yet. The
inventory is complete at 29 or complete at 30. The reviewer first reads which
one it is. `witness` still expects 29 at this point, so it gets the version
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

- **30:** the upgrade is done. Go on with block 26.
- **29:** nothing changed. The owner may run the same printed command again.
- **STOP, journal left:** preserve the files. Follow
  [Recover an interrupted SQLite write](CLI.md#recover-an-interrupted-sqlite-write)
  with the owner, then run this block again.
- **Any other stop:** do not go on. See the
  [upgrade guide](UPGRADE-v0.4.2.md) and the
  [stop rules](#stop-and-recovery-rules).

### 26. Host · Reviewer proves that nothing else changed

```bash
schema=$(inventory_version)
test "$schema" = 30
witness paused >"$W/upgraded.state"
tables >"$W/tables.after"
python3 - "$W/tables.before" "$W/tables.after" <<'PY'
import sys
a,b=({k:(int(n),h) for k,n,h in map(str.split,open(p))} for p in sys.argv[1:])
new=set(b)-set(a)
changed={k for k in a if b.get(k)!=a[k]}
print("new tables",sorted(new),"changed",sorted(changed))
if new!={"further_databases","database_names","database_accounts","visible_settings"} or any(b[k][0] for k in new): raise SystemExit("new tables")
if changed!={"purge_audit"} or b["purge_audit"][0]!=a["purge_audit"][0]+1: raise SystemExit("changed rows")
PY
docker ps -a --no-trunc --format '{{.ID}} {{.Names}} {{.State}}' | sort | cmp "$W/containers.before" -
preview after
sed 's/inventory schema 29$/inventory schema 30/' "$W/before.preview" | cmp - "$W/after.preview"
survivors after-upgrade
app_is "$app" 10 release=3 color=blue note=kept "long=$long"
reloads after-upgrade
health
capture upgraded
resume
```

Expect four new empty tables, one more row in the removal audit for the
upgrade itself, the same containers, the same Caddy file, the same preview and
still 5 reloads.
`upgraded` is the first backup on 30. It stays on the host.

## D · A second database and a desktop connection

**Owner approval 3** covers gates D to G. **MySQL stays installed on the server afterwards**, and Keelstead has no
command that removes it. Say so when asking. Gate D covers one more PostgreSQL database for the test site, one restart, one read-only
user and a connection from the owner's Mac through SSH. Nothing opens a port on the server.

### 27. Browser and host · Owner adds a second database

```bash
registry_ok
idle running
keelstead api enable
caddy_ref
survivors before-database
keelstead database list
```

Open the dashboard tunnel and the Firefox profile. The owner signs in.

1. **Settings** → **Environment variables** → **Edit** on `KS042_NOTE`. **Type** `Setting`, **Value** `seen`, **Operator password**.
   **Save for later**. Since the upgrade the row shows the value *seen*, and it is *Pending*.
2. **Database** tab → **New database**. **Database name** `ks042_reports`, **Engine** *PostgreSQL 16*. **Owner** fills itself in with
   `ks042_reports_owner`. **Create database**. The dialog says *Database created* and lists variables that start with
   `KS042_REPORTS_`. **Done**. The row says *Restart required*.

```bash
note env-set database-create
app_is "$app" 10 release=3 note=kept second=none
```

3. Host: `registry_ok`. **Settings** → **Restart now**. It ends with *Restarted. Revision r11 is ready in your private preview.* One restart
   brings both changes.

```bash
note restart
app_is "$app" 11 release=3 database=pgsql color=blue note=seen 'second=ks042_reports as ks042_reports_app'
keelstead database list
survivors second-database
reloads second-database
```

The application itself opened the new database with its own login. The first database keeps the generated `ks_…` name it
had before the upgrade. Expect 6 reloads.

### 28. Browser and host · Owner adds a read-only user

In the **Database** tab, **Database users** → **Add user**. **Database**: the main one, **not** `ks042_reports`. **Username**
`ks042_reader`, **Permission** *Read only*, **Operator password**. **Add user**. The password shows once. The owner
saves it in a private place now, then chooses **Done**. Block 29 opens another dialog, and this one cannot stay open beside it.
The reviewer never sees the password. If it is lost, stop. Do not make a second user.

```bash
note database-user-add
main=$(keelstead database list | awk -v s="$app" '$1==s && $2!="ks042_reports"{print $2,$3}')
echo "$main"
keelstead database users "$app" "${main% *}"
if grep -l ks042_reader "$W"/job-*; then exit 1; fi
```

Expect three logins, with `ks042_reader` as *read*. The recorded jobs hold neither the name nor the password.

### 29. Owner's Mac · A connection from the desktop

The owner needs `psql` on the Mac, for example from Postgres.app. Any other database program can be used in addition.

1. On the main database choose **Connect** → **Your computer**. The dialog shows a command that starts with
   `ssh -N -L 127.0.0.1:15432:`. Run it in a new terminal with the approved SSH destination in place of the sample
   login. It stays open and prints nothing.
2. In the owner shell define this check. Type the database name that the dialog shows after **Database**, then the password.
   It appears nowhere.

```bash
reader_check() (
  local db out
  read -r -p 'Database name: ' db </dev/tty
  read -rs -p 'Password of ks042_reader: ' PGPASSWORD </dev/tty
  echo
  export PGPASSWORD
  ask_db() { psql -X -w -At "host=127.0.0.1 port=15432 user=ks042_reader dbname=$1 connect_timeout=10" -c "$2" 2>&1; }
  out=$(ask_db "$db" 'select count(*) from ticks')
  [[ "$out" =~ ^[1-9][0-9]*$ ]] || { echo 'STOP: cannot read'; exit 1; }
  echo "reads $out rows"
  if out=$(ask_db "$db" "insert into ticks (kind) values ('intruder')"); then echo 'STOP: could write'; exit 1; fi
  grep -F 'permission denied for table ticks' <<<"$out"
  if out=$(ask_db ks042_reports 'select 1'); then echo 'STOP: opened another database'; exit 1; fi
  grep -E 'rejects connection|no pg_hba.conf entry|permission denied for database' <<<"$out"
  echo 'PASSED: reads one database and changes nothing'
)
command -v psql
reader_check
```

3. Stop the SSH command with Ctrl-C and close the **Connect** dialog. Delete the saved password after the run.

```bash
app_is "$app" 11 color=blue
listeners=$(ss -H -ltn 'sport = :5432 or sport = :15432')
test -z "$(awk '$4!~/^(127\.0\.0\.1|\[::1\]):5432$/' <<<"$listeners")"
idle running
test -z "$(fresh)"
```

PostgreSQL still listens on this server only.

## E · MySQL

**Part of approval 3.** Gate E covers the installation of MySQL 8.0 from Ubuntu's packages, which stays on the server, and one
private Laravel site with a MySQL database, one queue worker and one update.

### 30. Host and owner's terminal · Install MySQL once

```bash
free -m
test "$(free -m | awk '/^Mem:/{print $7}')" -ge 1200
df -h /var/lib
keelstead database install mysql --dry-run
units() { for u in docker caddy postgresql@16-main keelstead-agent; do systemctl show "$u" -p Id -p MainPID; done; }
units >"$W/units.before"
```

`--dry-run` changes nothing. It names the memory, the missing network port and every file it would write. Stop if it reports
another MySQL or MariaDB. The owner opens a separate terminal with `ssh -t "root@$H"`, runs this and answers `y`:

```bash
keelstead database install mysql
```

It ends with *MySQL 8.0 is ready.* Close that terminal. If it stops halfway, run the same command again after the owner's yes.

```bash
touch "$W/mysql"
services
units | cmp "$W/units.before" -
test -z "$(ss -H -ltn 'sport = :3306 or sport = :33060')"
test -S /var/run/mysqld/mysqld.sock
health
survivors mysql
free -m
idle running
```

Docker, Caddy, PostgreSQL and the agent keep their process numbers, so nothing restarted. MySQL has no network port.

### 31. Browser and host · Owner creates a Laravel site with MySQL and a queue worker

1. **Add site** → **PHP**. **Build preset** *Laravel*. Then **Docker image** and **Release image** `127.0.0.1:5015/ks042/laravel:1`.
2. **Only me for now**. Record the *Temporary address*.
3. *Database engine*: **MySQL 8.0**. *Create a private MySQL database* and *Run database migrations* stay on.
4. **Advanced settings**: **Database name** `ks042_shop`. **Queue workers** `1`. Turn **on** *Run the Laravel scheduler*.
   Turn **off** *Back up daily at 02:00 UTC*.
5. **Stop before the button.** The owner reads the engine, the database name, the worker number and the two switches aloud, and the
   reviewer confirms each one.
6. Host: `registry_ok`. Then **Create private preview**.

```bash
note setup
shop=$(made)
remember "$shop"
app_is "$shop" 1 release=1 database=mysql extra=no
shut "$shop" /
keelstead database list
keelstead database list | awk -v s="$shop" '$1==s && $3=="ks042_shop"{n++} END{exit n!=1}'
keelstead site scheduler "$shop" --status | tee "$W/scheduler"
grep -Eq 'enabled=true' "$W/scheduler"
keelstead site worker "$shop" --list
timers | cmp "$W/expected.timers" -
caddy_ref
survivors shop
reloads shop
```

Expect 7 reloads. Wait two minutes. The scheduler then has put a job into the queue every minute, and the worker has done it:

```bash
app_is "$shop" 1 release=1 database=mysql
test "$(count ticks)" -ge 1
test "$(count worked)" -ge 1
```

### 32. Browser and host · Owner updates it with a migration

**Open preview** on the new site and open `/steady` there **before** the next step. Then **Overview** → **Deploy**: **Release label**
`ks042 shop second`, **Release image** `127.0.0.1:5015/ks042/laravel:2`, *Run Laravel database migrations* on, operator
password. Host: `registry_ok`. **Deploy update**. It ends with *Revision r2 is ready in your private preview.*

```bash
note update
app_is "$shop" 2 release=2 database=mysql extra=yes
worked=$(count worked)
sleep 130
app_is "$shop" 2 release=2
test "$(count worked)" -gt "$worked"
app_is "$app" 11 release=3 color=blue
survivors shop-updated
reloads shop-updated
```

Expect *failed 0* on `/steady`, a worker that goes on with the new release, and still 7 reloads. MySQL cannot undo a table change that fails
halfway. The update therefore made and checked a backup first.

## F · A staging copy that refuses the production password

**Part of approval 3.** Gate F covers one private staging copy of the PostgreSQL site. It gets an empty database of its own for each of the two. No
application runs in the copy.

### 33. Browser and host · Owner creates the copy

1. On the PostgreSQL site open **Staging** → **Clone to staging**. **Staging domain** `copy-ks042.keelstead.test`. **Review**, then
   **Prepare staging**. **Done**.
2. *Staging database* stays **Start empty**. **Create private copy**, check the names and confirm with **Create private copy**. **Done**.

```bash
note stage-prepare stage-create
copy=copy-ks042.keelstead.test
remember "$copy"
keelstead database list
app_is "$app" 11 release=3 color=blue note=seen
survivors copy
reloads copy
```

### 34. Host · Reviewer tries the production password on the copy

The script reads the two database logins of the running production site from its container, as root, and prints no password. First it proves
that each login works on production. Then the copy's database must refuse it, and refuse the production password for its own login.

```bash
python3 - "$app" "$copy" "$(siteid "$app")" <<'PY'
import json,os,subprocess,sys
site,copy,key=sys.argv[1:]
def run(*a,**k): return subprocess.run(a,capture_output=True,text=True,**k)
def rows(*a): return [l.split() for l in run('keelstead','database',*a,check=True).stdout.splitlines()[1:]]
ids=run('docker','ps','-q','--filter','label=dev.keelstead.site='+key,check=True).stdout.split()
if not ids: raise SystemExit('no container')
env=dict(v.split('=',1) for v in json.loads(run('docker','inspect',ids[0],check=True).stdout)[0]['Config']['Env'])
def login(prefix,user,db):
    r=run('psql','-X','-w','-At','-h',env[prefix+'DB_HOST'],'-U',user,'-d',db,'-c','select 1',
          env={'PATH':os.environ['PATH'],'PGPASSWORD':env[prefix+'DB_PASSWORD'],'PGCONNECT_TIMEOUT':'10'})
    return r.returncode==0 and r.stdout.strip()=='1', r.stderr
closed=('rejects connection','no pg_hba.conf entry','permission denied for database')
mine={r[1]:r[2] for r in rows('list') if r[0]==site}
theirs={r[1]:r[2] for r in rows('list') if r[0]==copy}
if len(mine)!=2 or set(mine)!=set(theirs) or set(mine.values())&set(theirs.values()):
    raise SystemExit('STOP: the databases are not separate')
for name,real in theirs.items():
    prefix='KS042_REPORTS_' if name=='ks042_reports' else ''
    user=env[prefix+'DB_USERNAME']
    [own]=[u[0] for u in rows('users',copy,name) if u[1]=='application']
    if env[prefix+'DB_DATABASE']!=mine[name] or own==user: raise SystemExit('STOP: unexpected names')
    if not login(prefix,user,mine[name])[0]:
        raise SystemExit('STOP: the login does not work on production, so the test proves nothing')
    print('works on production:',user)
    for who,why in ((user,closed),(own,('password authentication failed',))):
        ok,said=login(prefix,who,real)
        words=[w for w in why if w in said]
        if ok or not words: raise SystemExit('STOP: unexpected answer for '+who+' on '+real)
        print('refused on the copy:',who,'-',words[0])
print('PASSED: the copy refuses the production passwords')
PY
```

## G · Verified backup and close

**Part of approval 3.** Gate G covers one full backup with all test sites, the
retirement of the staging copy and the two test sites, management off and the final checks. No purge and no
cleanup. MySQL and the network setting stay.

### 35. Host → Mac owner · A full backup with both engines

The owner checks Activity for the recorded actions, signs out and checks that the
protected content clears. Stop the dashboard tunnel. Keep the registry and
all three monitors running.

```bash
keelstead api disable
closed
caddy_ref
survivors before-close
idle running
app_is "$app" 11 release=3 color=blue note=seen "long=$long"
app_is "$shop" 2 release=2 database=mysql
capture active
```

```bash
fetch_set active
```

```bash
verify_set active
```

This set holds four PostgreSQL databases of test sites, two of them for the copy, and one MySQL database, with the saved values, the worker and the schedulers. The owner's
check proves that the encrypted archive opens and
matches its manifest. A restore is proven in the lab only.

### 36. Owner and host · Retire only the copy and the two test sites

The owner approves the exact printed list. It must contain `copy-ks042.keelstead.test` and
the two recorded `site-….localhost` addresses, and nothing else. The copy comes first, because a site with a staging copy cannot be retired.

```bash
sort "$W/targets" >"$W/retire.list"
awk -v a="$app" -v b="$shop" -v c="$copy" '$1!=a && $1!=b && $1!=c{bad=1} END{exit bad || NR!=3}' "$W/retire.list"
test "$(awk 'NR==1{print $1}' "$W/retire.list")" = "$copy"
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
  registry_ok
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

`registry_ok` runs before each site, as block 13
requires. If it fails, that site and the ones after it stay as they are. Follow
[tunnel loss](#tunnel-loss), then run only this second block again. It checks a
site that is already retired and goes on with the rest.

Expect 8 reloads: only management off is new. Without management the private addresses are already gone, so retiring them changes nothing in Caddy.
Files, databases, history and backups of the retired sites stay on the host. Keelstead keeps no recovery proof for a retired site with a
database, so the final set lists these three as *incomplete*. The 54 earlier ones stay as they are.

### 37. Mac and host · Close the registry and the ledger

Ctrl-C the registry forward of block 13. Then stop the
registry on the Mac with Ctrl-C and check the retained files.

```bash
if lsof -nP -iTCP:5015 -sTCP:LISTEN; then exit 1; fi
(cd "$HOME/ks042-registry"; shasum -a 256 -c SHA256SUMS; cat pins)
```

```bash
free_ports 5015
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
# ledger_is LINE...: the recorded result must be exactly these lines
ledger_is() {
  printf '%s\n' "$@" | cmp - "$W/ledger.txt" || { echo 'STOP: other jobs'; return 1; }
  echo 'PASSED: ledger'
}
ledger | tee "$W/ledger.txt"
```

```bash
ledger_is 'backup succeeded 1' 'database-create succeeded 1' 'database-user-add succeeded 1' 'env-set failed 1' \
  'env-set succeeded 6' 'restart succeeded 2' 'rollback succeeded 1' 'setup succeeded 2' \
  'stage-create succeeded 1' 'stage-prepare succeeded 1' 'update succeeded 3' 'actions 20'
```

Refused or cancelled dialogs and command line
changes create no job.

### 38. Host reviewer → Mac owner · Final checks and verified backup

```bash
services
closed
quiet
installed rc
cp "$W/initial.caddy" "$W/caddy.ref"
survivors final-state
keelstead recovery status
health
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

Expect v0.4.2-rc.1 and dashboard `cd51866d…`, inventory 30, queue 6,
20 new requests, no replay or lost jobs, clean doctor, dispatch running,
management off, 9443 closed, MySQL running, only the one disabled test timer and all original
sites, routes, containers and the Caddy file as in block 5.
The final set contains a full backup and receipt only.

### 39. Mac · Reviewer closes monitoring and reports

Wait 15 seconds after the final owner verification. Then stop all three monitors with
Ctrl-C and confirm that none remains on the host. `reloads all` in the host shell
lists every reload since block 1. In the primary Mac shell run
both blocks and review both the raw logs and the summary.

```bash
scp "root@$H:/root/ks042/"{edge.log,local.log,all.caddy-log} "$M/"
(cd "$M"; shasum -a 256 public.log edge.log local.log all.caddy-log)
```

Paste the report only after the first block has ended. While a command runs, a Mac
terminal keeps about 1,000 typed characters and drops the rest.

```bash
python3 - "$M" <<'PY'
import datetime,pathlib,sys
M=pathlib.Path(sys.argv[1])
def utc(t): return datetime.datetime.fromtimestamp(t,datetime.timezone.utc).isoformat()
reloads=[datetime.datetime.fromisoformat(line.split()[0]).timestamp()
         for line in (M/"all.caddy-log").read_text().splitlines() if "systemd[1]: Reloaded " in line]
swap=(M/"pre/manifest").stat().st_mtime
end=(M/"final/manifest").stat().st_mtime
stop=[]; near=0
print(len(reloads),"Caddy reloads",*map(utc,reloads))
for name in ("public.log","edge.log","local.log"):
    data=[line.split() for line in (M/name).read_text().splitlines()]
    times=[int(t) for t,_ in data]
    gaps=[b-a for a,b in zip(times,times[1:])]
    bad=[(int(t),code) for t,code in data if code!="200/2"]
    print(name,utc(times[0]),utc(times[-1]),len(data),"checks",len(bad),"failures",max(gaps),"s max gap")
    for t,code in bad:
        # A check starts at t and lasts four seconds at most. Allow two for the clocks.
        hit=[r for r in reloads if t-2<=r<=t+6]
        near+=bool(hit)
        print("  ",utc(t),code,"AT A RELOAD, F-1" if hit else "no reload near it")
        if not hit: stop.append(name+": failure away from a reload")
    if min(gaps)<=0 or max(gaps)>10: stop.append(name+": gap")
    if times[0]>swap: stop.append(name+": started after the first owner check")
    if times[-1]<end-10: stop.append(name+": ended before the final verification")
if near: print(near,"failures at a reload. Record each one under F-1. The owner decides.")
if stop: raise SystemExit("investigate: "+"; ".join(sorted(set(stop))))
print("no failure away from a reload")
PY
```

A failure in `public.log` alone, with `200/2` in `edge.log` at the same time, points at the network
between the Mac and the server. It is still a stop. The owner decides. A failure at a
reload is new evidence for F-1, because these monitors use HTTP/2 and the network setting is on. No
failure proves little, because one check every five seconds rarely meets a reload.

Keep all original logs untouched. Record owner decisions and skipped coverage,
handoffs, UTC gate and pause times, job and audit deltas, every reload count,
the counts, failures and gaps of the three logs, site
revisions, all backup IDs, ciphertext hashes and verification locations. List retained
test data, images and recovery sets, MySQL and the network setting. Keep private evidence and
keys under owner control until separate cleanup approval. Report observed
availability only. Sampling cannot exclude a shorter interruption. **F-1 stays open for HTTP/1.1
whatever the result.**

## Closing early

Use this instead of blocks 35 and 36 when the run ends after gate A, B, C, D or E.
**It needs its own owner approval**, for retiring the test sites that exist, the final
full backup and management off. No purge and no cleanup.

| The run ends after | Test sites | Jobs | Reloads |
| --- | --- | ---: | ---: |
| A | the PostgreSQL site | 7 | 3 |
| B, or C | the PostgreSQL site | 12 | 5 |
| D | the PostgreSQL site | 16 | 7 |
| E | both sites | 18 | 8 |

Management goes off first and takes the private addresses with it. Retiring a private site
then changes nothing in Caddy and causes no reload.
Add two reloads for each further pause with management off. If a setup failed or a step stopped halfway,
do not use this section. That needs its own decision.

**1.** If the dashboard is still open, the owner signs out and checks that the protected content
clears. Stop the dashboard tunnel. Keep the registry and all three monitors running. Then on
the host:

```bash
if test -n "$(ss -H -ltn 'sport = :9443')"; then keelstead api disable; fi
closed
test -z "$(fresh)"
idle running
caddy_ref
survivors before-early
awk -v a="$app" -v b="${shop:-}" '$1!=a && $1!=b{exit 1}' "$W/targets"
test "$(wc -l <"$W/targets")" = "$(( ${shop:+1} + 1 ))"
sort "$W/targets" >"$W/retire.list"
while read -r name id; do test "$(siteid "$name")" = "$id"; echo "$name $id"; done <"$W/retire.list"
```

The owner approves the exact printed list.

**2.** Run only the **second** block of [block 36](#36-owner-and-host--retire-only-the-copy-and-the-two-test-sites).
It retires every site of this list. Compare the reloads with the table.

**3.** Close the registry and run the first two blocks of
[block 37](#37-mac-and-host--close-the-registry-and-the-ledger). Instead of its last block run
the one that fits.

After A:

```bash
ledger_is 'backup succeeded 1' 'env-set succeeded 3' 'rollback succeeded 1' 'setup succeeded 1' \
  'update succeeded 1' 'actions 7'
```

After B or C:

```bash
ledger_is 'backup succeeded 1' 'env-set failed 1' 'env-set succeeded 5' 'restart succeeded 1' \
  'rollback succeeded 1' 'setup succeeded 1' 'update succeeded 2' 'actions 12'
```

After D:

```bash
ledger_is 'backup succeeded 1' 'database-create succeeded 1' 'database-user-add succeeded 1' 'env-set failed 1' \
  'env-set succeeded 6' 'restart succeeded 2' 'rollback succeeded 1' 'setup succeeded 1' \
  'update succeeded 2' 'actions 16'
```

After E:

```bash
ledger_is 'backup succeeded 1' 'database-create succeeded 1' 'database-user-add succeeded 1' 'env-set failed 1' \
  'env-set succeeded 6' 'restart succeeded 2' 'rollback succeeded 1' 'setup succeeded 2' \
  'update succeeded 3' 'actions 18'
```

**4.** Run [block 38](#38-host-reviewer--mac-owner--final-checks-and-verified-backup) and
[block 39](#39-mac--reviewer-closes-monitoring-and-reports) as written. Expect the new
requests of the table. After A or B expect inventory **29**, and after A to D no MySQL.

After A or B the server runs v0.4.2-rc.1 on inventory 29 and can still return to v0.4.1 with
a newly protected pair, as in block 19. Record which gates did not run. **A later run cannot use this
baseline as it is.** Blocks 1 to 8 expect v0.4.1-rc.1, its programs and its last evidence, and folders `/root/ks042` and
`~/ks042-live` that do not exist yet. Write a revised baseline for the state that this run left, with new
folder names, and have it reviewed first. Never delete or reuse the evidence of this run.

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
  (`pre old`, `baseline base`, `returned rc`, `reinstall base` or
  `schema30 rc`).
  Recheck every witness before resuming. Never start mixed versions.
- **An unfinished write.** `witness` says *sidecar present*, or the agent does not start, when an agent was stopped while it was
  saving. Look with `ls /var/lib/keelstead/*.db-journal`. Never delete that file. With the owner's yes, keep
  `keelstead-password.socket` and `keelstead-agent.service` stopped and run `keelstead inventory recover`, as in
  [Recover an interrupted SQLite write](CLI.md#recover-an-interrupted-sqlite-write). The protected files have changed then, so take a new
  protected set before any swap.
- **Before block 25** a return to v0.4.1 needs a newly drained, protected
  current pair as in block 19. Do not rewind to an earlier queue.
- **After block 25 never install v0.4.1.** It cannot open inventory 30. Prefer
  forward repair. Going back means an offline restore of `schema30` with its
  control set, which loses all later jobs, audit and data. That needs a
  separate owner-approved recovery plan. Never edit schema versions or repair
  rows by hand. **Never install v0.3.14** at any point.
- If a setup stops, the site stays private and says what failed. Record the job and
  its result. **Continue** on the site is a new action and needs the owner's yes.
- If an update or restart fails, the running release stays. Record it. Do not
  retry with other values to get past it. Block 21 is the only expected failure.
- If the MySQL installation stops, sites and PostgreSQL are not affected. Record its last lines. The same command continues it, after
  the owner's yes. Never remove its files or packages by hand.
- If the staging copy stops halfway, the PostgreSQL site keeps running. Record the job. Production cannot be retired while the
  copy exists.
- If a check fails at the time of a reload on one of the hello sites, record it for F-1 and tell the owner.
  Go on only after their decision. Do not add reloads to look for it again.

### A lost host shell

A failed check closes the host shell. That is a stop. The running sites and
jobs continue. After the owner agrees to go on, open a new host shell as in
the introduction and reload the saved helpers. The file holds functions, paths, names and IDs only.
Then repeat only read-only checks before choosing the next block. If the
shell was lost inside a swap, use the swap rule above instead.

If `note` closed the shell, look at the jobs in Activity and at `fresh` first. Go on only when
`fresh` shows exactly the expected jobs and they have ended with the expected results.
Then run that `note` line again, followed only by the lines **after** it in the same block.
**Never repeat the lines before it.** In block 20 they would install rc.1 again after the
services have resumed. Never add a line to `actions` by hand.

```bash
set -euo pipefail
umask 077
export LC_ALL=C TZ=UTC
test "$(stat -c '%u:%a' /root/ks042/shell.sh)" = 0:600
. /root/ks042/shell.sh
PROMPT_COMMAND=save_shell
for f in witness health installed survivors capture protect swap resume registry_ok note app_is preview retire ledger; do
  if declare -F "$f" >/dev/null; then echo "$f: ready"; else echo "$f: not defined yet"; fi
done
if systemctl is-active --quiet keelstead-agent.service; then
  keelstead agent status
else
  echo 'The agent is stopped. That is right only between protect and swap.'
fi
```

A helper exists only after its block has run, so *not defined yet* is normal before that:

| After block | New helpers |
| --- | --- |
| 1 and 2 | `room`, `services`, `closed`, `timers`, `idle`, `health`, `witness` |
| 5 | `payload`, `installed`, `caddy_ref`, `survivors` |
| 6 | `quiet`, `freeze`, `capture`, `offline`, `protect` |
| 8 | `swap`, `resume` |
| 13 | `free_ports`, `registry_ok` |
| 14 | `note`, `fresh`, `remember`, `made`, `app_is`, `count`, `shut`, `reloads` |
| 24 | `inventory_version`, `tables`, `preview` |
| 36 and 37 | `retire`, `ledger` |

If `shell.sh` does not exist, the shell was lost before block 4. Nothing was changed then. Start again with block 1.

### A lost Mac shell

In a new `/bin/bash` at the repo root with `H` set, restore the Mac helpers. They are read
from this file. The package files must still match. Before block 9 only `old` and `base` exist, so leave out `rc`. In the owner shell set `M` and
use only the line with `mac.sh`.

```bash
set -euo pipefail
umask 077
export PYTHONDONTWRITEBYTECODE=1
: "${H:?set the approved SSH destination privately}"
M="$HOME/ks042-live"
test ! -L "$M"
test "$(stat -f '%u:%Lp' "$M")" = "$(id -u):700"
test -z "$(git status --porcelain)"
awk '/^(package|fetch_set|verify_set)\(\) [{(]$/{on=1} on{print} /^[)}]$/{on=0}' \
  docs/REHEARSAL-v0.4.2.md >"$M/mac.sh"
. "$M/mac.sh"
declare -F package fetch_set verify_set
for key in old base rc; do
  echo "$(awk -v k="$key" '$1==k{print $4}' "$M/packages")  $M/$key.tgz" | shasum -a 256 -c -
done
"$M/keelstead-mac" version
```

If a monitor was lost, stop. Tell the owner. A new monitor needs a new log name, a
note of the unwatched time and a changed block 39.

### A lost dashboard tunnel

The dashboard shows a connection error. Host jobs continue. Do not repeat a
click. Restart the same tunnel from block 15 and sign in again if asked. Open the preview
again with **Open preview**. Find the last action
in Activity and with `fresh` on the host before doing anything else. If the
dialog is still open and offers **Retry same request**, use only that.

### Tunnel loss

Existing containers keep running if the registry tunnel drops. Stop
the gate. Record UTC, the last known good checks, job IDs and
listener state. Do not classify a transport failure as a product failure without
evidence. Do not restart containers or resubmit. If the
registry itself stopped, restart it in a foreground Mac shell from the
**same** immutable files after checking the recorded hashes and pins.

```bash
cd "$HOME/ks042-registry"
shasum -a 256 -c SHA256SUMS
cat pins
python3 -I -B serve.py
```

On the host require `free_ports 5015` before opening the tunnel of block 13 again, then
`registry_ok`. Stop on any refusal, unfamiliar listener or changed range. If
state is uncertain, preserve it for review. Never reuse a different digest,
publish the registry, or rely on a cached local image for recovery.

### Image dependencies and separate cleanup decision

- `pre` and `baseline` contain no site that needs a test image. `final` follows retirement.
- `returned`, the queued backup, `reinstall`, `schema30`, `upgraded`, `active` and the backups that the updates
  made need the `ks042/laravel` images. Record their IDs with the pins. Backups do not contain image layers.
- Every archive from block 26 on needs v0.4.2 or later to restore. `active` also needs MySQL on the other server.
- Keep the image archives, the registry directory, pins, checksums and
  evidence on the Mac. Keep the retired sites' files and databases, every recovery set and the
  images on the VPS. No prune, purge or evidence deletion. Present the owner
  with IDs, coverage, dependencies and space before any separate cleanup
  decision.

## Lab check of this guide

The Bash blocks above ran on 26 December 2026 from this file, in order, against lab packages
of v0.4.2-rc.1. A disposable offline ARM64 guest stood in for the server and a private folder
for the Mac. A browser made the owner's clicks. Each guest started on v0.4.1-rc.1 with
inventory 29, 54 covered retired sites, one disabled test timer and Caddy 2.11.9.

**Changed for the lab only:** ARM64 packages and hashes, revision 1 for the two existing sites, a PHP
image with PHP's own web server instead of FrankenPHP, and the registry, which ran inside the
guest. There was no SSH: the Mac's own `scp` and `sftp` talked to a small SFTP server, and the
public monitor and the desktop connection of block 29 went through the container program. The checks
that the commit is on GitHub were left out.

**Result.** Two rehearsals, each on its own fresh guest:

| Ended | Jobs | Reloads | Failed checks of the three monitors |
| --- | ---: | ---: | ---: |
| After gate G, all 39 steps | 20 | 8 | 0 of 447 |
| After gate B, with [closing early](#closing-early), on inventory 29 | 12 | 5 | 0 of 235 |

- In the full run the lab stopped once, at block 37, because its script had the wrong process number for
  its own registry. It then went on from that point. No block changed.
- An earlier pass, gate by gate, corrected this guide: labels of **Add site**, the message after **Restart now**,
  older *Setting* values that stay hidden until they are saved again, how PostgreSQL refuses a user on another
  database, and a check of both databases of the staging copy.
- At the overlap of block 22 `/steady` lost none of 152 requests, and none of 283 during the MySQL update of
  block 32. The change waited for the deployment.
- The second rehearsal also ran both blocks for a lost shell.
- The first try of the second rehearsal was given up after gate B: the lab copy had no guide file for the block of a
  lost Mac shell. The table shows the repeat on a fresh guest.
- Closing early after A, D and E was not run.

**A fault of the dashboard, found and corrected.** Once a new site's page stayed empty after **Create
private preview**. The site was there and healthy. The browser had lost one read, and the
page never read again. In the second rehearsal the browser
again lost a read just after that step, and the corrected page recovered. The dashboard now reads again for up to four seconds. If that fails too, the
page says *Could not load this site* and has **Try again**. The full run used the package
before this correction, the second rehearsal the one after it. A separate browser test dropped requests on purpose: one lost read, one
503 answer, and six seconds without answers followed by **Try again**. The site appeared each time.

**Corrected after a review.** A site opened from **Sites** showed *No databases yet* when its details could not be read. Its
page now waits for the details, or says *Could not load this site*. Block 22 now also requires that the change was
saved while the deployment ran. The new check passed on the recorded jobs of both rehearsals and refused five false
ones. The two rehearsals were not repeated for this.

**Failed requests seen by the lab browser.** `/steady` lost one request during **Restart now**
in the full run. In a closer test with 14 restarts all 6 failures were Chromium's own
`ERR_NETWORK_CHANGED`: that browser shares the server's network and notices Docker changing
containers. In the same seconds 2,791 `curl` requests with the same access all got status 200. The
owner's browser runs on another machine, so *failed 0* remains the requirement.

**Repeated with the real package.** All 39 steps ran again with the ARM64 package of
[v0.4.2-rc.1](milestones/v0.4.2.md#rc1-lab-evidence): 8 reloads and 0 of 439 checks failed. `/steady` lost one request during each
of the two updates. A closer test with six updates showed the same cause as above, `ERR_NETWORK_CHANGED`, while
a separate client got all 857 answers.

**Bad results are caught.** `note` and `ledger_is` met 21 good and bad cases, such as a missing or extra
job, a job still running, a failure where a success is expected, and the reverse. Each bad one
stopped the next command.

**First tried live:** SSH and its tunnels, `sftp` at its limited speed, the owner's typed
`yes`, Firefox with the profile, a desktop database tool through SSH, and FrankenPHP with these images
on the real server.
