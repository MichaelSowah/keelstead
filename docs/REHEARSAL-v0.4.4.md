# v0.4.4 VPS rehearsal

**Written for v0.4.4-rc.1 · source `033dd9dc3ee4a3b9e32769dfd81bfa378bc26d4a` · [passed on 27 December 2026](milestones/v0.4.4.md#vps-rehearsal-passed--27-december-2026).** Read the [stop rules](#stop-rules) and
the [lab check](#lab-check-of-this-guide) first.

The **operator** runs every terminal block, from a Mac over SSH. The **owner** gives one approval, makes and deletes two DNS records, types
every password, code and confirmation, clicks in the dashboard and opens both recovery sets with the recovery key. Nobody
else uses the server during the run.

## The run in short

**One approval, before step 3.** It covers steps 3 to 22: the baseline, the installation, **the one-way upgrade to inventory 32**, the test
site and the close. Say this when asking:

> After step 9 the server cannot simply go back to v0.4.3. Going back would mean an offline restore of the backup of step 5
> and loses all later work. The names `rehearsal-044.keelstead.dev` and `rehearsal-044b.keelstead.dev` get real certificates, so they
> **stay visible in public certificate logs for good**, also after we delete them.

The owner still types every confirmation. The operator reports each part in one line and goes on. A stop ends the approval until the owner decides.

**Left to the labs of `scripts/acceptance/all.sh`:** going back to v0.4.3, importing a certificate, counting what HTTP/1.1 and HTTP/3
lose at a reload, migrations with a database, commands and jobs that fail, workers with a command of their own, killed agents and restores.

**The test images are public.** `docker.io/nginx/nginx-unprivileged` by digest, NGINX 1.30.9 and then 1.31.11. The hello sites of this server
run the first one, and both ran here [in v0.1.2](milestones/v0.1.2.md#evidence-so-far). So nothing is built or pushed, and nobody signs in to a registry. The operator
creates the site in the terminal, because **Add site** in the dashboard makes only PHP sites today.

**One backup serves twice,** as the baseline and for the upgrade, which wants a full backup of exactly the inventory of now. Dispatch stays paused from
step 5 to step 10, and step 8 proves that rc.1 accepts the backup.

## Time table

The copies and the pace of the clicks come from the last live run. The other minutes are estimates.

| Step | Who | What | Owner | Clock |
| --- | --- | --- | ---: | ---: |
| 1 | Operator | Set up, check packages and images | – | before |
| 2 | **Owner** | Approval, two DNS records. *Meanwhile the operator does steps 3 and 4* | 3 | 0–3 |
| 5–6 | Operator | Backup, stop Keelstead, slow copy to the Mac | – | 3–9 |
| 7 | **Owner** | Open the backup | 1 | 9–10 |
| 8 | Operator | Install rc.1 | – | 10–11 |
| 9 | **Owner** | Type `yes` for the upgrade | 1 | 11–12 |
| 10–11 | Operator | Prove the upgrade, test site online, check the tunnel | – | 12–14 |
| 12 | **Owner** | Sign in, second name, make it the main one | 5 | 14–19 |
| 13 | **Owner** | Redirect, access logs, command, cron job | 6 | 19–25 |
| 14–15 | Operator | Check from outside and on the server, wait for the second run of the job | – | 25–27 |
| 16 | **Owner** | Update to image 2 | 2 | 27–29 |
| 17 | Operator | Check | – | 29–30 |
| 18 | **Owner** | Roll back, remove the job, yes to retiring the site | 2 | 30–32 |
| 19–20 | Operator | Retire, compare everything, last backup, slow copy | – | 32–38 |
| 21 | **Owner** | Delete the DNS records, open the last backup | 2 | 38–40 |
| 22 | Operator | Stop the monitors, write the report | – | 40–42 |
| | | **Together** | **22** | **42** |

With handing over and reading, plan **one hour**. The owner is called three times: for step 2, for steps 7 to 18, about 24 minutes, and for step 21.

**Limits of this run.** Only the one test site may change. `hello.keelstead.dev`, `hello.keelstead.test`, `purge-ks037.keelstead.test` and all
retired sites are only compared. No reboot, load test, fault injection, `--force`, purge, cleanup, or change to sshd or the Docker daemon. F-1 stays
open for HTTP/1.1: a new connection can still be dropped at a Caddy reload, and this run reloads 7 times. The monitors use HTTP/2.

**Secrets.** Nobody prints, copies or moves `/etc/keelstead/key-v1`, recovery keys, passwords or codes. The owner types them only into the
dashboard or a password prompt.

## How the blocks run

Each block of this guide has a name in its first line, such as `# host 4`. The small program of step 1 cuts it out of a
fixed copy of this file, saves it and runs it with bash:

```text
bash ~/ks044-live/go host 4
```

- **Every block must end with `PASSED:` and its name.** Anything else is a stop. The line `STOP at:` names the check
  that failed. A block that passed does not run twice.
- A block on the server goes on when the connection breaks. Give the same command again: it shows the same run and does
  not repeat anything.
- After a stop and the owner's yes, `go host N again` runs a server block again. Read the [stop rules](#stop-rules) first.
- `go look 'COMMAND'` is for extra reads. It runs in a shell of its own and cannot disturb a block.
- Everything printed is kept in `~/ks044-live/run` and `/root/ks044/run`. That is the record of the run.
- The owner's commands are `go verify pre`, `go upgrade` and `go verify final`, in a terminal window of their own.

## Before the clock · Operator alone

### 1. Mac · Operator sets up and checks

At the root of the reviewed checkout, with the two AMD64 packages in its `bin/`. The program asks for the SSH destination, which stays in a private file. It
creates `~/ks044-live` and stops if that exists. The Mac is on mains power with the lid open.

```text
mkdir -m 700 ~/ks044-live && awk '/^# go$/{on=1} /^```$/{on=0} on' docs/REHEARSAL-v0.4.4.md >~/ks044-live/go && bash ~/ks044-live/go start
```

It goes straight on to its first block and ends with `PASSED: mac 1`.

```bash
# go
# start | mac N | host N | look 'COMMAND' ............ operator
# verify SET | upgrade ............................... owner
set -euo pipefail
umask 077
export LC_ALL=C TZ=UTC
M=$HOME/ks044-live
case $M in *[!A-Za-z0-9/._-]*) echo "STOP: unexpected folder name $M"; exit 1 ;; esac
trap 'echo "STOPPED: $command $what"' ERR
command=${1:-} what=${2:-} mode=${3:-}
part() { awk -v b="# $1" '/^```bash$/{getline; on=($0==b)} /^```$/{on=0} on' "$M/guide.md"; }
remote() { ssh "root@$(cat "$M/host")" "$@"; }
finish() { if test "$1" = 0; then echo "PASSED: $command $what"; else echo "STOPPED: $command $what"; fi; exit "$1"; }
# Runs on the server. A block goes on when the connection breaks. The same command then shows it again.
runner='umask 077; cd /root/ks044/run || exit 1
if test "$2" = again; then
  if test ! -e "$1.exit" || test "$(cat "$1.exit")" = 0; then echo "It is still running or has passed."; exit 1; fi
  for x in "$1" "$1.log" "$1.exit"; do mv "$x" "$x.$(date +%s)"; done
fi
cat >"$1.new"
if test "$(tail -n 1 "$1.new")" != "# end"; then echo "The block did not arrive whole. Run it again."; exit 1; fi
if test -e "$1"; then rm "$1.new"; echo "Shown again, not repeated:"; else
  mv "$1.new" "$1"; : >"$1.log"
  setsid sh -c "bash $1; echo \$? >$1.exit" >"$1.log" 2>&1 </dev/null &
fi
tail -n +1 -f "$1.log" & t=$!
while test ! -e "$1.exit"; do sleep 1; done
sleep 1; kill $t; exit "$(cat "$1.exit")"'
case "$command" in
  start)
    test "$(uname -s)" = Darwin
    test -f docs/REHEARSAL-v0.4.4.md
    mkdir "$M/run"
    pwd >"$M/repo"
    cp docs/REHEARSAL-v0.4.4.md "$M/guide.md"
    read -r -p 'SSH destination, without a user name: ' H </dev/tty
    [[ "$H" =~ ^[A-Za-z0-9._-]+$ ]]
    printf '%s\n' "$H" >"$M/host"
    shasum -a 256 "$M/guide.md"
    exec bash "$M/go" mac 1 ;;
  mac)
    f="$M/run/mac-$what"
    if test -e "$f.ok"; then echo 'This block has passed already.'; exit 1; fi
    { part 'lib mac'; part "mac $what"; } >"$f"
    grep -qx "# mac $what" "$f"
    rc=0
    /bin/bash "$f" </dev/null 2>&1 | tee -a "$f.log" || rc=$?
    if test "$rc" = 0; then touch "$f.ok"; fi
    finish "$rc" ;;
  host)
    [[ "$what" =~ ^[0-9]+$ && "$mode" =~ ^(again)?$ ]]
    { part 'lib host'; part "host $what"; echo '# end'; } >"$M/run/host-$what"
    grep -qx "# host $what" "$M/run/host-$what"
    rc=0
    remote "sh -c '$runner' run host-$what '$mode'" <"$M/run/host-$what" || rc=$?
    finish "$rc" ;;
  look)
    { part 'lib host'; echo 'set +eE; trap - ERR'; printf '%s\n' "$what"; } | remote 'bash -s' ;;
  verify)
    [[ "$what" =~ ^(pre|final)$ ]]
    cd "$M/$what"
    id=$(cat id)
    shasum -a 256 -c SHA256SUMS
    read -r -p 'Path of the recovery key on this Mac: ' key </dev/tty
    test -f "$key"
    age -d -i "$key" archive.tar.age | "$M/keelstead-mac" backup verify "$id" --stdin | tee manifest | grep -v ' captured '
    grep -qF "Verified manifest $id " manifest
    finish 0 ;;
  upgrade)
    id=$(cat "$M/pre/id")
    [[ "$id" =~ ^[a-f0-9-]{36}$ ]]
    grep -F "Verified manifest $id " "$M/pre/manifest"
    ssh -t "root@$(cat "$M/host")" "keelstead inventory upgrade --to=32 --backup=$id"
    finish 0 ;;
  *) echo 'unknown command'; exit 1 ;;
esac
```

These helpers are put in front of every block on the Mac:

```bash
# lib mac
set -Eeuo pipefail
umask 077
export LC_ALL=C TZ=UTC PYTHONDONTWRITEBYTECODE=1
trap 'echo "STOP at: ${BASH_COMMAND%%$'"'\n'"'*}"' ERR
M=$HOME/ks044-live
cd "$(cat "$M/repo")"
H=root@$(cat "$M/host")
source=033dd9dc3ee4a3b9e32769dfd81bfa378bc26d4a
first=rehearsal-044.keelstead.dev second=rehearsal-044b.keelstead.dev
fetch() (
  local p="$M/$1" files=(id SHA256SUMS) id f
  if test "$1" = pre; then files+=(CONTROL.sha256); fi
  mkdir -p "$p"
  for f in "${files[@]}"; do scp "$H:/root/ks044/$1/$f" "$p/"; done
  id=$(cat "$p/id")
  [[ "$id" =~ ^[a-f0-9-]{36}$ ]]
  for f in receipt.json archive.tar.age; do
    printf 'get -a %s %s\n' "/var/lib/keelstead/backups/$id/$f" "$p/$f"
  done | sftp -l 5600 -b - "$H"
  cd "$p"
  shasum -a 256 -c SHA256SUMS
)
# visit URL: what a visitor gets here on the Mac, without following a redirect
visit() { curl -sS --http2 --noproxy '*' --max-time 10 -o "$M/page" -w '%{http_code}|%{redirect_url}\n' "$1"; }
```

The block builds a small `keelstead` for this Mac, which later opens the backups, and checks both packages. Then it asks Docker Hub
for the two manifests, without an account. Each must have exactly the digest of this guide.

```bash
# mac 1
git diff --exit-code "$source" HEAD -- ':!docs' ':!README.md' ':!scripts/acceptance'
test -z "$(git status --porcelain)"
GOPROXY=off CGO_ENABLED=0 go build -trimpath -o "$M/keelstead-mac" ./cmd/keelstead
"$M/keelstead-mac" version
cat >"$M/packages" <<'LIST'
old v0.4.3-rc.1 75c0b9c56610ef669828bbb3a0bd093e9eee9a5c 75b6b83b5b6f78f991a8b5fe8abe0507882b3a75a0e7467c43aaa92bdab1bd0e 76e6f9e8a420318b8927b768ff4baa14020f61e13abac802e7ab368ecc1acb24
rc v0.4.4-rc.1 033dd9dc3ee4a3b9e32769dfd81bfa378bc26d4a 20f513ea2a014dc1df9705dae43c1dac235b970e8d7a1becc5a3fa9b2db78b63 ec09007a518b0e045b209c3bd37246410de48e53477045a9ff7e81c43f1c1c3b
LIST
cat >"$M/images" <<'LIST'
1 sha256:71d2ce6de87c7c4ead9f956db54d6002bf9eb4c60041ad49e4dc7c6fc659a2bc
2 sha256:8f7dde828ae92704e384f0d03d15aad4e5aac6b21240b06fd3e6bcc097f1873a
LIST
while read -r key v rev sum dash; do
  file="bin/$v/keelstead-$v-linux-amd64.tar.gz"
  python3 scripts/package_release.py amd64 verify "$file" "$rev" "$sum"
  test "$(tar xOzf "$file" dashboard.json | shasum -a 256 | cut -d' ' -f1)" = "$dash"
  cp "$file" "$M/$key.tgz"
done <"$M/packages"
name=nginx/nginx-unprivileged
guest=$(curl -fsS "https://auth.docker.io/token?service=registry.docker.io&scope=repository:$name:pull" | sed -n 's/.*"token":"\([^"]*\)".*/\1/p')
while read -r n digest; do
  found=$(curl -fsS -H "Authorization: Bearer $guest" \
    -H 'Accept: application/vnd.oci.image.manifest.v1+json, application/vnd.docker.distribution.manifest.v2+json' \
    -H 'Accept: application/vnd.oci.image.index.v1+json, application/vnd.docker.distribution.manifest.list.v2+json' \
    "https://registry-1.docker.io/v2/$name/manifests/$digest" | shasum -a 256 | cut -d' ' -f1)
  test "sha256:$found" = "$digest"
  echo "image $n is public: $digest"
done <"$M/images"
cat >"$M/monitor" <<'SH'
set -eu
log=$1
shift
test ! -e "$log"
echo $$ >"$log.pid"
while :; do
  t=$(date -u +%s)
  code=$(curl -sS --http2 --noproxy '*' --max-time 4 -o /dev/null -w '%{http_code}/%{http_version}' "$@" 2>/dev/null) || code=ERR
  echo "$t $code" >>"$log"
  sleep 5
done
SH
```

**The operator now asks for the approval** and says that everything above has passed.

## Baseline · Record the server and take the backup

### 2. Owner · Approve and make two DNS records

1. Give the approval with the sentences above. The operator starts step 3 now.
2. Open the DNS page of `keelstead.dev` at Cloudflare. Look at the **A** record of `hello` and note its address.
3. Add an **A** record: name `rehearsal-044`, the same address, **DNS only** (grey cloud), TTL **1 min**.
4. Add a second one in the same way: name `rehearsal-044b`.
5. Have three things ready: the path of the recovery key, the phone with the authenticator app, and the separate Firefox profile of the last rehearsal.

**At the end you see** both records in the list, grey, with the address of `hello`. **Tell the operator.** Nobody looks the names up before that,
because a *does not exist* can stay in a cache for half an hour.

### 3. Mac · Operator copies the files, during step 2

The source commit must be on public `dev`, because the dashboard links to it. The block creates `/root/ks044` and stops if it exists. It also
starts the first of three monitors. `public.log` asks every five seconds from the Mac over the internet, `edge.log` and `local.log` from the server itself.

```bash
# mac 3
if pgrep -fl 'bash .*monitor|ssh .*9443'; then exit 1; fi
if lsof -nP -iTCP:9443 -sTCP:LISTEN; then exit 1; fi
git merge-base --is-ancestor "$source" "$(git ls-remote --exit-code https://github.com/MichaelSowah/keelstead.git refs/heads/dev | cut -f1)"
from=$(date -u +%s) there=$(ssh -n "$H" date -u +%s) to=$(date -u +%s)
echo "clock of the server $there, of this Mac $from to $to"
test "$there" -ge $((from - 2))
test "$there" -le $((to + 2))
ssh -n "$H" 'umask 077; mkdir /root/ks044 /root/ks044/run'
scp "$H":/var/lib/caddy/.local/share/caddy/pki/authorities/local/root.crt "$M/review.crt"
scp "$M"/{monitor,packages,images,old.tgz,rc.tgz} "$H:/root/ks044/"
cd "$M"
nohup bash monitor public.log https://hello.keelstead.dev/ >/dev/null 2>&1 </dev/null &
sleep 12
nohup caffeinate -ims -w "$(cat public.log.pid)" >/dev/null 2>&1 </dev/null &
cat public.log
test "$(grep -c ' 200/2$' public.log)" -ge 2
```

### 4. Host · Operator records the server, during step 2

It changes nothing outside `/root/ks044`. The server must be exactly as the [last run](milestones/v0.4.3.md#final-state) left it: v0.4.3-rc.1, inventory 31,
queue 7, 527 requests, two-factor login on, management off, dispatch running, one disabled test timer. A warning about an old backup is allowed here. From here on
nobody deploys, changes timers or sends jobs, except as listed in this guide.

```bash
# host 4
test ! -e "$W/vars"
keep began "$(date -u '+%Y-%m-%d %H:%M:%S UTC')"
if pgrep -fa 'bash .*monitor|serve\.py'; then exit 1; fi
big=$(find "$D/backups" -name archive.tar.age -printf '%s\n' | sort -n | tail -n 1)
free=$(df -B1 --output=avail "$D" | tail -n 1)
echo "largest archive $((big / 1048576)) MiB, free $((free / 1048576)) MiB"
test "$free" -gt "$((big * 6 + 10 * 1024 ** 3))"
test "$(keelstead version)" = 'keelstead v0.4.3-rc.1'
caddy version | tee caddy.version
grep '^v2\.11\.9 ' caddy.version
units >"$W/units"
closed
quiet
idle running
test "$(timedatectl show -p NTPSynchronized --value)" = yes
test "$(db queue 'select count(*) from second_factor')" = 1
health 'backup attention required'
keelstead site list
if db keelstead 'select domain from sites' | grep '^rehearsal-044'; then exit 1; fi
witness running | tee "$W/initial.state"
cmp "$prev/final.state" "$W/initial.state"
cd "$W"
touch actions targets
for key in old rc; do payload "$key"; done
installed old
survivors initial
```

These helpers are put in front of every block on the server. They only define names, and read the few values saved in
`/root/ks044/vars`.

```bash
# lib host
set -Eeuo pipefail
umask 077
export LC_ALL=C TZ=UTC
trap 'echo "STOP at: ${BASH_COMMAND%%$'"'\n'"'*}"' ERR
W=/root/ks044
prev=/root/ks043
D=/var/lib/keelstead
CA=/var/lib/caddy/.local/share/caddy/pki/authorities/local/root.crt
bins=(keelstead keelstead-agent keelstead-api)
first=rehearsal-044.keelstead.dev second=rehearsal-044b.keelstead.dev
image=docker.io/nginx/nginx-unprivileged
schema=31
if test -e "$W/vars"; then . "$W/vars"; fi
date -u
keep() { printf '%s=%q\n' "$1" "$2" >>"$W/vars"; printf -v "$1" %s "$2"; }
db() { python3 - "$@" <<'PY'
import sqlite3,sys
q=sqlite3.connect("file:/var/lib/keelstead/%s.db?mode=ro"%sys.argv[1],uri=True)
for row in q.execute(sys.argv[2],sys.argv[3:]): print(*row)
PY
}
# units: the four servers run, as the same processes since the same moment
units() {
  local u
  for u in docker caddy postgresql@16-main mysql; do test "$(systemctl is-active "$u")" = active; done
  systemctl show -p Id,ActiveState,MainPID,NRestarts,ActiveEnterTimestampMonotonic docker caddy postgresql@16-main mysql
}
closed() {
  local u
  for u in keelstead-api.socket keelstead-api.service; do
    test "$(systemctl show -p ActiveState --value "$u")" = inactive
  done
  printf off | cmp - /etc/keelstead/api.state
  test -z "$(ss -H -ltn 'sport = :9443')"
}
timers() {
  systemctl list-unit-files --type=timer --no-legend --no-pager |
    awk '$1~/^keelstead-backup-.*\.timer$/{print $1,$2}' | sort
}
quiet() {
  timers | cmp "$prev/expected.timers" -
  test -z "$(systemctl list-units --state=active,activating,deactivating --plain --no-legend --no-pager \
    'keelstead-backup-*' 'keelstead-password@*.service')"
}
# idle paused|running: no work is open and dispatch is in that state
idle() {
  keelstead agent status | python3 -c 'import json,sys
s=json.load(sys.stdin)["Status"]
if s["Paused"] != (sys.argv[1]=="paused") or any(s.get(k) for k in
 ("Active","Backup","Background","Queued","Incompatible","Holds","Stopping","BlockedID","BlockReason","Waits")):
    raise SystemExit("unexpected dispatch state: %s"%s)' "$1"
}
# health [PATTERN]: doctor is clean, or warns only about PATTERN
health() {
  local out rc=0
  out=$(keelstead doctor 2>&1) || rc=$?
  printf '%s\n' "$out"
  if test "$rc" = 0; then return 0; fi
  test "$rc" = 3
  test -n "${1:-}"
  if grep -vE "^OK |^WARN +$1|^Recovery export recorded" <<<"$out"; then return 1; fi
}
# digest: every table with its number of rows and a checksum of them
digest=$(cat <<'PY'
import hashlib,os,pathlib,sqlite3,stat,sys
def sha(data): return hashlib.sha256(data).hexdigest()
def show(db,tables):
    for table in tables:
        rows=sorted(db.execute('select * from "'+table+'"'),key=repr)
        print(table,len(rows),sha(repr(rows).encode()))
def names(db): return [n for n, in db.execute("select name from sqlite_schema where type='table' order by name").fetchall()]
def opened(name):
    p=pathlib.Path("/var/lib/keelstead",name+".db"); st=p.lstat()
    if st.st_uid or st.st_nlink!=1 or not stat.S_ISREG(st.st_mode) or stat.S_IMODE(st.st_mode)!=0o600: raise SystemExit("unsafe database")
    if any(os.path.lexists(str(p)+x) for x in ("-wal","-shm","-journal")): raise SystemExit("journal left: "+name)
    db=sqlite3.connect(p.as_uri()+"?mode=ro",uri=True); db.execute("pragma query_only=on"); db.execute("begin")
    return db
PY
)
tables() { python3 -c "$digest"$'\n''db=opened("keelstead"); show(db,names(db))'; }
# witness paused|running: layout, counts and digests of both databases, in the form of the last run
witness() {
  python3 - "$1" "$schema" < <(printf '%s\n' "$digest"; cat <<'PY'
layouts={31:"adaf7c8f1cc7a418bac302000a2cdb92a0f8b9ccf331f99e770889df0dcf9044",
         32:"41d3f73541a5a13ced975491819f15c8b5e0128db2946d9176374db705bf41be",
         7:"74c49c7e45fe950e7bb0947207b4cbe7fe64687fe180c3157b529f48567ff2b0"}
for name,version in ("keelstead",int(sys.argv[2])),("queue",7):
    db=opened(name); found=db.execute("pragma user_version").fetchone()[0]
    if found!=version: raise SystemExit("%s has version %s, not %s"%(name,found,version))
    if db.execute("pragma integrity_check").fetchall()!=[("ok",)] or db.execute("pragma foreign_key_check").fetchone(): raise SystemExit("integrity failure")
    layout=hashlib.sha256()
    for row in db.execute("select type,name,tbl_name,coalesce(sql,'') from sqlite_schema where name not glob 'sqlite_stat*' order by type,name"):
        for field in row: layout.update(field.encode()+bytes(1))
    if layout.hexdigest()!=layouts[version]: raise SystemExit("layout mismatch: "+name)
    print(name,version,layouts[version])
    if name=="keelstead":
        print("server",db.execute("select id from server").fetchall())
        for key, in db.execute("select distinct archive_id from purge_coverage order by archive_id"):
            rows=db.execute("select * from purge_coverage where archive_id=? order by environment_id",(key,)).fetchall()
            print("coverage",key,len(rows),sha(repr(rows).encode()))
        show(db,"""sites environments route_changes purge_intents purge_resources purge_completions purge_audit purge_coverage release_folders
            migration_folders release_details private_sites address_changes planned_changes planned_stages further_databases database_names
            database_accounts visible_settings release_serving site_limits""".split())
    else:
        paused=sys.argv[1]=="paused"
        if db.execute("select paused from control").fetchall()!=[(int(paused),)]: raise SystemExit("pause mismatch")
        if paused and db.execute("select count(*) from sessions").fetchone()!=(0,): raise SystemExit("session retained")
        print("operator",db.execute("select id,enabled,generation from operator").fetchall())
        print("audit sequence",db.execute("select seq from sqlite_sequence where name='audit'").fetchall())
        for row in db.execute("select id,operation,state from requests order by id"): print("job",*row)
        show(db,["requests","api_actions","api_backups","acknowledgements","operator","audit"])
PY
)
}
# payload KEY: check one package and unpack it. Its units must be the installed ones.
payload() (
  read -r key v rev sum dash < <(awk -v k="$1" '$1==k' "$W/packages")
  cd "$W"
  echo "$sum  $key.tgz" | sha256sum -c -
  mkdir "$key"
  tar xzf "$key.tgz" -C "$key"
  cd "$key"
  printf '%s\ndashboard-sha256=%s\n' "$rev" "$dash" | cmp - REVISION
  echo "$dash  dashboard.json" | sha256sum -c -
  sha256sum --quiet --strict -c SHA256SUMS
  for b in *.socket *.service; do cmp "$b" "/etc/systemd/system/$b"; done
  cmp keelstead-api.sysusers /etc/sysusers.d/keelstead-api.conf
  cmp keelstead-api.tmpfiles /etc/tmpfiles.d/keelstead-api.conf
  test "$(./keelstead version) $(./keelstead-agent version)" = "keelstead $v keelstead-agent $v"
  test "$(./keelstead-api version)" = "keelstead-api $v dashboard-sha256=$dash"
)
installed() {
  local b
  for b in "${bins[@]}"; do cmp "$W/$1/$b" "/usr/local/bin/$b"; "$b" version; done
}
# survivors LABEL: the three original sites, every other container with its start time, and the Caddy file.
# The Caddy file is compared only while no test site exists.
survivors() {
  local p="$W/$1" name rev mode port opts f
  keelstead site list | awk 'NR>1 && $1 !~ /^rehearsal-044/{print $1,$5,$6}' | sort >"$p.routes"
  printf '%s\n' 'hello.keelstead.dev 6 public-active' 'hello.keelstead.test 10 local-active' \
    'purge-ks037.keelstead.test 1 local-active' | cmp - "$p.routes"
  while read -r name rev mode; do
    keelstead site status "$name" | grep -E '^(Site|ID|Revision|Active deployment):'
    port=443 opts=(--noproxy '*')
    if test "$mode" = local-active; then port=8443; opts+=(--cacert "$CA"); fi
    curl -fsS --max-time 10 "${opts[@]}" --resolve "$name:$port:127.0.0.1" \
      -D "$p.$name.headers" -o "$p.$name.body" "https://$name:$port/"
    test "$(awk 'tolower($1)=="x-keelstead-revision:"{sub(/\r$/,"",$2);print $2}' "$p.$name.headers")" = "$rev"
    if test "$1" != initial; then cmp "$W/initial.$name.body" "$p.$name.body"; fi
  done <"$p.routes" >"$p.ids"
  docker ps -aq --no-trunc | xargs -r docker inspect \
    --format '{{.Id}} {{.Name}} {{.State.Status}} {{.State.StartedAt}} {{index .Config.Labels "dev.keelstead.site"}}' |
    awk 'FILENAME==ARGV[1]{mine[$2]=1;next} !($5 in mine){print $1,$2,$3,$4}' "$W/targets" - | sort >"$p.containers"
  if test "$1" = initial; then sha256sum /etc/caddy/Caddyfile >"$W/caddy.ref"; fi
  if test ! -s "$W/targets" || test -e "$W/retired"; then sha256sum /etc/caddy/Caddyfile | cmp "$W/caddy.ref" -; fi
  units | cmp "$W/units" -
  if test "$1" != initial; then
    for f in routes ids containers; do cmp "$W/initial.$f" "$p.$f"; done
  fi
  echo "original sites as before: $1"
}
# watched: both monitors run, are fresh and have no failure that the owner has not accepted
watched() {
  local name n
  for name in edge local; do
    kill -0 "$(cat "$W/$name.log.pid")"
    test "$(($(date +%s) - $(tail -n 1 "$W/$name.log" | cut -d' ' -f1)))" -le 12
    n=$(awk '$2!="200/2"{n++} END{print n+0}' "$W/$name.log")
    echo "$name.log: $(wc -l <"$W/$name.log") checks, $n failed"
    test "$n" -le "${accepted:-0}"
  done
}
# capture SET [running]: one checked full backup
capture() {
  local p="$W/$1" id state=${2:-paused}
  mkdir "$p"
  witness "$state" >"$p/coverage.before"
  keelstead backup create | tee "$p/capture"
  grep -Fx 'Scope: host' "$p/capture"
  id=$(awk '/^Backup: /{print $2}' "$p/capture")
  [[ "$id" =~ ^[a-f0-9-]{36}$ ]]
  echo "$id" >"$p/id"
  keelstead backup verify "$id"
  witness "$state" >"$p/coverage.after"
  # Earlier proofs of retired sites are unchanged. The new ones belong to this backup.
  grep -E '^(purge_(intents|resources|completions|audit) |coverage )' "$p/coverage.before" >"$p/coverage.old"
  awk -v id="$id" '/^purge_(intents|resources|completions|audit) / || ($1=="coverage" && $2!=id)' "$p/coverage.after" |
    cmp - "$p/coverage.old"
  db keelstead 'select environment_id from purge_coverage where archive_id=? order by 1' "$id" >"$p/coverage.new"
  echo "covered retired sites: $(grep -c . "$p/coverage.new")"
  { (cd "$D/backups/$id"; sha256sum archive.tar.age receipt.json); (cd "$p"; sha256sum id); } | tee "$p/SHA256SUMS"
}
offline() {
  closed
  quiet
  for u in keelstead-agent.service keelstead-password.socket; do
    test "$(systemctl show -p ActiveState --value "$u")" = inactive
  done
}
# swap KEY: stop Keelstead if it runs, and install the programs of KEY. Nothing else may have changed since the set `pre`.
swap() (
  p="$W/pre"
  if test "$(systemctl show -p ActiveState --value keelstead-agent.service)" = active; then idle paused; fi
  systemctl stop keelstead-password.socket keelstead-agent.service
  offline
  sha256sum -c "$p/live.sha256"
  (cd "$p"; sha256sum --strict -c CONTROL.sha256)
  cd "$W/$1"
  sha256sum --quiet --strict -c SHA256SUMS
  for b in "${bins[@]}"; do install -o root -g root -m 0755 "$b" "/usr/local/bin/$b"; done
  installed "$1"
  systemctl start keelstead-password.socket keelstead-agent.service
  for n in {1..30}; do if timeout 3 keelstead agent status >/dev/null 2>&1; then break; fi; sleep 1; done
  idle paused
  closed
  witness paused | cmp "$p/before" -
  survivors "with-$1"
  health
)
# reloads [N]: how often Caddy reloaded since step 4, and that it is exactly N
reloads() {
  journalctl -u caddy.service --since "$began" --utc --no-pager -o short-iso-precise |
    grep -F 'systemd[1]: Reloaded ' >"$W/reloads" || true
  echo "Caddy reloads: $(wc -l <"$W/reloads")"
  test "$(wc -l <"$W/reloads")" = "${1:-$(wc -l <"$W/reloads")}"
}
# fresh: ID, operation and state of every job that is not recorded yet
fresh() {
  db queue 'select id,operation,state from requests order by id' |
    awk 'FILENAME!="-"{for(i=1;i<=NF;i++) seen[$i]=1;next} !($1 in seen)' "$W/initial.state" "$W/actions" -
}
# note 'OPERATION STATE'...: wait until exactly these new jobs have ended like this
note() {
  local n want
  if test -e "noted-$0"; then echo 'recorded before'; return 0; fi
  want=$(printf '%s\n' "$@" | sort)
  for n in {1..60}; do
    fresh >"$W/note.new"
    if test "$(cut -d' ' -f2- "$W/note.new" | sort)" = "$want"; then
      tee -a "$W/actions" <"$W/note.new"
      touch "noted-$0"
      return 0
    fi
    sleep 2
  done
  cat "$W/note.new"
  return 1
}
# The test site is known by its ID, because its main name changes.
sid() { awk '{print $2}' "$W/targets"; }
app() { db keelstead 'select domain from sites where id=?' "$(sid)"; }
# page NAME PATH: status and redirect over HTTPS on this server, with the public certificate
page() { curl -sS --max-time 10 --noproxy '*' --resolve "$1:443:127.0.0.1" -o "$W/page" -w '%{http_code}|%{redirect_url}\n' "https://$1$2"; }
# app_is NAME REVISION IMAGE: the site serves this version under this main name
app_is() {
  local port box
  test "$(app)" = "$1"
  test "$(keelstead site status "$1" | awk '/^Revision: /{print $2}')" = "$2"
  test "$(page "$1" /)" = '200|'
  grep -F 'Welcome to nginx!' "$W/page"
  port=$(find "/etc/caddy/keelstead/$1" -maxdepth 1 -name '*.live' -printf '%f\n')
  [[ "$port" =~ ^([0-9]+)-([0-9]+)\.live$ ]]
  box=$(docker ps -q --no-trunc --filter "publish=${BASH_REMATCH[1]}" --filter "label=dev.keelstead.site=$(sid)")
  [[ "$box" =~ ^[a-f0-9]{64}$ ]]
  docker inspect --format '{{.Config.Image}}' "$box" | grep -Fx "$image@$(awk -v n="$3" '$1==n{print $2}' "$W/images")"
}
# output PATTERN: how many saved outputs of commands and jobs have it
output() { db activity 'select body from outputs where site_id=?' "$(sid)" | grep -cF -- "$1" || true; }
# rule_is: the redirect of step 13 works on the main name, and the old name leads there
rule_is() {
  test "$(page "$second" /old)" = "308|https://$second/index.html"
  test "$(page "$first" '/old?a=1')" = "301|https://$second/old?a=1"
}
```

### 5. Host · Operator starts the other monitors and takes the backup

It pauses dispatch, takes and checks a full backup, stops Keelstead and keeps the programs, settings, keys and both databases of now. All
sites keep running.

```bash
# host 5
cd "$W"
nohup bash monitor local.log --cacert "$CA" --resolve hello.keelstead.test:8443:127.0.0.1 \
  https://hello.keelstead.test:8443/ >/dev/null 2>&1 </dev/null &
nohup bash monitor edge.log --resolve hello.keelstead.dev:443:127.0.0.1 https://hello.keelstead.dev/ >/dev/null 2>&1 </dev/null &
sleep 12
watched
survivors before
idle running
keelstead agent pause
idle paused
capture pre
keelstead audit export >pre/audit.jsonl
idle paused
systemctl stop keelstead-password.socket keelstead-agent.service
offline
witness paused >pre/before
sha256sum "$D"/{queue,keelstead}.db /etc/caddy/Caddyfile >pre/live.sha256
cd /
files=(usr/local/bin/keelstead{,-agent,-api} etc/systemd/system/keelstead-* etc/keelstead etc/caddy
  etc/sysusers.d/keelstead-api.conf etc/tmpfiles.d/keelstead-api.conf "${D#/}"/{backup-attempts,keelstead.db,queue.db})
if test -f "$D/Caddyfile.previous"; then files+=("${D#/}/Caddyfile.previous"); fi
tar cf "$W/pre/control.tar" "${files[@]}"
tar df "$W/pre/control.tar"
tar tf "$W/pre/control.tar" | grep -E '^etc/keelstead/key-v[0-9]+$'
sha256sum -c "$W/pre/live.sha256"
cd "$W/pre"
sha256sum control.tar | tee CONTROL.sha256
```

Expect *covered retired sites: 55*. Dispatch stays paused and Keelstead stopped until step 8.

### 6. Mac · Operator copies the set

The copy is slowed down on purpose, so that it does not disturb the public monitor. Allow four minutes. After an
interruption run the block again: it goes on at the last byte.

```bash
# mac 6
fetch pre
```

### 7. Owner · Open the backup

**From here to step 18 stay at the computer,** about 24 minutes. The checks of the operator in between take one or two minutes each.

`bash ~/ks044-live/go verify pre`

Type the path of the recovery key. The archive is only read, never unpacked to disk. A warning of `age` about future quantum computers
is normal. **At the end you see** *Verified manifest* with the ID of the backup and `PASSED: verify pre`.

**Nothing is installed before this has passed.**

## Upgrade · Install rc.1 and move the inventory to 32

### 8. Host · Operator installs v0.4.4-rc.1

`swap` replaces the three programs, starts Keelstead with dispatch still paused, and compares both databases, every site, every container and the
Caddy file, byte for byte. Then the block runs the upgrade without a terminal. It has to accept the backup, refuse to go on without a person and change nothing.

```bash
# host 8
swap rc
tables >"$W/tables.before"
inventory() { grep '/keelstead\.db$' "$W/pre/live.sha256" | sha256sum -c -; }
inventory
id=$(cat "$W/pre/id")
out=$(setsid --wait keelstead inventory upgrade --to=32 --backup="$id" 2>&1 </dev/null) || true
printf '%s\n' "$out"
grep -Fx 'inventory upgrade requires an interactive terminal' <<<"$out"
inventory
idle paused
reloads 0
watched
echo "The backup for the upgrade: $id"
```

### 9. Owner · The one-way upgrade

`bash ~/ks044-live/go upgrade`

It shows the backup that you opened in step 7, then *Verified full backup* with the same ID and *Upgrade inventory from schema 31 to
32?* Compare the ID, then type `yes`. Any other answer changes nothing. **At the end you see** *Inventory upgraded from schema 31
to 32.* and `PASSED: upgrade`.

If the connection breaks here, do not repeat it. Step 10 finds out what happened.

### 10. Host · Operator proves the upgrade and puts the test site online

First the proof: twelve new empty tables, one changed table, `purge_audit`, with one more line for the upgrade itself, **no Caddy reload since step 4**, and every
original site, container and server process as before. Then management goes on, and the test site goes online under its first name. Keelstead
waits for the certificate, about 15 seconds.

```bash
# host 10
if pgrep -x keelstead; then echo 'The upgrade is still running. Wait, then run this block again.'; exit 1; fi
if test -e "$D/keelstead.db-journal"; then echo 'Unfinished write. See the stop rules.'; exit 1; fi
if test "$(db keelstead 'pragma user_version')" = 31; then echo 'Still 31, nothing changed. The owner may repeat step 9.'; exit 1; fi
if test "$schema" = 31; then keep schema 32; fi
witness paused >"$W/upgraded.state"
tables >"$W/tables.after"
python3 - "$W/tables.before" "$W/tables.after" <<'PY'
import sys
a,b=({k:(int(n),h) for k,n,h in map(str.split,open(p))} for p in sys.argv[1:])
new={k:b[k][0] for k in set(b)-set(a)}; changed={k for k in a if b.get(k)!=a[k]}
print("new tables",*sorted(new)); print("changed",*changed)
if len(new)!=12 or any(new.values()): raise SystemExit("new tables")
if changed!={"purge_audit"} or b["purge_audit"][0]!=a["purge_audit"][0]+1: raise SystemExit("changed rows")
PY
survivors after-upgrade
health
quiet
reloads 0
address=$(getent ahosts hello.keelstead.dev | awk '{print $1}' | sort -u)
ip -4 -o address | grep -F " $address/"
for n in "$first" "$second"; do test "$(getent ahosts "$n" | awk '{print $1}' | sort -u)" = "$address"; done
keelstead agent resume
idle running
keelstead api enable | tee "$W/enable"
test "$(ss -H -ltn 'sport = :9443' | awk '{print $4}')" = '127.0.0.1:9443'
keelstead site create "$first" --type=docker --port=8080 --health=/
id=$(keelstead site status "$first" | awk '/^ID: /{print $2}')
[[ "$id" =~ ^[a-f0-9-]{36}$ ]]
echo "$first $id" >"$W/targets"
keelstead site authorize "$first" --repository="$image"
keelstead site deploy "$first" --image="$image@$(awk '$1==1{print $2}' "$W/images")" --private --expected-revision=0
candidate=$(keelstead site status "$first" | awk '/^Candidate: /{print $2}')
keelstead site activate "$first" --candidate="$candidate" --public --expected-revision=0
app_is "$first" 1 1
keelstead site domain "$first" --list | tee "$W/names"
awk -v n="$first" '$1==n && $2=="main" && $4=="issued" && $NF~/^(letsencrypt|zerossl)$/{ok=1} END{exit !ok}' "$W/names"
test "$(curl -sS --max-time 10 --noproxy '*' --resolve "$first:80:127.0.0.1" -o /dev/null -w '%{http_code}|%{redirect_url}' "http://$first/a?b=1")" = "308|https://$first/a?b=1"
survivors with-site
reloads
watched
```

Expect *Caddy reloads: 2*: one from management, one from the new site.

### 11. Mac · Operator opens the tunnel and checks its certificate

**This comes before the owner types a password.** The dashboard uses a certificate of the server's own Caddy, which no browser knows. The block
proves three things: the certificate file came over SSH with the fingerprint that the server printed, the only listener on port 9443 of the Mac is this SSH tunnel, and
the page behind it holds a certificate of exactly this authority. Then it looks at the test site from outside.

```bash
# mac 11
scp "$H:/root/ks044/enable" "$M/"
printed=$(sed -n 's/^Caddy root SHA-256 //p' "$M/enable")
found=$(openssl x509 -in "$M/review.crt" -outform DER | shasum -a 256 | cut -d' ' -f1)
echo "printed by the server $printed"
echo "in review.crt         $found"
[[ "$printed" =~ ^[a-f0-9]{64}$ ]]
test "$printed" = "$found"
ssh -f -N -o ExitOnForwardFailure=yes -o ServerAliveInterval=30 -L 127.0.0.1:9443:127.0.0.1:9443 "$H" >/dev/null 2>&1
tunnel=$(lsof -t -nP -iTCP:9443 -sTCP:LISTEN)
[[ "$tunnel" =~ ^[0-9]+$ ]]
ps -o args= -p "$tunnel" | grep -F '127.0.0.1:9443:127.0.0.1:9443'
origin=$(grep -oE 'https://ks-[a-z0-9-]+\.localhost:9443' "$M/enable" | head -n 1)
test "$(curl -sS --noproxy '*' --max-time 10 --cacert "$M/review.crt" --resolve "${origin#https://}:127.0.0.1" -o /dev/null -w '%{http_code}' "$origin/")" = 200
for n in "$first" "$second"; do
  test "$(dig +short @1.1.1.1 A "$n")" = "$(dig +short @1.1.1.1 A hello.keelstead.dev)"
  test -z "$(dig +short @1.1.1.1 AAAA "$n")"
done
test "$(visit "https://$first/")" = '200|'
echo "The certificate of the tunnel is right. The owner may sign in: $origin"
```

The operator sends the owner the address in the last line.

## Dashboard · Names, routing, a command and a cron job

The owner opens the test site from the list of sites, `rehearsal-044.keelstead.dev`, and stays on it. Its sections are tabs at the top.

### 12. Owner · Sign in, add the second name and make it the main one

1. **Only after `PASSED: mac 11`.** In the separate Firefox profile open **Settings** → **Privacy & Security** → **Certificates** → **View Certificates** →
   **Authorities** → **Import**. Choose `~/ks044-live/review.crt` and tick only websites. If it is there from the last run, Firefox says so. Never trust it in macOS.
2. Open the address of step 11. **If Firefox warns about the certificate, stop and tell the operator.** Type nothing.
3. Sign in with your **Password** and an **Authentication code** from the phone. Leave **Email address** empty. **Source** opens commit `033dd9d`.
4. Open `rehearsal-044.keelstead.dev`. The tab **Domains & SSL** shows it as *Main*, *Let’s Encrypt*, *Issued*.
5. **Add domains**. **Domain names**: `rehearsal-044b.keelstead.dev`. It must say *Ready*. Leave *Redirect to the main domain*. Press **Add domains** and wait for *Domains
   added.* → **Done**. The second line says *Redirects to main* and *Issued*. If it says *Waiting for certificate*, wait and reload the page.
6. In that line press **Make main**. The dialog shows `rehearsal-044.keelstead.dev → rehearsal-044b.keelstead.dev`. Type your **Operator password** and
   press **Make main**. Wait for *The site restarted on its new main domain.* → **Done**.

**At the end you see** `rehearsal-044b.keelstead.dev` as *Main* and the first name as *Redirects to main*. **Tell the operator** and go straight on.

### 13. Owner · A redirect, access logs, a saved command and a cron job

1. Tab **Routing** → **Routing rules** → **Add rule**. *Redirect*, **Source path** `/old`, **Destination** `/index.html`, *308*. Press **Save**.
2. **Logging**: *Access logs* are on. Set **Access log retention** to `7`.
3. **Review changes**. It lists *Routing rules changed* and *Access log retention · 14 → 7*. Press **Apply**. It says *Routing changes applied.*
4. Tab **Deployments** → **Commands** → **Add command**. Type this line, then your **Operator password**, and press **Save commands**. It says *Commands saved. Nothing ran.*

   ```text
   sh -c 'nginx -v 2>&1; echo ks044 done'
   ```

5. Tab **Workers & Cron** → **Cron jobs** → **Add cron job**. **Name** `Tick`, **Schedule** *Every minute*, and this **Command**. Type your **Operator password**, press **Add
   cron job**, then **Done**.

   ```text
   sh -c 'echo tick; nginx -v 2>&1'
   ```

**At the end you see** the job *Tick* with a next run. **Tell the operator.** The next step waits for its second run.

### 14. Mac · Operator checks both names from outside, during step 13

The new main name answers. The old one, still with its own certificate, leads there with the path and the query. Plain HTTP leads to HTTPS.

```bash
# mac 14
test "$(visit "https://$second/")" = '200|'
grep -F 'Welcome to nginx!' "$M/page"
test "$(visit "https://$first/a?b=1")" = "301|https://$second/a?b=1"
test "$(visit "http://$second/a?b=1")" = "308|https://$second/a?b=1"
echo "both names are right from outside"
```

### 15. Host · Operator checks names, routing, logs and the job

An access log keeps the path of a request and leaves out its query, because queries can hold passwords. The block sends one and looks. Then it waits until
the job has run twice by itself, each time once.

```bash
# host 15
note 'domain-add succeeded' 'domain-main succeeded' 'routing-apply succeeded' 'commands-save succeeded' 'cron-save succeeded'
app_is "$second" 2 1
keelstead site domain "$second" --list | tee "$W/names"
test "$(awk 'NR>1 && $4=="issued"{print $1,$2}' "$W/names" | sort)" = "$first redirect"$'\n'"$second main"
rule_is
keelstead site routing show "$second" | tee "$W/routing"
grep -F 'redir /old /index.html 308' "$W/routing"
grep -F 'roll_keep_for 7d' "$W/routing"
page "$second" '/old?probe=ks044probe'
sleep 2
log=/var/log/caddy/keelstead-$(sid).log
test "$(stat -c '%U:%a' "$log")" = caddy:640
grep -cF '"/old?"' "$log"
if grep -F ks044probe "$log"; then exit 1; fi
keelstead site commands show "$second"
test "$(output 'ks044 done')" = 0
for n in {1..75}; do if test "$(output 'tick\nnginx version: nginx/1.30.9')" -ge 2; then break; fi; sleep 2; done
keelstead site cron list "$second"
db activity 'select state,count(*),count(distinct due) from runs where site_id=? group by state' "$(sid)" | tee "$W/runs"
awk '$1!="ok" || $2!=$3 || $2<2{exit 1}' "$W/runs"
survivors with-routing
health
reloads
watched
```

Expect *Caddy reloads: 5*. Adding the name, making it the main one and applying the routing cost one each. Saving the command and the job cost none.

### 16. Owner · Update to image 2

1. On the site's **Overview** press **Deploy**.
2. **Release image**: paste this line. Leave the **Release label**.

   ```text
   docker.io/nginx/nginx-unprivileged@sha256:8f7dde828ae92704e384f0d03d15aad4e5aac6b21240b06fd3e6bcc097f1873a
   ```

3. Under **Commands** the line *Command 1 · sh -c 'nginx -v 2>&1; echo ks044 done'* is ticked. Tick **Back up first** too.
4. Press **Deploy update** and wait.

**At the end you see** *Revision r3 is online.*, and *Command 1* with *Exit 0*. Open its **Output**: `nginx version: nginx/1.31.11` and `ks044 done`.

### 17. Host · Operator checks the update

The command ran once, in the new image. The routing settings stayed. The job goes on in the new version, within a minute.

```bash
# host 17
note 'update succeeded'
app_is "$second" 3 2
rule_is
test "$(output 'nginx version: nginx/1.31.11\nks044 done')" = 1
db keelstead 'select command,state,exit_code from command_steps where site_id=?' "$(sid)" | tee "$W/steps"
test "$(cat "$W/steps")" = '1 ok 0'
for n in {1..60}; do if test "$(output 'tick\nnginx version: nginx/1.31.11')" -ge 1; then break; fi; sleep 2; done
test "$(output 'tick\nnginx version: nginx/1.31.11')" -ge 1
reloads "$(wc -l <"$W/reloads")"
watched
```

### 18. Owner · Roll back, remove the job, and say yes to retiring the site

1. On the site's **Overview** press **Roll back**. It shows *Current* r3 and *Restore* r2, and says *Rollback runs no commands.*
2. Press **Confirm rollback**. It asks for no password, because both versions are public already. **Overview** then shows revision r4.
3. Tab **Workers & Cron** → **Cron jobs** → **Remove** beside *Tick*, and **Remove** again. It says *Cron job removed.* → **Done**.
4. Your picture at the top right → **Sign out**. The sites disappear from the page.
5. **Say yes to retiring exactly one site, `rehearsal-044b.keelstead.dev`,** with its old name. Its files, history and backups stay on the server.

**Leave the DNS records alone until step 21.** You are free for about six minutes.

## Close

### 19. Host · Operator retires the site, compares everything and takes the last backup

It checks the rollback first: image 1 is back, the redirect still works, no command ran again, and the job is gone. Then it retires the one site.
Every earlier job must be as at the start, and only the jobs of this run may be new.

```bash
# host 19
cd "$W"
if test -e early; then
  mapfile -t rows < <(fresh | awk '{print $2" succeeded"}')
  if test "${#rows[@]}" -gt 0; then note "${rows[@]}"; fi
else
  note 'rollback succeeded' 'cron-remove succeeded'
fi
if test ! -e retired; then
  test "$(wc -l <targets)" = 1
  name=$(app)
  [[ "$name" =~ ^rehearsal-044b?\.keelstead\.dev$ ]]
  if test ! -e early; then
    app_is "$second" 4 1
    rule_is
    test "$(output 'ks044 done')" = 1
    keelstead site cron list "$second" | grep -F 'has no cron jobs.'
  fi
  test "$(db queue 'select count(*) from sessions')" = 0
  keelstead site retired | awk 'NR>1{print $1,$2}' >retired.before
  keelstead site delete "$name" >delete.plan
  keelstead site delete "$name" "$(grep -oE -- '--confirm=[^ ]+' delete.plan | head -n 1)"
  rm delete.plan
  keelstead site retired | awk 'NR>1{print $1,$2}' | sort | cmp - <({ cat retired.before; echo "$(sid) $name"; } | sort)
  touch retired
fi
test -z "$(docker ps -aq --filter "label=dev.keelstead.site=$(sid)")"
if test "$(cat /etc/keelstead/api.state)" != off; then keelstead api disable; fi
closed
quiet
idle running
installed rc
survivors final-state
health
test -z "$(fresh)"
witness running >jobs.now
grep '^job ' jobs.now | grep -vFf <(cut -d' ' -f1 actions) | cmp - <(grep '^job ' initial.state)
test "$(db queue "select count(*) from requests where finished='' or payload is not null")" = 0
cut -d' ' -f2- actions | sort | uniq -c | tee ledger
if grep -v ' succeeded$' ledger; then exit 1; fi
if test ! -e final; then capture final running; fi
{ cat pre/coverage.new; sid; } | sort | cmp - final/coverage.new
idle running
witness running >final.state
grep -E '^(requests|api_actions|audit |operator|keelstead |queue )' final.state
timers >expected.timers
keelstead audit export >final.audit
reloads
watched
```

Expect *covered retired sites: 56*, 8 new jobs, 535 requests, inventory 32, queue 7 and *Caddy reloads: 7*.

### 20. Mac · Operator closes the tunnel and copies the last set

Four minutes again.

```bash
# mac 20
p=$(lsof -t -nP -iTCP:9443 -sTCP:LISTEN || true)
if test -n "$p"; then
  ps -o args= -p "$p" | grep -F '127.0.0.1:9443:127.0.0.1:9443'
  kill "$p"
  sleep 2
fi
if lsof -nP -iTCP:9443 -sTCP:LISTEN; then exit 1; fi
fetch final
```

### 21. Owner · Delete the DNS records and open the last backup

1. At Cloudflare delete the two **A** records `rehearsal-044` and `rehearsal-044b`. Leave `hello` alone.
2. `bash ~/ks044-live/go verify final`

**At the end you see** *Verified manifest* and `PASSED: verify final`. That was your last task.

### 22. Mac · Operator stops the monitors and writes the report

Each monitor is stopped by its process number. The block first runs a small one of its own on the server, `host 22`. Then it waits until both names are gone from public DNS.

```bash
# mac 22
bash "$M/go" host 22
cd "$M"
p=$(cat public.log.pid)
ps -o args= -p "$p" | grep -F 'monitor public.log'
kill "$p"
sleep 6
if pgrep -fl 'bash .*monitor'; then exit 1; fi
scp "$H:/root/ks044/"{edge.log,local.log,reloads,final.state,ledger} "$M/"
shasum -a 256 public.log edge.log local.log
python3 - <<'PY'
import datetime,os,sys
utc=lambda t:datetime.datetime.fromtimestamp(t,datetime.timezone.utc).strftime("%H:%M:%S")
reloads=[datetime.datetime.fromisoformat(x.split()[0]).timestamp() for x in open("reloads")]
print(len(reloads),"Caddy reloads",*map(utc,reloads))
stop=[]
for name in "public.log","edge.log","local.log":
    data=[(int(t),code) for t,code in map(str.split,open(name))]
    gap=max(b[0]-a[0] for a,b in zip(data,data[1:]))
    bad=[(t,code) for t,code in data if code!="200/2"]
    print(name,utc(data[0][0]),utc(data[-1][0]),len(data),"checks",len(bad),"failed, longest gap",gap,"s")
    for t,code in bad: print("  ",utc(t),code,"at a reload, F-1" if any(t-2<=r<=t+6 for r in reloads) else "no reload near it")
    if bad or gap>10 or data[0][0]>os.path.getmtime("pre/manifest") or data[-1][0]<os.path.getmtime("final/manifest")-10: stop.append(name)
sys.exit("The owner decides about: "+" ".join(stop) if stop else print("no failed check"))
PY
for n in "$first" "$second"; do
  for i in {1..30}; do if test -z "$(dig +short @1.1.1.1 A "$n")"; then break; fi; sleep 5; done
  test -z "$(dig +short @1.1.1.1 A "$n")"
done
echo "both names are gone from public DNS"
```

```bash
# host 22
sleep 6
watched
for name in edge local; do
  p=$(cat "$W/$name.log.pid")
  tr '\0' ' ' <"/proc/$p/cmdline" | grep -F "monitor $name.log"
  kill "$p"
done
sleep 6
if pgrep -fa 'bash monitor'; then exit 1; fi
reloads
```

A failure in `public.log` alone points at the network between the Mac and the server. Record every failure, also an accepted one.

The operator writes the result with UTC times, job counts, revisions, the names and checksums of both recovery
sets, the monitor report and every decision of the owner. Recovery sets, the test images on the server and both `ks044` folders
stay until the owner decides about them.

## Closing early

Possible at any point from step 10 to step 18, with the owner's yes to closing and to retiring the one test site.

1. If the dashboard is open, the owner signs out.
2. `bash ~/ks044-live/go look 'touch /root/ks044/early'`
3. Run steps 19 to 22 as written. Step 19 then records the jobs that did run, and retires the site with whatever it has. It still stops if one of them failed.

The server then has inventory 32. **Before step 9** there is a way back to v0.4.3-rc.1, in the [stop rules](#way-back).
After an early close a later run needs a new baseline and new folder names. Never delete or reuse the evidence of this run.

## Stop rules

- At the first surprise start nothing new. Keep the monitors and all sites running. Record the time, the step and the last lines. The owner decides.
- Never use `--force`, purge or edit a database to get past a stop.
- **Before `go host N again`** find out how far the block came, with `go look`. Blocks 4, 5, 8 and 10 change or create things and may need a shorter
  block of their own, which the owner approves. Blocks 15, 17 and 19 can run again as they are.
- **An unfinished write.** A check says *journal left*. Never delete that file. With the owner's yes, keep `keelstead-agent.service` and
  `keelstead-password.socket` stopped and follow [Recover an interrupted SQLite write](CLI.md#recover-an-interrupted-sqlite-write).
- **After step 9 never install v0.4.3.** It cannot open inventory 32. Prefer a repair of rc.1. Going back means an offline restore of
  `pre` and its `control.tar`, with a plan of its own. It loses every later job, record and change.
- **More than 24 hours** between steps 5 and 9, or any change of the inventory in between: the upgrade refuses the backup.
  A new one needs a new set, a new copy and the owner's decision.
- **A name gets no certificate.** Check both records: right address, grey cloud, no AAAA record. The main name keeps working meanwhile. Do not add and remove the
  name again and again, because Let's Encrypt limits the number of certificates.
- **An update that fails** leaves the old version online. Do not try other values to get past it. *A job is still running* means: wait a minute, then press the same button.
- **A code that is refused.** *This code was already used* means: wait for the next one. After five wrong codes the page waits 15 minutes.
  If the phone is lost, `keelstead operator two-factor --remove` on the server lets the owner in again.
- **A failed monitor check.** Tell the owner. If they accept it, the operator adds the accepted number, for example
  `go look 'echo accepted=1 >>/root/ks044/vars'`, and records it.
- **The tunnel is lost.** Jobs on the server go on. Do not repeat a click. Stop the old tunnel by its process number, open it with the `ssh -f` line of step 11 and look
  in **Activity** first. If the page offers **Retry same request**, use only that.

`control.tar` holds keys and stays on the server, readable only by root. Never open or copy it. It helps after a failed installation, not after the loss of the server.

### Way back

**Only before step 9, and only with the owner's yes,** for example when step 8 fails. It installs the programs of v0.4.3-rc.1 again, also after an installation
that stopped in the middle. It stops if either database is not, byte for byte, the one of step 5.

```bash
# host 30
swap old
quiet
keelstead agent resume
idle running
reloads 0
watched
```

The run is over then. The operator stops the monitors with `go host 22` and by hand on the Mac, the owner deletes the DNS records, and the operator writes down what happened.

## Lab check of this guide

All blocks ran on 27 December 2026 from this file, in order, on disposable offline ARM64 guests with the ARM64 packages of v0.4.3-rc.1 and
v0.4.4-rc.1. Each run began on a fresh guest like the server: v0.4.3-rc.1, inventory 31, queue 7, two-factor login on, MySQL, the network setting, 55
covered retired sites, one disabled test timer and Caddy 2.11.9.

| Run on a fresh guest | New jobs | Caddy reloads | Failed monitor checks | Time in the lab |
| --- | ---: | ---: | ---: | --- |
| All 22 steps | 8 | 7 | 0 | 3 min 32 s |
| Closed early after step 15 | 5 | 7 | 0 | 3 min 1 s |
| Closed early after step 11 | 0 | 4 | 0 | 1 min 14 s |
| Way back after step 8, with rc.1 running | 0 | 0 | 0 | 55 s |
| Way back after step 5, with Keelstead stopped | 0 | 0 | 0 | 50 s |

**Changed for the lab:** ARM64 packages and checksums, and revision 1 for the two hello sites. Docker Hub was a stand-in inside the guest, with a token for everybody and two
small NGINX images that report the versions of the real ones. DNS and the certificate authority were the lab's own, so the check of the issuer
also accepted that one. The container program replaced SSH, and a small relay replaced the tunnel. The check for the public commit was answered by the lab.

**Only the real server can prove:** public DNS, certificates of Let's Encrypt, the two real images with the AMD64 packages, a real SSH tunnel, the monitor
over the internet, Firefox and the phone. Whether Docker Hub still has both images is asked for the first time in step 1.

**The owner's clicks were API calls,** the same ones that the dashboard sends, with codes computed from the key. Every label was
read in the source of the dashboard. No browser ran this guide.

**Stops that were tried:** *no* at the upgrade question, then step 10, then the upgrade and step 10 again; a wrong certificate file in step 11, which
stopped before the tunnel was opened; MySQL stopped by hand, which the checks of the server processes and of `keelstead doctor` both named.

**Corrected on the way:** the guide said that the rollback asks for a password and the name. It does not, because both versions are public. Three checks, of
the clock, the server processes and the doctor, were made stricter after the early closes and the ways back had run. The full run was repeated with the final text.
