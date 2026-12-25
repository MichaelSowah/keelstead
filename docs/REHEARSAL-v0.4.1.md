# v0.4.1 VPS rehearsal

**Completed on v0.4.1-rc.1 · source `1edab8aa06319628da8db5eecd4d3c3e2635b4e4` ·
[results](milestones/v0.4.1.md#vps-rehearsal-passed--25-december-2026).**
The steps below are unchanged. Read the [corrections for the next guide](milestones/v0.4.1.md#found-during-the-rehearsal)
before reusing them. They need new live permission. Follow the
[proposed live gates](milestones/v0.4.1-plan.md#proposed-live-gates) and read the
[stop rules](#stop-and-recovery-rules) before starting. The
[lab check](#lab-check-of-this-guide) lists what was tried locally and what was not.

The reviewer is the sole executor on the host. The owner approves each gate
separately, including reads, enters every password and typed confirmation,
changes DNS and verifies each off-host set. No other session uses the host. No
push here. Keep the reviewed checkout fixed. Record UTC and IDs privately throughout.

| Gate | Steps | Exit check |
| --- | --- | --- |
| A · Baseline | 1–8 | Confirm the actual baseline, monitor both sites, protect `pre`, install tagged v0.3.14 paused |
| B · Install and return | 9–17 | Install rc.1 on inventory 28, restart one test site with one click, return to v0.3.14, check history, reinstall. **Last point with a simple return** |
| C · Upgrade to 29 | 18–20 | Protect `schema29`, then the owner upgrades the inventory. **One way, approved on its own** |
| D · Private Laravel | 21–26 | Create a private Laravel site with its database, open it, update it with a migration, restart it under steady requests, roll it back |
| E · Put online | 27–30 | One failed Put online that leaves the site private, then a real public HTTPS certificate on the owner's test domain |
| F · Close | 31–35 | Verified backup, retire the two test sites, management off, monitor totals |

**Owner decisions before starting.** Plan about four hours, mostly waiting
for copies. A break is possible after A, after B, before C, after D and before F.

1. The approval for C is separate and is asked for again right before it.
   Stopping after B leaves a working server on inventory 28. To end the run there,
   or later without the public site, use [closing early](#closing-early).
2. Whether the reviewed commits may be pushed to public `dev` before B. The
   dashboard links to its own source, so that commit must be readable.
3. One new domain name for E, with access to its DNS. See
   [block 27](#27-owner-reviewer-and-dns--choose-the-domain) first. The
   certificate puts this name in public certificate logs for good.

**What this run leaves open.** Record each one in the result.

- **F-1.** A Caddy reload can drop a new connection to any site on the server.
  This run counts every reload and compares its time with every failed check. It
  does not look for the cause and does not close F-1.
- Queue workers. The AMD64 PHP image on the Mac has no `pcntl`, so the test site
  runs the scheduler and no worker. Workers passed on native AMD64.
- Daily backup from the form, Laravel 10, plain PHP, restores, off-site transfer,
  kills, damaged data and load are lab cases.
- A second reload that fails after going online is a lab case.
- The run starts and ends with the one disabled test timer of earlier runs.

Only fresh synthetic sites may change. Both hello sites and the replacement
`purge-ks037` are read-only witnesses. Protect all existing live and retired
sites, data and prior evidence. No reboot, clock change, fault injection, load
test, forced removal, queue export or cleanup. The only schema change is block 19.
The failure in E comes from a DNS record that points to a reserved address. Nothing
on the server is broken for it.

Run one block at a time. Disable shell tracing and interactive history expansion
(`set +x; set +H`) before pasting commands. Stop on any failure, unexpected
output, lost shell or missing approval. Use one persistent root Bash on the
host and one `/bin/bash` at the repo root on the Mac. Keep helper definitions
for later steps. Set `H` privately to the approved SSH destination **without**
a username in each Mac shell using SSH. Require a known host key, no automatic
forwards, an encrypted Mac volume, tracing off and uninterrupted power. After
approval A, open the host shell with `ssh -t "root@$H" 'bash --noprofile --norc -i'`.
Use separate foreground terminals for the three monitors, the dashboard
forward, the registry and its reverse forward. Only the owner runs
`verify_set`. In a separate owner shell set `M="$HOME/ks041-live"`,
`set -euo pipefail` and `umask 077` at the same checkout. The owner may
instead run the reviewer's prepared copy of the same function.

The offline control tar contains secrets and stays root-only on the host.
Only its checksum goes off-host alongside encrypted archives and receipts.
A host backup by itself cannot recover the job queue.

## A · Establish final v0.3.14

**Owner approval A** covers baseline reads, monitors, the freeze, protected
copies and the final v0.3.14 install. Review the
[last live record](milestones/v0.3.14.md#vps-rehearsal-passed--23-december-2026) first. The recovery
identity and previously confirmed [key export](INSTALLATION.md#4-download-and-confirm-recovery)
must be available to the owner. Verify the export decrypts privately before
any swap. Leave all previous sets intact.

### 1. Host · Reviewer, read only

Confirm the previous monitors, tunnels and registry have stopped. Inspect
the private output of `pgrep -fl 'bash .*monitor|ssh .*9443|serve.py'` on both
machines (no match is normal). Check the Mac has no listener with
`lsof -nP -iTCP:9443 -iTCP:5015 -sTCP:LISTEN`. A listener on another
address that belongs to a known local program can stay.
Do not kill unknown processes. The last rehearsal is a comparison point only.

```bash
set -euo pipefail
umask 077
export LC_ALL=C TZ=UTC
W=/root/ks041
prev=/root/ks0314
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
run keeps eight server sets. Stop if it fails. Never prune to make room.

Expect the three v0.3.14-rc.4 versions, dashboard `512d4935…`, a healthy agent,
recovery confirmed, one disabled test timer and three active sites. Check public
`hello.keelstead.dev` r6, local `hello.keelstead.test` r10 and the exact
`purge-ks037` replacement hostname, ID, revision and marker. Stop for any
drift or another timer. Do not disable timers by pattern.

**Caddy version.** Private previews are tested with 2.11.9. If this server runs an
older one, gates A–C can go on and D and E cannot. Ubuntu's 2.6.2 refuses the
configuration of a private site. Do not upgrade Caddy inside this run. Tell the
owner before going on.

### 2. Host · Reviewer, read-only state witness

Define once. The witness hashes full rows, including the signed binding and
input fingerprints. It prints only IDs, states, counts and digests. Compare
privately. Running it on the paused host also checks for active sessions.
`schema` is the inventory version that the run expects. It changes in block 20.

```bash
schema=28
witness() {
  python3 - "$1" "$schema" <<'PY'
import hashlib, pathlib, sqlite3, stat, sys
def sha(data):
    return hashlib.sha256(data).hexdigest()
inventory={28:"bb715c9285a7e56b4397d7e8ef985e5f9d02c50ccde6cd3c18ccb2956ec89e0b",
           29:"721247a3c39c1beb212e5205a42591c873888ca7fbfcc48c87f103d2a835f732"}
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
                "purge_completions","purge_audit","purge_coverage","release_folders","migration_folders"]
        if version==29: tables+=["release_details","private_sites","address_changes","planned_changes","planned_stages"]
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

Expect inventory 28, queue 6 and the counts of the last final state. Block 5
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
M="$HOME/ks041-live"
test ! -L "$M"
mkdir -m 700 "$M"
df -h "$M"
rev=1edab8aa06319628da8db5eecd4d3c3e2635b4e4
git diff --exit-code "$rev" HEAD -- ':!docs' ':!README.md' ':!scripts/acceptance'
test -z "$(git status --porcelain)"
test "$(git rev-parse 'v0.3.14^{}')" = d8a9dd77da67a4be3c2f1023cff561040b5dfefd
GOPROXY=off CGO_ENABLED=0 go build -trimpath -o "$M/keelstead-mac" ./cmd/keelstead
"$M/keelstead-mac" version
cat >"$M/packages" <<'LIST'
old v0.3.14-rc.4 70952f1afb33f7654c14485cfbbb20181a35a31f 0cc4fb0cc5260c8aa18bff019743f0bb050d23e9026bb880eaca5eb44c7ba600 512d4935d826ba6e1053806ec7e6f9889acf1633cb3f3c550c3abf8e2c9d66c4
base v0.3.14 d8a9dd77da67a4be3c2f1023cff561040b5dfefd 291c6a28aa583e9d6cb24e1f8016beaefc11a1ed8a618d74d565b5ef96f76140 41532e3775a8ab1ee59d10a94f9147854b61f4666b4438e3a7a99e1c748de138
rc v0.4.1-rc.1 1edab8aa06319628da8db5eecd4d3c3e2635b4e4 cfc3225b65fdfee2d9611e020cc6eff5accb7dc8c0e7c4d4cfbd19fa3043bdbf 1d053baf17db529a707b290dd151b0affa0070916681d8e0943e3b68dbc4a98d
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
log points at the server.

In a second Mac terminal start the public monitor. Leave it running in the
foreground. Stop only at F. Keep the Mac on mains power with the lid open.
`caffeinate` prevents idle sleep, which would otherwise look like an outage.

```bash
set -euo pipefail
umask 077
M="$HOME/ks041-live"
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
    for v in W D CA prev began schema web app old pub here kept newjob archive \
      phpPin onePin twoPin phpRef oneRef twoRef; do
      if test -n "${!v+x}"; then printf '%s=%q\n' "$v" "${!v}"; fi
    done
    if declare -p bins >/dev/null 2>&1; then declare -p bins; fi
  } >"$W/shell.new"
  mv "$W/shell.new" "$W/shell.sh"
}
PROMPT_COMMAND=save_shell
```

```bash
skew=$(( $(date -u +%s) - $(ssh "root@$H" date -u +%s) ))
echo "clock difference $skew s"
test "${skew#-}" -le 2
scp "$M"/{monitor,packages,old.tgz,base.tgz} "root@$H:/root/ks041/"
```

```bash
sha256sum "$W/packages"
```

Check the hash against block 3 and inspect `monitor` before running it.
Start both host monitors from two new Mac terminals with `H` set. Watch all logs
continuously. Require 200s and investigate gaps over ten seconds.

```bash
ssh -t "root@$H" 'umask 077; cd /root/ks041 && bash monitor local.log --cacert /var/lib/caddy/.local/share/caddy/pki/authorities/local/root.crt --resolve hello.keelstead.test:8443:127.0.0.1 https://hello.keelstead.test:8443/'
```

```bash
ssh -t "root@$H" 'umask 077; cd /root/ks041 && bash monitor edge.log --resolve hello.keelstead.dev:443:127.0.0.1 https://hello.keelstead.dev/'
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
  case "$1" in online|final) state=running ;; esac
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
    var/lib/keelstead/queue.db "root/ks041/$1/audit.jsonl")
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
  local p="$M/$1" src="/root/ks041/$1" id files control=yes
  case "$1" in online|final) control=no ;; esac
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

### 8. Host · Reviewer installs final v0.3.14 after owner verification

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

Expect three v0.3.14 versions, API dashboard `41532e37…`, identical state
after the swap, healthy sites and management off. Leave dispatch paused
for B. If pausing the session here, obtain approval to `resume` on final
v0.3.14 and repeat the freeze before B.

## B · Install rc.1 and return once

**Owner approval B** covers the candidate transfer and install on inventory 28,
three small synthetic images served from the Mac, one test site, one look at the
dashboard, one restart, the return to v0.3.14, one queued backup and the
reinstall. Confirm the separate owner-approved push of `dev`
has completed. Anonymous access to the exact dashboard source is required
before transferring the candidate. The reviewer does not publish anything.

### 9. Mac · Reviewer checks public source and package

```bash
rev=1edab8aa06319628da8db5eecd4d3c3e2635b4e4
remote=$(git ls-remote --exit-code https://github.com/MichaelSowah/keelstead.git refs/heads/dev | awk '{print $1}')
git merge-base --is-ancestor "$rev" "$remote"
curl -qfsSL "https://github.com/MichaelSowah/keelstead/tree/$rev" -o /dev/null
package rc
python3 scripts/package_release.py arm64 verify \
  bin/v0.4.1-rc.1/keelstead-v0.4.1-rc.1-linux-arm64.tar.gz "$rev" \
  db54c88996f1d41cabccd29bef5df1c5eb0ca5de64cde2512967ba51807e9bc8
scp "$M/rc.tgz" "root@$H:/root/ks041/"
```

If the public tip is unknown locally, stop for source verification. Do not
alter the checkout to force a match.

### 10. Host · Reviewer, then Mac owner, then host reviewer

Run these blocks in order, handing off after each. Verify the new recovery
point made by final v0.3.14 independently of `pre`.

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

Expect v0.4.1-rc.1, dashboard `1d053baf…`, both schemas unchanged and no job
replay. Keep other producers frozen.

### 11. Mac · Reviewer builds the three images

Use the Mac as a temporary read-only registry for three small synthetic AMD64
images. No public publication, registry installation on the host, daemon changes or
additional hosting charge. The owner may approve blocks 11 and 12 in
advance. Start the registry listener only in B.

All images only add files to an image that is already on this Mac. Nothing is
downloaded and nothing runs here. The base is the one built from
the [PHP template](../templates/ci/php.Dockerfile) with the standard FrankenPHP
server. The Laravel images hold an unchanged new Laravel 13 application from
`bin/v0.4.1-rc.1/laravel-13.tar.gz` plus the files below. Its configuration files are
not edited. Release 2 adds one migration.

The front page is public after E. It shows the release, one column, a counter and its
own address. It shows no key, name or password. `/steady` asks the front page
twice a second and counts the answers. Use a new Mac `/bin/bash`, the registry shell.

```bash
set -euo pipefail
umask 077
app="$PWD/bin/v0.4.1-rc.1/laravel-13.tar.gz"
echo "0f6dec641e196055a13f4895dc2beea9997b3d17d44992f51fcb2c3acfbf1b10  $app" | shasum -a 256 -c -
R="$HOME/ks041-registry"
mkdir -m 700 "$R"
mkdir -p "$R/context"/{php/public,laravel}
cd "$R/context"
tar xzf "$app" -C laravel
test ! -e laravel/.env
test -f laravel/bootstrap/cache/packages.php
phpBase=127.0.0.1:5015/keelstead/php84:test
test "$(podman image inspect --format '{{.Digest}} {{.Architecture}}' "$phpBase")" = \
  'sha256:ab4e5f64a751867c1d838512c0db402bbae9a0b9355281c280a0c129736f26c9 amd64'
```

Paste each of the next blocks after the one before it has ended.

```bash
cat >php/public/index.php <<'PHP'
<?php
echo 'ks041-php ', basename(__DIR__), ' ', PHP_MAJOR_VERSION, "\n";
PHP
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
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Route;
use Illuminate\Support\Facades\Schema;

Route::get('/', fn () => response()->json([
    'test' => 'ks041-laravel',
    'release' => trim(file_get_contents(base_path('release.txt'))),
    'database' => DB::connection()->getDriverName(),
    'extra' => Schema::hasColumn('ticks', 'extra'),
    'ticks' => DB::table('ticks')->count(),
    'app_url' => config('app.url'),
    'link' => url('/steady'),
])->header('X-Robots-Tag', 'noindex'));
Route::get('/steady', fn () => response(file_get_contents(resource_path('steady.html')))
    ->header('X-Robots-Tag', 'noindex'));
PHP
cat >laravel/routes/console.php <<'PHP'
<?php
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Schedule;

Schedule::call(fn () => DB::table('ticks')->insert(['kind' => 'tick']))->everyMinute();
PHP
```

```bash
cat >laravel/resources/steady.html <<'HTML'
<!doctype html><meta charset="utf-8"><title>ks041 steady</title>
<h1>ks041 steady</h1><pre id="out">starting</pre>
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
  local tag="localhost/ks041-$1:$2"
  if podman image exists "$tag"; then exit 1; else test "$?" = 1; fi
  chmod -R a+rX php laravel
  printf 'FROM %s\nCOPY %s/ /app/\n' "$phpBase" "$1" >Containerfile
  podman build --pull=never --platform linux/amd64 -t "$tag" -f Containerfile .
  podman image inspect --format '{{.Architecture}} {{.Config.User}} {{.Config.WorkingDir}} {{json .Config.Entrypoint}} {{json .Config.Cmd}}' "$tag"
  podman save --format oci-archive -o "$R/$1-$2.tar" "$tag"
}
```

```bash
image php 1
echo 1 >laravel/release.txt
image laravel 1
echo 2 >laravel/release.txt
migration 2026_01_02_000000_extra \
  "Schema::table('ticks', fn (Blueprint \$t) => \$t->string('extra')->nullable());"
image laravel 2
cd "$R"
shasum -a 256 php-1.tar laravel-1.tar laravel-2.tar >SHA256SUMS
ls -l ./*.tar
```

Expect `amd64`, user `65532:65532` and `/app` three times.

### 12. Mac · Reviewer verifies the archives and serves only their pinned bytes

From the registry shell, inspect the OCI descriptors and every content hash.
Reject a list, an ambiguous descriptor, extra volumes or a different
OS or architecture. Only the exact manifest and blob routes and the three tags are served.
Large layers are sent at about 700 KB per second in total, so that a pull does not
fill the Mac's connection and disturb the public monitor.
Keep this terminal open in the foreground through block 33.

```bash
cat >serve.py <<'PY'
from hashlib import sha256
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json, pathlib, re, socket, tarfile, threading, time
images = [('php','1'),('laravel','1'),('laravel','2')]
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
    repo = '/v2/ks041/'+name+'/'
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
print('linux/amd64 php:1 laravel:1 laravel:2',*pins,flush=True)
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
R="$HOME/ks041-registry"
test "$(lsof -nP -iTCP:5015 -sTCP:LISTEN -Fn | sed -n 's/^n//p')" = '127.0.0.1:5015'
cat >"$M/check.py" <<'PY'
import hashlib,json,re,sys,urllib.request
base='http://127.0.0.1:5015/v2/ks041/'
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
for (name,tag),k in zip((('php','1'),('laravel','1'),('laravel','2')),pins):
    m=get(name,'manifests',k)
    if m!=get(name,'manifests',k,tag) or m['schemaVersion']!=2 or not m['layers']: raise SystemExit('manifest')
    c=get(name,'blobs',m['config']['digest'])
    if (c['os'],c['architecture'])!=('linux','amd64'): raise SystemExit('wrong platform')
    print(name+':'+tag,k,'linux/amd64')
PY
read -r phpPin onePin twoPin <"$R/pins"
python3 -I -B "$M/check.py" "$phpPin" "$onePin" "$twoPin"
{ cat "$R/pins" "$R/SHA256SUMS"; } >"$M/images.private"
shasum -a 256 "$R/pins" "$M/check.py"
scp "$R/pins" "$M/check.py" "root@$H:/root/ks041/"
```

### 13. Host and Mac · Reviewer opens the registry tunnel

Host reviewer, before opening **or reopening** the reverse tunnel.
Compare both hashes with the Mac before executing the checker. The registry
port must be free, outside the kernel's temporary range and not bound by any container.

```bash
sha256sum "$W/pins" "$W/check.py"
read -r phpPin onePin twoPin <"$W/pins"
phpRef="127.0.0.1:5015/ks041/php@$phpPin"
oneRef="127.0.0.1:5015/ks041/laravel@$onePin"
twoRef="127.0.0.1:5015/ks041/laravel@$twoPin"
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
layer. The base layers may still be on the server from the last run. If not, expect
about three minutes for them.

```bash
registry_ok() {
  local sockets
  sockets=$(ss -H -ltnp 'sport = :5015')
  test "$(printf '%s\n' "$sockets" | awk '{print $4}')" = '127.0.0.1:5015'
  grep -F 'sshd' <<<"$sockets"
  python3 -I -B "$W/check.py" "$phpPin" "$onePin" "$twoPin"
}
registry_ok
for ref in "$phpRef" "$oneRef" "$twoRef"; do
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
until block 33.

### 14. Host · Reviewer adds one PHP site on inventory 28

```bash
web=restart-ks041.keelstead.test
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
jobs() {
  keelstead job list | python3 -c 'import json,sys
for j in json.load(sys.stdin)["Jobs"]: print(j["ID"],j["Operation"])' | sort
}
fresh() {
  jobs | awk 'FILENAME!="-"{for(i=1;i<=NF;i++) seen[$i]=1;next} !($1 in seen)' \
    "$W/before-console" "$W/actions" -
}
note() {
  local want=${2:-succeeded} row='' id op state='' n
  for n in {1..60}; do
    row=$(fresh) || return 1
    test -z "$row" || break
    sleep 2
  done
  if test -z "$row"; then echo 'STOP: no new job'; return 1; fi
  if test "$(wc -l <<<"$row")" != 1; then echo 'STOP: more than one new job' "$row"; return 1; fi
  read -r id op <<<"$row"
  echo "$id $op"
  if test "$op" != "$1"; then echo "STOP: expected $1"; return 1; fi
  for n in {1..150}; do
    keelstead job status "$id" >"$W/job.now" || return 1
    state=$(python3 -c 'import json,sys
print(json.load(open(sys.argv[1]))["Job"]["State"])' "$W/job.now") || return 1
    case "$state" in queued|waiting|running|background) sleep 2 ;; *) break ;; esac
  done
  python3 -c 'import json,sys
j=json.load(open(sys.argv[1]))["Job"]
print(j["State"],j["Started"],j["Finished"],j["Result"])' "$W/job.now" || return 1
  if test "$state" != "$want"; then echo "STOP: $state, expected $want. Not recorded."; return 1; fi
  mv "$W/job.now" "$W/job-$id" || return 1
  printf '%s %s\n' "$id" "$state" >>"$W/actions" || return 1
  row=$(fresh) || return 1
  if test -n "$row"; then echo 'STOP: another new job' "$row"; return 1; fi
  echo "RECORDED $id"
  date -u
}
# steady NAME SECONDS: about four requests a second, each on a new connection
steady() {
  python3 - "$1" "$2" "$CA" <<'PY'
import collections,http.client,socket,ssl,sys,time
name,seconds,ca=sys.argv[1],int(sys.argv[2]),sys.argv[3]
context=ssl.create_default_context(cafile=ca)
seen=collections.Counter(); failed=[]
end=time.monotonic()+seconds
print("READY for",seconds,"s",flush=True)
while time.monotonic()<end:
    began=time.monotonic(); now=time.strftime("%H:%M:%SZ",time.gmtime())
    try:
        raw=socket.create_connection(("127.0.0.1",8443),timeout=5)
        with context.wrap_socket(raw,server_hostname=name) as sock:
            c=http.client.HTTPConnection(name,8443); c.sock=sock
            c.request("GET","/",headers={"Connection":"close"})
            r=c.getresponse(); r.read()
            if r.status!=200: raise OSError("status %s"%r.status)
            seen["r"+r.headers["X-Keelstead-Revision"]]+=1
    except (OSError,http.client.HTTPException) as e: failed.append((now,repr(e)))
    time.sleep(max(0,.25-(time.monotonic()-began)))
print("answered",dict(seen),"failed",len(failed),*failed)
if failed or len(seen)!=2: raise SystemExit("expected two revisions and no failure")
PY
}
unused "$web"
keelstead site retired >"$W/retired.start"
registry_ok
reloads before-site
keelstead site create "$web" --type=php --port=8080 --health=/
remember "$web"
keelstead site authorize "$web" --repository="${phpRef%@*}"
keelstead site deploy "$web" --image="$phpRef" --private --expected-revision=0 | tee "$W/deploy"
go_live "$web" "$W/deploy"
page "$web" 1 'ks041-php public 8'
caddy_ref
survivors one-site
reloads one-site
```

Expect exactly one new reload, for the new hostname.

`note` records one finished job. It waits up to two minutes for the job to appear and
five for its end. No job, a second job, another action, another result or a job that
is still running closes the host shell, so nothing after it runs. See
[a lost host shell](#a-lost-host-shell).

### 15. Mac and browser · Owner looks at 28 and restarts the site once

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
headers, tokens or private destinations. The owner looks at these pages first and
saves nothing:

1. **Source** opens the reviewed commit. The original sites are listed.
2. **Add site** → **Laravel** → **Docker image**. The summary says *Upgrade the saved
   data on the server to create a site here:* and shows
   `keelstead inventory upgrade --to=29`. **Create site and put it online** is visible
   and disabled. Go back.
3. `restart-ks041.keelstead.test` → **Overview** → **Deploy**. **Release label**
   is visible and disabled. Close it without deploying.

Then the restart. The reviewer starts `steady`, waits for *READY* and tells the
owner. The owner opens **Settings** of `restart-ks041.keelstead.test` and chooses
**Restart** once. No dialog may open. The page stays where it is, shows that it is
working and ends with *Restarted*.

```bash
registry_ok
reloads before-restart
steady "$web" 90
```

```bash
note restart
page "$web" 2 'ks041-php public 8'
reloads after-restart
```

`steady` sends about four requests a second, each on a new connection, from the
server itself. This is no load test. Expect every request answered with 200, first
by r1 and then by r2, and **no reload**: a restart never reloads Caddy. If a
request failed, record its time and stop. It cannot be F-1, because nothing was
reloaded.

Then the owner signs out and checks that the protected content clears. Stop the
dashboard tunnel with Ctrl-C. Keep the registry tunnel.

### 16. Host → Mac → host · Reviewer and owner return to final v0.3.14

```bash
test -z "$(fresh)"
keelstead api disable
closed
survivors after-look
reloads after-look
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
page "$web" 2 'ks041-php public 8'
keelstead recovery status
test -z "$(fresh)"
```

Expect final v0.3.14 with the site that rc.1 restarted, unchanged history with the
restart in it and all original sites unchanged. Then submit one new full backup on v0.3.14.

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

### 17. Mac owner → host reviewer · Verify the new set, then reinstall rc.1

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
page "$web" 2 'ks041-php public 8'
note backup
```

The identical submission must return the original successful job and archive,
with no new work. **This is the last point with a simple return.** The owner
decides here whether to go on to C. To end the run here, use
[closing early](#closing-early) instead of blocks 31 and 32.

## C · Upgrade the inventory to 29

**Owner approval C, asked for separately.** Before asking, the reviewer reports
that A and B passed and says this in plain words: after this gate the server
cannot simply go back to v0.3.14. Going back needs an offline restore of the
`schema29` set, which loses all later work. The upgrade only adds five empty
tables. An approval of B, D or E does not include it.
The approval covers the fresh protected set, the owner's own typed confirmation
and the checks after it.

### 18. Host → Mac → host · Reviewer protects, owner verifies the fresh set

The backup is made by v0.4.1-rc.1 and must be less than 24 hours old when the
upgrade starts. Nothing may change the inventory after it. The sites keep
running. `swap` starts the services again with the same programs.

After `protect`, the upgrade command runs once **without a terminal**. It
checks this backup against the inventory and then stops, because only a person
at a terminal can confirm. The block requires exactly
53 covered retired sites, the number after the last run, and *inventory upgrade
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
if version not in (28,29): raise SystemExit("unexpected inventory %s"%version)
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
survivors before-upgrade
freeze
protect schema29 rc
covered=$(grep -c . "$W/schema29/coverage.new")
echo "$covered covered retired sites"
test "$covered" = 53
out=$(setsid --wait keelstead inventory upgrade --to=29 --backup="$(cat "$W/schema29/id")" 2>&1 </dev/null) || true
printf '%s\n' "$out"
grep -Fx 'inventory upgrade requires an interactive terminal' <<<"$out"
test "$(inventory_version)" = 28
sha256sum -c "$W/schema29/live.sha256"
```

```bash
fetch_set schema29
```

```bash
verify_set schema29
```

```bash
swap schema29 rc
preview before
tables >"$W/tables.before"
docker ps -a --no-trunc --format '{{.ID}} {{.Names}} {{.State}}' | sort >"$W/containers.before"
reloads before-upgrade
printf '\nkeelstead inventory upgrade --to=29 --backup=%s\n' "$(cat "$W/schema29/id")"
```

`preview` only reads. It shows what permanent removal of an earlier retired site
would mean. The same answer must come back after the upgrade. Expect 3 reloads:
the test site in block 14, and management on and off.

### 19. Owner's own terminal · The one-way upgrade

The owner opens a separate terminal and runs the exact printed command there.

```bash
ssh -t "root@$H"
```

The question must name this server, the backup ID of `schema29`, its time and
*from schema 28 to 29*. Compare them with block 18, then type `yes`. Any
other answer cancels and leaves 28. Expect
*Inventory upgraded from schema 28 to 29.* Close that terminal.

If the terminal is lost during the command, do not run it again yet. The
inventory is complete at 28 or complete at 29. The reviewer first reads which
one it is. `witness` still expects 28 at this point, so it gets the version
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

- **29:** the upgrade is done. Go on with block 20.
- **28:** nothing changed. The owner may run the same printed command again.
- **STOP, journal left:** preserve the files. Follow
  [Recover an interrupted SQLite write](CLI.md#recover-an-interrupted-sqlite-write)
  with the owner, then run this block again.
- **Any other stop:** do not go on. See the
  [upgrade guide](UPGRADE-v0.4.1.md) and the
  [stop rules](#stop-and-recovery-rules).

### 20. Host · Reviewer proves that nothing else changed

```bash
schema=$(inventory_version)
test "$schema" = 29
witness paused >"$W/upgraded.state"
tables >"$W/tables.after"
python3 - "$W/tables.before" "$W/tables.after" <<'PY'
import sys
a,b=({k:(int(n),h) for k,n,h in map(str.split,open(p))} for p in sys.argv[1:])
new=set(b)-set(a)
changed={k for k in a if b.get(k)!=a[k]}
print("new tables",sorted(new),"changed",sorted(changed))
if new!={"release_details","private_sites","address_changes","planned_changes","planned_stages"} or any(b[k][0] for k in new): raise SystemExit("new tables")
if changed!={"purge_audit"} or b["purge_audit"][0]!=a["purge_audit"][0]+1: raise SystemExit("changed rows")
PY
docker ps -a --no-trunc --format '{{.ID}} {{.Names}} {{.State}}' | sort | cmp "$W/containers.before" -
preview after
sed 's/inventory schema 28$/inventory schema 29/' "$W/before.preview" | cmp - "$W/after.preview"
survivors after-upgrade
page "$web" 2 'ks041-php public 8'
reloads after-upgrade
keelstead doctor
capture upgraded
resume
```

Expect five new empty tables, one more row in the removal audit for the
upgrade itself, the same containers, the same Caddy file, the same preview and
still 3 reloads.
`upgraded` is the first backup on 29. It stays on the host.

## D · Private Laravel site

**Owner approval D** covers one private Laravel site with its own database,
created, updated, restarted and rolled back in the dashboard. It needs Caddy
2.11.9 or later from block 1, inventory 29 and the open registry tunnel.

### 21. Browser and host · Owner creates the site from the form

Host reviewer first:

```bash
registry_ok
idle running
free -m
df -h /var/lib/docker
keelstead api enable
openssl x509 -in "$CA" -outform DER | sha256sum
```

Open the dashboard tunnel and the Firefox profile of block 15. The owner signs in.

1. **Add site** → **Laravel**. The upgrade note is gone and the form is active.
2. *Where is your site?* **Docker image**. **Release image**:
   `127.0.0.1:5015/ks041/laravel:1`. Below it appears *Found · sha256:…*. Compare it with the
   second digest of block 12.
3. *Who can open this site?* **Only me for now**. Record the *Temporary address*.
4. *Create a private PostgreSQL database* and *Run database migrations* stay on.
5. **Advanced settings**: **Queue workers** `0`. Turn **on** *Run the Laravel
   scheduler*. Turn **off** *Back up daily at 02:00 UTC*, which is on by default and
   would add a timer. Leave the rest.
6. **Create private preview**. Leave the page open until it says *Your private
   preview is ready.*

The host reviewer then runs:

```bash
note setup
app=$(keelstead site list | awk '$1~/^site-[0-9a-f]{8}\.localhost$/{print $1}')
[[ "$app" =~ ^site-[0-9a-f]{8}\.localhost$ ]]
old=$app
remember "$app"
backend() {
  local file
  file=$(find "/etc/caddy/keelstead/$app" -maxdepth 1 -name '*.live' -printf '%f\n')
  [[ "$file" =~ ^([0-9]+)-([0-9]+)\.live$ ]]
  test "${BASH_REMATCH[2]}" = "$(rev "$app")"
  printf '%s\n' "${BASH_REMATCH[1]}"
}
# app_is RELEASE REVISION EXTRA ADDRESS: what the application itself answers
app_is() {
  local port
  test "$(rev "$app")" = "$2"
  port=$(backend)
  curl -fsS --max-time 20 --noproxy '*' -H "Host: ${4#https://}" -H 'X-Forwarded-Proto: https' \
    "http://127.0.0.1:$port/" >"$W/app.json"
  python3 - "$W/app.json" "$1" "$3" "$4" <<'PY'
import json,sys
got=json.load(open(sys.argv[1])); release,extra,address=sys.argv[2:]
print(got)
want={"test":"ks041-laravel","release":release,"database":"pgsql","extra":extra=="yes",
      "app_url":address,"link":address+"/steady"}
if {k:got.get(k) for k in want}!=want: raise SystemExit("unexpected answer")
PY
}
ticks() { python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["ticks"])' "$W/app.json"; }
# Nobody without the owner's browser gets the application.
shut() {
  local got
  got=$(curl -sS --max-time 20 --noproxy '*' --cacert "$CA" -w '\n%{http_code}' \
    --resolve "$old:9443:127.0.0.1" "https://$old:9443$1")
  test "${got##*$'\n'}" = 401
  grep -F 'This private preview is closed.' <<<"$got" >/dev/null
  if grep -F 'ks041' <<<"$got"; then echo EXPOSED; return 1; fi
  echo "$1 is closed without the browser's access"
}
app_is 1 1 no "https://$app:9443"
shut /
shut /steady
keelstead site scheduler "$app" --status
timers | cmp "$W/expected.timers" -
caddy_ref
survivors private-site
reloads private-site
```

Expect revision 1, `pgsql`, no `extra` column and `https` in both addresses.
The database, its tables and the application key were all made by the setup. The
timer list is unchanged. Expect 5 reloads: management on and the new private address.

Wait two minutes, then prove that the scheduler writes to the database:

```bash
app_is 1 1 no "https://$app:9443"
test "$(ticks)" -ge 1
```

### 22. Browser · Owner opens the private preview

1. On the site choose **Open preview**. A new tab shows the same text as block 21, at
   `https://site-….localhost:9443`.
2. Copy that address into a **private window** of the same Firefox profile. It must
   say *This private preview is closed. Open it again from Keelstead.* Close the window.
3. In the preview tab open `/steady`. *answered* counts up and *failed* stays 0. Keep this tab open.

The reviewer waits for the owner's three answers. Nothing on the host changes and
no job is created: `test -z "$(fresh)"`.

### 23. Browser and host · Owner deploys release 2 with its migration

Host: `registry_ok`. Then the owner:

1. **Overview** → **Deploy**. **Release label**: `ks041 second`. **Release image**:
   `127.0.0.1:5015/ks041/laravel:2`. *Found* shows the third digest of block 12.
2. Turn on *Run Laravel database migrations*. Below it stands *Back up before
   updating · Required for migrations*.
3. Type the operator password and choose **Deploy update**. It ends with
   *Revision r2 is ready in your private preview.*
4. **Deployments** shows r2 with the label `ks041 second`. `/steady` now counts
   *r2 release 2* and still shows no failure.

```bash
note update
app_is 2 2 yes "https://$app:9443"
shut /
survivors updated
reloads updated
```

Expect release 2 with the new column and still 5 reloads. The update made its own
backup of the site first.

### 24. Browser and host · Owner restarts under steady requests

The owner reloads `/steady`, so that it counts from zero, and leaves it for 20 seconds.
Host: `registry_ok`. The owner then chooses **Settings** → **Restart** once. No dialog opens.
After *Restarted* the page stays open for another 20 seconds. The owner reads out
all its lines.

```bash
note restart
app_is 2 3 yes "https://$app:9443"
reloads app-restarted
```

Expect *failed 0*, both *r2 release 2* and *r3 release 2*, and still 5 reloads. A
browser reuses its connection, so this does not test new connections. Block 15 did.

### 25. Browser and host · Owner rolls back

Host: `registry_ok`. The owner chooses **Roll back** on **Overview**. The dialog *Roll back release*
shows *Current* r3 and *Restore* r1 and says that database changes stay. Choose **Confirm rollback**.

```bash
note rollback
app_is 1 4 yes "https://$app:9443"
test "$(ticks)" -ge 3
survivors rolled-back
reloads rolled-back
```

Expect release 1 as revision 4 **with** the new column: the code went back and the
data stayed. Still 5 reloads.

### 26. Browser and host · Signing out closes the preview

The owner leaves `/steady` open and signs out in the dashboard. Within 60 seconds *failed* counts
up. Reload the tab. It must say *This private preview is closed. Open it again from
Keelstead.* These failures are the expected result.

```bash
app_is 1 4 yes "https://$app:9443"
idle running
test -z "$(fresh)"
```

The site itself keeps running. The owner may stop here for the day. Then turn management off
with `keelstead api disable` and run `closed`. The later reload counts grow by two for each such pause.

## E · Put online

**Owner approval E** covers one new public name, two attempts to put the private
site online with it, and the owner's own DNS changes for that name. The page
becomes public in block 30 and stays public until block 32. Anyone can open it. It
holds no personal data.

### 27. Owner, reviewer and DNS · Choose the domain

The owner chooses one name, for example one label below a domain they control. Require
all of these:

- The name was never used, has no DNS record and is not covered by a wildcard record.
- It is not one of the original sites and not below another live service that could be confused with it.
- The owner can add, change and remove its record during the gate.
- No CAA record of the parent domain forbids Let's Encrypt.
- **The owner accepts that the name appears for good in public certificate logs.**

No record is created yet. Do not look the name up anywhere before its record exists. A
resolver can remember *missing* for up to an hour. The host reviewer runs this line alone and
types the name.

```bash
read -r -p 'Test domain: ' pub
```

```bash
[[ "$pub" =~ ^([a-z0-9]([a-z0-9-]*[a-z0-9])?\.)+[a-z]{2,}$ ]]
[[ "$pub" != *.test && "$pub" != *.localhost && "$pub" != hello.* ]]
unused "$pub"
dns() {
  python3 -I - "$1" <<'PY'
import socket,sys
try: print(*sorted({a[4][0] for a in socket.getaddrinfo(sys.argv[1],443,type=socket.SOCK_STREAM)}))
except socket.gaierror as e:
    if e.errno not in (socket.EAI_NONAME,socket.EAI_NODATA): raise
    print("no address")
PY
}
here=$(dns hello.keelstead.dev)
[[ "$here" =~ ^[0-9.]+$ ]]
ip -o -4 addr show scope global | awk '{sub(/\/.*/,"",$4);print $4}' | grep -Fx "$here"
test "$(dns "none-$pub")" = 'no address'
```

The last line looks up a different name that will never exist. An address there means
a wildcard record. Then choose another domain. If the server's own interface does
not hold the public address, stop: Keelstead would treat every domain as *elsewhere*.

### 28. Browser and host · Put online fails and the site stays private

The owner signs in again, chooses **Open preview** and opens `/steady`. Then:

1. **Put online** on the site. Type **none-** followed by the test domain and choose
   **Put online**. The dialog says *… does not point to a server yet. Add its DNS
   record, wait a few minutes and try again.* Choose **Cancel**. No job exists.

```bash
test -z "$(fresh)"
reloads before-failure
```

2. In the DNS settings the owner adds one `A` record for the test domain with the address
   `192.0.2.1`, **DNS only** without a proxy, and the shortest TTL offered. This address is
   reserved for documentation. No server has it, so no certificate can be issued.
3. After two minutes the host reviewer checks what the server sees:

```bash
test "$(dns "$pub")" = 192.0.2.1
registry_ok
date -u
```

4. **Put online**, type the test domain, choose **Put online**. The dialog comes back:
   *… points to another address. This is normal behind a proxy such as Cloudflare.
   Otherwise HTTPS fails and the site stays private. Choose Put online again to
   continue.* Choose **Put online** again.
5. For about 90 seconds the page says *It stays private until HTTPS works.* Meanwhile
   `/steady` must keep answering. A failed answer at the time of a reload is recorded for F-1.
6. It ends with *The site didn’t go online* and *The site is still private.*

```bash
note publish failed
python3 - "$W/job-$(awk 'END{print $1}' "$W/actions")" <<'PY'
import json,sys
j=json.load(open(sys.argv[1]))["Job"]
print(j["State"],j["Result"])
if j["Result"]!="https_failed": raise SystemExit("another failure")
PY
app_is 1 4 yes "https://$app:9443"
shut /
if grep -F "$pub" /etc/caddy/Caddyfile; then exit 1; fi
if curl -sS --max-time 10 --noproxy '*' --resolve "$pub:443:127.0.0.1" -o /dev/null "https://$pub/"; then exit 1; fi
survivors after-failure
reloads after-failure
```

Expect the same revision 4, the same Caddy file as before the attempt, a refused
TLS connection for the public name and exactly two more reloads: the public
address was added and removed again.

**Do this only once.** Let's Encrypt allows five failed checks per name and hour,
and one attempt can use two of them. If something unexpected happened, stop instead of trying again.

### 29. Owner, host and Mac · Point the domain to the server

The owner changes the **same** record to the server's address, the one that
`hello.keelstead.dev` has. Keep it DNS only. Add no `AAAA` record. Wait at least five
minutes. Then the host reviewer runs this and repeats only this block until it passes:

```bash
seen=$(dns "$pub")
echo "$seen"
test "$seen" = "$here" && echo READY
```

If it does not say *READY*, wait two more minutes and run it again. In the primary Mac shell,
run this line alone and type the test domain again. Then paste the next block.

```bash
read -r -p 'Test domain: ' pub
```

```bash
want=$(dig +short A hello.keelstead.dev @1.1.1.1)
[[ "$want" =~ ^[0-9.]+$ ]] || exit 1
test "$(dig +short A "$pub" @1.1.1.1)" = "$want"
test -z "$(dig +short AAAA "$pub" @1.1.1.1)"
```

### 30. Browser, host and Mac · The site goes online with a public certificate

Host: `registry_ok`. The owner chooses **Put online**, types the test domain and chooses
**Put online** once. No warning about another address may appear. It ends with *The site is
online over HTTPS.*

```bash
kept=$(ticks)
note publish
app=$pub
awk -v old="$old" -v new="$pub" '$1==old{$1=new;n++} {print} END{exit n!=1}' "$W/targets" >"$W/targets.new"
mv "$W/targets.new" "$W/targets"
test "$(siteid "$app")" = "$(awk -v n="$app" '$1==n{print $2}' "$W/targets")"
app_is 1 5 yes "https://$pub"
test "$(ticks)" -ge "$kept"
if keelstead site list | grep -F "$old"; then exit 1; fi
if curl -sS --max-time 10 --noproxy '*' --cacert "$CA" --resolve "$old:9443:127.0.0.1" -o /dev/null "https://$old:9443/"; then exit 1; fi
keelstead site scheduler "$app" --status
timers | cmp "$W/expected.timers" -
caddy_ref
survivors online
reloads online
```

Expect the same site ID, revision 5 with the new address, the rows of the
private time, no private address and two more reloads. Then the primary Mac shell, over the
real internet and without any special trust:

```bash
curl -fsS --noproxy '*' --max-time 20 -D "$M/online.headers" -o "$M/online.json" \
  -w '%{http_code} from %{remote_ip}, certificate check %{ssl_verify_result}\n' "https://$pub/"
python3 - "$M/online.json" "https://$pub" <<'PY'
import json,sys
got=json.load(open(sys.argv[1])); print(got)
if (got["test"],got["release"],got["extra"],got["app_url"],got["link"])!=(
    "ks041-laravel","1",True,sys.argv[2],sys.argv[2]+"/steady"): raise SystemExit("unexpected answer")
PY
awk 'tolower($1)=="x-keelstead-revision:"{sub(/\r$/,""); n++; fields=NF; v=$2}
     END{print n+0,"revision header:",v; exit !(n==1 && fields==2 && v=="5")}' "$M/online.headers"
if grep -i '^x-keelstead-access' "$M/online.headers"; then exit 1; fi
{ openssl s_client -connect "$pub:443" -servername "$pub" </dev/null 2>/dev/null || true; } |
  openssl x509 -noout -issuer -subject -dates | tee "$M/online.certificate"
curl -sS --noproxy '*' --max-time 20 -o /dev/null -w '%{http_code} %{redirect_url}\n' "http://$pub/"
```

Expect 200, certificate check 0, exactly one revision header with 5, a public issuer such as Let's Encrypt, this name and a redirect
from `http` to the same `https` address. The owner opens the domain in an **ordinary** browser
that does not trust the server's own CA. It must show the page without a warning.

Two read-only looks in the dashboard. The site has **Visit site** instead of **Put
online**. **Roll back** says *The earlier release used different settings.* and offers no
confirmation, because the address changed. Close it. `test -z "$(fresh)"` on the host.

## F · Verified backup and close

**Owner approval F** covers one full backup with both test sites active, the
retirement of the two test sites, removal of the DNS record by the owner,
management off and the final checks. No purge and no cleanup.

### 31. Host → Mac owner · A full backup with the new site

The owner checks Activity for the recorded actions, signs out and checks that the
protected content clears. Stop the dashboard tunnel. Keep the registry and
all three monitors running.

```bash
keelstead api disable
closed
caddy_ref
survivors before-close
idle running
app_is 1 5 yes "https://$pub"
capture online
```

```bash
fetch_set online
```

```bash
verify_set online
```

This set holds the Laravel site with its database, saved values and scheduler. The owner's
check proves that the encrypted archive opens and
matches its manifest. A restore is proven in the lab only.

### 32. Owner and host · Retire only the two test sites

The owner approves the exact printed list. It must contain `restart-ks041.keelstead.test` and
the test domain, and nothing else.

```bash
sort "$W/targets" >"$W/retire.list"
awk -v a="$web" -v b="$pub" '$1!=a && $1!=b{bad=1} END{exit bad || NR!=2}' "$W/retire.list"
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
requires. If it fails, that site and the one after it stay as they are. Follow
[tunnel loss](#tunnel-loss), then run only this second block again. It checks a
site that is already retired and goes on with the rest.

Expect 12 reloads: management off and one for each of the two hostnames.
Files, databases, history and backups of the retired sites stay on the host.

The owner now removes the DNS record of the test domain. In the primary Mac shell:

```bash
curl -fsS --noproxy '*' --max-time 10 -o /dev/null https://hello.keelstead.dev/
code=0
curl -sS --noproxy '*' --max-time 10 -o /dev/null "https://$pub/" || code=$?
case "$code" in
  6) echo 'offline: the name has no address' ;;
  35) echo 'offline: the server refuses the name' ;;
  *) echo "STOP: curl ended with $code"; exit 1 ;;
esac
```

The first request proves that the Mac and the server are reachable. The second must fail
with 6, or with 35 while a resolver still remembers the old record.

### 33. Mac and host · Close the registry and the ledger

Ctrl-C the registry forward of block 13. Then stop the
registry on the Mac with Ctrl-C and check the retained files.

```bash
if lsof -nP -iTCP:5015 -sTCP:LISTEN; then exit 1; fi
(cd "$HOME/ks041-registry"; shasum -a 256 -c SHA256SUMS; cat pins)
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
ledger_is 'backup succeeded 1' 'publish failed 1' 'publish succeeded 1' 'restart succeeded 2' \
  'rollback succeeded 1' 'setup succeeded 1' 'update succeeded 1' 'actions 8'
```

Refused or cancelled dialogs and command line
changes create no job.

### 34. Host reviewer → Mac owner · Final checks and verified backup

```bash
services
closed
quiet
installed rc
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

Expect v0.4.1-rc.1 and dashboard `1d053baf…`, inventory 29, queue 6,
8 new requests, no replay or lost jobs, clean doctor, dispatch running,
management off, 9443 closed, only the one disabled test timer and all original
sites, routes, containers and the Caddy file as in block 5.
The final set contains a full backup and receipt only.

### 35. Mac · Reviewer closes monitoring and reports

Wait 15 seconds after the final owner verification. Then stop all three monitors with
Ctrl-C and confirm that none remains on the host. `reloads all` in the host shell
lists every reload since block 1. In the primary Mac shell run
both blocks and review both the raw logs and the summary.

```bash
scp "root@$H:/root/ks041/"{edge.log,local.log,all.caddy-log} "$M/"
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
    bad=[(int(t),code) for t,code in data if code!="200"]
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

A failure in `public.log` alone, with 200 in `edge.log` at the same time, points at the network
between the Mac and the server. It is still a stop. The owner decides. A failure at a
reload is evidence for F-1. No failure proves nothing about F-1, because one check every five
seconds rarely meets a reload.

Keep all original logs untouched. Record owner decisions and skipped coverage,
handoffs, UTC gate and pause times, job and audit deltas, every reload count,
the counts, failures and gaps of the three logs, site
revisions, the certificate's issuer and dates, all backup IDs, ciphertext hashes and verification locations. List retained
test data, images and recovery sets. Keep private evidence and
keys under owner control until separate cleanup approval. Report observed
availability only. Sampling cannot exclude a shorter interruption. **F-1 stays open
whatever the result.**

## Closing early

Use this instead of blocks 31 and 32 when the run ends without a public test site.
**It needs its own owner approval**, for retiring the test sites that exist, the final
full backup and management off. No purge and no cleanup.

| The run ends after | Test sites | Jobs | Reloads |
| --- | --- | ---: | ---: |
| B, or C | the restart site | 2 | 4 |
| D | the restart site and the private site | 6 | 7 |
| the failed Put online of block 28 | both | 7 | 9 |
| a second failed Put online in block 30 | both | 8 | 11 |

Management goes off first and takes the private address with it. Retiring the private site
then changes nothing in Caddy and causes no reload.
Add two reloads for each pause with management off. If Put online ended as
**switched** or succeeded, or the setup of block 21 failed, do not use this section. That needs
its own decision.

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
awk -v a="$web" -v b="${app:-}" 'b!="" && b!~/^site-[0-9a-f]+\.localhost$/{exit 1}
  $1!=a && $1!=b{exit 1}' "$W/targets"
test "$(wc -l <"$W/targets")" = "$(( ${app:+1} + 1 ))"
sort "$W/targets" >"$W/retire.list"
while read -r name id; do test "$(siteid "$name")" = "$id"; echo "$name $id"; done <"$W/retire.list"
```

The owner approves the exact printed list.

**2.** Run only the **second** block of [block 32](#32-owner-and-host--retire-only-the-two-test-sites).
It retires every site of this list. Compare the reloads with the table. If a DNS record was
made for E, the owner removes it now.

**3.** Close the registry and run the first two blocks of
[block 33](#33-mac-and-host--close-the-registry-and-the-ledger). Instead of its last block run
the one line that fits.

After B or C:

```bash
ledger_is 'backup succeeded 1' 'restart succeeded 1' 'actions 2'
```

After D:

```bash
ledger_is 'backup succeeded 1' 'restart succeeded 2' 'rollback succeeded 1' \
  'setup succeeded 1' 'update succeeded 1' 'actions 6'
```

After one failed Put online:

```bash
ledger_is 'backup succeeded 1' 'publish failed 1' 'restart succeeded 2' 'rollback succeeded 1' \
  'setup succeeded 1' 'update succeeded 1' 'actions 7'
```

After two:

```bash
ledger_is 'backup succeeded 1' 'publish failed 2' 'restart succeeded 2' 'rollback succeeded 1' \
  'setup succeeded 1' 'update succeeded 1' 'actions 8'
```

**4.** Run [block 34](#34-host-reviewer--mac-owner--final-checks-and-verified-backup) and
[block 35](#35-mac--reviewer-closes-monitoring-and-reports) as written. Expect the new
requests of the table instead of 8. After B expect inventory **28** instead of 29.

After B the server runs v0.4.1-rc.1 on inventory 28 and can still return to v0.3.14 with
a newly protected pair, as in block 16. Record which gates did not run. A later run starts again at
gate A.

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
  `schema29 rc`).
  Recheck every witness before resuming. Never start mixed versions.
- **Before block 19** a return to v0.3.14 needs a newly drained, protected
  current pair as in block 16. Do not rewind to an earlier queue.
- **After block 19 never install v0.3.14.** It cannot open inventory 29. Prefer
  forward repair. Going back means an offline restore of `schema29` with its
  control set, which loses all later jobs, audit and data. That needs a
  separate owner-approved recovery plan. Never edit schema versions or repair
  rows by hand.
- If the setup of block 21 stops, the site stays private and says what failed. Record the job and
  its result. **Continue** on the site is a new action and needs the owner's yes.
- If an update or restart fails, the running release stays. Record it. Do not
  retry with other values to get past it.
- If block 30 also ends with `https_failed`, the site is still private and nothing is lost. Record
  the DNS answers and Caddy's messages for that time. A further attempt needs a new owner
  decision and at least one hour. Without one, record it with `note publish failed` in a new host
  shell and use [closing early](#closing-early).
- If Put online ends as **switched**, the site **is** online and only its cleanup is open. Do not
  start it again. With the owner's yes run `keelstead site reconcile`, then inspect the job
  with the [job recovery guide](JOBS.md#stop-cancel-and-recover).
- If a check fails at the time of a reload on one of the hello sites, record it for F-1 and tell the owner.
  Go on only after their decision. Do not add reloads to look for it again.

### A lost host shell

A failed check closes the host shell. That is a stop. The running sites and
jobs continue. After the owner agrees to go on, open a new host shell as in
the introduction and reload the saved helpers. The file holds functions, paths, names and IDs only.
Then repeat only read-only checks before choosing the next block. If the
shell was lost inside a swap, use the swap rule above instead.

If `note` closed the shell, look at the job in Activity and at `fresh` first. Go on only when
`fresh` shows exactly the one expected job and that job has ended with the expected result.
Then run that `note` line again, followed only by the lines **after** it in the same block.
**Never repeat the lines before it.** In block 17 they would install rc.1 again after the
services have resumed. The one exception is `kept=$(ticks)` in block 30: run it first, because it only
reads a saved answer. Never add a line to `actions` by hand.

```bash
set -euo pipefail
umask 077
export LC_ALL=C TZ=UTC
test "$(stat -c '%u:%a' /root/ks041/shell.sh)" = 0:600
. /root/ks041/shell.sh
PROMPT_COMMAND=save_shell
declare -F witness survivors installed freeze protect swap resume
keelstead agent status
```

### A lost Mac shell

In a new `/bin/bash` at the repo root with `H` set, restore the Mac helpers. They are read
from this file. The three package files must still match. In the owner shell set `M` and
use only the line with `mac.sh`.

```bash
set -euo pipefail
umask 077
export PYTHONDONTWRITEBYTECODE=1
: "${H:?set the approved SSH destination privately}"
M="$HOME/ks041-live"
test ! -L "$M"
test "$(stat -f '%u:%Lp' "$M")" = "$(id -u):700"
test -z "$(git status --porcelain)"
awk '/^(package|fetch_set|verify_set)\(\) [{(]$/{on=1} on{print} /^[)}]$/{on=0}' \
  docs/REHEARSAL-v0.4.1.md >"$M/mac.sh"
. "$M/mac.sh"
declare -F package fetch_set verify_set
for key in old base rc; do
  echo "$(awk -v k="$key" '$1==k{print $4}' "$M/packages")  $M/$key.tgz" | shasum -a 256 -c -
done
"$M/keelstead-mac" version
```

If a monitor was lost, stop. Tell the owner. A new monitor needs a new log name, a
note of the unwatched time and a changed block 35.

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
cd "$HOME/ks041-registry"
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
- `returned`, the queued backup, `reinstall`, `schema29` and `upgraded` contain the restart site and need
  `ks041/php`. `online` and the update's own backup of block 23 also need the Laravel
  images. Record their IDs with the pins. Backups do not contain image layers.
- Every archive from block 20 on needs v0.4.1 or later to restore.
- Keep the image archives, the registry directory, pins, checksums and
  evidence on the Mac. Keep the retired sites' files and databases, every recovery set and the
  images on the VPS. No prune, purge or evidence deletion. Present the owner
  with IDs, coverage, dependencies and space before any separate cleanup
  decision.
- The certificate of the test domain stays in Caddy's storage until it expires. It is not
  renewed without a route.

## Lab check of this guide

The Bash blocks above ran on 25 December 2026 from this file, in order, against the
rc.1 packages. A disposable offline ARM64 guest stood in for the server and a private
folder for the Mac. A browser made the owner's clicks. Each guest started on v0.3.14-rc.4 with
inventory 28, 53 covered retired sites, one disabled test timer and Caddy 2.11.9.

**Changed for the lab only:** ARM64 packages and hashes, site revisions, a PHP image
with PHP's own web server instead of FrankenPHP, a shorter `steady` and the registry
connection. The Mac's own `scp` and `sftp` talked to a small SFTP server in the guest, without
SSH. A small DNS server and certificate authority inside the guest stood in for the
internet, so **the certificate was not a public one**. The typed domain was a fixed name.
The `dig` checks of block 29 were left out. The Mac's requests of blocks 30 and 32 ran
unchanged, but inside the guest.

**Result.** Three rehearsals, each on its own fresh guest:

| Ended | Jobs | Reloads | Failed checks of the three monitors |
| --- | ---: | ---: | ---: |
| After gate B, with [closing early](#closing-early), on inventory 28 | 2 | 4 | 0 |
| After two failed **Put online**, with closing early, on inventory 29 | 8 | 11 | 0 |
| After gate F, all 35 steps in one go | 8 | 12 | 0 |

- The second rehearsal corrected this guide. It first expected 12 reloads and stopped at 11:
  retiring a private site while management is off changes nothing in Caddy. It then went on
  from that point.
- Closing early after C, after D and after one failed **Put online** was not run to the end. The
  job lists after D and after the failure were compared at those moments. After C the jobs and
  reloads are those of B, because the upgrade adds neither. The other reloads follow from the
  second rehearsal.
- In that rehearsal `note` also met a real failed job where a success was expected. It stopped the shell
  and recorded nothing.
- In the full run the failed **Put online** took 93 seconds. `/steady` answered all 198 requests
  until then. The next try took 4 seconds.
- In an earlier trial both blocks for a lost shell restored a new shell. A saved host file with
  mode 0644 was refused.

**Failed requests seen by the lab browser.** `/steady` lost a request during an update
and a restart. All 82 failures in a closer test were Chromium's own
`ERR_NETWORK_CHANGED`: that browser shared the server's network and noticed Docker
changing containers. Over the same 28 restarts, 4,406 `curl` requests with the same
access all got status 200, without a Caddy reload. The owner's browser runs on another
machine, so *failed 0* remains the requirement.

**Bad results are caught.** None of these let the next command run:

- `note`: no job, two jobs, another action, a job still queued or running, a failed job, a
  success where a failure is expected, and an unreadable list or status. It recorded a late, a
  slow and an expected failed job.
- The revision header of block 30: missing, twice, empty, or anything but 5.
- The offline check of block 32: a domain that still answers, a refused connection, and a Mac
  without a connection. It accepted a missing address and a refused name, with the Mac's `curl`.
- `ledger_is`: a job more, a job less and an empty ledger.
- The report of block 35: a failure away from a reload, a mixture, a gap, a late start and an
  early end. It accepted a clean set and a failure at a reload.

**AMD64 images.** Blocks 11 and 12 also ran unchanged for AMD64. Both
Laravel images then ran under emulation: migrations, both releases, the scheduler's
list and `https` addresses behind a proxy. The registry sent about 690 KB per second.

**First tried live:** SSH and its tunnels, `sftp` at its limited speed, the owner's typed
`yes`, real DNS, Let's Encrypt, the ordinary browser in block 30, Firefox with the profile, and
FrankenPHP with these images on the real server.
