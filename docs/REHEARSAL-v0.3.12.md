# v0.3.12 VPS rehearsal

**Review copy · v0.3.12-rc.4 · source `cccfbf4654b5d4cc2369d2100f5ed0b08647eee8`.**
No live permission is implied. Follow [plan G](milestones/v0.3.12-plan.md#g-proposed-live-gates).
Read the [stop rules](#stop-and-recovery-rules) before starting.
The reviewer is the sole executor on the host. The owner approves each gate
separately, including reads, enters every password and typed confirmation,
and verifies each off-host set. The author stays off the host. No push here.
Keep the reviewed checkout fixed. Record UTC and IDs privately throughout.

| Gate | Steps | Exit check |
| --- | --- | --- |
| A | 1–8 | Confirm actual baseline, monitor both sites, protect `pre`, install tagged v0.3.11 paused |
| B | 9–11 | Verify published source, protect `baseline`, install rc.4, open the private console |
| C | 12–18 | Verify two AMD64 images and both loopback listeners, switch during a real Laravel task |
| D | 19–22 | Settings, private copy, promotion, normal drains and retirement, close the registry tunnel |
| E | 23–24 | Optional D5 and D6 with separate approvals, or record the gaps |
| F | 25–30 | Protect `returned`, run v0.3.11 with current data, queue one backup, protect `reinstall`, return to rc.4, verify `final` |

Only fresh synthetic sites may change. Both hello sites and the replacement
`purge-ks037` are read-only witnesses. Protect all existing live and retired
sites, data and prior evidence. No reboot, destructive testing, forced removal,
schema change, queue export or cleanup. Never simulate a stuck task or memory
pressure. Only E may publish a dedicated synthetic hostname.

Run one block at a time. Disable shell tracing and interactive history expansion
(`set +x; set +H`) before pasting commands. Stop on any failure, unexpected output, lost shell
or missing approval. Use one persistent root Bash on the host and one
`/bin/bash` at the repo root on the Mac. Keep helper definitions for later
steps. Set `H` privately to the approved SSH destination **without** a username
in each Mac shell using SSH. Require a known host key, no automatic forwards,
an encrypted Mac volume, tracing off and uninterrupted power. After approval A,
open the host shell with `ssh -t "root@$H" 'bash --noprofile --norc -i'`.
Use separate foreground terminals for the two monitors, the dashboard
forward, the registry and its reverse forward. Only the owner runs block 7
and all later `verify_set` calls. In a separate owner shell set `H`, use
`M="$HOME/ks0312-live"`, `set -euo pipefail` and `umask 077` at the same checkout.
Provision space for five recovery points, a promotion backup, a queued
backup, test images, retained files and the private Mac registry. The
offline control tar contains secrets and stays root-only on the host.
Only its checksum goes off-host alongside encrypted archives and receipts.
A host backup by itself cannot recover the job queue.

## A · Establish final v0.3.11

**Owner approval A** covers baseline reads, monitors, the freeze, protected
copies and the final v0.3.11 install. Review the [last live record](milestones/v0.3.11.md)
first. The recovery identity and previously confirmed [key export](INSTALLATION.md#4-download-and-confirm-recovery)
must be available to the owner. Verify the export decrypts privately before
any swap. Leave all previous sets intact.

### 1. Host · Reviewer, read only

Confirm the previous public monitor and dashboard tunnel have stopped on
the Mac and the previous local monitor has stopped on the host. Inspect
the private output of `pgrep -fl 'bash .*monitor|ssh .*9443'` on both
machines (no match is normal). Check the Mac has no listener on 9443 or 5015 with
`lsof -nP -iTCP:9443 -iTCP:5015 -sTCP:LISTEN` before starting either service.
Do not kill unknown processes. Check the actual service and dispatch state.
The last rehearsal is a comparison point only.

```bash
set -euo pipefail
umask 077
export LC_ALL=C TZ=UTC
W=/root/ks0312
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
  systemctl list-units --type=timer --all --plain --no-legend --no-pager |
    awk '$1~/^keelstead-backup-.*\.timer$/{print $1,$3,$4}' | sort
}
idle() {
  local status
  status=$(keelstead agent status)
  printf '%s\n' "$status"
  python3 -c 'import json,sys
s=json.load(sys.stdin)["Status"]
if s["Paused"] != (sys.argv[1]=="paused") or any(s.get(k) for k in
 ("Active","Backup","Queued","Incompatible","Holds","Stopping","BlockedID","BlockReason","Waits")):
    raise SystemExit("unexpected dispatch state")' "$1" <<<"$status"
}
services
for u in agent.service api.service api.socket password.socket password@check.service; do
  systemctl show "keelstead-$u" -p FragmentPath -p DropInPaths -p ActiveState -p UnitFileState
  test -z "$(systemctl show "keelstead-$u" -p DropInPaths --value)"
done
closed
idle running
timers
test -z "$(timers)"
keelstead recovery status
keelstead site list
keelstead backup history
keelstead doctor
sha256sum /etc/caddy/Caddyfile
docker ps -a --no-trunc --format '{{.ID}} {{.Names}} {{.State}}' | sort
```

Expect the three rc.3 versions, dashboard `7983fc31…`, a healthy agent,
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

Expect inventory 27, queue 6, 382 requests, 90 actions and 447 audit rows. Compare with the last rehearsal before accepting any different counts. Check the audit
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
M="$HOME/ks0312-live"
test ! -L "$M"
mkdir -m 700 "$M"
df -h "$M"
git diff --exit-code cccfbf4 HEAD -- ':!docs' ':!README.md'
test -z "$(git status --porcelain)"
test "$(git rev-parse 'v0.3.11^{}')" = f3e1b726c81bb9eb831b15f752a512efb6947e17
cat >"$M/packages" <<'LIST'
old v0.3.11-rc.3 6093ba24358997fb3e8ee88121ce7807c36cf54d 81251041016bd10fd6d0b8d842d347c5b577d86adeb6acaff2f1bd641900c672 7983fc3192fea66492e452bc53030e7b87fb90f144167be77185d2082f8833c0
base v0.3.11 f3e1b726c81bb9eb831b15f752a512efb6947e17 0021c2378435724722a7fb484b26b987d8b264c08d819f3c9f67d5440439679b 85a0cb144983030b2fd6206af3435ec7ed3a9f916da937579b82fb9665ea74f5
rc v0.3.12-rc.4 cccfbf4654b5d4cc2369d2100f5ed0b08647eee8 48c76ce9d81300fdf4134d19dc3e7005b7f3e5058b920cd361cd7fd1982f0e6a 39d0ddf3936a82c1973c19ba52f39f3217d9971e2b568a1472ef4d131aa20473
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

Compare the printed file hash out of band.

### 4. Mac and host · Reviewer monitors

In a second Mac terminal start the public monitor. Leave it running in the
foreground. Stop only at F. Store the same script for the local monitor.
Keep the Mac on mains power with the lid open. `caffeinate` prevents idle
sleep, which would otherwise look like an outage in the log.

```bash
set -euo pipefail
umask 077
M="$HOME/ks0312-live"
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
```

```bash
scp "$M"/{monitor,packages,old.tgz,base.tgz} "root@$H:/root/ks0312/"
```

Host shell, then open a dedicated second reviewer terminal for the host monitor.

```bash
sha256sum "$W/packages"
```

Check the hash against block 3 and inspect `monitor` before running it.
Start the second terminal from the Mac. Watch both logs continuously, even
during each program swap. Require 200s and investigate gaps over ten seconds.

```bash
ssh -t "root@$H" 'umask 077; cd /root/ks0312 && bash monitor local.log --cacert /var/lib/caddy/.local/share/caddy/pki/authorities/local/root.crt --resolve hello.keelstead.test:8443:127.0.0.1 https://hello.keelstead.test:8443/'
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
timers >"$W/initial.timers"
test ! -s "$W/initial.timers"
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

```bash
quiet() {
  local active
  timers >"$W/timers.now"
  cmp "$W/initial.timers" "$W/timers.now"
  active=$(systemctl list-units --state=active,activating,deactivating --plain \
    --no-legend --no-pager 'keelstead-backup-*.service' 'keelstead-password@*.service')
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
    var/lib/keelstead/queue.db "root/ks0312/$1/audit.jsonl")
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

### 7. Mac · Owner verifies before every swap

Run in the primary Mac shell with a Go toolchain and modules already cached.
The checked-out CLI validates the streamed manifest for inventory 27. No
credentials go to the reviewer. Check the printed digests against the host
and inspect the verified member counts. Decrypted data stays in the pipe.
The control set stays on the host. Keep its checksum here as evidence.

```bash
verify_set() (
  local p="$M/$1" src="root@$H:/root/ks0312/$1" id key f
  mkdir -m 700 "$p"
  for f in id SHA256SUMS; do scp "$src/$f" "$p/"; done
  if test "$1" != final; then scp "$src/CONTROL.sha256" "$p/"; fi
  id=$(cat "$p/id")
  [[ "$id" =~ ^[a-f0-9-]{36}$ ]]
  for f in archive.tar.age receipt.json; do
    scp "root@$H:/var/lib/keelstead/backups/$id/$f" "$p/"
  done
  (cd "$p"; cat SHA256SUMS; shasum -a 256 -c SHA256SUMS)
  read -r -p 'Mac recovery identity path: ' key </dev/tty
  test -f "$key"
  age -d -i "$key" "$p/archive.tar.age" |
    GOPROXY=off go run ./cmd/keelstead backup verify "$id" --stdin | tee "$p/manifest"
  grep -F "Verified manifest $id " "$p/manifest"
  if test "$1" != final; then cat "$p/CONTROL.sha256"; fi
)
verify_set pre
```

### 8. Host · Reviewer installs final v0.3.11 after owner verification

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

Expect three v0.3.11 versions, API dashboard `85a0cb14…`, identical state
after the swap, healthy sites and management off. Leave dispatch paused
for B. If pausing the session here, obtain approval to `resume` on final
v0.3.11 and repeat the freeze before B.

## B · Install rc.4

**Owner approval B.** Confirm the separate owner-approved push of `dev`
has completed. Anonymous access to the exact dashboard source is required
before transferring the candidate. The reviewer does not publish anything.

### 9. Mac · Reviewer checks public source and package

```bash
rev=cccfbf4654b5d4cc2369d2100f5ed0b08647eee8
remote=$(git ls-remote --exit-code https://github.com/MichaelSowah/keelstead.git refs/heads/dev | awk '{print $1}')
git merge-base --is-ancestor "$rev" "$remote"
curl -qfsSL "https://github.com/MichaelSowah/keelstead/tree/$rev" -o /dev/null
package rc
python3 scripts/package_release.py arm64 verify \
  bin/v0.3.12-rc.4/keelstead-v0.3.12-rc.4-linux-arm64.tar.gz "$rev" \
  4f9b5a900324f15d4ca98f22be5297c3db6f1a0a3e46b28d8e07c0d7368be930
scp "$M/rc.tgz" "root@$H:/root/ks0312/"
```

If the public tip is unknown locally, stop for source verification. Do not
alter the checkout to force a match.

### 10. Host · Reviewer, then Mac owner, then host reviewer

Run these blocks in order, handing off after each. Verify the new recovery
point made by final v0.3.11 independently of `pre`.

```bash
payload rc
protect baseline base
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

Expect rc.4, dashboard `39d0ddf3…`, unchanged schemas and no job replay.
Only the management block may now differ in Caddy. Keep other producers frozen.

### 11. Mac · Reviewer holds the tunnel, owner signs in

In another Mac terminal run the first two commands and compare the CA
fingerprint with block 10 **before** opening the tunnel.

```bash
scp "root@$H":/var/lib/caddy/.local/share/caddy/pki/authorities/local/root.crt "$HOME/ks0312-live/review.crt"
openssl x509 -in "$HOME/ks0312-live/review.crt" -outform DER | shasum -a 256
```

```bash
ssh -N -o ExitOnForwardFailure=yes -o ServerAliveInterval=30 \
  -L 127.0.0.1:9443:127.0.0.1:9443 "root@$H"
```

Use a dedicated Firefox profile with [profile-only trust](INSTALLATION.md#reach-the-probe-from-a-workstation).
Use the exact printed `https://ks-….localhost:9443` origin. Never trust this
root system-wide. The owner signs in manually. Check Source opens the
reviewed commit, the original sites and activity match, and no mutation
appears from navigation. Do not record passwords, cookies, headers, tokens,
request payloads or private destinations.

Check the disabled future controls remain visible and inert. During C and D
inspect the deployment, staging and promotion slideovers at desktop and
390 px. Check keyboard access to the confirmation fields, visible action
buttons and final result, and a refreshed initiating page after each action.
Screenshots must exclude credentials and values.

## C · Private registry and processes

**Owner approval C.** Use the Mac as a temporary read-only registry for two
synthetic AMD64 releases. No public publication, registry installation on
the host, daemon changes or additional hosting charge. Allow for normal
download and transfer costs. Keep the Mac awake. The owner may approve
Mac-only preparation (12 and the archive checks) in advance. Start the
registry listener only in C. Allow about 400 MB for the two saved archives
plus build space, Podman storage and transfer overhead.
Use new private directories. Do not reuse the ARM64 lab images.

### 12. Mac · Reviewer builds the fixtures

In a new Bash with Podman running, PHP 8.4, Composer 2 and Python 3.9+
use a fresh skeleton, the pinned Linux AMD64 official PHP CLI parent and
no credentials or application key. Review the sources and lock privately.
The example uses a minimal marker HTTP handler and the actual Laravel
scheduler. Two groups will run idle test workers. No queue or external
integration is required. Prepare the Laravel caches on the Mac. Building the
layers never executes AMD64 instructions there.

```bash
set -euo pipefail
umask 077
R="$HOME/ks0312-registry"
mkdir -m 700 "$R"
mkdir "$R/context"
cd "$R/context"
composer create-project laravel/laravel app 12.12.2 \
  --no-interaction --no-plugins --no-scripts --no-dev --prefer-dist --no-audit
test ! -e app/.env
test ! -e app/auth.json
mkdir app/bin
cat >app/bin/worker <<'SH'
#!/bin/sh
set -eu
case "$1" in mail|imports) ;; *) exit 2;; esac
trap 'exit 0' TERM INT
while :; do sleep 1; done
SH
cat >app/routes/console.php <<'PHP'
<?php
use Illuminate\Support\Facades\Schedule;
Schedule::call(function () {
    $log = '/uploads/ticks';
    $tick = intdiv(time(), 60);
    $release = trim(file_get_contents('/app/release'));
    foreach (['start', 'finish'] as $event) {
        if ($event === 'finish') sleep(18);
        $line = sprintf("%d %s %s %.6f\n", $tick, $release, $event, microtime(true));
        if (file_put_contents($log, $line, FILE_APPEND | LOCK_EX) !== strlen($line)) {
            throw new RuntimeException('marker write failed');
        }
    }
})->name('marker')->everyMinute();
PHP
cat >app/router.php <<'PHP'
<?php
header('Content-Type: text/plain');
echo 'ks0312-', trim(file_get_contents('/app/release')), "\n";
PHP
cat >Containerfile <<'DOCKER'
FROM docker.io/library/php@sha256:e885d0e36ecaf21b79f6bcc00f24e1e4015f4822085b0bf837a590247d455a4d
WORKDIR /app
COPY app/ /app/
ENV APP_ENV=testing LOG_CHANNEL=stderr CACHE_STORE=array SESSION_DRIVER=array
COPY release /app/release
USER 65532:65532
ENTRYPOINT []
CMD ["php","-S","0.0.0.0:8080","/app/router.php"]
DOCKER
(cd app
 export APP_ENV=testing CACHE_STORE=array SESSION_DRIVER=array LOG_CHANNEL=stderr
 php artisan --version
 php artisan schedule:list | grep -F marker
 test -s bootstrap/cache/packages.php && test -s bootstrap/cache/services.php || exit 1
 test ! -e .env
 chmod -R a+rX .
 chmod 755 bin/worker)
for v in 1 2; do
  tag="localhost/ks0312-marker:r$v"
  if podman image exists "$tag"; then exit 1; else test "$?" = 1; fi
  printf '%s\n' "$v" >release
  chmod 644 release
  podman build --platform linux/amd64 -t "$tag" .
  test "$(podman image inspect --format '{{.Os}}/{{.Architecture}}' "$tag")" = linux/amd64
  podman save --format oci-archive -o "$R/r$v.tar" "$tag"
done
cd "$R"
shasum -a 256 context/app/composer.lock r1.tar r2.tar >SHA256SUMS
```


### 13. Mac · Reviewer verifies both archives and serves only their pinned bytes

From the registry shell, inspect the OCI descriptors and every content hash.
A single-platform image manifest identifies its platform through its config
blob. Reject a list, an ambiguous descriptor, extra volumes or a different
OS or architecture. Only the exact manifest and blob routes are served.
Keep this terminal open in the foreground through block 22.

```bash
cat >serve.py <<'PY'
from hashlib import sha256
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json, pathlib, re, socket, tarfile
repo = '/v2/ks0312/marker/'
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
R="$HOME/ks0312-registry"
lsof -nP -iTCP:5015 -sTCP:LISTEN
test "$(lsof -nP -iTCP:5015 -sTCP:LISTEN -Fn | sed -n 's/^n//p')" = '127.0.0.1:5015'
cat >"$M/check.py" <<'PY'
import hashlib,json,re,sys,urllib.request
base='http://127.0.0.1:5015/v2/ks0312/marker/'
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
printf '127.0.0.1:5015/ks0312/marker r1=%s r2=%s\n' "$first" "$second" >"$M/images.private"
cat "$R/SHA256SUMS" >>"$M/images.private"
shasum -a 256 "$R/pins" "$M/check.py"
scp "$R/pins" "$M/check.py" "root@$H:/root/ks0312/"
```

Host reviewer, before opening **or reopening** the reverse tunnel.
Compare both hashes with the Mac before executing the checker.
Keelstead allocates temporary container ports from the kernel range.
Exclude that whole range and the local-service range. Inspect all
bindings, including stopped containers. Stop for any conflict.

```bash
sha256sum "$W/pins" "$W/check.py"
read -r first second <"$W/pins"
repo=127.0.0.1:5015/ks0312/marker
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
TLS probe. The first transfer is about 198 MB and counts against the
five-minute private launch limit if left until Launch. Record the pull
times and platforms privately. Stop before registration on any failure.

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

**Mandatory before every Laravel action** in C and D, including each
preview and confirmation, deployment, stage action, restart, promotion,
disable and retirement, run `registry_ok` in the host shell. Require both
original private pins and platforms. Check the listener and tunnel again
after each switch. Never rely on cached layers. Launch, restart, rollback
and active-site restore pull by digest. See [tunnel loss](#tunnel-loss)
before any retry. Keep the same tunnel open until both IDs are retired.

### 16. Host and browser · Register one new local application

Reviewer, define the checks below once. Use the same evidence files through
E. Each browser action is a separate step. Before each accepted write
and after each terminal result, compare the Overview ID, revision, job ID
and state with the host. After success run `note JOB_UUID` once. Capture
preview latency, UTC, release and environment IDs privately. Never
capture request bodies, cookies, passwords, registry destinations in
audit or a HAR. A cancel or preview must create no job. Stop if the
result is uncertain. Do not resubmit with a fresh key.

```bash
app=marker-ks0312.keelstead.test
copy=stage-ks0312.keelstead.test
keelstead site retired >"$W/retired.start"
touch "$W/actions" "$W/targets"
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
  local id=$1
  [[ "$id" =~ ^[a-f0-9-]{36}$ ]]
  test ! -e "$W/job-$id"
  keelstead job status "$id" | tee "$W/job-$id" |
    python3 -c 'import json,sys
j=json.load(sys.stdin)["Job"]
if j["State"]!="succeeded" or j["ID"]!=sys.argv[1]: raise SystemExit("job mismatch")
print(j["ID"],j["Operation"],j["State"],j["Started"],j["Finished"])' "$id"
  printf '%s\n' "$id" >>"$W/actions"
  date -u
}
review_id() {
  local id
  id=$(siteid "$1")
  grep -Fx "$1 $id" "$W/targets"
  keelstead site status "$1"
  timers | cmp - "$W/initial.timers"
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
unused "$app"
unused "$copy"
registry_ok
idle running
free -m
df -h /var/lib/docker /srv
```

Allow for three worker replicas at peak, one scheduler and simultaneous
web, candidate and staging containers. Stop on insufficient capacity.
Register **Docker**, `marker-ks0312.keelstead.test`, port **8080**, health
`/`. No database. Owner verifies all confirmations. Before any data,
record the job, then run on the host.

```bash
remember "$app"
pid=$(siteid "$app")
keelstead site status "$app" | tee "$W/registration"
for line in "Site: $app" 'Type: docker' 'Port: 8080' 'Health: /' 'Revision: 0' \
  "Application: $pid Environment: production"; do grep -Fx "$line" "$W/registration"; done
if grep -q '^Database:' "$W/registration"; then exit 1; fi
up="/srv/keelstead/sites/$pid/$pid/uploads"
release_ok() {
  local domain=$1 n=$2 digest=$3 rev=$4
  registry_ok
  keelstead site status "$domain" >"$W/current-site"
  grep -Fx "Revision: $rev" "$W/current-site"
  grep -Fx "Active image: $repo@$digest" "$W/current-site"
  local response platform
  response=$(localget "$domain")
  test "$response" = "ks0312-$n"
  platform=$(docker image inspect "$repo@$digest" --format '{{.Os}}/{{.Architecture}}')
  test "$platform" = linux/amd64
  docker image inspect "$repo@$digest" --format '{{.Os}}/{{.Architecture}} {{.Id}} {{.RepoDigests}}'
}
```

Approve exactly `127.0.0.1:5015/ks0312/marker` in Edit release. The owner
types the repository, domain and password after checking the permanent
binding. Launch the **first** digest privately, then activate **local**
only. Run `release_ok "$app" 1 "$first" 1`. Check the image digest and
platform without a platform filter on Docker inspect.

Enable **persistent uploads** now so the scheduled work in step 18 can
write its markers. The opt-in is permanent. Check the site and web
container do not restart on save. Explicitly **Restart** at the same
digest to apply the mount. Check Settings and run the following.

```bash
release_ok "$app" 1 "$first" 2
test -d "$up" && test ! -L "$up" || exit 1
test "$(stat -c '%u:%a' "$up")" = 65532:700
found=$(find "$up" -mindepth 1 -print -quit)
test -z "$found"
reloads before-process
```

### 17. Browser and host · Reviewer measures process previews and checks ownership

Keep block 15's per-action check throughout. In Firefox Network record
only UTC, verb, HTTP status and elapsed milliseconds for each preview,
especially `scheduler-enable/preview`. Record the complete request
duration including tunnel latency. A successful preview exercises the
shared 2.5 s preflight. The browser measurement includes transport and
cannot isolate server time. Stop for a timeout or missing evidence.
Use the [action contract](milestones/v0.3.12-actions.md). The owner
confirms the exact domain and reauthenticates for every new process or
settings operation except scale. Record each accepted ID with `note`.

```bash
workers() {
  keelstead site worker "$app" --list | tee "$W/current.groups"
}
containers() {
  docker ps -aq --no-trunc --filter "label=dev.keelstead.site=$pid" \
    --filter "label=dev.keelstead.role=$1"
}
owners() {
  local active sched work c
  active=$(keelstead site status "$app" | awk '/^Active deployment: /{print $3}')
  [[ "$active" =~ ^[a-f0-9-]{36}$ ]]
  workers
  grep -Fx 'mail desired=1 running=1 draining=0' "$W/current.groups"
  grep -F 'state=running draining=false' "$W/current.groups" | grep -F "deployment=$active "
  keelstead site scheduler "$app" --status | tee "$W/current.owner"
  grep -Fx "scheduler: running enabled=true draining=false drain=60s deployment=$active" "$W/current.owner"
  grep -Fx "Scheduler owner: $active" "$W/current.owner"
  sched=$(containers scheduler)
  work=$(containers worker)
  for c in "$sched" "$work"; do
    [[ "$c" =~ ^[a-f0-9]{64}$ ]]
    test "$(docker inspect -f '{{.State.Running}} {{index .Config.Labels "dev.keelstead.candidate"}}' "$c")" = "true $active"
  done
  test "$(docker inspect -f '{{.HostConfig.Init}}' "$sched")" = true
  date -u
}
workers
keelstead site scheduler "$app" --status
```

Check there is no external scheduler or competing owner. In the production
process controls take one action per row. Run `workers` after each and
compare the dashboard to the host. Each running slot must belong to the
active deployment. Require zero draining slots after every settlement.

| Action | Settled running counts |
| --- | --- |
| Enable `mail` using Generic worker, one replica, 30 s drain | mail 1 |
| Enable `imports` the same way | mail 1, imports 1 |
| Scale mail to 2 and confirm without password | mail 2, imports 1 |
| Scale mail back to 1 | mail 1, imports 1 |
| Disable imports normally | mail 1, imports 0 |

Enable **Laravel scheduler** with a **60 s** drain. Confirm the preview
shows `php artisan schedule:work`. Run `owners`. Allow up to two minute
boundaries for the first complete pair. Require one release 1 start and
finish about 18 seconds apart. Compare reload totals with `before-process`,
including the service journal. Expect zero process-related reloads.

```bash
owners
test -f "$up/ticks" && test ! -L "$up/ticks" || exit 1
cat "$up/ticks"
reloads after-process
```

### 18. Browser and host · Activate during the short task

Launch the second digest privately on the same site. Check the ready
candidate ID, exact image, unchanged local release 1 and sole scheduler.
Prepare the local **Activate** confirmation, leaving only submit. The
owner must be ready. In the host shell run the following **before** the
next minute. The watcher detects a fresh start and rechecks the tunnel.
Submit immediately on `SUBMIT NOW`. If time is short, wait for another
start without submitting. Never delay a task to make this work.

```bash
release_ok "$app" 1 "$first" 2
owners
watch_start() {
  local t sample
  t=$(date +%s)
  timeout 80 python3 - "$up/ticks" "$t" <<'PY'
import sys,time
with open(sys.argv[1]) as f:
    f.seek(0,2)
    while True:
        line=f.readline()
        if not line:
            time.sleep(.1)
            continue
        minute,release,event,when=line.split()
        if release=='1' and event=='start' and float(when)>=int(sys.argv[2]):
            print(line.strip())
            break
PY
  registry_ok
  date -u
  echo 'SUBMIT NOW'
  for i in {1..90}; do
    t=$(date -u +%s.%N)
    sample=$(localget "$app") || sample=ERR
    printf '%s %s\n' "$t" "$sample"
    sleep 1
  done | tee "$W/handoff"
}
watch_start
```

While the owner confirms, the host watcher takes 90 local HTTPS samples
over at least 90 seconds. A failed request records `ERR` and sampling
continues. Let the watcher finish even if a request fails. Require the
first task to finish before the new release serves, the scheduler to move
to the new deployment and the next complete pair to show release 2.
Record the activation ID once below.
A late submission, a failed sample or missing overlap leaves the gate
open. Compare the samples with the job times.

After success set `activation` to the accepted job UUID. Wait for a
release 2 finish and run the marker checks between tasks.

```bash
note "${activation:?set the activation job UUID}"
release_ok "$app" 2 "$second" 3
owners
ticks() {
  python3 - "$up/ticks" "$activation" "$W/handoff" <<'PY'
import datetime,pathlib,sqlite3,sys
def require(ok,why):
    if not ok: raise SystemExit(why)
samples=[s.split() for s in pathlib.Path(sys.argv[3]).read_text().splitlines()]
require(not any('ERR' in row for row in samples),'ERR in activation HTTPS samples, gate remains open')
require(len(samples)==90 and all(len(row)==2 for row in samples),'incomplete activation HTTPS samples')
def ts(s):
    require(s.endswith("Z"),"expected UTC")
    base,_,fraction=s[:-1].partition(".")
    return datetime.datetime.fromisoformat(base+"+00:00").timestamp()+float("0."+fraction)
q=sqlite3.connect('file:/var/lib/keelstead/queue.db?mode=ro',uri=True)
[(op,state,submitted,started,finished)]=q.execute(
    'select operation,state,submitted,started,finished from requests where id=?',(sys.argv[2],)).fetchall()
require((op,state)==('activate','succeeded'),'wrong job')
seen=set()
pending=None
pairs=[]
for line in pathlib.Path(sys.argv[1]).read_text().splitlines():
    minute,r,event,when=line.split()
    t=float(when)
    if event=='start':
        require(r in ('1','2') and not pending and minute not in seen and
                int(t//60)==int(minute),'duplicate or invalid start')
        seen.add(minute)
        pending=(minute,r,t)
    else:
        require(event=='finish' and pending and pending[:2]==(minute,r) and 17<=t-pending[2]<60,'invalid finish')
        pairs.append((r,pending[2],t))
        pending=None
require(not pending,'unfinished task')
[(a,b)]=[(a,b) for r,a,b in pairs if r=='1' and a<ts(submitted)<=ts(started)<b<=ts(finished)]
require(any(r=='2' and a2>b for r,a2,b2 in pairs),'missing new scheduler tick')
require(any(a<float(t)<b and v=='ks0312-1' for t,v in samples),'missing old response')
require(any(float(t)>b and v=='ks0312-2' for t,v in samples),'missing new response')
require(all(v in ('ks0312-1','ks0312-2') and (float(t)>b or v=='ks0312-1') for t,v in samples),'early switch')
print(len(seen),'unique completed ticks, overlapping task',a,b,'job',submitted,started,finished)
PY
}
ticks
cp "$up/ticks" "$W/early.ticks"
reloads after-switch
idle running
keelstead audit export >"$W/process.audit"
```

Check each process job against one acceptance and a successful terminal
transition in the private audit. Check for gaps in minute numbers and
explain any missed minute before proceeding. Keep mail and the scheduler
running for D. Coordinate the next approval so the registry stays available.

## D · Settings, promotion and normal shutdown

**Owner approval D.** Continue to run `registry_ok` before each Laravel
operation. Keep both monitors running. No force option or hung-task test
is permitted on this host. Do not proceed to E or F with a scheduler
still enabled or draining.

### 19. Browser and host · Reviewer checks configuration changes

Use only new dummy values. In Settings check the persistent uploads
opt-in from step 16 now reports mounted. Keep `early.ticks` as an
immutable prefix. Check ownership and capture the deployment before
editing.

```bash
release_ok "$app" 2 "$second" 3
owners
grep '^Active deployment:' "$W/current-site" >"$W/before-settings"
prefix_ok() {
  head -n "$(wc -l <"$W/early.ticks")" "$up/ticks" | cmp - "$W/early.ticks"
}
prefix_ok
reloads before-settings
```

Perform six separate writes, recording each accepted ID. Add setting
`TRIAL`, edit it, remove it, add setting `ONLY_PROD`, add secret `BOTH`
and rotate it. Use distinct harmless values for each save. Check each
preview hides values, each successful save changes the saved configuration
and leaves active configuration unchanged. A replacement field must open
empty. Check the deployment, worker and scheduler are unchanged.

```bash
keelstead site env list "$app" | tee "$W/prod.pending"
grep -F 'Pending: true' "$W/prod.pending"
release_ok "$app" 2 "$second" 3
grep '^Active deployment:' "$W/current-site" | cmp - "$W/before-settings"
owners
reloads after-settings
```

Require zero reloads during saves. Explicitly restart after a finish marker.
Wait for the job, then check the new production configuration. Require
matching active and saved revisions and no `TRIAL`, staging-only key
or displayed value.

```bash
names_ok() {
  local name=$1 only=$2 absent=$3
  keelstead site env list "$name" >"$W/$only.names"
  grep -F 'Pending: false' "$W/$only.names"
  grep -Fx "$only=********" "$W/$only.names"
  grep -Fx 'BOTH=********' "$W/$only.names"
  if grep -Eq "^(TRIAL|$absent)=" "$W/$only.names"; then exit 1; fi
}
release_ok "$app" 2 "$second" 4
names_ok "$app" ONLY_PROD ONLY_STAGE
owners
prefix_ok
reloads after-restart
```

### 20. Browser and host · Reviewer proves staging isolation

Run `unused "$copy"`. From production Staging prepare and create a private
copy named `stage-ks0312.keelstead.test`. Choose no database, empty
uploads, manual expiry and blocked outbound connections. Record each
accepted job. Confirm the application and environment IDs before edits.

```bash
remember "$copy"
sid=$(siteid "$copy")
test "$sid" != "$pid"
keelstead site status "$copy" | grep -Fx "Application: $pid Environment: staging"
stUp="/srv/keelstead/sites/$pid/$sid/uploads"
empty_copy() {
  test -d "$stUp"
  test ! -L "$stUp"
  test ! "$stUp" -ef "$up"
  local found
  found=$(find "$stUp" -mindepth 1 -print -quit)
  test -z "$found"
  prefix_ok
}
empty_copy
keelstead site env list "$copy" >"$W/stage.initial"
if grep -Eq '^(TRIAL|ONLY_PROD|BOTH)=' "$W/stage.initial"; then exit 1; fi
```

Check the managed staging controls. Separately approve the same exact
repository on the copy. **Update staging** with the second digest and
activate locally. Run `release_ok "$copy" 2 "$second" 1`. In the copy
add setting `ONLY_STAGE` and secret `BOTH` with different dummy values.
Require pending changes only on staging. Launch the **first** digest on
the copy and activate it locally to apply those changes. Require the
copy has only a web container, no worker or scheduler and no upload markers.

```bash
release_ok "$copy" 1 "$first" 2
names_ok "$copy" ONLY_STAGE ONLY_PROD
empty_copy
test "$(docker ps -aq --filter "label=dev.keelstead.site=$sid" | wc -l)" -eq 1
release_ok "$app" 2 "$second" 4
names_ok "$app" ONLY_PROD ONLY_STAGE
owners
reloads before-promotion
```

### 21. Browser and host · Reviewer checks promotion, then owner approves each retirement

Run checks with **No pending migrations**. Confirm the tested staging
digest and production revision 4. The comparison must show only
`ONLY_PROD` on production and `ONLY_STAGE` on staging, neither the shared
name nor values, hashes or managed overrides. Production keeps its settings
and uploads. After a finish marker, the owner confirms the exact target
and password. Promote once. Record the job, both deployment IDs and the
verified safety backup ID and ciphertext hash privately.

```bash
release_ok "$app" 1 "$first" 5
owners
names_ok "$app" ONLY_PROD ONLY_STAGE
names_ok "$copy" ONLY_STAGE ONLY_PROD
empty_copy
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
reloads after-promotion
tail -n 6 "$up/ticks"
```

Wait for a **new** release 1 pair after the promotion. On rc.4 use
**Disable scheduler** between tasks. Wait for a normal drain. Then
disable mail normally. Record both jobs. Require no owner, process or
drain and a stable log across a full minute. If a task fails to drain,
stop and investigate on rc.4. Never force it or remove the container.

```bash
keelstead site scheduler "$app" --status | tee "$W/disabled"
grep -F 'enabled=false draining=false' "$W/disabled"
grep -Fx 'Scheduler owner: none' "$W/disabled"
workers
remaining=$(containers scheduler)
test -z "$remaining"
remaining=$(containers worker)
test -z "$remaining"
ticks
prefix_ok
cp "$up/ticks" "$W/stopped.ticks"
sleep 65
cmp "$up/ticks" "$W/stopped.ticks"
reloads after-disable
review_id "$copy"
```

Check no process-only reload. The owner approves removal of the exact
private ID. Use **Remove staging** on the copy and record the job.
Run `retired_id "$copy"` then `review_id "$app"`. Obtain **separate**
owner approval for this production fixture ID and retire it via Settings.
Keep the reverse forward open for both actions. No purge.

```bash
retired_id "$app"
retired_id "$copy"
registry_ok
for target in "$pid" "$sid"; do
  remaining=$(docker ps -aq --filter "label=dev.keelstead.site=$target")
  test -z "$remaining"
done
cmp "$up/ticks" "$W/stopped.ticks"
keelstead audit export >"$W/retired.audit"
idle running
reloads after-retirement
```

Review the synthetic jobs, operator audit and agent journal privately
for any disclosure of the dummy values, including deleted and rotated
values. Check submitted, accepted and terminal IDs against `actions`.
Correlate reloads with additions and removals of hostnames separately.

### 22. Mac and host · Reviewer closes only the registry forward

After both retirements, Ctrl-C the foreground SSH command from block 15.
Keep the console and monitors open. On the host verify closure.

```bash
registry_closed() {
  local listeners
  listeners=$(ss -H -ltnp 'sport = :5015')
  test -z "$listeners"
}
registry_closed
date -u
```

Stop the foreground registry on the Mac with Ctrl-C. In the primary
Mac shell check the listener and retained files.

```bash
if lsof -nP -iTCP:5015 -sTCP:LISTEN; then exit 1; fi
(cd "$R"; shasum -a 256 -c SHA256SUMS; cat pins)
```

Record closure time and both pins privately. Leave the data intact.
If E is skipped, continue to F only with owner approval.

## E · Optional public proxy, previously D5–D6

**Owner decision E at rehearsal time.** If declined or prerequisites are
missing, record D5 and D6 as skipped, leave the public evidence gap open
and go to F. Only this gate can use a public hostname. Require a new,
dedicated production name with owner-controlled DNS pointing only here,
a separate approved HTTPS origin with a unique harmless fixed response
and valid TLS, and an agreed DNS cleanup plan. Never publish a stage,
management endpoint or any of the earlier responders. No changes to the
three protected names. See [the original cases](REHEARSAL-v0.3.10.md).

### 23. Mac and browser · Reviewer, owner approves D5

```bash
if test -z "${public:-}"; then read -r -p 'Approved disposable public domain: ' public </dev/tty; fi
if test -z "${origin:-}"; then read -r -p 'Approved origin hostname: ' origin </dev/tty; fi
for name in "$public" "$origin"; do
  [[ "$name" =~ ^[a-z0-9][a-z0-9.-]+[.][a-z]+$ ]]
  case "$name" in *.test|*.localhost|hello.keelstead.dev|purge-ks037.*) exit 1;; esac
  dig +short "$name" A
  dig +short "$name" AAAA
done
test "$origin" != "$public"
fetch() { curl --noproxy '*' -fsS --max-time 15 "https://$1/"; }
fetch "$origin" >"$M/https.marker"
test -s "$M/https.marker"
shasum -a 256 "$M/https.marker"
```

Compare addresses, TLS identity and marker with the owner's supplied
values. Check both names against the active and retired lists. On the host
set `public` to the same approved name and run `unused "$public"` before
registration. Register only that proxy, run `remember "$public"` and
record the job. Use `note` for every accepted E action. Approve the exact
HTTPS origin and verify its pin, launch privately, check no route yet,
then activate publicly. Require trusted TLS and
`fetch "$public" | cmp - "$M/https.marker"` on the Mac. If D6 is declined,
record that gap and go straight to the approved retirement below.

### 24. Host, browser and Mac · Separate owner approval for D6

On the host inspect the first four outputs before starting the responder.
Require port 18114 free, outside the temporary range and unclaimed by
Docker or another approved origin. Stop if any check is inconclusive.

```bash
read -r low high </proc/sys/net/ipv4/ip_local_port_range
(( high < 10000 || low > 19999 ))
docker ps -a --no-trunc --format '{{.ID}} {{.Ports}}'
ss -ltnp
responder() {
  local p=$1 unit="ks0312-$1.service"
  [[ "$p" =~ ^1811[1-4]$ ]]
  test "$(systemctl show -p LoadState --value "$unit")" = not-found
  test -z "$(ss -H -ltn "sport = :$p")"
  systemd-run --unit="$unit" --collect --property=DynamicUser=yes \
    --property=NoNewPrivileges=yes --property=ProtectHome=yes \
    /usr/bin/python3 -I -B -c '
from http.server import BaseHTTPRequestHandler,HTTPServer
import sys
port=int(sys.argv[1])
class Marker(BaseHTTPRequestHandler):
    def log_message(self,*args): pass
    def do_GET(self):
        data=("ks0312-"+str(port)+"\n").encode()
        self.send_response(200)
        self.send_header("Content-Type","text/plain")
        self.send_header("Content-Length",str(len(data)))
        self.end_headers()
        self.wfile.write(data)
HTTPServer(("127.0.0.1",port),Marker).serve_forever()
' "$p"
  sleep 1
  systemctl show -p MainPID -p InvocationID "$unit" | tee "$W/$p.unit"
  check_responder "$p"
}
check_responder() {
  local p=$1 unit="ks0312-$1.service"
  systemctl is-active "$unit"
  systemctl show -p MainPID -p InvocationID "$unit" | cmp - "$W/$p.unit"
  test "$(ss -H -ltn "sport = :$p" | awk '{print $4}')" = "127.0.0.1:$p"
  ss -H -ltnp "sport = :$p" | grep -F "pid=$(systemctl show -p MainPID --value "$unit"),"
  test "$(curl --noproxy '*' --max-time 5 -fsS "http://127.0.0.1:$p/")" = "ks0312-$p"
}
end_responder() {
  check_responder "$1"
  systemctl stop "ks0312-$1.service"
  test -z "$(ss -H -ltn "sport = :$1")"
}
responder 18114
check_responder 18114
keelstead site status "$public"
```

Approve `http://127.0.0.1:18114` on this disposable proxy only. Launch
privately. Check **Publish local service**, exact domain, port, public
visibility, warning and unchecked acknowledgement. Cancel once. Confirm
unchanged revision, no publish job and the HTTPS marker. Recheck
`check_responder 18114` immediately before each switch to loopback. Have
the owner acknowledge, type the domain and reauthenticate. Follow this
sequence, waiting for each terminal result and checking the next revision.

| Browser action | Mac check after the switch |
| --- | --- |
| Publish the local marker | `test "$(fetch "$public")" = ks0312-18114` |
| Launch and activate the approved HTTPS origin | `fetch "$public" \| cmp - "$M/https.marker"` |
| Guarded rollback to loopback exactly once, with fresh confirmation | `test "$(fetch "$public")" = ks0312-18114` |
| Explicit launch and activation back to HTTPS | `fetch "$public" \| cmp - "$M/https.marker"` |

Check the publish audit events. Only after HTTPS is restored, run
`end_responder 18114` on the host and recheck the external HTTPS marker.
For either public path use `review_id "$public"`, obtain separate owner
confirmation, retire only that ID, record the job, run `retired_id "$public"`,
then have the owner retire the test
DNS record. Record the DNS result. Do not remove an upstream still in use.

## F · Current-history return and close

**Owner approval F** starts on rc.4 and covers both swaps, the single queued backup and final
checks. Resolve any missing evidence first. No destructive work while on
the older reader. Never substitute the earlier `baseline` databases.

### 25. Browser, Mac and host · Owner signs out, reviewer reconciles

Confirm Activity and both histories for the recorded actions before
sign-out. Verify protected content clears. Stop the SSH tunnel with Ctrl-C
and close the dedicated profile. Keep both monitors running. On the host
disable management, check the three original sites and pause.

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
remaining=$(containers scheduler)
test -z "$remaining"
remaining=$(containers worker)
test -z "$remaining"
cmp "$up/ticks" "$W/stopped.ticks"
reloads before-return
freeze
keelstead audit export >"$W/after-tests.audit"
```

Do not return to v0.3.11 unless the Laravel scheduler drained normally
on rc.4, both fixtures are retired, the registry port is closed and all
history is settled. Compare the audit and recorded IDs privately. Check
one acceptance and one successful final transition for each job, the
expected password verifications and no secrets or raw destinations.
Require unchanged prior retired identities and original routes.

```bash
ledger() {
  python3 - "$W" "${1:-}" <<'PY'
import hashlib,json,pathlib,sqlite3,sys
root=pathlib.Path(sys.argv[1])
extra=sys.argv[2]
before=(root/"before-console").read_text().splitlines()
base={s.split()[1] for s in before if s.startswith("job ")}
counts={s.split()[0]:int(s.split()[1]) for s in before if s.startswith(("requests ","api_actions "))}
ids=(root/"actions").read_text().splitlines()
entries=[s.split() for s in (root/"targets").read_text().splitlines()]
targets={env for name,env in entries}
def require(ok,why):
    if not ok: raise SystemExit(why)
require(len(base)==counts["requests"] and extra not in base.union(ids),"baseline or backup ID")
require(len(targets)==len(entries)==len({name for name,env in entries}),"target ledger")
require(ids and len(set(ids))==len(ids) and not base.intersection(ids),"action ledger")
q=sqlite3.connect("file:/var/lib/keelstead/queue.db?mode=ro",uri=True)
q.execute("pragma query_only=on")
q.execute("begin")
require(q.execute("select count(*) from requests where finished='' or payload is not null").fetchone()==(0,),"unsettled or retained payload")
jobs={r[0] for r in q.execute("select id from requests")}
require(jobs==base.union(ids).union([extra] if extra else []),"job set changed")
actions={r[0] for r in q.execute("select job from api_actions")}
require(actions-base==set(ids) and len(actions & base)==counts["api_actions"],"action set changed")
if extra:
    require(q.execute("select operation,actor,state from requests where id=?",(extra,)).fetchall()
            ==[("backup","local-root","succeeded")],"unexpected return job")
for key in ids:
    [(op,state,actor,env,binding)]=q.execute("""select r.operation,r.state,r.actor,a.environment,r.binding
      from requests r join api_actions a on a.job=r.id where r.id=? and a.actor=r.actor
      and a.operation=r.operation and a.state=r.state and a.fingerprint=r.fingerprint
      and a.outcome=r.result and r.finished<>''""",(key,)).fetchall()
    b=json.loads(binding)
    require(state=="succeeded" and env in targets and b.get("Action"),key+" binding")
    events=q.execute("select event,outcome from audit where job=? and request=? and actor=?",
                     (key,key,actor)).fetchall()
    require(sum(e==op+".accepted" for e,_ in events)==1 and
            events.count((op+".transition",state))==1,key+" audit")
    pair=b.get("Pair")
    if op.startswith("stage-") and op!="stage-prepare":
        side="Production" if op in ("stage-create","stage-seed","stage-promote") else "Stage"
        require(pair and pair[side]==env and pair["Signature"] and pair["Production"] in targets and
                pair["Stage"] in targets and pair["Production"]!=pair["Stage"],key+" pair")
    print(key,op,env,pair["Baseline"] if pair else "-")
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
`before-console` sets plus one row in requests and api_actions for
each distinct ID in `actions`. A preview, cancellation before submission,
retry or manual backup adds no job. Only the queued backup in block 27
adds one further request. Exclude just that ID from later comparison
hashes. Inspect the operator, audit sequence and coverage separately
using `witness`. Check every signature and paired association survives.

### 26. Host → Mac → host · Reviewer and owner return to final v0.3.11

Use the same handoffs as blocks 6–8. Stop between blocks until the owner
confirms the manifest and the control checksum matches the host.

```bash
protect returned rc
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

Check the retired Docker copy from D. Require that exact ID and its
promotion blocker. A different blocker alone is insufficient. Keep
management closed. Confirm all prior terminal jobs are unchanged.
v0.3.11 may display new operations as **Other**. It must not execute
them. Compare old and current status for each recorded action. Use
only the read-only purge preview, never confirmation.

### 27. Host · Reviewer submits one new full backup on v0.3.11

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

### 28. Mac owner → host reviewer · Verify the new set, then reinstall rc.4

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
across the two readers is covered by the [real-job lab](milestones/v0.3.12.md).
Do not extract browser keys or resubmit retired actions.

### 29. Host reviewer → Mac owner · Final checks and verified backup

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
verify_set final
```

Expect v0.3.12-rc.4 and dashboard `39d0ddf3…`, inventory 27, queue 6,
exactly the recorded action delta plus one
queued backup, no replay or lost jobs, clean doctor, dispatch running,
management off, 9443 closed, no timers and all original sites unchanged.
The final set contains a full backup and receipt only.

### 30. Mac · Reviewer closes monitoring and reports

After final owner verification stop both foreground monitors with Ctrl-C.
Confirm no monitor remains on the host. In the primary Mac shell run the
following and review both the raw logs and summary.

```bash
scp "root@$H:/root/ks0312/local.log" "$M/local.log"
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

### Tunnel loss

Existing containers keep running if the registry tunnel drops. Stop
the gate. Record UTC, the last known good checks, job IDs, active and
candidate deployments, marker tail and listener state. Do not classify
a transport failure as a product failure without evidence. Do not restart
containers or resubmit. Confirm both processes on the Mac. If the
registry itself stopped, restart it in a foreground Mac shell from the
**same** immutable files after checking the recorded hashes and pins.

```bash
cd "$HOME/ks0312-registry"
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
- The promotion safety archive captures the pre-switch production site
  on release 2 with release 1 in history. It and any other capture with a live
  Laravel environment depend on the registry for that environment.
  Record the archive IDs with both image pins. Backups do not contain
  image layers. Before a restore involving these releases, rollback or
  deploy, restore the same loopback endpoint, check `registry_ok` and
  verify the exact digests. This applies to recovery on a replacement
  host too, with separate approval.
- `returned`, the queued archive, `reinstall` and `final` follow retirement.
  Retired history and retained data may still reference these digests.
  There is no live Laravel deployment to pull for the ordinary return.
  Do not infer that older restores can dispense with the images.
- Keep both AMD64 archives, registry data, pins, lockfile, hashes and
  evidence on the Mac. Keep the synthetic sites' retained files, promotion
  links, all recovery sets and both Laravel images on the VPS alongside
  the two nginx images. No prune, purge or evidence deletion. Present
  the owner with IDs, database and file coverage, dependencies, retention
  and space before any separate cleanup decision. A blocker always stands.
