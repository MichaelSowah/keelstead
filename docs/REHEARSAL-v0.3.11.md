# v0.3.11 VPS rehearsal

**For review. No live permission is implied.** Follow the six [approved gates](milestones/v0.3.11-plan.md#vps-rehearsal-gates).
The reviewer is the sole executor on the host and runs the monitors. The owner
approves **each gate separately**, including A before any connection, enters
every password and typed confirmation, and verifies the encrypted sets on the
Mac. Hand over the browser or terminal for these steps. The author stays off
the host. Keep the checkout fixed and evidence private. Use UTC throughout.

**Run status.** The reviewer completed A–D on rc.2 and paused after
the owner found dashboard faults. **Start at [Continuation on rc.3](#continuation-on-rc3)**.
Blocks 1–23 document the earlier run, with corrections to 13, 16 and 18.
Do not repeat those gates. The continuation keeps the current queue and
inventory through a return to final v0.3.10 and finishes on v0.3.11-rc.3.

The original run started on v0.3.10-rc.3, established final v0.3.10 and
installed v0.3.11-rc.2. Queue 6 and inventory 27 throughout. No reboot,
schema work, queue export, session automation, crash injection, purge or waiver. Only new
synthetic `.test` names are in scope, except the separately approved public
production proxy in E. Never change either hello site, `purge-ks037` or any
existing active or retired resource. Do not reuse the reviewer's lab folder
`~/ks0311-review`.

| Gate | Steps | Evidence needed to proceed |
| --- | --- | --- |
| [A](#a--establish-final-v0310) | 1–8 | Monitors running, `pre` verified twice, final v0.3.10 paused |
| [B](#b--install-rc2) | 9–11 | Public source, `baseline` verified twice, rc.2 serving through the tunnel |
| [C](#c--console-and-production-fixture) | 12–14 | Both memory controls and restart checked on one synthetic site |
| [D](#d--private-staging-and-promotion) | 15–23 | Three promotions, safety receipts, refusals, progress, data checks and retirements |
| [R1](#r1--verify-and-install-rc3) | After D | Drift checked, prior-rc3 verified twice, rc.3 running |
| [R2](#r2--recheck-the-dashboard) | Before E | Dashboard rechecked, static promotion verified, three new IDs retired |
| [E](#e--optional-public-proxy-previously-d5d6) | 24–25 | Separate public decisions and results, or explicit skips |
| [F](#f--current-history-return-and-close) | 26–31 | `returned`, `reinstall` and `final` verified twice, current history, original sites, monitor report |

“Verified twice” means host ciphertext verification by the reviewer and
off-host verification of the decrypted manifest by the owner. Each swap
also needs a verified offline control set. That set contains `/etc/keelstead`
and **never leaves the host**, even encrypted. Only its checksum is copied.
See [stop and recovery rules](#stop-and-recovery-rules) before starting.

Run each numbered block separately. Use one persistent root Bash on the host
and one Bash in the reviewed local dev checkout on the Mac. Keep these shells
for the functions below. On any failure **stop**, including unexpected output,
a missing approval or a lost shell. Do not rerun setup over existing files.
The monitor and tunnel blocks use extra terminals. Open the reviewer
host shell with `ssh -t root@keelstead-vps 'bash --noprofile --norc -i'`
after approval A for the original run or R1 for the continuation.
Use `/bin/bash` on the Mac. Without a reviewer terminal,
pass the two digest values as `first` and `second`, call `note JOB_UUID`
and set `public` and `origin` explicitly instead of using the corresponding
input prompts. The owner must run block 7 personally in the primary Mac
terminal. For a separate owner shell first set `H=keelstead-vps`,
`M="$HOME/ks0311-live"`, `set -euo pipefail` and `umask 077` in the
same fixed checkout. Keep that shell for later calls to `verify_set`.
Use a known host key,
an encrypted Mac volume and an approved root SSH alias. Keep command tracing
off. For the original run check space for five full recovery sets, safety and queued
backups, test images, seed scratch and retained files before starting.

## A · Establish final v0.3.10

**Owner approval A** covers baseline reads, monitors, the freeze, protected
copies and the final v0.3.10 install. Review the [last live record](milestones/v0.3.10.md#vps-rehearsal)
first. The recovery identity and previously confirmed [key export](INSTALLATION.md#4-download-and-confirm-recovery)
must be available to the owner. Verify the export decrypts privately before
any swap. Leave all previous sets intact.

### 1. Host · Reviewer, read only

```bash
set -euo pipefail
umask 077
export LC_ALL=C TZ=UTC
W=/root/ks0311
D=/var/lib/keelstead
CA=/var/lib/caddy/.local/share/caddy/pki/authorities/local/root.crt
test "$(id -u)" = 0
test ! -e "$W" && test ! -L "$W" || exit 1
test "$(uname -m)" = x86_64
. /etc/os-release
test "$VERSION_ID" = 24.04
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
  test -z "$(ss -H -ltn 'sport = :9443')"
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
keelstead recovery status
keelstead site list
keelstead backup history
keelstead doctor
sha256sum /etc/caddy/Caddyfile
docker ps -a --no-trunc --format '{{.ID}} {{.Names}} {{.State}}' | sort
```

Expect the three rc.3 versions, dashboard `9711fb5b…`, a healthy agent,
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

Expect inventory 27, queue 6, 320 jobs and 29 actions. Compare the audit
sequence and stable operator identity. Treat any unexpected difference as a stop.

### 3. Mac · Reviewer, verify the two existing program sets

Use the saved approved alias. Check the local release and candidate source
commits. The owner authorizes publication separately. No push is performed
by this guide.

```bash
set -euo pipefail
umask 077
export PYTHONDONTWRITEBYTECODE=1
H=keelstead-vps
M="$HOME/ks0311-live"
test ! -L "$M"
mkdir -m 700 "$M"
df -h "$M"
git diff --exit-code d3f5db0 HEAD -- ':!docs' ':!README.md'
test -z "$(git status --porcelain)"
test "$(git rev-parse 'v0.3.10^{}')" = d0b8c897d32d29ddbfbae205f53307cd0192d49c
cat >"$M/packages" <<'LIST'
old v0.3.10-rc.3 5b70e3c7f191db3770ba39d5be51d45ff9d004a2 a6896969607cf0ea95d96a04ae5173127a2045e3a488af79c50fed245a8517ad 9711fb5b9da9a7d2856ae3dc96075bb1d8d658265ffee3f533d69ca661ccb749
base v0.3.10 d0b8c897d32d29ddbfbae205f53307cd0192d49c 218f08e1fb2fe36df8fb0cc537e48c2ec53e3282ac092a67d775570095cfbe82 a70d84dab5fbb124d9d4165c94c82d1d83f913887d14ccd1c290c98424dea8ea
rc v0.3.11-rc.2 d3f5db0e618870506f26f9de822dd7324f0d4123 d7db2fcd2c70fb4ddbd03e454e552577e4ec451d09b587d9c561ac44d0997e60 60a723eb1b1646440935f4ebe882cc7212e647d117e426dc39dcf653fd863bca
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
M="$HOME/ks0311-live"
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
scp "$M"/{monitor,packages,old.tgz,base.tgz} "root@$H:/root/ks0311/"
```

Host shell, then open a dedicated second reviewer terminal for the host monitor.

```bash
sha256sum "$W/packages"
```

Check the hash against block 3 and inspect `monitor` before running it.
Start the second terminal from the Mac. Watch both logs continuously, even
during each program swap. Require 200s and investigate gaps over ten seconds.

```bash
ssh -t root@keelstead-vps 'umask 077; cd /root/ks0311 && bash monitor local.log --cacert /var/lib/caddy/.local/share/caddy/pki/authorities/local/root.crt --resolve hello.keelstead.test:8443:127.0.0.1 https://hello.keelstead.test:8443/'
```

### 5. Host · Reviewer verifies payloads and survivors

```bash
bins=(keelstead keelstead-agent keelstead-api)
payload() (
  local v rev sum dash b
  read -r key v rev sum dash < <(awk -v k="$1" '$1==k' "${payloadPins:-$W/packages}")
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
    var/lib/keelstead/queue.db "root/ks0311/$1/audit.jsonl")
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
  sha256sum id >>SHA256SUMS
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
  local p="$M/$1" src="root@$H:/root/ks0311/$1" id key f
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

### 8. Host · Reviewer installs final v0.3.10 after owner verification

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

Expect three v0.3.10 versions, API dashboard `a70d84da…`, identical state
after the swap, healthy sites and management off. Leave dispatch paused
for B. If pausing the session here, obtain approval to `resume` on final
v0.3.10 and repeat the freeze before B.

## B · Install rc.2

**Owner approval B.** Confirm the separate owner-approved push of `dev`
has completed. Anonymous access to the exact dashboard source is required
before transferring the candidate. The reviewer does not publish anything.

### 9. Mac · Reviewer checks public source and package

```bash
rev=d3f5db0e618870506f26f9de822dd7324f0d4123
remote=$(git ls-remote --exit-code https://github.com/MichaelSowah/keelstead.git refs/heads/dev | awk '{print $1}')
git merge-base --is-ancestor "$rev" "$remote"
curl -qfsSL "https://github.com/MichaelSowah/keelstead/tree/$rev" -o /dev/null
package rc
python3 scripts/package_release.py arm64 verify \
  bin/v0.3.11-rc.2/keelstead-v0.3.11-rc.2-linux-arm64.tar.gz "$rev" \
  9b43b324a0dcfe3c86c1b872e4376730ef1288fae543d431224f9f24109e6f52
scp "$M/rc.tgz" "root@$H:/root/ks0311/"
```

If the public tip is unknown locally, stop for source verification. Do not
alter the checkout to force a match.

### 10. Host · Reviewer, then Mac owner, then host reviewer

Run these blocks in order, handing off after each. Verify the new recovery
point made by final v0.3.10 independently of `pre`.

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

Expect rc.2, dashboard `60a723eb…`, unchanged schemas and no job replay.
Only the management block may now differ in Caddy. Keep other producers frozen.

### 11. Mac · Reviewer holds the tunnel, owner signs in

In another Mac terminal run the first two commands and compare the CA
fingerprint with block 10 **before** opening the tunnel.

```bash
scp root@keelstead-vps:/var/lib/caddy/.local/share/caddy/pki/authorities/local/root.crt "$HOME/ks0311-live/review.crt"
openssl x509 -in "$HOME/ks0311-live/review.crt" -outform DER | shasum -a 256
```

```bash
ssh -N -o ExitOnForwardFailure=yes -o ServerAliveInterval=30 \
  -L 127.0.0.1:9443:127.0.0.1:9443 root@keelstead-vps
```

Use a dedicated Firefox profile with [profile-only trust](INSTALLATION.md#reach-the-probe-from-a-workstation).
Use the exact printed `https://ks-….localhost:9443` origin. Never trust this
root system-wide. The owner signs in manually. Check Source opens the
reviewed commit, the original sites and activity match, and no mutation
appears from navigation. Do not record passwords, cookies, headers, tokens,
request payloads or private destinations.

## C · Console and production fixture

**Owner approval C** covers only the new local fixture below, its synthetic
database, uploads and the reviewed resource budget. The reviewer drives
the UI. The owner enters every typed confirmation and password, including
deliberate mismatches. Use this division throughout D and E too.

### 12. Host · Reviewer checks the proposed test names

```bash
app=app-ks0311.keelstead.test
empty=empty-ks0311.keelstead.test
masked=masked-ks0311.keelstead.test
fresh=fresh-ks0311.keelstead.test
static=static-ks0311.keelstead.test
stStatic=static-stage-ks0311.keelstead.test
proxy=proxy-ks0311.keelstead.test
stProxy=proxy-stage-ks0311.keelstead.test
keelstead site list >"$W/live.start"
keelstead site retired >"$W/retired.start"
python3 - "$W/live.start" "$W/retired.start" <<'PY'
import pathlib,sys
if any("ks0311" in pathlib.Path(p).read_text().lower() for p in sys.argv[1:]):
    raise SystemExit("name already used")
PY
repo=docker.io/nginx/nginx-unprivileged
docker image ls --digests --no-trunc "$repo"
if test -z "${first:-}" || test -z "${second:-}"; then
  read -r -p 'Approved 1.30.9 sha256:… and 1.31.11 sha256:…: ' first second </dev/tty
fi
for digest in "$first" "$second"; do
  [[ "$digest" =~ ^sha256:[0-9a-f]{64}$ ]]
  docker image inspect "$repo@$digest" --format '{{.Os}}/{{.Architecture}} {{.Id}} {{.RepoDigests}}'
done
test "$first" != "$second"
siteid() {
  local id
  id=$(keelstead site status "$1" | awk '/^ID: /{print $2}') || return 1
  [[ "$id" =~ ^[a-f0-9-]{36}$ ]] || return 1
  printf '%s\n' "$id"
}
note() {
  local id=${1:-}
  if test -z "$id"; then read -r -p 'Accepted dashboard job UUID: ' id </dev/tty; fi
  [[ "$id" =~ ^[a-f0-9-]{36}$ ]]
  if test -f "$W/actions" && grep -Fxq "$id" "$W/actions"; then
    keelstead job status "$id"
    return
  fi
  keelstead job status "$id" | tee "$W/job-$id"
  printf '%s\n' "$id" >>"$W/actions"
}
```

Confirm the two distinct Linux AMD64 images against the prior approved
digests, registry availability, port 8080, GET `/`, shell and sleep support.
Never select by tag alone or pass a platform filter to inspect. If either
fixture is unavailable, stop for a reviewed replacement. Check space for
production, a candidate, staging, worker and scheduler together.

**For each accepted browser action from here on**, wait for the terminal
result, run `note` once on the host and compare the ID, operation, target,
state and revision with Activity and site status. Expect success. Record
UTC, environment and release IDs privately. Cancel, preview, validation
and denied checks must add zero requests. Never retry an uncertain write
with a new key. Keep the browser on the initiating tab through progress
and result. Require refreshed values there after closing the dialog.

### 13. Browser, then host · Reviewer and owner create synthetic data

Use **Add Application** → Docker, `app-ks0311.keelstead.test`, port 8080,
health `/`. Cancel once. Then register and open Overview. Require a new
UUID, no deployment or database, revision zero. Before adding data, check
the registered domain, type and port on the host. The port cannot be
changed after registration. On any mismatch stop and record the UUID for
separate owner-approved retirement. Do not provision the incorrect site.

```bash
keelstead site status "$app" | tee "$W/registered"
grep -Fx 'Site: app-ks0311.keelstead.test' "$W/registered"
grep -Fx 'Type: docker' "$W/registered"
grep -Fx 'Port: 8080' "$W/registered"
grep -Fx 'Revision: 0' "$W/registered"
pid=$(siteid "$app")
printf '%s %s\n' "$app" "$pid" >"$W/targets"
```

Compare the recorded ID with the dashboard. Only then provision this fixture.

```bash
test "$(siteid "$app")" = "$pid"
keelstead database create "$app" orders
keelstead site uploads "$app" --enable
database() {
  python3 - "$1" "$2" <<'PY'
import sqlite3,sys,uuid
db=sqlite3.connect("file:/var/lib/keelstead/keelstead.db?mode=ro",uri=True)
[(key,)]=db.execute("""select d.id from databases d join sites s on d.site_id=s.id
  where s.domain=? and s.id=? and d.name='orders'""",sys.argv[1:]).fetchall()
print("ks_"+uuid.UUID(key).hex)
PY
}
sql() {
  [[ "$1" =~ ^ks_[0-9a-f]{32}$ ]]
  runuser -u postgres -- psql -XqAt -v ON_ERROR_STOP=1 -d "$1" -c "$2"
}
prodDB=$(database "$app" "$pid")
sql "$prodDB" "SET ROLE ${prodDB}_ddl; CREATE TABLE customers(email text); INSERT INTO customers VALUES ('before')"
test "$(sql "$prodDB" 'SELECT email FROM customers')" = before
```

Reload the app. Under Approved sources, review `docker.io/nginx/nginx-unprivileged`.
Check the permanent binding warning. Mistype the domain, then the repository
separately. Expect no complaint mid-entry, a specific message on leaving the
wrong field and no submit. Correct both and approve with fresh verification.
**Deploy privately** using the first immutable digest. Compare the candidate
and container image ID to block 12. Activate **local** only.

### 14. Host and browser · Reviewer verifies memory through both entry points

```bash
webid() {
  docker ps --no-trunc --filter "label=dev.keelstead.site=$1" \
    --format '{{.ID}} {{.Label "dev.keelstead.role"}}' |
    awk 'NF==1{n++;print $1} END{exit n!=1}'
}
liveapp() {
  local c
  test "$(siteid "$app")" = "$pid"
  c=$(webid "$pid")
  test "$(docker inspect -f '{{.Image}}' "$c")" = "$(docker image inspect -f '{{.Id}}' "$repo@$1")"
  test "$(docker inspect -f '{{.HostConfig.Memory}}' "$c")" = "$(($2*1024*1024))"
  keelstead site status "$app"
  localget "$app" | sha256sum
}
original=$(webid "$pid")
liveapp "$first" 256
up="/srv/keelstead/sites/$pid/$pid/uploads"
test -d "$up" && test ! -L "$up" || exit 1
marker() (
  set -C
  printf '%s\n' "$1" >"$up/$1"
  chown 65532:65532 "$up/$1"
)
marker before
```

1. In Settings → Runtime settings → Edit try the disabled port and health
   fields and other dimmed controls. Expect **Not connected yet**, no edit,
   changed value, local success or POST. Try an invalid memory value, then
   320 MiB. Review the old and new limit and cancel. Repeat and confirm.
   Expect one `memory` job, configured 320 pending, live 256, no private
   candidate or **Candidate saved**. Verify `liveapp "$first" 256` and
   `test "$(webid "$pid")" = "$original"`.
2. Use the separate **Change memory** action for 384 MiB within budget.
   Require the same review and one more `memory` job, the same container
   and 256 live. Restart after checking the exact digest, pull requirement
   and expected revision. Confirm progress followed by the result without
   a redirect. Check the next revision, unchanged content, no pending limit
   and a different container.

```bash
liveapp "$first" 384
test "$(webid "$pid")" != "$original"
test "$(cat "$up/before")" = before
idle running
keelstead doctor
```

## D · Private staging and promotion

**Owner approval D** covers the three fixture families, a test-only mask,
local marker services and the process budget. Also get explicit permission
at each retirement, including replacement. Use only IDs recorded here.
No production data from the existing applications, external test traffic,
migrations, induced failures or forced stops.

### 15. Host · Reviewer sets up a measurable graceful drain

```bash
test "$(siteid "$app")" = "$pid"
slow='trap "sleep 35; exit 0" TERM; while :; do sleep 1; done'
keelstead site worker "$app" --enable --drain-timeout=60 -- /bin/sh -c "$slow"
keelstead site scheduler "$app" --enable --drain-timeout=60 -- /bin/sh -c "$slow"
processes() {
  keelstead site worker "$app" --list
  keelstead site scheduler "$app" --status
  docker ps --no-trunc --filter "label=dev.keelstead.site=$pid" \
    --format '{{.ID}} {{.Label "dev.keelstead.role"}} {{.Status}}'
}
processes
remember() {
  local sid
  sid=$(siteid "$1")
  test "$sid" != "${pid:-}"
  awk -v id="$sid" -v name="$1" '$2==id || $1==name{exit 1}' "$W/targets"
  printf '%s %s\n' "$1" "$sid" >>"$W/targets"
  keelstead site status "$1"
}
copycheck() {
  local sid dir db
  sid=$(siteid "$1")
  grep -Fx "$1 $sid" "$W/targets"
  dir="/srv/keelstead/sites/$pid/$sid/uploads"
  test -d "$dir"
  test ! -L "$dir"
  test -z "$(find "$dir" -mindepth 1 -print -quit)"
  db=$(database "$1" "$sid")
  test "$db" != "$prodDB"
  if test "$2" = empty; then
    test "$(sql "$db" "SELECT to_regclass('public.customers') IS NULL")" = t
  else
    test "$(sql "$db" 'SELECT count(*),count(email) FROM customers')" = '1|0'
  fi
}
```

Require one healthy worker and one scheduler. Neither performs work.
The scheduler drains first, then the worker. Each waits 35 seconds after
TERM, within its own 60-second allowance. Allow for this on rollback too.

### 16. Browser and host · Reviewer checks empty allocation, owner confirms removal

On the app's Staging tab choose **Clone to staging**, enter the exact
`empty-ks0311.keelstead.test`, review and prepare. Confirm the new baseline
matches the live revision and there is no new site yet. Choose **Start
empty** → **Create private copy**. Require empty uploads and manual
retirement. No option for copying uploads or automatic expiry may submit.

```bash
remember "$empty"
copycheck "$empty" empty
test "$(sql "$prodDB" 'SELECT email FROM customers')" = before
liveapp "$first" 384
```

Check the new staging ID, application ID, baseline, isolated database and
no attached process. For **every removal** in this run, first compare
`keelstead site status DOMAIN` with `cat "$W/targets"`. Require no backup
timer, uncertain outcome or unrecorded dependency. Have the owner approve
that UUID, review the retention notice, acknowledge, type the exact target
domain and reauthenticate. Open **Remove staging** from the production
site’s Staging tab, verify the copy ID and cancel. In rc.3 open **Remove
staging** on the private copy’s own Staging tab. Verify the same ID in
**Remove private copy** and confirm once. Check
`keelstead site retired` for that UUID and `keelstead site list` for absence
of its route. Retain data and history. Never use purge as cleanup.

### 17. Host and browser · Reviewer installs a scoped mask, owner authorizes the copy

```bash
test "$(siteid "$app")" = "$pid"
masks=/etc/keelstead/staging-masks
if test ! -e "$masks"; then mkdir -m 700 "$masks"; fi
test ! -L "$masks"
test "$(stat -c '%u:%g:%a' "$masks")" = 0:0:700
policy="$masks/$pid.json"
test ! -e "$policy"
test ! -L "$policy"
printf '%s\n' '[{"table":"customers","column":"email","action":"null"}]' >"$W/mask.json"
(set -C; cat "$W/mask.json" >"$policy")
test "$(stat -c '%u:%g:%a' "$policy")" = 0:0:600
sha256sum "$policy"
```

Reload. Prepare a **new** baseline for `masked-ks0311.keelstead.test`.
Select **Masked copy** and review **Create masked copy**. Check the UI
exposes no policy bytes, paths or credentials. Submit with the owner's
password and wait for completion. Then make two synthetic writes to the
production fixture alone.

```bash
remember "$masked"
sid=$(siteid "$masked")
copycheck "$masked" masked
test "$(siteid "$app")" = "$pid"
test "$(database "$app" "$pid")" = "$prodDB"
test "$(sql "$prodDB" 'SELECT email FROM customers')" = before
sql "$prodDB" "SET ROLE ${prodDB}_ddl; INSERT INTO customers VALUES ('after')"
marker after
data_ok() {
  test "$(database "$app" "$pid")" = "$prodDB"
  test "$(sql "$prodDB" 'SELECT email FROM customers ORDER BY email')" = $'after\nbefore'
  test "$(cat "$up/before")" = before
  test "$(cat "$up/after")" = after
  copycheck "$masked" masked
}
data_ok
```

### 18. Browser and host · Reviewer tests isolation and refusal messages

Open **Edit release** for the private copy. Approve the same repository
separately with owner verification. On the private copy choose **Update
staging** to deploy the exact first digest. Check
the private candidate, activate locally and check stage r1. No public
choice, copied passwords, workers, scheduler or production origin.

```bash
stage_ok() {
  local c
  c=$(webid "$sid")
  test "$(docker inspect -f '{{.Image}}' "$c")" = "$(docker image inspect -f '{{.Id}}' "$repo@$1")"
  docker inspect -f '{{json .HostConfig.Dns}} {{json .NetworkSettings.Networks}} {{json .HostConfig.PortBindings}}' "$c"
  test "$(docker ps -q --filter "label=dev.keelstead.site=$sid" | wc -l)" -eq 1
  keelstead site status "$masked"
  localget "$masked" | sha256sum
  data_ok
}
stage_ok "$first"
nft list ruleset >"$W/firewall"
grep -F 'ks-app-s' "$W/firewall"
```

Check the staging bridge against the host's outbound deny rules, loopback
DNS and loopback-only port. Inspect **Migration evidence** at 390 and
1366 px. Require clear space between **No pending migrations** and the
arrow. Keep outbound traffic blocked.

1. In production Settings choose **Save candidate** for the stage using
   the second digest. Expect one private launch. Reload and verify
   **Candidate saved** against the ready ID in `keelstead site status "$masked"`.
   On Staging → **Run checks**, require 409 `stage_candidate_pending`,
   “Staging has a private candidate.” No promotion job. Cancel.
2. Use **Test in staging** for that ID and local visibility. Require
   `stage_ok "$second"` and `liveapp "$first" 384`. Now deploy the second
   digest privately on the **production fixture**, leaving it unactivated.
   Repeat **Run checks**. Require 409 `production_candidate_pending`,
   “Production has a private candidate.” No job from the refusal. Discard
   only this production candidate by its reviewed ID. Confirm unchanged
   live revision and the stage still at r2.

### 19. Browser · Reviewer times one promotion, owner confirms

Run checks again. Verify both revisions, baseline, second digest, no
pending migrations, unchanged production visibility, memory and retained
data. Within two minutes use **Review promotion**, confirm unchanged
schema, type the production fixture's domain and reauthenticate.

- Record UTC at acceptance. Observe only method, path, status and time
  in Firefox Network. Never export a HAR. Keep the result dialog open.
  Once Running, switch tabs for 15 seconds. Allow an in-flight read to
  finish. Expect no further polls while hidden. Return and require an
  immediate job read and active progress again.
- Stay visible through the drain. Require continued reads about every
  ten seconds, including one **after 60 seconds**, one submission, and
  the terminal result in the dialog with no spinner. An unfinished visible
  dialog refreshes idle login only. The absolute 12-hour limit remains.
  If it finishes too soon, the timing check is unproven. Stop for review,
  without killing, delaying traffic or repeating the promotion.
- Run `note` and compare the job in both histories. Confirm one new
  production revision, one worker and one scheduler on the new release,
  and the original production data. Use the linked safety receipt for
  **each** promotion in D, including static and proxy.

```bash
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
  keelstead backup verify "$id"
  sha256sum "$D/backups/$id/archive.tar.age"
}
safety "$masked"
liveapp "$second" 384
stage_ok "$second"
processes
```

### 20. Browser and host · Reviewer verifies rollback and replacement

Roll back the production app to the first digest with the owner typing
the domain. Confirm the next revision, both production writes, and the
unchanged private release. Run checks on the stale stage. Require
`production_changed`, “Production changed since this copy was made”,
no promotion and **Review promotion** disabled.

```bash
liveapp "$first" 384
stage_ok "$second"
processes
```

Choose **Refresh copy**. Verify the owner-approved retirement of **only**
`$sid` before preparing `fresh-ks0311.keelstead.test` and allocating
**Start empty** against the post-rollback revision. Check that refresh
did not silently seed or reuse the old ID.

```bash
remember "$fresh"
test "$(siteid "$fresh")" != "$sid"
copycheck "$fresh" empty
test "$(siteid "$app")" = "$pid"
keelstead site scheduler "$app" --disable
keelstead site worker "$app" --disable
cmp "$W/mask.json" "$policy"
test ! -L "$policy"
unlink "$policy"
```

With separate owner confirmations, remove the fresh stage and then
**Retire application** for the synthetic Docker site. Confirm both IDs
retired and all fixture containers gone. Keep the mask evidence private.

### 21. Browser and host · Reviewer exercises static snapshots

Register `static-ks0311.keelstead.test` as Static. Use the CLI only for
private bundle preparation. Review each ready candidate ID in the
dashboard before activating locally.

```bash
remember "$static"
mkdir "$W/v1" "$W/v2"
printf 'ks0311-static-one\n' >"$W/v1/index.html"
printf 'ks0311-static-two\n' >"$W/v2/index.html"
keelstead site deploy "$static" --dir="$W/v1" --private --expected-revision=0
```

Activate r1. Prepare `static-stage-ks0311.keelstead.test` from it and
create the empty private copy. Review the copied candidate and activate
that snapshot locally on staging.

```bash
remember "$stStatic"
localget "$static" | cmp - "$W/v1/index.html"
localget "$stStatic" | cmp - "$W/v1/index.html"
keelstead site deploy "$stStatic" --dir="$W/v2" --private --expected-revision=1
```

Activate the second stage snapshot. Compare again **before** promotion.

```bash
localget "$static" | cmp - "$W/v1/index.html"
localget "$stStatic" | cmp - "$W/v2/index.html"
```

Run checks, review the new digest and promote with the owner. Check the
local marker and backup, then retire the stage followed by its parent
using the block 16 approval procedure.

```bash
localget "$static" | cmp - "$W/v2/index.html"
safety "$stStatic"
```

### 22. Host · Reviewer creates harmless, loopback-only responders

Reserve three unused ports with the owner. Stop on any conflicting unit,
Docker mapping, existing approved destination or overlapping ephemeral
range. These services only return a constant marker. They never read files
or proxy requests. Keep the fourth port unused unless E is approved.

```bash
read -r low high </proc/sys/net/ipv4/ip_local_port_range
(( high < 10000 || low > 19999 ))
docker ps -a --no-trunc --format '{{.ID}} {{.Ports}}'
ss -ltnp
responder() {
  local p=$1 unit="ks0311-$1.service"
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
        data=("ks0311-"+str(port)+"\n").encode()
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
  local p=$1 unit="ks0311-$1.service"
  systemctl is-active "$unit"
  systemctl show -p MainPID -p InvocationID "$unit" | cmp - "$W/$p.unit"
  test "$(ss -H -ltn "sport = :$p" | awk '{print $4}')" = "127.0.0.1:$p"
  ss -H -ltnp "sport = :$p" | grep -F "pid=$(systemctl show -p MainPID --value "$unit"),"
  test "$(curl --noproxy '*' --max-time 5 -fsS "http://127.0.0.1:$p/")" = "ks0311-$p"
}
end_responder() {
  check_responder "$1"
  systemctl stop "ks0311-$1.service"
  test -z "$(ss -H -ltn "sport = :$1")"
}
for p in 18111 18112 18113; do responder "$p"; done
```

### 23. Browser and host · Reviewer verifies the proxy destination

Register `proxy-ks0311.keelstead.test`, Reverse proxy, health `/`. Use
exact URLs without a trailing slash. Recheck each responder before approval
and switching. Approvals require the owner. All activations here are local.

1. Approve `http://127.0.0.1:18111`, launch and activate on production.
2. Prepare `proxy-stage-ks0311.keelstead.test` and allocate. Check the
   stage has no inherited live upstream. Approve `http://127.0.0.1:18112`
   as the separate **test** destination, launch and activate it.
3. Approve `http://127.0.0.1:18113` on the production fixture. Require no
   route change from approval. Run checks with **18113** as the production
   destination. Inspect both sites and the local visibility.

```bash
remember "$proxy"
remember "$stProxy"
for p in 18111 18112 18113; do check_responder "$p"; done
test "$(localget "$proxy")" = ks0311-18111
test "$(localget "$stProxy")" = ks0311-18112
```

Promote with fresh verification. Require the production marker from
18113 and the stage still on 18112.

```bash
test "$(localget "$proxy")" = ks0311-18113
test "$(localget "$stProxy")" = ks0311-18112
safety "$stProxy"
```

Remove the stage and retire the fixture with the owner's separate
confirmations. Check both retired IDs before stopping the external services.

```bash
keelstead site list
keelstead site retired
cat "$W/targets"
```

```bash
for p in 18111 18112 18113; do end_responder "$p"; done
idle running
keelstead doctor
```

## Continuation on rc.3

**Resume here after the pause.** A–D passed on rc.2. Do not replay them.
Dispatch is running, management is off, and the tunnel and monitors have
stopped. The pause backup was a CLI capture, so it adds no queue job.
Keep `paused-rc3`, `hold`, the original logs, all recovery sets and package
key `rc` intact. Follow the preamble's roles, strict shells, protected
evidence, stop rules and owner-only password and confirmation steps.

### R1 · Verify and install rc.3

**One owner approval R1** before connecting. Publication is separate and
must already have been approved and completed. R1 includes the new backup,
the owner's verification handoff and the swap. Keep management off until R2.

**Mac reviewer.** Use the shared dev checkout, frozen for this run. The
public tip must contain the exact build source. Stop on an unknown tip,
a private or missing source link, or either package mismatch.

```bash
set -euo pipefail
umask 077
export PYTHONDONTWRITEBYTECODE=1
H=keelstead-vps
M="$HOME/ks0311-live"
test -d "$M" && test ! -L "$M" || exit 1
rev=6093ba24358997fb3e8ee88121ce7807c36cf54d
test -z "$(git status --porcelain)"
git merge-base --is-ancestor "$rev" HEAD
git diff --exit-code "$rev" HEAD -- ':!docs' ':!README.md'
remote=$(git ls-remote --exit-code https://github.com/MichaelSowah/keelstead.git refs/heads/dev | awk '{print $1}')
git merge-base --is-ancestor "$rev" "$remote"
curl -qfsSL "https://github.com/MichaelSowah/keelstead/tree/$rev" -o /dev/null
df -h "$M"
```

Use a separate pin list. Compare its first three rows with block 3.
Only the AMD64 archive goes to the host.

```bash
mkdir -m 700 "$M/r3"
cp "$M/packages" "$M/r3/packages"
cat >>"$M/r3/packages" <<'LIST'
rc3 v0.3.11-rc.3 6093ba24358997fb3e8ee88121ce7807c36cf54d 81251041016bd10fd6d0b8d842d347c5b577d86adeb6acaff2f1bd641900c672 7983fc3192fea66492e452bc53030e7b87fb90f144167be77185d2082f8833c0
LIST
cat "$M/r3/packages"
awk 'NF!=5 || seen[$1]++ {exit 1} END{if(NR!=4)exit 1}' "$M/r3/packages"
read -r key v src sum dash < <(awk '$1=="rc3"' "$M/r3/packages")
test "$src" = "$rev"
for arch in amd64 arm64; do
  file="bin/$v/keelstead-$v-linux-$arch.tar.gz"
  if test "$arch" = arm64; then
    sum=8dfd2bbdfa874bf7fbb16a73be2f08c4f0176be9d239019d3b87eacfaf4b8541
  fi
  python3 scripts/package_release.py "$arch" verify "$file" "$src" "$sum"
  test "$(tar xOzf "$file" dashboard.json | shasum -a 256 | awk '{print $1}')" = "$dash"
done
shasum -a 256 "$M/r3/packages" "$M/monitor"
```

**Restore shell definitions only.** In fresh shells copy just the named
function definitions from this guide, through their closing `}` or `)`.
Skip all surrounding commands, especially the old directory creation,
captures and swaps. The owner loads `verify_set` from block 7 in the
separate Mac shell described in the preamble. The host reviewer starts
the approved interactive root Bash and sets the following.

```bash
set -euo pipefail
umask 077
export LC_ALL=C TZ=UTC
W=/root/ks0311
D=/var/lib/keelstead
CA=/var/lib/caddy/.local/share/caddy/pki/authorities/local/root.crt
bins=(keelstead keelstead-agent keelstead-api)
test "$(id -u)" = 0
test "$(uname -m)" = x86_64
test ! -L "$W"
test "$(stat -c '%u:%g:%a' "$W")" = 0:0:700
```

| Host definitions | From block |
| --- | --- |
| `services closed timers idle` and `witness` | 1 and 2 |
| `payload installed localget survivors` | 5 |
| `quiet freeze coverage_delta capture offline protect` | 6 |
| `swap resume` | 8 |
| `siteid note`, `remember` and `safety` | 12, 15 and 19 |
| `ledger` through its closing brace, before the call writing `settled` | 26 |

**Host reviewer, read-only drift check.** Keep outside producers idle.
Compare against the recorded end of D. In `$W/targets` the reviewer used
`wrongport-app-ks0311.keelstead.test` as a label for the retired
`app-ks0311.keelstead.test` registration with the wrong port. Keep the
evidence unchanged. Only the exact label and UUID paired below map to
that domain. Its replacement, `pp-ks0311.keelstead.test`, is also retired.
Neither is a live target. Check the pause backup ID in history and space
for four more full sets, the safety capture and the return job.

```bash
date -u
df -h / "$D" /srv
services
closed
idle running
installed rc
for k in rc base; do
  sum=$(awk -v k="$k" '$1==k{print $4}' "$W/packages")
  echo "$sum  $W/$k.tgz" | sha256sum -c -
  for b in "${bins[@]}"; do tar xOzf "$W/$k.tgz" "$b" | cmp - "$W/$k/$b"; done
done
timers | cmp - "$W/initial.timers"
test ! -s "$W/initial.timers"
sha256sum -c "$W/initial.caddy"
docker ps -a --no-trunc --format '{{.ID}} {{.Names}} {{.State}}' | sort | cmp - "$W/initial.containers"
keelstead site list | awk 'NR>1{print $1,$5,$6}' | sort | cmp - "$W/initial.routes"
while read -r name revno mode; do
  keelstead site status "$name" | grep -E '^(Site|ID|Revision|Active deployment):'
done <"$W/initial.routes" | cmp - "$W/initial.ids"
witness running | grep -E '^(server |operator |requests |api_actions |queue |keelstead )'
grep -E '^(server |operator |requests |api_actions )' "$W/before-console"
test "$(awk 'END{print NR}' "$W/actions")" = 50
test "$(awk 'END{print NR}' "$W/targets")" = 9
for name in wrongport-app-ks0311.keelstead.test pp-ks0311.keelstead.test; do
  awk -v n="$name" '$1==n{hits++} END{exit hits!=1}' "$W/targets"
done
retired_targets() {
  keelstead site retired | awk -v wrong="69bce6b0-f0b4-4a19-b4d9-82902fcd98a9" \
    -v label="wrongport-app-ks0311.keelstead.test" '
    FILENAME != "-" {
      if (NF != 2 || $2 in expected || ($1 == label) != ($2 == wrong)) {
        print "Invalid target:", $0; bad=1
      }
      expected[$2] = ($2 == wrong ? "app-ks0311.keelstead.test" : $1)
      next
    }
    FNR == 1 { next }
    $1 in expected {
      seen[$1]++
      if ($2 != expected[$1]) { print "Wrong retired domain:", $1, $2; bad=1 }
    }
    END {
      for (id in expected) if (seen[id] != 1) { print "Missing or duplicate retired ID:", id; bad=1 }
      exit bad
    }' "$W/targets" -
}
retired_targets
ledger
keelstead backup history
keelstead doctor
for n in r3 rc3 rc3.tgz prior-rc3 local-r3.log returned reinstall final; do
  test ! -e "$W/$n"
  test ! -L "$W/$n"
done
sha256sum "$W/monitor" "$W/packages"
```

Require the three original sites, identical protected IDs, routes,
containers and Caddyfile, unchanged server and operator IDs,
management off (the earlier toggles advanced the operator generation),
queue 6, inventory 27 and a clean doctor. Expect the `before-console` job and
action counts plus 50 each (370 requests and 79 actions if starting
from 320 and 29). Review every ID. Compare the two monitor scripts with
block 4 and each other. Stop on drift before staging anything.

**Restart monitoring.** In two separate Mac terminals run one command
each. Keep both in the foreground until block 31. Require 200s, no gaps
over ten seconds and a fresh sample on each before proceeding.

```bash
M="$HOME/ks0311-live"
caffeinate -ims bash "$M/monitor" "$M/r3/public.log" https://hello.keelstead.dev/
```

```bash
ssh -t root@keelstead-vps 'umask 077; cd /root/ks0311 && bash monitor local-r3.log --cacert /var/lib/caddy/.local/share/caddy/pki/authorities/local/root.crt --resolve hello.keelstead.test:8443:127.0.0.1 https://hello.keelstead.test:8443/'
```

**Host**, then **Mac reviewer**, then **host**. Keep separate copies
of the D lists. Compare the new pin file hash with the Mac before using it.

```bash
mkdir -m 700 "$W/r3"
cp "$W"/{actions,targets} "$W/r3/"
keelstead site retired >"$W/r3/retired"
ledger >"$W/r3/paused-ledger"
survivors r3-start
```

```bash
scp "$M/r3/packages" "root@$H:/root/ks0311/r3/"
scp "bin/$v/keelstead-$v-linux-amd64.tar.gz" "root@$H:/root/ks0311/rc3.tgz"
```

```bash
payloadPins="$W/r3/packages"
sha256sum "$payloadPins"
head -n 3 "$payloadPins" | cmp - "$W/packages"
```

After the match, validate the payload, pause dispatch and protect the
current rc.2 programs and data. Apply all block 6 coverage and control checks.

```bash
payload rc3
freeze
protect prior-rc3 rc
ledger | cmp - "$W/r3/paused-ledger"
```

**Mac owner** runs block 7's verifier personally. Confirm receipt and
manifest, compare coverage, ciphertext and control checksums. Leave the
control tar on the host. Stop with services stopped until verification.

```bash
verify_set prior-rc3
```

**Host reviewer** after owner verification.

```bash
swap prior-rc3 rc3
installed rc3
ledger | cmp - "$W/r3/paused-ledger"
resume
closed
keelstead doctor
```

Expect three v0.3.11-rc.3 versions, dashboard `7983fc31…`, identical
witness, no replay and management off. Maintain the producer freeze.

### R2 · Recheck the dashboard

**One owner approval R2.** Only the three fresh local names below.
Keep the R1 shells and monitors. The owner types passwords and confirmations
and approves **each retirement separately by UUID**. Never deploy the Docker
registration. No fixture databases, public routes, old names or purge.

**Host reviewer.** Check full names before each claim, including optional E.
Keep the D lists as prefixes. Reuse `siteid`, `remember` and `note` with
the block 12 rules for every accepted job, including retirements. Append
each new UUID once after success. Replays return the same ID. Cancellations,
previews and refusals must add nothing. Stop on uncertain results.

```bash
rDocker=port-r3-ks0311.keelstead.test
rStatic=web-r3-ks0311.keelstead.test
rCopy=copy-r3-ks0311.keelstead.test
unused() {
  { keelstead site list && keelstead site retired && cat "$W/targets"; } |
    awk -v n="$1" '$1==n || $2==n {print; bad=1} END{exit bad}'
}
for n in "$rDocker" "$rStatic" "$rCopy"; do unused "$n"; done
installed rc3
idle running
keelstead api enable
test "$(ss -H -ltn 'sport = :9443' | awk '{print $4}')" = '127.0.0.1:9443'
openssl x509 -in "$CA" -outform DER | sha256sum
keelstead doctor
```

**Mac reviewer** in a separate terminal. Compare the existing profile CA
fingerprint with the host and original block 11 evidence **before** the
tunnel. Stop on any mismatch. Follow block 11's dedicated Firefox and
owner sign-in rules. Require the rc.3 Source link and unchanged original
sites. Leave management and this tunnel open for E or F.

```bash
openssl x509 -in "$HOME/ks0311-live/review.crt" -outform DER | shasum -a 256
```

```bash
ssh -N -o ExitOnForwardFailure=yes -o ServerAliveInterval=30 \
  -L 127.0.0.1:9443:127.0.0.1:9443 root@keelstead-vps
```

**Browser and host, Docker.** Check the six selectable cards, descriptions,
icons and selected tick, and disabled Python and WordPress. Choose Docker,
enter `port-r3-ks0311.keelstead.test`, 8080 and `/ready`. Change type to
Static, inspect the SPA fallback arrow and switch back to Docker. Require
all three values preserved. Review, register and record the job. Compare
the Overview ID with the host, with no data or deployment.

```bash
remember "$rDocker"
keelstead site status "$rDocker" | tee "$W/r3/registered"
grep -Fx "Site: $rDocker" "$W/r3/registered"
grep -Fx 'Type: docker' "$W/r3/registered"
grep -Fx 'Port: 8080' "$W/r3/registered"
grep -Fx 'Revision: 0' "$W/r3/registered"
```

For **each** retirement in R2 and E run `review_id DOMAIN` first,
compare with the dialog ID, check dependency and timer facts and obtain
the owner's separate approval. Never confirm a continuation warning in
this check. After success record the job and run `retired_id DOMAIN`.

```bash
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
review_id "$rDocker"
```

Open Settings → **Retire site**. Check the tick aligns with the first
line, the domain and operation are not repeated and the buttons stay in
view before and during scrolling. Check desktop and 390 px without
submitting twice. Owner confirms this ID only. Record the job.

```bash
retired_id "$rDocker"
unused "$rStatic"
```

**Static snapshots.** Register `web-r3-ks0311.keelstead.test` as Static
with SPA fallback off. Record the job. The reviewer prepares only the
two private snapshots via CLI. Compare candidate IDs before each local
dashboard activation and record each accepted job.

```bash
remember "$rStatic"
keelstead site status "$rStatic" | grep -Fx 'Type: static'
mkdir "$W/r3/one" "$W/r3/two"
printf 'ks0311-r3-one\n' >"$W/r3/one/index.html"
printf 'ks0311-r3-two\n' >"$W/r3/two/index.html"
keelstead site deploy "$rStatic" --dir="$W/r3/one" --private --expected-revision=0
```

Activate locally on production (r1).

```bash
localget "$rStatic" | cmp - "$W/r3/one/index.html"
unused "$rCopy"
```

On production's Staging tab prepare `copy-r3-ks0311.keelstead.test` via
**Clone to staging**. Record preparation. Inspect Database **before**
creating the copy. The prepared view offers **Start empty** even for a
static site. Check text-to-arrow clearance and alignment with **Create
private copy** at desktop and 390 px. The offline browser lab's prepared
`dispatch.io` fixture is the safe comparison screen for both choices.
Never provision an extra live database to see it. Create the empty copy,
record the job and verify its new ID.

```bash
remember "$rCopy"
```

Activate the copied snapshot locally on staging (r1), then prepare the
distinct second snapshot so the promotion actually changes production.

```bash
localget "$rCopy" | cmp - "$W/r3/one/index.html"
keelstead site deploy "$rCopy" --dir="$W/r3/two" --private --expected-revision=1
```

Activate the second staging snapshot locally (r2).

```bash
localget "$rStatic" | cmp - "$W/r3/one/index.html"
localget "$rCopy" | cmp - "$W/r3/two/index.html"
```

On production run checks and review the new release. Check the pinned
buttons at both widths. Static promotion has no container schema tick.
Check that tick in the offline `promotion-schema` browser case and check
the retirement tick live. Owner confirms one promotion. Record the job,
verify the safety archive and compare the new bytes.

```bash
localget "$rStatic" | cmp - "$W/r3/two/index.html"
safety "$rCopy"
review_id "$rCopy"
ledger >"$W/r3/pre-cancel"
```

Open **Remove staging** on production, check the exact copy ID and cancel.
Compare the request and action rows. Session audit can change independently.

```bash
ledger >"$W/r3/post-cancel"
diff -u <(grep -v '^audit ' "$W/r3/pre-cancel") <(grep -v '^audit ' "$W/r3/post-cancel")
review_id "$rCopy"
```

Open the **copy’s own Staging tab → Remove staging**. Require the same
ID, aligned checkbox and pinned buttons. After owner confirmation and
job success, check removal before requesting the parent ID approval.

```bash
retired_id "$rCopy"
localget "$rStatic" | cmp - "$W/r3/two/index.html"
review_id "$rStatic"
```

Retire only the parent via Settings with separate owner confirmation.
Record the job. Expect Docker registration and retirement, static
registration and activation, preparation, allocation, two stage activations,
one promotion, copy removal and parent retirement. Reconcile these by ID
and verb, not by counting button clicks. Keep both lists for F.

```bash
retired_id "$rStatic"
retired_targets
ledger | tee "$W/r3/after-r2"
idle running
keelstead doctor
```

## E · Optional public proxy, previously D5–D6

**Owner decision E at rehearsal time.** If declined or prerequisites are
missing, record D5 and D6 as skipped, leave the public evidence gap open
and go to F. Only this gate can use a public hostname. Require a new,
dedicated production name with owner-controlled DNS pointing only here,
a separate approved HTTPS origin with a unique harmless fixed response
and valid TLS, and an agreed DNS cleanup plan. Never publish a stage,
management endpoint or any of the earlier responders. No changes to the
three protected names. See [the original cases](REHEARSAL-v0.3.10.md).

### 24. Mac and browser · Reviewer, owner approves D5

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

### 25. Host, browser and Mac · Separate owner approval for D6

Use only the port checks and three function definitions in block 22.
Skip the old responder loop. Check Docker and the ephemeral range, then run the following on the host.

```bash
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
| Publish the local marker | `test "$(fetch "$public")" = ks0311-18114` |
| Launch and activate the approved HTTPS origin | `fetch "$public" \| cmp - "$M/https.marker"` |
| Guarded rollback to loopback exactly once, with fresh confirmation | `test "$(fetch "$public")" = ks0311-18114` |
| Explicit launch and activation back to HTTPS | `fetch "$public" \| cmp - "$M/https.marker"` |

Check the publish audit events. Only after HTTPS is restored, run
`end_responder 18114` on the host and recheck the external HTTPS marker.
For either public path use `review_id "$public"`, obtain separate owner
confirmation, retire only that ID, record the job, run `retired_id "$public"`,
then have the owner retire the test
DNS record. Record the DNS result. Do not remove an upstream still in use.

## F · Current-history return and close

**Owner approval F** starts on rc.3 and covers both swaps, the single queued backup and final
checks. Resolve any missing evidence first. No destructive work while on
the older reader. Never substitute the earlier `baseline` databases.

### 26. Browser, Mac and host · Owner signs out, reviewer reconciles

Confirm Activity and both histories for the recorded actions before
sign-out. Verify protected content clears. Stop the SSH tunnel with Ctrl-C
and close the dedicated profile. Keep both monitors running. On the host
disable management, check the three original sites and pause.

```bash
installed rc3
keelstead api disable
closed
survivors after-tests
retired_targets
keelstead site retired >"$W/retired.end"
cat "$W/targets" "$W/retired.end"
for list in actions targets; do
  head -n "$(awk 'END{print NR}' "$W/r3/$list")" "$W/$list" | cmp - "$W/r3/$list"
done
awk 'NR>1{print $1,$2}' "$W/r3/retired" | sort >"$W/r3/prior"
awk 'NR>1{print $1,$2}' "$W/retired.end" | sort >"$W/r3/current"
comm -23 "$W/r3/prior" "$W/r3/current" | cmp - /dev/null
comm -13 "$W/r3/prior" "$W/r3/current" |
  cmp - <(awk 'NR==FNR{old[$2]=1;next} !($2 in old){print $2,$1}' "$W/r3/targets" "$W/targets" | sort)
freeze
keelstead audit export >"$W/after-tests.audit"
```

Require every synthetic UUID retired, all pre-existing retired IDs
unchanged, no test route, no changes to the protected deployments,
containers or Caddyfile and no unaccounted request. Check the private
audit for the expected fresh verification and any publish events, no
secrets and no raw destinations. Use this check before and after the
return. It compares signed bytes and retry mappings without printing keys.
In R1 load just the definition below. At F run both blocks.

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

Check the two original production memory changes and three D promotions
plus the one R2 static promotion. Reconcile the operations against the
approved paths including any E work. The ledger expects the baseline from
`before-console` plus the distinct IDs in `actions` (50 from C–D plus the
actual R2 and optional E admissions) for both requests and action rows.
The described R2 path has 11 new actions (two Docker and nine static),
so with E skipped the normal projection is 381 requests and 90 actions
before block 28, then 382 and 90. Use the observed sets as the check.
Count each ID once. CLI private snapshots, manual backups, cancellations
and retries of accepted IDs add zero queue jobs. The one new queued backup
in block 28 adds a request only. Its ID is excluded from the comparison
hashes so the rest must still match exactly.

### 27. Host → Mac → host · Reviewer and owner return to final v0.3.10

Use the same handoffs as blocks 6–8. Stop between blocks until the owner
confirms the manifest and the control checksum matches the host.

```bash
protect returned rc3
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
probeID=$(awk -v n="$rCopy" '$1==n{print $2}' "$W/targets")
[[ "$probeID" =~ ^[a-f0-9-]{36}$ ]]
retired_id "$rCopy"
keelstead site retired | awk -v id="$probeID" '$1==id && $3=="staging" && $4=="static"{ok=1} END{exit !ok}'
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

Use R2's retired `copy-r3-ks0311.keelstead.test` (`$rCopy`), whose
promotion and safety receipt were checked before retirement. Require the
recorded promotion dependency on that exact ID.
An inspection error or different blocker alone is a failure. Check
unchanged terminal states. Unknown verbs appear as **Other** in the
older redacted reader, tested in the return lab. Raw CLI records can keep
the original operation. Leave management closed. Expect only primary
queue attribution for new paired actions on the older version.

### 28. Host · Reviewer submits one new full backup on v0.3.10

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

### 29. Mac owner → host reviewer · Verify the new set, then reinstall rc.3

```bash
verify_set reinstall
```

```bash
swap reinstall rc3
installed rc3
ledger "$newjob" | cmp - "$W/settled"
preview rc3
count_refs() { awk -F= '/^Retain: queue jobs=/{print $2}' "$W/$1.preview"; }
test "$(count_refs rc3)" -gt "$(count_refs base)"
keelstead job status "$newjob"
keelstead backup verify "$archive"
resume
printf '{"ID":"%s","Operation":"backup"}\n' "$newjob" | keelstead job submit
keelstead job status "$newjob"
idle running
ledger "$newjob" | cmp - "$W/settled"
```

Require both sides of each pair again, unchanged signatures and audit
sequence across each swap, an increased static stage history count and
the same promotion dependency. The identical CLI submission must return
the original successful job and archive, with no new work. Browser replay
across the two readers is covered by the [real-job lab](milestones/v0.3.11.md).
Do not extract browser keys or resubmit retired actions.

### 30. Host reviewer → Mac owner · Final checks and verified backup

```bash
services
closed
quiet
installed rc3
survivors final-state
keelstead recovery status
keelstead doctor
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

Expect v0.3.11-rc.3 and dashboard `7983fc31…`, inventory 27, queue 6,
exactly the recorded action delta plus one
queued backup, no replay or lost jobs, clean doctor, dispatch running,
management off, 9443 closed, no timers and all original sites unchanged.
The final set contains a full backup and receipt only.

### 31. Mac · Reviewer closes monitoring and reports

After final owner verification stop both foreground monitors with Ctrl-C.
Confirm no monitor remains on the host. In the primary Mac shell run the
following and review both the raw logs and summary.

```bash
scp "root@$H:/root/ks0311/local-r3.log" "$M/r3/local.log"
python3 - "$M/r3" <<'PY'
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

Report the two monitoring windows separately. Exclude the pause from
coverage. Keep the original logs untouched. Record owner decisions and skipped coverage, handoffs, UTC gate and pause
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
  (historical `pre old` and `baseline base`, then `prior-rc3 rc`,
  `returned rc3` or `reinstall base`).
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
