# v0.4.3 VPS rehearsal

**Written for v0.4.3-rc.1 · source `75c0b9c56610ef669828bbb3a0bd093e9eee9a5c` · not run live yet.** Read the
[gates of the plan](milestones/v0.4.3-plan.md#proposed-live-gates), the [stop rules](#stop-rules) and the
[lab check](#lab-check-of-this-guide) first.

The **operator** runs every terminal block, from a Mac over SSH. The **owner** gives two approvals, types every password,
code, token and confirmation, clicks in the dashboard and opens each recovery set with the recovery key. Nobody else
uses the server during the run.

## The run in short

| Part | Steps | What happens |
| --- | --- | --- |
| Preparation | 1–5 | Two small test images go to a private package of the owner on GitHub |
| Baseline | 6–9 | Record the server, start three monitors, take a verified backup |
| A · Install and return | 10–12 | Install rc.1 on inventory 30, check every site, return to v0.4.2, check again, install rc.1 again |
| B · Upgrade and two-factor login | 13–22 | **One way:** inventory 31, then queue 7. Turn two-factor login on, sign in with a code, remove it from the terminal, turn it on again |
| C · Private image, port and limits | 23–35 | A new private site from the private image, another port, a wrong port, new limits, a rollback. Retire the site, remove the credential, compare every original site |
| Close | 36–40 | Management off, last verified backup, monitors off, tokens deleted |

**The two approvals**

| Approval | Covers |
| --- | --- |
| 1 | Steps 1 to 12: the push of the two test images, the baseline and gate A |
| 2 | Steps 13 to 40: gates B and C and the close. It names **the one-way upgrade to inventory 31**: after it the server cannot simply go back to v0.4.2 |

Within an approval the operator reports each finished gate in one line and goes on. A stop ends the approval until the
owner decides. [Closing early](#closing-early) after gate A or B needs the owner's yes.

**Why the return goes to final v0.4.2 and not to v0.4.2-rc.1.** v0.4.2 is what users have and what the
[upgrade guide](UPGRADE-v0.4.3.md#return-to-v042) promises. Its programs differ from rc.1 only in the version text, so
nothing is lost, and the return is proven for the released files. The programs of rc.1 stay on the server for the case
that the first installation has to be undone.

**What the owner does**, about 40 minutes in a run of two to three hours:

| Step | Task | Minutes |
| --- | --- | ---: |
| before 1 | Approval 1. The source commit must be on public `dev`, because the dashboard links to it | 2 |
| 3, 5 | A token to push, sign in to ghcr.io, look at the package, delete the token | 6 |
| 9, 11, 14, 37 | Open one recovery set each time | 1 each |
| before 13 | Approval 2 | 1 |
| 16 | Type `yes` for the upgrade | 1 |
| 19 | Sign in, turn two-factor login on with the phone, sign in with a code | 5 |
| 21 | The same again after the removal | 4 |
| 23 | A read-only token, the credential and the site | 7 |
| 25, 27, 29, 31 | Update, wrong port, new limits, rollback | 2 each |
| 33, 34 | Yes to the retirement, remove the credential, sign out | 3 |
| 40 | Delete the token, decide about the package | 2 |

**Decide before starting:** two-factor login stays **on** after the run. Keep the entry in the phone app. Management is off
at the end, so it matters again only at the next sign-in.

**Limits of this run.** Only the new `site-….localhost` site may change. `hello.keelstead.dev`, `hello.keelstead.test`,
`purge-ks037.keelstead.test` and all retired sites are only compared. No reboot, load test, fault injection, `--force`, purge,
cleanup, or change to sshd or the Docker daemon. Restores, killed agents and wrong clocks are lab cases. F-1 stays open for
HTTP/1.1: a new connection can still be dropped at a Caddy reload, and the monitors use HTTP/2.

**Secrets.** Nobody prints, copies or moves `/etc/keelstead/key-v1`, recovery keys, passwords, tokens, codes or the key behind
the QR code. The owner types them only into the dashboard, GitHub or a password prompt. No screenshots of those pages.

## How the blocks run

Each block of this guide has a name in its first line, such as `# host 6`. The small program of step 1 cuts it out of a
fixed copy of this file, saves it and runs it with bash. So the same short command works in zsh and in bash:

```text
bash ~/ks043-live/go host 6
```

- **Every block must end with `PASSED:` and its name.** Anything else is a stop. The line `STOP at:` names the check
  that failed. A block that passed does not run twice.
- A block on the server goes on when the connection breaks. Give the same command again: it shows the same run and does
  not repeat anything.
- After a stop and the owner's yes, `go host N again` runs a server block again. Read the [stop rules](#stop-rules) first.
- `go look 'COMMAND'` is for extra reads. It runs in a shell of its own and cannot disturb a block or the run.
- Everything printed is kept in `~/ks043-live/run` and `/root/ks043/run`. That is the record of the run.
- The owner's commands are `go login`, `go verify SET` and `go upgrade`.

## Preparation · Two test images in a private package

**Approval 1 starts here.**

### 1. Mac · Operator sets up

At the root of the reviewed checkout. It asks for the SSH destination, which stays in a private file. It creates the
folders `~/ks043-live` and `/root/ks043` and stops if one exists. Both volumes must be encrypted, the Mac on mains power with the lid open.

```text
mkdir -m 700 ~/ks043-live && awk '/^# go$/{on=1} /^```$/{on=0} on' docs/REHEARSAL-v0.4.3.md >~/ks043-live/go && bash ~/ks043-live/go start
```

Last line: `PASSED: start`. It also prints the checksum of the guide in use.

```bash
# go
# start | mac N | host N | look 'COMMAND' ............ operator
# login | verify SET | upgrade ....................... owner
set -euo pipefail
umask 077
export LC_ALL=C TZ=UTC
M=$HOME/ks043-live
case $M in *[!A-Za-z0-9/._-]*) echo "STOP: unexpected folder name $M"; exit 1 ;; esac
trap 'echo "STOPPED: $command $what"' ERR
command=${1:-} what=${2:-} mode=${3:-}
part() { awk -v b="# $1" '/^```bash$/{getline; on=($0==b)} /^```$/{on=0} on' "$M/guide.md"; }
remote() { ssh "root@$(cat "$M/host")" "$@"; }
finish() { if test "$1" = 0; then echo "PASSED: $command $what"; else echo "STOPPED: $command $what"; fi; exit "$1"; }
# Runs on the server. A block goes on when the connection breaks. The same command then shows it again.
runner='umask 077; cd /root/ks043/run || exit 1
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
    test -f docs/REHEARSAL-v0.4.3.md
    mkdir "$M/run"
    pwd >"$M/repo"
    cp docs/REHEARSAL-v0.4.3.md "$M/guide.md"
    read -r -p 'SSH destination, without a user name: ' H </dev/tty
    [[ "$H" =~ ^[A-Za-z0-9._-]+$ ]]
    printf '%s\n' "$H" >"$M/host"
    remote 'umask 077; mkdir /root/ks043 /root/ks043/run'
    shasum -a 256 "$M/guide.md"
    finish 0 ;;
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
  login)
    podman login --authfile "$M/push.json" --username michaelsowah ghcr.io
    finish 0 ;;
  verify)
    [[ "$what" =~ ^(pre|returned|schema31|final)$ ]]
    cd "$M/$what"
    id=$(cat id)
    shasum -a 256 -c SHA256SUMS
    read -r -p 'Path of the recovery key on this Mac: ' key </dev/tty
    test -f "$key"
    age -d -i "$key" archive.tar.age | "$M/keelstead-mac" backup verify "$id" --stdin | tee manifest | grep -v ' captured '
    grep -qF "Verified manifest $id " manifest
    finish 0 ;;
  upgrade)
    id=$(cat "$M/schema31/id")
    [[ "$id" =~ ^[a-f0-9-]{36}$ ]]
    ssh -t "root@$(cat "$M/host")" "keelstead inventory upgrade --to=31 --backup=$id"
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
M=$HOME/ks043-live
cd "$(cat "$M/repo")"
H=root@$(cat "$M/host")
repo=ghcr.io/michaelsowah/ks043-rehearsal
source=75c0b9c56610ef669828bbb3a0bd093e9eee9a5c
fetch() (
  local p="$M/$1" files=(id SHA256SUMS) id f
  if test "$1" != final; then files+=(CONTROL.sha256); fi
  mkdir -p "$p"
  for f in "${files[@]}"; do scp "$H:/root/ks043/$1/$f" "$p/"; done
  id=$(cat "$p/id")
  [[ "$id" =~ ^[a-f0-9-]{36}$ ]]
  for f in receipt.json archive.tar.age; do
    printf 'get -a %s %s\n' "/var/lib/keelstead/backups/$id/$f" "$p/$f"
  done | sftp -l 5600 -b - "$H"
  cd "$p"
  shasum -a 256 -c SHA256SUMS
)
stop_monitor() {
  local p
  p=$(cat "$1.pid")
  ps -o args= -p "$p" | grep -F "monitor $1"
  kill "$p"
  sleep 6
  if ps -p "$p"; then return 1; fi
}
```

### 2. Mac · Operator checks the packages and builds the images

The two images hold the same tiny PHP page on the real FrankenPHP base of the last rehearsal, which is already on
this Mac. Image 1 listens on port 8080, image 2 on port 3000. Both answer `/health`. Nothing is downloaded. The three
AMD64 packages must be in `bin/` of the checkout.

```bash
# mac 2
git diff --exit-code "$source" HEAD -- ':!docs' ':!README.md' ':!scripts/acceptance'
test -z "$(git status --porcelain)"
test "$(git rev-parse 'v0.4.2^{}')" = 55bfea60ce002427bcb72214789ee88eb05ae2d4
git merge-base --is-ancestor "$source" "$(git ls-remote --exit-code https://github.com/MichaelSowah/keelstead.git refs/heads/dev | cut -f1)"
GOPROXY=off CGO_ENABLED=0 go build -trimpath -o "$M/keelstead-mac" ./cmd/keelstead
"$M/keelstead-mac" version
cat >"$M/packages" <<'LIST'
old v0.4.2-rc.1 711e97bf90c990b4f68511dd9847bc1cb33908be 0d1d4a1982bf844a73501844145f52f252f34d779777228581062fdb61d08ee8 cd51866d01b2cec885f6bfb3d69c97a9a95827c37a72ff3e8d69a5b8c4ece83c
base v0.4.2 55bfea60ce002427bcb72214789ee88eb05ae2d4 8f4702e61f4c7cbddff5db3e09ca3d5b8d49e3643efb5f9befe4c0505f598de2 69bd6717620f09c2748fbb7ebcb69a4c4dfc1688ec6fe7a3c1c17f52347f1f65
rc v0.4.3-rc.1 75c0b9c56610ef669828bbb3a0bd093e9eee9a5c 75b6b83b5b6f78f991a8b5fe8abe0507882b3a75a0e7467c43aaa92bdab1bd0e 76e6f9e8a420318b8927b768ff4baa14020f61e13abac802e7ab368ecc1acb24
LIST
while read -r key v rev sum dash; do
  file="bin/$v/keelstead-$v-linux-amd64.tar.gz"
  python3 scripts/package_release.py amd64 verify "$file" "$rev" "$sum"
  test "$(tar xOzf "$file" dashboard.json | shasum -a 256 | cut -d' ' -f1)" = "$dash"
  cp "$file" "$M/$key.tgz"
done <"$M/packages"
base=localhost/ks042-php84:full
test "$(podman image inspect --format '{{.Digest}} {{.Architecture}}' "$base")" = \
  'sha256:c29b692ddf8d10d2d75b0cdba11f0a7dfb9781721939f076b9a138db03954ffa amd64'
mkdir -p "$M/image"
cat >"$M/image/index.php" <<'PHP'
<?php
$path = parse_url($_SERVER['REQUEST_URI'], PHP_URL_PATH);
header('Content-Type: application/json');
if ($path === '/slow') sleep(25);
elseif ($path !== '/' && $path !== '/health') http_response_code(404);
echo json_encode(['test' => 'ks043', 'release' => getenv('KS_RELEASE'), 'port' => getenv('SERVER_NAME'), 'path' => $path], JSON_UNESCAPED_SLASHES), "\n";
PHP
cat >"$M/image/Containerfile" <<LIST
FROM $base
ARG RELEASE
ARG PORT
COPY --chmod=0644 index.php /app/public/index.php
ENV KS_RELEASE=\$RELEASE SERVER_NAME=:\$PORT
LABEL org.opencontainers.image.source= org.opencontainers.image.title=ks043-rehearsal
LIST
for pair in 1:8080 2:3000; do
  n=${pair%:*}
  podman build --no-cache --pull=never --network=none --platform linux/amd64 --build-arg "RELEASE=$n" --build-arg "PORT=${pair#*:}" \
    -t "$repo:$n" "$M/image"
  podman image inspect --format '{{join .Config.Env " "}} {{.Architecture}}' "$repo:$n" |
    grep -oE "KS_RELEASE=$n SERVER_NAME=:${pair#*:} amd64\$"
done
podman images --filter "reference=$repo"
```

### 3. Owner · Make the push token and sign in to ghcr.io

1. Open `https://github.com/settings/tokens/new?scopes=write:packages`. The address chooses the right permissions.
2. **Note:** `ks043 push`. **Expiration:** *7 days*.
3. Only **write:packages** and **read:packages** may be ticked. Untick **repo** if it is.
4. Press **Generate token** and copy the token. GitHub shows it once.
5. In a terminal: `bash ~/ks043-live/go login`. Paste the token at `Password:` and press Return. Nothing shows while you paste.

Last line: `PASSED: login`. The sign-in is kept in one private file, which step 4 deletes.

### 4. Mac · Operator pushes, then checks that the package is private

About 100 MB go up. The second image adds almost nothing. The check at the end asks ghcr.io without a sign-in and must
be refused.

```bash
# mac 4
trap 'rm -f "$M/push.json"' EXIT
rm -f "$M/images"
for n in 1 2; do
  podman push --authfile "$M/push.json" --digestfile "$M/digest" "$repo:$n"
  digest=$(cat "$M/digest")
  [[ "$digest" =~ ^sha256:[a-f0-9]{64}$ ]]
  echo "$n $digest" >>"$M/images"
done
podman logout --authfile "$M/push.json" ghcr.io
name=${repo#ghcr.io/}
guest=$(curl -sS "https://ghcr.io/token?service=ghcr.io&scope=repository:$name:pull" | sed -n 's/.*"token":"\([^"]*\)".*/\1/p')
for n in 1 2; do
  code=$(curl -sS -o /dev/null -w '%{http_code}' -H "Authorization: Bearer $guest" "https://ghcr.io/v2/$name/manifests/$n")
  echo "image $n without a sign-in: $code"
  case "$code" in 401|403|404) ;; *) exit 1 ;; esac
done
cat "$M/images"
```

If it is **not** private, stop. The owner opens the package, **Package settings**, and looks at its visibility.

### 5. Owner · Look at the package and delete the push token

1. Open `https://github.com/MichaelSowah?tab=packages` and choose **ks043-rehearsal**. Beside the name it says **Private**.
2. Open `https://github.com/settings/tokens` and delete **ks043 push** with **Delete**. It is not needed again.

## Baseline · Record the server and take a backup

### 6. Host · Operator reads the state

Read only. The server must be exactly as the [last run](milestones/v0.4.2.md#final-state) left it: v0.4.2-rc.1, inventory 30,
queue 6, 522 requests, MySQL and the network setting on, management off, dispatch running, one disabled test timer.
A warning about an old backup is allowed here. The clock must be synchronised, because codes depend on it.

```bash
# host 6
test ! -e "$W/vars"
test "$(uname -m)" = x86_64
grep -Fx 'VERSION_ID="24.04"' /etc/os-release
keep began "$(date -u '+%Y-%m-%d %H:%M:%S UTC')"
if pgrep -fa 'bash .*monitor|serve\.py'; then exit 1; fi
big=$(find "$D/backups" -name archive.tar.age -printf '%s\n' | sort -n | tail -n 1)
free=$(df -B1 --output=avail "$D" | tail -n 1)
echo "largest archive $((big / 1048576)) MiB, free $((free / 1048576)) MiB"
test "$free" -gt "$((big * 20 + 10 * 1024 ** 3))"
free -m
for b in "${bins[@]}"; do test "$(command -v "$b")" = "/usr/local/bin/$b"; "$b" version; done
test "$(keelstead version)" = 'keelstead v0.4.2-rc.1'
caddy version
docker version --format '{{.Server.Version}}'
services
for u in agent.service api.service api.socket password.socket password@check.service; do
  test -z "$(systemctl show "keelstead-$u" -p DropInPaths --value)"
done
closed
quiet
idle running
test "$(timedatectl show -p NTPSynchronized --value)" = yes
test "$(sysctl -n net.ipv4.tcp_migrate_req)" = 1
health 'backup attention required'
keelstead recovery status
keelstead site list
witness running | tee "$W/initial.state"
cmp "$prev/final.state" "$W/initial.state"
```

These helpers are put in front of every block on the server. They only define names, and read the few values saved in
`/root/ks043/vars`.

```bash
# lib host
set -Eeuo pipefail
umask 077
export LC_ALL=C TZ=UTC
trap 'echo "STOP at: ${BASH_COMMAND%%$'"'\n'"'*}"' ERR
W=/root/ks043
prev=/root/ks042
D=/var/lib/keelstead
CA=/var/lib/caddy/.local/share/caddy/pki/authorities/local/root.crt
bins=(keelstead keelstead-agent keelstead-api)
schema=30 queue=6
if test -e "$W/vars"; then . "$W/vars"; fi
date -u
keep() { printf '%s=%q\n' "$1" "$2" >>"$W/vars"; printf -v "$1" %s "$2"; }
db() { python3 - "$@" <<'PY'
import sqlite3,sys
q=sqlite3.connect("file:/var/lib/keelstead/%s.db?mode=ro"%sys.argv[1],uri=True)
for row in q.execute(sys.argv[2],sys.argv[3:]): print(*row)
PY
}
services() {
  local u
  for u in docker caddy postgresql mysql keelstead-agent keelstead-password.socket; do
    echo "$u $(systemctl is-active "$u")" | grep ' active$'
  done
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
  test "$rc" = 3 && test -n "${1:-}"
  if grep -vE "^OK |^WARN +$1|^Recovery export recorded" <<<"$out"; then return 1; fi
}
# witness paused|running: layout, counts and digests of both databases
witness() {
  python3 - "$1" "$schema" "$queue" <<'PY'
import hashlib,os,pathlib,sqlite3,stat,sys
def sha(data): return hashlib.sha256(data).hexdigest()
state,schema,queue=sys.argv[1],int(sys.argv[2]),int(sys.argv[3])
layouts={30:"b50ebd96f104c95b05ecd41da92bf72e55d2a07d0126aec9917ee9ca71db04e3",
         31:"adaf7c8f1cc7a418bac302000a2cdb92a0f8b9ccf331f99e770889df0dcf9044",
         6:"bd5520f3b4c6f24c3cd1d48d6656207ceb32e420a076823926c05661eeaa18a8",
         7:"74c49c7e45fe950e7bb0947207b4cbe7fe64687fe180c3157b529f48567ff2b0"}
for name,version in ("keelstead",schema),("queue",queue):
    p=pathlib.Path("/var/lib/keelstead",name+".db"); st=p.lstat()
    if st.st_uid or st.st_nlink!=1 or not stat.S_ISREG(st.st_mode) or stat.S_IMODE(st.st_mode)!=0o600:
        raise SystemExit("unsafe database")
    if any(os.path.lexists(str(p)+x) for x in ("-wal","-shm","-journal")): raise SystemExit("journal left: "+name)
    db=sqlite3.connect(p.as_uri()+"?mode=ro",uri=True)
    db.execute("pragma query_only=on"); db.execute("begin")
    found=db.execute("pragma user_version").fetchone()[0]
    if found!=version: raise SystemExit("%s has version %s, not %s"%(name,found,version))
    if db.execute("pragma integrity_check").fetchall()!=[("ok",)] or db.execute("pragma foreign_key_check").fetchone():
        raise SystemExit("integrity failure")
    layout=hashlib.sha256()
    for row in db.execute("""select type,name,tbl_name,coalesce(sql,'') from sqlite_schema
        where name not glob 'sqlite_stat*' order by type,name"""):
        for field in row: layout.update(field.encode()+bytes(1))
    if layout.hexdigest()!=layouts[version]: raise SystemExit("layout mismatch: "+name)
    print(name,version,layouts[version])
    if name=="keelstead":
        print("server",db.execute("select id from server").fetchall())
        for key, in db.execute("select distinct archive_id from purge_coverage order by archive_id"):
            rows=db.execute("select * from purge_coverage where archive_id=? order by environment_id",(key,)).fetchall()
            print("coverage",key,len(rows),sha(repr(rows).encode()))
        tables=["sites","environments","route_changes","purge_intents","purge_resources",
                "purge_completions","purge_audit","purge_coverage","release_folders","migration_folders",
                "release_details","private_sites","address_changes","planned_changes","planned_stages",
                "further_databases","database_names","database_accounts","visible_settings"]
        if version==31: tables+=["release_serving","site_limits"]
    else:
        if db.execute("select paused from control").fetchall()!=[(int(state=="paused"),)]: raise SystemExit("pause mismatch")
        if state=="paused" and db.execute("select count(*) from sessions").fetchone()!=(0,): raise SystemExit("session retained")
        print("operator",db.execute("select id,enabled,generation from operator").fetchall())
        print("audit sequence",db.execute("select seq from sqlite_sequence where name='audit'").fetchall())
        tables=["requests","api_actions","api_backups","acknowledgements","operator","audit"]
        for row in db.execute("select id,operation,state from requests order by id"): print("job",*row)
    for table in tables:
        rows=sorted(db.execute("select * from "+table),key=repr)
        print(table,len(rows),sha(repr(rows).encode()))
PY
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
  test "$(./keelstead version)" = "keelstead $v"
  test "$(./keelstead-agent version)" = "keelstead-agent $v"
  test "$(./keelstead-api version)" = "keelstead-api $v dashboard-sha256=$dash"
)
installed() {
  local b
  for b in "${bins[@]}"; do cmp "$W/$1/$b" "/usr/local/bin/$b"; "$b" version; done
}
caddy_ref() { sha256sum /etc/caddy/Caddyfile >"$W/caddy.ref"; }
# survivors LABEL: the three original sites, every other container and the Caddy file
survivors() {
  local p="$W/$1" name rev mode port opts f
  keelstead site list >"$p.sites"
  awk 'FILENAME==ARGV[1]{mine[$1]=1;next} FNR>1 && !($1 in mine){print $1,$5,$6}' \
    "$W/targets" "$p.sites" | sort >"$p.routes"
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
  docker ps -a --no-trunc --format '{{.ID}} {{.Names}} {{.State}} {{.Label "dev.keelstead.site"}}' |
    awk 'FILENAME==ARGV[1]{mine[$2]=1;next} !($4 in mine){print $1,$2,$3}' "$W/targets" - |
    sort >"$p.containers"
  if test "$1" = initial; then caddy_ref; cp "$W/caddy.ref" "$W/initial.caddy"; fi
  sha256sum /etc/caddy/Caddyfile | cmp "$W/caddy.ref" -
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
freeze() {
  closed
  quiet
  idle running
  keelstead agent pause
  idle paused
}
resume() {
  quiet
  keelstead agent resume
  idle running
}
# coverage_delta PATH ARCHIVE: earlier proofs are unchanged. Prints the new ones.
coverage_delta() {
  grep -E '^(purge_(intents|resources|completions|audit) |coverage )' "$1.before" >"$1.old"
  awk -v id="$2" '/^purge_(intents|resources|completions|audit) / || ($1=="coverage" && $2!=id)' "$1.after" |
    cmp - "$1.old"
  db keelstead 'select environment_id,coverage_sha256,fingerprint from purge_coverage where archive_id=? order by 1' "$2"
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
  coverage_delta "$p/coverage" "$id" >"$p/coverage.new"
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
# protect SET INSTALLED: backup, stop Keelstead, keep programs, settings, keys and both databases
protect() (
  p="$W/$1"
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
    var/lib/keelstead/queue.db "root/ks043/$1/audit.jsonl")
  if test -f "$D/Caddyfile.previous"; then files+=(var/lib/keelstead/Caddyfile.previous); fi
  sha256sum "$D"/{queue,keelstead}.db /etc/caddy/Caddyfile >"$p/live.sha256"
  tar cf "$p/control.tar" "${files[@]}"
  test "$(stat -c '%u:%g:%a' "$p" "$p/control.tar" | paste -sd' ')" = '0:0:700 0:0:600'
  tar df "$p/control.tar" -C /
  tar tf "$p/control.tar" >"$p/members"
  for f in "${files[@]}"; do grep -Eq "^$f/?$" "$p/members"; done
  grep -Eq '^etc/keelstead/key-v[0-9]+$' "$p/members"
  sha256sum -c "$p/live.sha256"
  cd "$p"
  sha256sum control.tar | tee CONTROL.sha256
)
# swap SET NEXT: install the three programs of NEXT over what SET protects
swap() (
  p="$W/$1"
  offline
  sha256sum -c "$p/live.sha256"
  (cd "$p"; sha256sum --strict -c CONTROL.sha256)
  cd "$W/$2"
  sha256sum --quiet --strict -c SHA256SUMS
  for b in "${bins[@]}"; do install -o root -g root -m 0755 "$b" "/usr/local/bin/$b"; done
  installed "$2"
  systemctl start keelstead-password.socket keelstead-agent.service
  for n in {1..30}; do if timeout 3 keelstead agent status >/dev/null 2>&1; then break; fi; sleep 1; done
  services
  idle paused
  closed
  witness paused >"$p/after"
  cmp "$p/before" "$p/after"
  survivors "$1"
  health
)
reloads() {
  journalctl -u caddy.service --since "$began" --utc --no-pager -o short-iso-precise |
    grep -F 'systemd[1]: Reloaded ' >"$W/reloads" || true
  echo "Caddy reloads: $(wc -l <"$W/reloads")"
}
jobstate() { keelstead job status "$1" | python3 -c 'import json,sys;print(json.load(sys.stdin)["Job"]["State"])'; }
# fresh: ID and operation of every job that is not recorded yet
fresh() {
  keelstead job list | python3 -c 'import json,sys
for j in json.load(sys.stdin)["Jobs"]: print(j["ID"],j["Operation"])' | sort |
    awk 'FILENAME!="-"{for(i=1;i<=NF;i++) seen[$i]=1;next} !($1 in seen)' "$W/initial.state" "$W/actions" -
}
# note 'OPERATION STATE'...: exactly these new jobs, each ended like this
note() {
  local rows id op n state
  if test -e "noted-$0"; then echo 'recorded before'; return 0; fi
  for n in {1..60}; do rows=$(fresh); if test "$(grep -c . <<<"$rows")" -ge "$#"; then break; fi; sleep 2; done
  : >"$W/note.new"
  while read -r id op; do
    test -n "$id"
    for n in {1..150}; do
      state=$(jobstate "$id")
      case "$state" in queued|waiting|running|background) sleep 2 ;; *) break ;; esac
    done
    echo "$id $op $state" >>"$W/note.new"
  done <<<"$rows"
  cat "$W/note.new"
  test "$(cut -d' ' -f2- "$W/note.new" | sort)" = "$(printf '%s\n' "$@" | sort)"
  test "$(fresh)" = "$rows"
  cut -d' ' -f1,3 "$W/note.new" >>"$W/actions"
  touch "noted-$0"
  echo "RECORDED: $# jobs"
}
siteid() {
  local id
  id=$(keelstead site status "$1" | awk '/^ID: /{print $2}')
  [[ "$id" =~ ^[a-f0-9-]{36}$ ]]
  echo "$id"
}
rev() { keelstead site status "$1" | awk '/^Revision: /{print $2}'; }
# box: the one web container of the test site
box() {
  local id
  id=$(docker ps -q --no-trunc --filter "label=dev.keelstead.site=$(awk '{print $2}' "$W/targets")")
  [[ "$id" =~ ^[a-f0-9]{64}$ ]]
  echo "$id"
}
backend() {
  local file
  file=$(find "/etc/caddy/keelstead/$app" -maxdepth 1 -name '*.live' -printf '%f\n')
  [[ "$file" =~ ^([0-9]+)-([0-9]+)\.live$ ]]
  echo "${BASH_REMATCH[1]}"
}
ask() { curl -fsS --max-time 60 --noproxy '*' -H "Host: $app:9443" -H 'X-Forwarded-Proto: https' "http://127.0.0.1:$(backend)$1"; }
# app_is REVISION RELEASE PORT MEMORY GRACE: the program, its image and its limits
app_is() {
  test "$(rev "$app")" = "$1"
  ask / | tee "$W/app.json"
  python3 -c 'import json,sys
got=json.load(open(sys.argv[1]))
if (got["test"],got["release"],got["port"])!=("ks043",sys.argv[2],":"+sys.argv[3]): raise SystemExit("unexpected answer")' \
    "$W/app.json" "$2" "$3"
  docker inspect --format '{{.Config.Image}} {{.HostConfig.Memory}}' "$(box)" | tee "$W/box"
  grep -qF "$(awk -v n="$2" '$1==n{print $2}' "$W/images")" "$W/box"
  test "$(awk '{print $2/1048576}' "$W/box")" = "$4"
  keelstead site status "$app" | grep -E '^(Port|Health|Memory|Time)' | tee "$W/limits"
  printf '%s\n' "Port: $3" 'Health: /health' "Memory for new containers (MiB): $4" \
    "Time to finish requests: $5 s, for new containers $5 s" | cmp - "$W/limits"
}
# factor on|off: two-factor login is saved or not
factor() {
  test "$(db queue 'select count(*) from second_factor')" = "$(test "$1" = on && echo 1 || echo 0)"
  echo "two-factor login: $1"
}
```

### 7. Mac · Operator copies the files and starts the public monitor

Three monitors ask every five seconds from here to the end: `public.log` from the Mac over the internet, `edge.log` and
`local.log` on the server itself. Each one saves its process number, so that it can be stopped for certain.

```bash
# mac 7
if pgrep -fl 'bash .*monitor|ssh .*9443'; then exit 1; fi
if lsof -nP -iTCP:9443 -sTCP:LISTEN; then exit 1; fi
skew=$(($(date -u +%s) - $(ssh -n "$H" date -u +%s)))
echo "clock difference $skew s"
test "${skew#-}" -le 2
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
scp "$M"/{monitor,packages,images,old.tgz,base.tgz,rc.tgz} "$H:/root/ks043/"
cd "$M"
nohup bash monitor public.log https://hello.keelstead.dev/ >/dev/null 2>&1 </dev/null &
sleep 12
nohup caffeinate -ims -w "$(cat public.log.pid)" >/dev/null 2>&1 </dev/null &
cat public.log
test "$(grep -c ' 200/2$' public.log)" -ge 2
```

### 8. Host · Operator checks the packages and protects the running version

From here on nobody deploys, changes timers or sends jobs, except as listed in this guide.

```bash
# host 8
cd "$W"
touch actions targets
for key in old base rc; do payload "$key"; done
installed old
survivors initial
sleep 5
survivors recheck
nohup bash monitor local.log --cacert "$CA" --resolve hello.keelstead.test:8443:127.0.0.1 \
  https://hello.keelstead.test:8443/ >/dev/null 2>&1 </dev/null &
nohup bash monitor edge.log --resolve hello.keelstead.dev:443:127.0.0.1 https://hello.keelstead.dev/ >/dev/null 2>&1 </dev/null &
sleep 12
watched
{ sha256sum /root/.docker/config.json 2>/dev/null || echo none; } >docker-login
freeze
protect pre old
```

Expect *covered retired sites: 54*. Keelstead is stopped now, and all sites keep running.

### 9. Mac and owner · Copy the set and open it

The copy is slowed down on purpose, so that it does not disturb the public monitor. Allow four minutes. After an
interruption run the block again: it goes on at the last byte.

```bash
# mac 9
fetch pre
```

**Owner:** `bash ~/ks043-live/go verify pre`. Type the path of the recovery key. The archive is only read, never unpacked to disk. A warning
of `age` about future quantum computers is normal. Last line: `PASSED: verify pre`.

## A · Install rc.1, return to v0.4.2, install rc.1 again

### 10. Host · Operator installs v0.4.3-rc.1 on inventory 30

`swap` replaces the three programs, starts Keelstead and compares both databases, every site, every container and the
Caddy file. Then the block takes the backup for the way back, made by rc.1.

```bash
# host 10
swap pre rc
resume
watched
freeze
protect returned rc
```

### 11. Mac and owner · Copy the set and open it

```bash
# mac 11
fetch returned
```

**Owner:** `bash ~/ks043-live/go verify returned`.

### 12. Host · Operator returns to final v0.4.2, checks and reinstalls rc.1

On v0.4.2 one backup runs as a job. After the reinstallation the same request must return the first result and start
nothing. The set `reinstall` stays on the server: the verified set `returned` is minutes old and holds the same sites.

```bash
# host 12
swap returned base
resume
watched
witness running >"$W/queued.before"
keep newjob "$(cat /proc/sys/kernel/random/uuid)"
submit() { printf '{"ID":"%s","Operation":"backup"}\n' "$newjob" | keelstead job submit; }
result() { keelstead job status "$newjob" | python3 -c 'import json,sys;print(json.load(sys.stdin)["Job"]["Result"])'; }
submit
for n in {1..150}; do state=$(jobstate "$newjob"); case "$state" in queued|waiting|running|background) sleep 2 ;; *) break ;; esac; done
test "$state" = succeeded
archive=$(result)
keelstead backup verify "$archive"
witness running >"$W/queued.after"
coverage_delta "$W/queued" "$archive" | wc -l
test "$(fresh)" = "$newjob backup"
freeze
protect reinstall base
swap reinstall rc
resume
submit
test "$(jobstate "$newjob") $(result)" = "succeeded $archive"
note 'backup succeeded'
idle running
reloads
watched
```

Expect *Caddy reloads: 0*. **Gate A has passed.** The server runs v0.4.3-rc.1 on inventory 30 and can still go back.

## B · Upgrade the inventory, then two-factor login

**Approval 2.** Say this when asking: *After step 16 the server cannot simply go back to v0.4.2. Going back would mean an
offline restore of the set of step 13 and loses all later work.* The upgrade adds three empty tables. No site restarts.

### 13. Host · Operator takes the backup for the upgrade

The upgrade must follow within 24 hours. The block also runs the upgrade command without a terminal. It has to check the backup, refuse and change nothing.

```bash
# host 13
survivors before-upgrade
freeze
protect schema31 rc
cmp <(cut -d' ' -f1 "$W/pre/coverage.new") <(cut -d' ' -f1 "$W/schema31/coverage.new")
out=$(setsid --wait keelstead inventory upgrade --to=31 --backup="$(cat "$W/schema31/id")" 2>&1 </dev/null) || true
printf '%s\n' "$out"
grep -Fx 'inventory upgrade requires an interactive terminal' <<<"$out"
sha256sum -c "$W/schema31/live.sha256"
```

### 14. Mac and owner · Copy the set and open it

```bash
# mac 14
fetch schema31
```

**Owner:** `bash ~/ks043-live/go verify schema31`.

### 15. Host · Operator starts Keelstead again and records every table

```bash
# host 15
swap schema31 rc
tables() { python3 - <<'PY'
import hashlib,sqlite3
db=sqlite3.connect("file:/var/lib/keelstead/keelstead.db?mode=ro",uri=True); db.execute("begin")
for name, in db.execute("select name from sqlite_schema where type='table' order by name").fetchall():
    rows=sorted(db.execute('select * from "'+name+'"'),key=repr)
    print(name,len(rows),hashlib.sha256(repr(rows).encode()).hexdigest())
PY
}
declare -f tables >"$W/tables.sh"
tables >"$W/tables.before"
docker ps -a --no-trunc --format '{{.ID}} {{.Names}} {{.State}}' | sort >"$W/containers.before"
echo "The owner compares this backup with the question: $(cat "$W/schema31/id")"
```

### 16. Owner · The one-way upgrade

`bash ~/ks043-live/go upgrade`

It shows the server, *Verified full backup* with the ID of step 15, and *Upgrade inventory from schema 30 to 31?* Compare
the ID, then type `yes` after *Continue?* Any other answer changes nothing. Expect *Inventory upgraded from schema 30 to 31.* and then `PASSED: upgrade`.

If the connection breaks here, do not repeat it. Step 17 finds out what happened.

### 17. Host · Operator proves that nothing else changed and opens the dashboard

```bash
# host 17
if pgrep -x keelstead; then echo 'The upgrade is still running. Wait, then run this block again.'; exit 1; fi
if test -e "$D/keelstead.db-journal"; then echo 'Unfinished write. See the stop rules.'; exit 1; fi
if test "$(db keelstead 'pragma user_version')" = 30; then echo 'Still 30, nothing changed. The owner may repeat step 16.'; exit 1; fi
if test "$schema" = 30; then keep schema 31; fi
witness paused >"$W/upgraded.state"
. "$W/tables.sh"
tables >"$W/tables.after"
python3 - "$W/tables.before" "$W/tables.after" <<'PY'
import sys
a,b=({k:(int(n),h) for k,n,h in map(str.split,open(p))} for p in sys.argv[1:])
new={k:b[k][0] for k in set(b)-set(a)}; changed={k for k in a if b.get(k)!=a[k]}
print("new tables",new,"changed",changed)
if new!={"credentials":0,"release_serving":0,"site_limits":0}: raise SystemExit("new tables")
if changed!={"purge_audit"} or b["purge_audit"][0]!=a["purge_audit"][0]+1: raise SystemExit("changed rows")
PY
docker ps -a --no-trunc --format '{{.ID}} {{.Names}} {{.State}}' | sort | cmp "$W/containers.before" -
survivors after-upgrade
health
capture upgraded
cmp <(cut -d' ' -f1 "$W/schema31/coverage.new") <(cut -d' ' -f1 "$W/upgraded/coverage.new")
resume
keelstead api enable | tee "$W/enable"
test "$(ss -H -ltn 'sport = :9443' | awk '{print $4}')" = '127.0.0.1:9443'
openssl x509 -in "$CA" -outform DER | sha256sum | cut -d' ' -f1 >"$W/ca.sha256"
caddy_ref
reloads
watched
```

Expect three new empty tables and one changed table, `purge_audit`, with one more line for the upgrade itself. The backup `upgraded` stays
on the server. Expect *Caddy reloads: 1*, from opening the dashboard.

### 18. Mac · Operator opens the tunnel

```bash
# mac 18
scp "$H":/var/lib/caddy/.local/share/caddy/pki/authorities/local/root.crt "$M/review.crt"
test "$(openssl x509 -in "$M/review.crt" -outform DER | shasum -a 256 | cut -d' ' -f1)" = "$(ssh -n "$H" cat /root/ks043/ca.sha256)"
ssh -f -N -o ExitOnForwardFailure=yes -o ServerAliveInterval=30 -L 127.0.0.1:9443:127.0.0.1:9443 "$H" >/dev/null 2>&1
lsof -nP -iTCP:9443 -sTCP:LISTEN
ssh -n "$H" cat /root/ks043/enable | grep -oE 'https://ks-[a-z0-9-]+\.localhost:9443' | head -n 1
```

The last line before `PASSED` is the address of the dashboard.

### 19. Owner · Turn on two-factor login

Have the phone with an authenticator app ready, such as the one you use for GitHub. **This is the first time that a
real phone reads this QR code, so it is a check of its own.**

1. Open the address of step 18 in the separate Firefox profile of the last rehearsal. If it is gone, make one with the
   certificate `~/ks043-live/review.crt`, as in [the installation guide](INSTALLATION.md#reach-the-probe-from-a-workstation).
   Never trust that certificate in macOS.
2. Sign in with your **Password**. Leave **Email address** empty. The original sites are listed. **Source** opens commit `75c0b9c`.
3. **Server** → **Security** → **Panel access**. Beside **Two-factor login** it says *Off*. Press **Turn on**.
4. Type your **Operator password** and press **Continue**.
5. Compare *Server time* with your phone: the minutes must be the same in UTC. Then scan the QR code with the app.
   **Check:** the app accepts it and shows an entry *Keelstead* with the name of the server and six digits. Tell the operator which app it is.
6. Type the six digits into **Authentication code** and press **Turn on**. It says *Two-factor login is on. Other sessions
   were signed out.* Press **Done**.
7. Your picture at the top right → **Sign out**.
8. Sign in again. The page now asks for **Password** and **Authentication code**. **Wait for the next code of the app**, because each
   code works once.

If the app does not accept the QR code, stop and tell the operator. Do not type the key by hand to get past it.

### 20. Host · Operator checks it, then removes it as if the phone were lost

The queue moved to version 7 when two-factor login was turned on. The command asks nothing and signs everybody out.

```bash
# host 20
if test "$queue" = 6; then keep queue 7; fi
witness running >"$W/factor.state"
factor on
test "$(db queue 'select count(*) from sessions')" = 1
keelstead operator two-factor --remove | tee "$W/removed"
grep -Fx 'Two-factor login is off and every session is signed out.' "$W/removed"
factor off
test "$(db queue 'select count(*) from sessions')" = 0
keelstead operator two-factor --remove | grep -Fx 'Two-factor login was already off. Nothing changed.'
witness running | grep -E '^(queue|operator|requests)'
watched
```

### 21. Owner · Turn it on again

1. Click anything in the dashboard. It shows the sign-in page.
2. Sign in with your **Password** alone.
3. Delete the old entry in the phone app. It no longer works.
4. Repeat points 3 to 8 of step 19. There is a new QR code.

### 22. Host · Operator checks it

```bash
# host 22
factor on
test "$(db queue 'select count(*) from sessions')" = 1
test -z "$(fresh)"
survivors after-factor
reloads
watched
```

Expect still *Caddy reloads: 1*. **Gate B has passed.**

## C · A private image, another port, a wrong port, new limits and a rollback

### 23. Owner · Save the credential and create the site

1. In another browser window open `https://github.com/settings/tokens/new?scopes=read:packages`. **Note:** `ks043 read`.
   **Expiration:** *7 days*. Only **read:packages** may be ticked. Press **Generate token** and copy it.
2. In the dashboard: **Add site** → **PHP** → **Docker image**. **Release image**: `ghcr.io/michaelsowah/ks043-rehearsal:1`
3. Wait. It must say *This image is private. Add a credential for ghcr.io.* Press **Add credential** beside it.
4. **Registry** `ghcr.io` and **Owner or path** `michaelsowah` are filled in. Add **User name** `michaelsowah`, the **Token**, your
   **Operator password** and a new **Authentication code**. Press **Check and save**, then **Done**.
5. Below the image it now says *Found · sha256:…* and *Private image · credential for ghcr.io/michaelsowah*. Read the first digits of the
   sha256 to the operator. They must match image 1 of step 4.
6. **Only me for now**. Leave **Build preset** at *Generic PHP*. Turn **off** *Create a private PostgreSQL database*.
7. **Advanced settings**: **Container port** `8080`, **Health path** `/health`, **Memory limit (MB)** `512`. Turn **off** *Back up daily at 02:00 UTC*.
8. **Create private preview**. Wait for *Your private preview is ready.* Then **Open preview**: a line with `"release":"1"`. Close that tab and choose **Open site**.

### 24. Host · Operator checks the site

```bash
# host 24
note 'credential-add succeeded' 'setup succeeded'
name=$(keelstead site list | awk '$1~/^site-[0-9a-f]+\.localhost$/{print $1;n++} END{exit n!=1}')
keep app "$name"
echo "$app $(siteid "$app")" >"$W/targets"
app_is 1 1 8080 512 15
test "$(db keelstead 'select count(*) from credentials')" = 1
code=$(curl -sS -o "$W/closed.html" -w '%{http_code}' --noproxy '*' --cacert "$CA" --resolve "$app:9443:127.0.0.1" "https://$app:9443/")
test "$code" = 401
if grep -F ks043 "$W/closed.html"; then exit 1; fi
quiet
reloads
watched
```

### 25. Owner · Deploy image 2, which listens on port 3000

1. On the site's **Overview** press **Deploy**.
2. **Release image**: `ghcr.io/michaelsowah/ks043-rehearsal:2`. Leave the **Release label**.
3. **Advanced settings**: **HTTP port** `3000`. **Health path** stays `/health`.
4. The review says *Port 3000 · Health path /health*. Press **Deploy update**.
5. It ends with *Revision r2 is ready in your private preview.*

### 26. Host · Operator checks the update

```bash
# host 26
note 'update succeeded'
app_is 2 2 3000 512 15
keep container "$(box)"
reloads
watched
```

### 27. Owner · Try a wrong port

1. On the site: **Settings** → **Runtime** → **Edit**.
2. **HTTP port** `3001`. Press **Save and restart**. This takes about half a minute.
3. It must fail and say *No answer on port 3001 at /health. The site is unchanged.*
4. Open the preview again: it still answers with `"release":"2"`.

### 28. Host · Operator checks that the site never changed

The same container must still run, on the same revision.

```bash
# host 28
note 'runtime failed'
test "$(box)" = "$container"
app_is 2 2 3000 512 15
reloads
watched
```

### 29. Owner · Change the memory limit and the grace period

1. The form is still open. Set **HTTP port** back to `3000`, or press **Cancel** and then **Edit**.
2. **Memory limit** `384`, **Grace period** `30`. *Review changes* lists only these two.
3. **Save and restart**. It says *Runtime settings applied.*

### 30. Host · Operator checks the limits and the longer grace period

A page that needs 25 seconds is requested, and the site is restarted at once. The old container must be allowed to finish it,
longer than the old limit of 15 seconds after the switch.

```bash
# host 30
note 'runtime succeeded'
app_is 3 2 3000 384 30
old=$(box)
ask /slow >"$W/slow.json" &
slow=$!
sleep 2
keelstead site restart "$app"
test "$(box)" != "$old"
wait "$slow"
ended=$(date +%s)
cat "$W/slow.json"
grep -F '"path":"/slow"' "$W/slow.json"
switched=$(find "/etc/caddy/keelstead/$app" -maxdepth 1 -name '*.live' -printf '%Cs')
echo "the old container finished the page $((ended - switched)) s after the switch"
test "$((ended - switched))" -gt 15
app_is 4 2 3000 384 30
reloads
watched
```

### 31. Owner · Roll back

1. On the site's **Overview** press **Roll back**.
2. It shows *Port 3000 → 8080*. It also says that this version ran with 512 MiB and 15 s and will start with 384 MiB and 30 s.
3. **Confirm rollback**. Wait until **Overview** shows revision r5.

### 32. Host · Operator checks the rollback and lists the site to retire

Image 1 is back with its own port. The limits of today stay.

```bash
# host 32
note 'rollback succeeded'
app_is 5 1 8080 384 30
reloads
watched
test "$(wc -l <"$W/targets")" = 1
test "$(siteid "$app")" = "$(awk '{print $2}' "$W/targets")"
echo "TO RETIRE: $(cat "$W/targets")"
```

### 33. Owner and host · Retire the test site

**The owner says yes to exactly the one `site-….localhost` address printed above.** Files, history and backups of the site stay.

```bash
# host 33
keelstead site retired | awk 'NR>1{print $1,$2}' >"$W/retired.before"
keelstead site delete "$app" >"$W/delete.plan"
keelstead site delete "$app" "$(grep -oE -- '--confirm=[^ ]+' "$W/delete.plan" | head -n 1)"
rm "$W/delete.plan"
read -r name id <"$W/targets"
keelstead site retired | awk 'NR>1{print $1,$2}' | sort | cmp - <({ cat "$W/retired.before"; echo "$id $name"; } | sort)
test -z "$(docker ps -aq --filter "label=dev.keelstead.site=$id")"
test -z "$(fresh)"
reloads
watched
```

### 34. Owner · Remove the credential and sign out

1. **Server** → **Settings** → **Integrations** → **Registry credentials**. The line `ghcr.io` · `michaelsowah` says *Passed* and *0 sites*.
2. **Remove**, and **Remove** again in the dialog. It says *Credential removed.* **Done**.
3. The table now says *No credentials. Public images need none.*
4. Your picture → **Sign out**. The sites disappear from the page.

### 35. Host · Operator compares every original site

Tokens of GitHub start with `ghp_`. None may be in a log, a record, a Docker file or the readable data of Keelstead. The search prints file names only.

```bash
# host 35
note 'credential-remove succeeded'
test "$(db keelstead 'select count(*) from credentials')" = 0
test "$(db queue 'select count(*) from sessions')" = 0
factor on
{ sha256sum /root/.docker/config.json 2>/dev/null || echo none; } | cmp "$W/docker-login" -
if grep -rlaE 'ghp_[A-Za-z0-9]{36}' "$W" /etc /run/keelstead* "$D" /root/.docker /tmp --exclude='key-v*' 2>/dev/null; then exit 1; fi
if journalctl --since "$began" --no-pager -o json --all | grep -qE 'ghp_[A-Za-z0-9]{36}'; then echo 'token in the journal'; exit 1; fi
survivors after-c
reloads
watched
```

**Gate C has passed.**

## Close

### 36. Host · Operator turns management off and takes the last backup

`ledger` compares the job list with the start: no earlier job changed, and only the jobs of this run are new.

```bash
# host 36
if test "$(cat /etc/keelstead/api.state)" != off; then keelstead api disable; fi
closed
quiet
idle running
installed rc
cp "$W/initial.caddy" "$W/caddy.ref"
survivors final-state
services
health
test -z "$(fresh)"
python3 - "$W" <<'PY' | tee "$W/ledger"
import collections,pathlib,sqlite3,sys
W=pathlib.Path(sys.argv[1])
lines=lambda name:(W/name).read_text().splitlines()
before={x.split()[1]:x.split()[2:] for x in lines("initial.state") if x.startswith("job ")}
mine=dict(x.split() for x in lines("actions"))
q=sqlite3.connect("file:/var/lib/keelstead/queue.db?mode=ro",uri=True)
now={i:[o,s] for i,o,s in q.execute("select id,operation,state from requests")}
def need(ok,why):
    if not ok: raise SystemExit("STOP: "+why)
need(set(now)==set(before)|set(mine),"other jobs")
need(all(now[i]==v for i,v in before.items()),"an earlier job changed")
need(all(now[i][1]==s for i,s in mine.items()),"a new job changed")
need(not q.execute("select count(*) from requests where finished='' or payload is not null").fetchone()[0],"open job")
for (o,s),n in sorted(collections.Counter(map(tuple,(now[i] for i in mine))).items()): print(o,s,n)
PY
if test -s "$W/targets"; then
  printf '%s 1\n' 'backup succeeded' 'credential-add succeeded' 'credential-remove succeeded' 'rollback succeeded' \
    'runtime failed' 'runtime succeeded' 'setup succeeded' 'update succeeded' | cmp - "$W/ledger"
else
  echo 'backup succeeded 1' | cmp - "$W/ledger"
fi
capture final running
idle running
witness running >"$W/final.state"
grep -E '^(requests|api_actions|audit |operator|keelstead |queue )' "$W/final.state"
timers >"$W/expected.timers"
keelstead audit export >"$W/final.audit"
reloads
watched
```

After gate C expect 8 new jobs, 530 requests, inventory 31, queue 7 and *Caddy reloads: 4*.

### 37. Mac and owner · Close the tunnel, copy the last set and open it

```bash
# mac 37
p=$(lsof -t -nP -iTCP:9443 -sTCP:LISTEN || true)
if test -n "$p"; then
  ps -o args= -p "$p" | grep -F '127.0.0.1:9443:127.0.0.1:9443'
  kill "$p"
  sleep 2
fi
if lsof -nP -iTCP:9443 -sTCP:LISTEN; then exit 1; fi
fetch final
```

**Owner:** `bash ~/ks043-live/go verify final`.

### 38. Host · Operator stops the two monitors of the server

Each one is stopped by its process number. Closing a connection does not stop it.

```bash
# host 38
sleep 12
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

### 39. Mac · Operator stops the public monitor and writes the report

```bash
# mac 39
cd "$M"
stop_monitor public.log
if pgrep -fl 'bash .*monitor'; then exit 1; fi
scp "$H:/root/ks043/"{edge.log,local.log,reloads,final.state,ledger} "$M/"
shasum -a 256 public.log edge.log local.log
python3 - <<'PY'
import datetime,os,sys
utc=lambda t:datetime.datetime.fromtimestamp(t,datetime.timezone.utc).strftime("%H:%M:%S")
reloads=[datetime.datetime.fromisoformat(x.split()[0]).timestamp() for x in open("reloads")]
first,last=os.path.getmtime("pre/manifest"),os.path.getmtime("final/manifest")
print(len(reloads),"Caddy reloads",*map(utc,reloads))
stop=[]
for name in "public.log","edge.log","local.log":
    data=[(int(t),code) for t,code in map(str.split,open(name))]
    gap=max(b[0]-a[0] for a,b in zip(data,data[1:]))
    bad=[(t,code) for t,code in data if code!="200/2"]
    print(name,utc(data[0][0]),utc(data[-1][0]),len(data),"checks",len(bad),"failed, longest gap",gap,"s")
    for t,code in bad: print("  ",utc(t),code,"at a reload, F-1" if any(t-2<=r<=t+6 for r in reloads) else "no reload near it")
    if bad or gap>10 or data[0][0]>first or data[-1][0]<last-10: stop.append(name)
if stop: sys.exit("The owner decides about: "+" ".join(stop))
print("no failed check")
PY
```

A failure in `public.log` alone points at the network between the Mac and the server. Record every failure, also an accepted one.

### 40. Owner · Tidy up at GitHub

1. Open `https://github.com/settings/tokens` and delete **ks043 read**.
2. Keep the package **ks043-rehearsal** private until v0.4.3 is released. The backups of the retired site need its images for
   a restore. To delete it later: the package → **Package settings** → **Delete this package**.
3. Keep the entry in the phone app. The next sign-in needs it.

The operator writes the result with UTC times, gates, job counts, revisions, the names and checksums of the recovery
sets, the monitor report and every decision of the owner. Recovery sets, images on the server and both `ks043` folders
stay until the owner decides about them.

## Closing early

Possible after gate A and after gate B, with the owner's yes. Nothing has to be retired then.

1. If the dashboard is open, the owner signs out.
2. Run steps 36 to 39 as written. Step 36 sees that there is no test site and expects one new job, the backup.

| After gate | Inventory | Queue | Caddy reloads | Two-factor login | Way back to v0.4.2 |
| --- | ---: | ---: | ---: | --- | --- |
| A | 30 | 6 | 0 | off | Programs, as in steps 10 to 12 |
| B | 31 | 7 | 2 | on | Only an offline restore of `schema31` |

Ending **inside** gate C needs its own decision. The site must be retired first (step 33), then the credential removed (step 34).
Step 36 then stops at the job list, because fewer jobs ran. Compare it by hand.

After an early close a later run needs a new baseline and new folder names. Never delete or reuse the evidence of this run.

## Stop rules

- At the first surprise start nothing new. Keep the monitors and all sites running. Record the time, the step and the last lines. The owner decides.
- Never use `--force`, purge, edit a database, or repeat a switch to get past a stop.
- **Before `go host N again`** find out how far the block came, with `go look`. Blocks that only read or compare may run again as they are.
  Steps 8, 10, 12, 13, 15, 17, 20, 30, 33 and 36 change something. They may need a shorter block of their own, which the owner approves.
- **A failed installation** (steps 10, 12, 15). If Keelstead is stopped and `sha256sum -c /root/ks043/SET/live.sha256` still passes,
  the owner may approve `swap` with the same set and its own programs: `pre old`, `returned rc`, `reinstall base`, `schema31 rc`.
  Never run a mix of versions.
- **An unfinished write.** A check says *journal left*. Never delete that file. With the owner's yes, keep `keelstead-agent.service` and
  `keelstead-password.socket` stopped and follow [Recover an interrupted SQLite write](CLI.md#recover-an-interrupted-sqlite-write). Take a new set before any `swap`.
- **After step 16 never install v0.4.2.** It cannot open inventory 31. Prefer a repair of rc.1. Going back means an offline restore of
  `schema31` and its `control.tar`, with a plan of its own. It loses every later job, record and change.
- **A setup or update that fails** leaves what was there before. Do not try other values to get past it. Step 27 is the only expected failure.
- **A code that is refused.** *This code was already used* means: wait for the next one. After five wrong codes the page waits 15 minutes.
  If right codes are refused, compare the clocks. Step 20 shows the way back in with a lost phone.
- **The image is not found or refused.** Check the user name, that the token is not expired and has **read:packages**. Never make the package public to get past it.
- **A failed monitor check.** Tell the owner. If they accept it, the operator adds the accepted number, for example
  `go look 'echo accepted=1 >>/root/ks043/vars'`, and records it.
- **The tunnel is lost.** Jobs on the server go on. Do not repeat a click. Stop the old tunnel by its process number, open it with the `ssh -f` line of step 18 and look
  in **Activity** first. If the page offers **Retry same request**, use only that.
- **A monitor is lost.** Stop. A new one needs a new file name and a note about the unwatched time.

`control.tar` holds keys and stays on the server, readable only by root. Never open or copy it. It helps after a failed installation, not after the loss of the server.

## Lab check of this guide

All blocks ran on 27 December 2026 from this file, in order, on disposable offline ARM64 guests with the ARM64
packages of v0.4.2-rc.1, v0.4.2 and v0.4.3-rc.1. Each run began on a fresh guest on v0.4.2-rc.1 with inventory 30, MySQL, the network
setting, 54 covered retired sites, one disabled test timer and Caddy 2.11.9.

| Run on a fresh guest | New jobs | Caddy reloads | Failed monitor checks | Time in the lab |
| --- | ---: | ---: | ---: | --- |
| All 40 steps | 8 | 4 | 0 | 4 min 49 s |
| Closed early after gate A | 1 | 0 | 0 real, 1 planted | 1 min 49 s |
| Closed early after gate B | 1 | 2 | 0 | 2 min 45 s |

**Changed for the lab:** ARM64 packages and checksums, and revision 1 for the two hello sites. The base image has PHP's own web
server behind a small stand-in for FrankenPHP. `ghcr.io` was a private registry inside the guest with a token service and a
certificate of the lab. The Mac side was a private folder on this Mac with its own `scp` and `sftp`. The container program
replaced SSH. The check for the public commit was answered by the lab.

**The owner's clicks were API calls,** the same ones that the dashboard sends, with codes computed from the key. Every label was
read in the source of the dashboard. No browser ran this guide.

**Stops that were tried:** a connection cut in the middle of step 12, which went on and was shown again; *no* at the upgrade question, then
step 17, then the upgrade; a planted failed check, which stopped `watched` and the report until it was accepted; another job, another
result and a missing job in the record; a planted token, which the search of step 35 found.

**Corrected on the way:** podman gave both images the same content from its cache. The build now uses no cache and checks
each image. The page of 25 seconds ended 23 seconds after the switch, so the old limit of 15 seconds would have cut it off.

**First tried live:** ghcr.io and the pages of GitHub, the push itself, the phone app and its QR code, SSH with its tunnel and the
slowed-down copy, Firefox, the clicks themselves, and the real FrankenPHP on AMD64: port 3000 through `SERVER_NAME`, and whether it
finishes a running page when it is stopped.
