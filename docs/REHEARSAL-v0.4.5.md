# v0.4.5 VPS rehearsal

**For v0.4.5-rc.1,** built from `308d83f`, with the public PHP images of 28 December 2026. [Passed on 28 December 2026](milestones/v0.4.5.md#vps-rehearsal-passed--28-december-2026).
Read the [stop rules](#stop-rules) and
the [lab check](#lab-check-of-this-guide) first.

The **operator** runs every terminal block, from a Mac over SSH. The **owner** gives one approval, makes and deletes one DNS record, types
every password, code and confirmation, clicks in the dashboard and opens both recovery sets with the recovery key. Nobody
else uses the server during the run.

## The run in short

**One approval, before step 3.** It covers steps 3 to 21: the baseline, the installation, **the one-way upgrade to inventory 33**, the new network rules, two test
sites and the close. Say this when asking:

> After step 9 the server cannot simply go back to v0.4.4. Going back would mean an offline restore of the backup of step 5
> and loses all later work. The name `rehearsal-045.keelstead.dev` gets a real certificate, so it
> **stays visible in public certificate logs for good**, also after we delete it. Two PHP images stay on the server, each about 250 MB to download and 750 MB on the disk.

The owner still types every confirmation. The operator reports each part in one line and goes on. A stop ends the approval until the owner decides.

**Only what needs the real server.** Three things are proven nowhere else, because every lab is offline: Keelstead reads **a real public repository from GitHub**, Composer installs
**a real package from Packagist** through the new network rules, and both sites run on **the published PHP images**, by their exact digests. Beside them the archive helper
under the real systemd, and the upgrade of this inventory.

**Left to the labs:** hostile archives and packages, private repositories and packages, databases, migrations and commands, Laravel, staging, killed agents, restarts, restores, and going
back to v0.4.4.

| Test site | Files | What it shows |
| --- | --- | --- |
| `rehearsal-045.keelstead.dev`, public | This public repository, project folder `templates/examples/php` | GitHub, a project folder, PHP 8.5 and then 8.4 |
| `rehearsal-045.keelstead.test`, only on the server | Two small ZIPs that step 1 makes | An upload, **one real package** (`psr/log`), a kept folder, a new version, a rollback |

The example in the repository has no packages. So the ZIP carries one, or this run would never download anything through the new rules.

**One backup serves twice,** as the baseline and for the upgrade, which wants a full backup of exactly the inventory of now. Dispatch stays paused from
step 5 to step 10, and step 8 proves that rc.1 accepts the backup.

**What comes from outside is tried before the one-way step.** Step 8 looks up the new name and downloads both PHP images. If that fails, there is still a [way back](#way-back).

## Time table

The copies and the pace of the clicks come from the last live run. The other minutes are estimates.

| Step | Who | What | Owner | Clock |
| --- | --- | --- | ---: | ---: |
| 1 | Operator | Set up, check packages and images, make the ZIPs | – | before |
| 2 | **Owner** | Approval, one DNS record. *Meanwhile the operator does steps 3 and 4* | 3 | 0–3 |
| 5–6 | Operator | Backup, stop Keelstead, slow copy to the Mac | – | 3–9 |
| 7 | **Owner** | Open the backup | 1 | 9–10 |
| 8 | Operator | Install rc.1, look up the new name, download two PHP images | – | 10–13 |
| 9 | **Owner** | Type `yes` for the upgrade | 1 | 13–14 |
| 10–11 | Operator | Prove the upgrade, network rules, check the tunnel | – | 14–16 |
| 12 | **Owner** | Sign in, site from GitHub | 6 | 16–22 |
| 13 | **Owner** | Site from a ZIP | 4 | 22–26 |
| 14 | Operator | Check | – | 26–27 |
| 15 | **Owner** | New ZIP, PHP 8.4 for the other site | 5 | 27–32 |
| 16 | Operator | Check | – | 32–33 |
| 17 | **Owner** | Roll back, sign out, yes to retiring both sites | 2 | 33–35 |
| 18–19 | Operator | Retire, compare everything, last backup, slow copy | – | 35–41 |
| 20 | **Owner** | Delete the DNS record, open the last backup | 2 | 41–43 |
| 21 | Operator | Stop the monitors, write the report | – | 43–45 |
| | | **Together** | **24** | **45** |

With handing over and reading, plan **one hour**. The owner is called three times: for step 2, for steps 7 to 17, about 26 minutes, and for step 20.

**Limits of this run.** Only the two test sites may change. `hello.keelstead.dev`, `hello.keelstead.test`, `purge-ks037.keelstead.test` and all
retired sites are only compared. No reboot, load test, fault injection, `--force`, purge, cleanup, or change to sshd, the Docker daemon or `nftables.service`. F-1 stays
open for HTTP/1.1: a new connection can still be dropped at a Caddy reload, and this run reloads 6 times. The monitors use HTTP/2.

**Secrets.** Nobody prints, copies or moves recovery keys, passwords or codes. The owner types them only into the
dashboard or a password prompt. No GitHub token is needed. `/etc/keelstead/key-v1` never leaves the server and nobody opens it. Step 5 puts a second copy
of it into `control.tar`, which also stays on the server, readable only by root.

## How the blocks run

Each block of this guide has a name in its first line, such as `# host 4`. The small program of step 1 cuts it out of a
fixed copy of this file, saves it and runs it with bash:

```text
bash ~/ks045-live/go host 4
```

- **Every block must end with `PASSED:` and its name.** Anything else is a stop. The line `STOP at:` names the check
  that failed. A block that passed does not run twice. The blocks compare all expected numbers themselves.
- A block on the server goes on when the connection breaks. Give the same command again: it shows the same run and does
  not repeat anything.
- After a stop and the owner's yes, `go host N again` runs a server block again. Read the [stop rules](#stop-rules) first.
- `go look 'COMMAND'` is for extra reads. It runs in a shell of its own and cannot disturb a block.
- Everything printed is kept in `~/ks045-live/run` and `/root/ks045/run`. That is the record of the run.
- The owner's commands are `go verify pre`, `go upgrade` and `go verify final`, in a terminal window of their own.

## Before the clock · Operator alone

### 1. Mac · Operator sets up and checks

At the root of the reviewed checkout, with the two AMD64 packages in its `bin/`. The program asks for the SSH destination, which stays in a private file. It
creates `~/ks045-live` and stops if that exists. The Mac is on mains power with the lid open.

```text
mkdir -m 700 ~/ks045-live && awk '/^# go$/{on=1} /^```$/{on=0} on' docs/REHEARSAL-v0.4.5.md >~/ks045-live/go && bash ~/ks045-live/go start
```

It goes straight on to its first block and ends with `PASSED: mac 1`.

```bash
# go
# start | mac N | host N | look 'COMMAND' ............ operator
# verify SET | upgrade ............................... owner
set -euo pipefail
umask 077
export LC_ALL=C TZ=UTC
M=$HOME/ks045-live
case $M in *[!A-Za-z0-9/._-]*) echo "STOP: unexpected folder name $M"; exit 1 ;; esac
trap 'echo "STOPPED: $command $what"' ERR
command=${1:-} what=${2:-} mode=${3:-}
part() { awk -v b="# $1" '/^```bash$/{getline; on=($0==b)} /^```$/{on=0} on' "$M/guide.md"; }
remote() { ssh "root@$(cat "$M/host")" "$@"; }
finish() { if test "$1" = 0; then echo "PASSED: $command $what"; else echo "STOPPED: $command $what"; fi; exit "$1"; }
# Runs on the server. A block goes on when the connection breaks. The same command then shows it again.
runner='umask 077; cd /root/ks045/run || exit 1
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
    test -f docs/REHEARSAL-v0.4.5.md
    mkdir "$M/run"
    pwd >"$M/repo"
    cp docs/REHEARSAL-v0.4.5.md "$M/guide.md"
    read -r -p 'SSH destination, without a user name: ' H </dev/tty
    grep -Eqx '[A-Za-z0-9._-]+' <<<"$H"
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
    grep -Eqx '[0-9]+ (again)?' <<<"$what $mode"
    { part 'lib host'; part "host $what"; echo '# end'; } >"$M/run/host-$what"
    grep -qx "# host $what" "$M/run/host-$what"
    rc=0
    remote "sh -c '$runner' run host-$what '$mode'" <"$M/run/host-$what" || rc=$?
    finish "$rc" ;;
  look)
    { part 'lib host'; echo 'set +eE; trap - ERR'; printf '%s\n' "$what"; } | remote 'bash -s' ;;
  verify)
    grep -Eqx 'pre|final' <<<"$what"
    cd "$M/$what"
    id=$(cat id)
    shasum -a 256 -c SHA256SUMS
    read -r -p 'Path of the recovery key on this Mac: ' key </dev/tty
    test -f "$key"
    age -d -i "$key" archive.tar.age | "$M/keelstead-mac" backup verify "$id" --stdin | tee manifest | grep -v ' captured '
    grep -qF "Verified manifest $id " manifest
    finish 0 ;;
  upgrade)
    if test "$(remote 'cat /root/ks045/run/host-8.exit' </dev/null)" != 0; then
      echo 'Not yet. The server does not say that step 8 has passed. Nothing was changed. Tell the operator.'
      exit 1
    fi
    id=$(cat "$M/pre/id")
    grep -Eqx '[a-f0-9-]{36}' <<<"$id"
    test "${#id}" = 36
    grep -F "Verified manifest $id " "$M/pre/manifest"
    ssh -t "root@$(cat "$M/host")" "keelstead inventory upgrade --to=33 --backup=$id"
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
trap 'echo "STOP at: ${BASH_COMMAND%%$'"'\n'"'*}" >&2' ERR
M=$HOME/ks045-live
cd "$(cat "$M/repo")"
H=root@$(cat "$M/host")
source=308d83f62df361da56e2e590759e53038edfb8f1
first=rehearsal-045.keelstead.dev
# none COMMAND: it works and prints nothing. absent COMMAND: a search that finds nothing, and did not fail
none() { local out; out=$("$@") || { echo "Failed: $*"; return 1; }; if test -n "$out"; then echo "Expected nothing from $*: $out"; return 1; fi; }
absent() { local rc=0; "$@" || rc=$?; if test "$rc" != 1; then echo "Expected no match from $*"; return 1; fi; }
fetch() (
  local p="$M/$1" files=(id SHA256SUMS) id f
  if test "$1" = pre; then files+=(CONTROL.sha256); fi
  mkdir -p "$p"
  for f in "${files[@]}"; do scp "$H:/root/ks045/$1/$f" "$p/"; done
  id=$(cat "$p/id")
  grep -Eqx '[a-f0-9-]{36}' <<<"$id"
  test "${#id}" = 36
  for f in receipt.json archive.tar.age; do
    printf 'get -a %s %s\n' "/var/lib/keelstead/backups/$id/$f" "$p/$f"
  done | sftp -l 5600 -b - "$H"
  cd "$p"
  shasum -a 256 -c SHA256SUMS
)
```

The block builds a small `keelstead` for this Mac, which later opens the backups, and checks both packages. The script of v0.4.5 knows only packages with Composer, so the old package is compared with its known checksum. Then it asks the registry
for the two PHP images, without an account. Each must have exactly the digest of this guide and of the release. The example on GitHub must be the one of this checkout. Last it makes the two ZIPs.

```bash
# mac 1
grep -Eqx '[a-f0-9]{40}' <<<"$source"
git diff --exit-code "$source" HEAD -- ':!docs' ':!README.md' ':!scripts/acceptance'
none git status --porcelain
GOPROXY=off CGO_ENABLED=0 go build -trimpath -o "$M/keelstead-mac" ./cmd/keelstead
"$M/keelstead-mac" version
cat >"$M/packages" <<'LIST'
old v0.4.4-rc.1 033dd9dc3ee4a3b9e32769dfd81bfa378bc26d4a 20f513ea2a014dc1df9705dae43c1dac235b970e8d7a1becc5a3fa9b2db78b63 ec09007a518b0e045b209c3bd37246410de48e53477045a9ff7e81c43f1c1c3b
rc v0.4.5-rc.1 308d83f62df361da56e2e590759e53038edfb8f1 255fc3eff6beebb0807839139e19e74ca09dc34942c1863f45d9f4d291cc431e 4eeb62cbc9834e2216872f6b803bf45f1d6250cc7f37b066b64956bb7c4a30c1
LIST
cat >"$M/images" <<'LIST'
8.4 ghcr.io/keelstead/php@sha256:10f650069702e85455fda106da8e1b74f16a21673a4ea0ee2e4bc67e7f30f145
8.5 ghcr.io/keelstead/php@sha256:96b106098ef4a04aaaa0e7597e395b8f8d92b97f6b2e67709c2fd2a4c6fe8787
LIST
while read -r key v rev sum dash; do
  file="bin/$v/keelstead-$v-linux-amd64.tar.gz"
  echo "$sum  $file" | shasum -a 256 -c -
  if test "$key" = rc; then python3 scripts/package_release.py amd64 verify "$file" "$rev" "$sum"; fi
  test "$(tar xOzf "$file" dashboard.json | shasum -a 256 | cut -d' ' -f1)" = "$dash"
  cp "$file" "$M/$key.tgz"
done <"$M/packages"
while read -r php image; do
  grep -F "{PHP: \"$php\"" internal/engine/images.go | grep -F "\"$image\""
  grep -Eqx 'ghcr\.io/[a-z0-9/_-]+@sha256:[a-f0-9]{64}' <<<"$image"
  name=${image#ghcr.io/} digest=${image#*@}
  name=${name%@*}
  guest=$(curl -fsS "https://ghcr.io/token?service=ghcr.io&scope=repository:$name:pull" | sed -n 's/.*"token":"\([^"]*\)".*/\1/p')
  found=$(curl -fsS -H "Authorization: Bearer $guest" \
    -H 'Accept: application/vnd.oci.image.index.v1+json, application/vnd.oci.image.manifest.v1+json' \
    -H 'Accept: application/vnd.docker.distribution.manifest.list.v2+json, application/vnd.docker.distribution.manifest.v2+json' \
    "https://ghcr.io/v2/$name/manifests/$digest" | shasum -a 256 | cut -d' ' -f1)
  test "sha256:$found" = "$digest"
  echo "PHP $php is public: $digest"
done <"$M/images"
git ls-remote --symref https://github.com/keelstead/keelstead.git HEAD | tee "$M/head"
grep -Fx $'ref: refs/heads/main\tHEAD' "$M/head"
awk '$2=="HEAD" && $1!="ref:"{print $1}' "$M/head" >"$M/commit"
git diff --exit-code "$(cat "$M/commit")" HEAD -- templates/examples/php
python3 - "$M" <<'PY'
import json, sys, zipfile
lock = {
  "content-hash": "4007f116a4167ba3d02869aa00fe430b",
  "packages": [{
    "name": "psr/log", "version": "3.0.2",
    "source": {"type": "git", "url": "https://github.com/php-fig/log.git", "reference": "f16e1d5863e37f8d8c2a01719f5b34baa2b714d3"},
    "dist": {"type": "zip", "url": "https://api.github.com/repos/php-fig/log/zipball/f16e1d5863e37f8d8c2a01719f5b34baa2b714d3",
             "reference": "f16e1d5863e37f8d8c2a01719f5b34baa2b714d3", "shasum": ""},
    "require": {"php": ">=8.0.0"}, "type": "library", "autoload": {"psr-4": {"Psr\\Log\\": "src"}},
    "notification-url": "https://packagist.org/downloads/", "license": ["MIT"]}],
  "packages-dev": [], "aliases": [], "minimum-stability": "stable", "stability-flags": {}, "prefer-stable": False,
  "prefer-lowest": False, "platform": {"php": ">=8.4 <8.6"}, "platform-dev": {}, "plugin-api-version": "2.6.0"}
project = {"name": "keelstead/rehearsal", "require": {"php": ">=8.4 <8.6", "psr/log": "3.0.2"}}
index = """<?php
require __DIR__ . '/../vendor/autoload.php';
$kept = '/app/data/visits';
if ($_SERVER['REQUEST_URI'] === '/count') file_put_contents($kept, "x\\n", FILE_APPEND | LOCK_EX);
echo json_encode([
    'release' => trim(file_get_contents(__DIR__ . '/../release.txt')),
    'php' => PHP_MAJOR_VERSION . '.' . PHP_MINOR_VERSION,
    'package' => interface_exists(Psr\\Log\\LoggerInterface::class),
    'code' => @file_put_contents(__DIR__ . '/new.php', 'x') === false ? 'read-only' : 'writable',
    'visits' => is_file($kept) ? count(file($kept)) : 0,
]), "\\n";
"""
for n in "1", "2":
    with zipfile.ZipFile("%s/rehearsal-%s.zip" % (sys.argv[1], n), "w", zipfile.ZIP_DEFLATED) as z:
        for name, text in {"composer.json": json.dumps(project), "composer.lock": json.dumps(lock),
                           "public/index.php": index, "release.txt": n + "\n",
                           "data/.gitkeep": ""}.items():
            z.writestr(name, text)
PY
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

### 2. Owner · Approve and make one DNS record

1. Give the approval with the sentences above. The operator starts step 3 now.
2. Open the DNS page of `keelstead.dev` at Cloudflare. Look at the **A** record of `hello` and note its address.
3. Add an **A** record: name `rehearsal-045`, the same address, **DNS only** (grey cloud), TTL **1 min**.
4. Have three things ready: the path of the recovery key, the phone with the authenticator app, and the separate Firefox profile of the last rehearsal.

**At the end you see** the record in the list, grey, with the address of `hello`. **Tell the operator.** Nobody looks the name up before that,
because a *does not exist* can stay in a cache for half an hour. Step 8 is the first to look.

### 3. Mac · Operator copies the files, during step 2

The source commit must be on public `dev`, because the dashboard links to it. The block creates `/root/ks045` and stops if it exists. It also
starts the first of three monitors. `public.log` asks every five seconds from the Mac over the internet, `edge.log` and `local.log` from the server itself.

```bash
# mac 3
absent pgrep -fl 'bash .*monitor|ssh .*9443'
absent lsof -nP -iTCP:9443 -sTCP:LISTEN
git merge-base --is-ancestor "$source" "$(git ls-remote --exit-code https://github.com/keelstead/keelstead.git refs/heads/dev | cut -f1)"
from=$(date -u +%s) there=$(ssh -n "$H" date -u +%s) to=$(date -u +%s)
echo "clock of the server $there, of this Mac $from to $to"
test "$there" -ge $((from - 2))
test "$there" -le $((to + 2))
ssh -n "$H" 'umask 077; mkdir /root/ks045 /root/ks045/run'
scp "$H":/var/lib/caddy/.local/share/caddy/pki/authorities/local/root.crt "$M/review.crt"
scp "$M"/{monitor,packages,images,commit,old.tgz,rc.tgz} "$H:/root/ks045/"
cd "$M"
nohup bash monitor public.log https://hello.keelstead.dev/ >/dev/null 2>&1 </dev/null &
sleep 12
nohup caffeinate -ims -w "$(cat public.log.pid)" >/dev/null 2>&1 </dev/null &
cat public.log
test "$(grep -c ' 200/2$' public.log)" -ge 2
```

### 4. Host · Operator records the server, during step 2

It changes nothing outside `/root/ks045`. The server must be exactly as the [last run](milestones/v0.4.4.md#vps-rehearsal-passed--27-december-2026) left it: v0.4.4-rc.1, inventory 32,
queue 7, 535 requests, two-factor login on, management off, dispatch running, one disabled test timer. A warning about an old backup is allowed here. From here on
nobody deploys, changes timers or sends jobs, except as listed in this guide. It also writes down whether a tool that changes network rules by itself is active, such as `fail2ban` or `ufw`.
Step 10 compares all rules, and such a tool can stop it without any fault of Keelstead.

```bash
# host 4
test ! -e "$W/vars"
keep began "$(date -u '+%Y-%m-%d %H:%M:%S UTC')"
absent pgrep -fa 'bash .*monitor|serve\.py'
big=$(find "$D/backups" -name archive.tar.age -printf '%s\n' | sort -n | tail -n 1)
free=$(df -B1 --output=avail "$D" | tail -n 1)
echo "largest archive $((big / 1048576)) MiB, free $((free / 1048576)) MiB"
test "$free" -gt "$((big * 6 + 12 * 1024 ** 3))"
test "$(keelstead version)" = 'keelstead v0.4.4-rc.1'
caddy version | tee caddy.version
grep '^v2\.11\.9 ' caddy.version
units >"$W/units"
closed
quiet
idle running
test "$(timedatectl show -p NTPSynchronized --value)" = yes
test "$(systemctl show -p ActiveState --value nftables.service)" = inactive
for f in "${fresh_files[@]}"; do test ! -e "$f"; done
test "$(db queue 'select count(*) from second_factor')" = 1
health 'backup attention required'
keelstead site list
db keelstead 'select domain from sites' >"$W/sites"
absent grep '^rehearsal-045' "$W/sites"
for u in fail2ban ufw firewalld crowdsec; do echo "$u $(systemctl show -p ActiveState --value "$u")"; done | tee "$W/firewalls"
witness running | tee "$W/initial.state"
cmp "$prev/final.state" "$W/initial.state"
cd "$W"
touch actions targets
for key in old rc; do payload "$key"; done
installed old
survivors initial
```

These helpers are put in front of every block on the server. They only define names, and read the few values saved in
`/root/ks045/vars`.

```bash
# lib host
set -Eeuo pipefail
umask 077
export LC_ALL=C TZ=UTC
trap 'echo "STOP at: ${BASH_COMMAND%%$'"'\n'"'*}" >&2' ERR
W=/root/ks045
prev=/root/ks044
D=/var/lib/keelstead
CA=/var/lib/caddy/.local/share/caddy/pki/authorities/local/root.crt
bins=(keelstead keelstead-agent keelstead-api)
first=rehearsal-045.keelstead.dev second=rehearsal-045.keelstead.test
units_new=(keelstead-archive.socket keelstead-archive@.service)
# what v0.4.5 puts on a server for the first time
fresh_files=("${units_new[@]/#//etc/systemd/system/}" /etc/keelstead-composer.nft /etc/systemd/system/keelstead-composer.service
  /usr/local/lib/keelstead/composer.phar)
schema=32
if test -e "$W/vars"; then . "$W/vars"; fi
date -u
# none COMMAND: it works and prints nothing. absent COMMAND: a search that finds nothing, and did not fail
none() { local out; out=$("$@") || { echo "Failed: $*"; return 1; }; if test -n "$out"; then echo "Expected nothing from $*: $out"; return 1; fi; }
absent() { local rc=0; "$@" || rc=$?; if test "$rc" != 1; then echo "Expected no match from $*"; return 1; fi; }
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
  none ss -H -ltn 'sport = :9443'
}
timers() {
  systemctl list-unit-files --type=timer --no-legend --no-pager |
    awk '$1~/^keelstead-backup-.*\.timer$/{print $1,$2}' | sort
}
quiet() {
  timers | cmp "$prev/expected.timers" -
  none systemctl list-units --state=active,activating,deactivating --plain --no-legend --no-pager \
    'keelstead-backup-*' 'keelstead-password@*.service'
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
  absent grep -vE "^OK |^WARN +$1|^Recovery export recorded" <<<"$out"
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
layouts={32:"41d3f73541a5a13ced975491819f15c8b5e0128db2946d9176374db705bf41be",
         33:"b599ed2dcb14774cdc71bd2955636e5c04988847302ddb70e615aeff46ff99de",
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
# payload KEY: check one package and unpack it. Its units must be the installed ones, except the two new ones.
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
  for b in *.socket *.service; do
    if [[ " ${units_new[*]} " != *" $b "* ]]; then cmp "$b" "/etc/systemd/system/$b"; fi
  done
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
# The Caddy file is compared only while no test site exists and management is off, because both change it.
survivors() {
  local p="$W/$1" name rev mode port opts f
  keelstead site list | awk 'NR>1 && $1 !~ /^rehearsal-045/{print $1,$5,$6}' | sort >"$p.routes"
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
  if test "$(cat /etc/keelstead/api.state)" = off && { test ! -s "$W/targets" || test -e "$W/retired"; }; then
    sha256sum /etc/caddy/Caddyfile | cmp "$W/caddy.ref" -
  fi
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
# capture SET [running]: one checked full backup. Run again, it goes on with the backup that is there.
# Keelstead prints the ID only when a backup is complete.
capture() {
  local p="$W/$1" id state=${2:-paused}
  mkdir -p "$p"
  if test ! -e "$p/coverage.before"; then
    witness "$state" >"$p/coverage.tmp"
    mv "$p/coverage.tmp" "$p/coverage.before"
  fi
  touch "$p/capture"
  if ! grep '^Backup: ' "$p/capture"; then keelstead backup create | tee "$p/capture"; fi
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
# swap KEY: stop Keelstead if it runs, and install the programs and new units of KEY. Nothing else may have changed since the set `pre`.
swap() (
  p="$W/pre"
  if test "$(db keelstead 'pragma user_version')" != 32; then echo 'Not possible after step 9. Nothing was changed.'; exit 1; fi
  if test "$(systemctl show -p ActiveState --value keelstead-agent.service)" = active; then
    idle paused
    sha256sum -c "$p/live.sha256"
  fi
  systemctl stop keelstead-password.socket keelstead-agent.service
  offline
  sha256sum -c "$p/live.sha256"
  (cd "$p"; sha256sum --strict -c CONTROL.sha256)
  cd "$W/$1"
  sha256sum --quiet --strict -c SHA256SUMS
  for b in "${bins[@]}"; do install -o root -g root -m 0755 "$b" "/usr/local/bin/$b"; done
  installed "$1"
  if test "$1" = rc; then
    install -o root -g root -m 0644 "${units_new[@]}" /etc/systemd/system/
    systemctl daemon-reload
    systemctl enable --now keelstead-archive.socket
  else
    if test -e /etc/systemd/system/keelstead-archive.socket; then systemctl disable --now keelstead-archive.socket; fi
    rm -f "${units_new[@]/#//etc/systemd/system/}"
    systemctl daemon-reload
  fi
  systemctl start keelstead-password.socket keelstead-agent.service
  for n in {1..30}; do if timeout 3 keelstead agent status >/dev/null 2>&1; then break; fi; sleep 1; done
  idle paused
  closed
  witness paused | cmp "$p/before" -
  survivors "with-$1"
  if test "$1" = rc; then health 'Composer cannot run on this server'; else health; fi
)
# reloads [N]: how often Caddy reloaded since step 4, and that it is exactly N. $extra are those of a failed start of management.
reloads() {
  journalctl -u caddy.service --since "$began" --utc --no-pager -o short-iso-precise >"$W/caddy.journal"
  grep -F 'systemd[1]: Reloaded ' "$W/caddy.journal" >"$W/reloads" || test $? = 1
  echo "Caddy reloads: $(wc -l <"$W/reloads")"
  if test -n "${1:-}"; then test "$(wc -l <"$W/reloads")" = "$(($1+${extra:-0}))"; fi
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
# rules: every network rule except those of Composer, without counters
rules() { nft -s list ruleset 2>/dev/null | awk '/^table inet keelstead_composer/{off=1} !off{print} /^}/{off=0}' | sort; }
# mine: the test sites that exist, with their IDs
mine() { db keelstead 'select domain,id from sites where domain in (?,?) order by domain' "$first" "$second" | tee "$W/targets"; }
# page NAME PATH: the status over HTTPS on this server. The text goes to "$W/page".
page() {
  local port=443 opts=()
  if [[ "$1" = *.test ]]; then port=8443; opts=(--cacert "$CA"); fi
  curl -sS --max-time 10 --noproxy '*' ${opts[@]+"${opts[@]}"} --resolve "$1:$port:127.0.0.1" -o "$W/page" -w '%{http_code}\n' "https://$1:$port$2"
}
# site_is NAME REVISION PHP: the site answers with this version, in a container of exactly this PHP image
site_is() {
  local id image
  id=$(awk -v n="$1" '$1==n{print $2}' "$W/targets")
  image=$(awk -v p="$3" '$1==p{print $2}' "$W/images")
  test -n "$id"
  test -n "$image"
  test "$(keelstead site status "$1" | awk '/^Revision: /{print $2}')" = "$2"
  test "$(page "$1" /)" = 200
  docker ps --no-trunc --filter "label=dev.keelstead.site=$id" --format '{{.ID}}' |
    xargs docker inspect --format '{{.Config.Image}} {{.HostConfig.ReadonlyRootfs}}' | tee "$W/box"
  grep -F "$image " "$W/box"
}
# says RELEASE PHP VISITS: the page of the second site. Its package is there and its code is read-only.
says() {
  page "$second" /
  cat "$W/page"
  python3 - "$W/page" "$@" <<'PY'
import json,sys
want={"release":sys.argv[2],"php":sys.argv[3],"package":True,"code":"read-only","visits":int(sys.argv[4])}
got=json.load(open(sys.argv[1]))
if got!=want: raise SystemExit("expected %s"%want)
PY
}
# no_composer: no container, network or work file of a check is left
no_composer() {
  none docker ps -aq --filter label=dev.keelstead.packages
  none docker network ls -q --filter label=dev.keelstead.packages
  test ! -e /srv/keelstead/packages/work.img
}
# rules_closed: the rules of Composer are there and let nothing through
rules_closed() {
  nft list table inet keelstead_composer >"$W/composer.rules"
  absent grep -F 'elements = {' "$W/composer.rules"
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
test "$(wc -l <pre/coverage.new)" = 56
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

It proves 56 covered retired sites. Dispatch stays paused and Keelstead stopped until step 8.

### 6. Mac · Operator copies the set

The copy is slowed down on purpose, so that it does not disturb the public monitor. Allow four minutes. After an
interruption run the block again: it goes on at the last byte.

```bash
# mac 6
fetch pre
```

### 7. Owner · Open the backup

**From here to step 17 stay at the computer,** about 26 minutes. The checks of the operator in between take one to four minutes each.

`bash ~/ks045-live/go verify pre`

Type the path of the recovery key. The archive is only read, never unpacked to disk. A warning of `age` about future quantum computers
is normal. **At the end you see** *Verified manifest* with the ID of the backup and `PASSED: verify pre`.

**Nothing is installed before this has passed.**

## Upgrade · Install rc.1, move the inventory to 33, add the network rules

### 8. Host · Operator installs v0.4.5-rc.1

`swap` replaces the three programs, adds the two units of the archive helper, starts Keelstead with dispatch still paused, and compares both databases, every site, every container and the
Caddy file, byte for byte. Then the block runs the upgrade without a terminal. It has to accept the backup, refuse to go on without a person and change nothing.

Last comes everything from outside: the new name must have exactly the address of `hello`, and `keelstead php install` gets both PHP images. That only downloads and does not touch the inventory. Allow three minutes.

```bash
# host 8
swap rc
tables >"$W/tables.before"
inventory() { grep '/keelstead\.db$' "$W/pre/live.sha256" | sha256sum -c -; }
inventory
id=$(cat "$W/pre/id")
out=$(setsid --wait keelstead inventory upgrade --to=33 --backup="$id" 2>&1 </dev/null) || true
printf '%s\n' "$out"
grep -Fx 'inventory upgrade requires an interactive terminal' <<<"$out"
address=$(getent ahosts hello.keelstead.dev | awk '{print $1}' | sort -u)
ip -4 -o address | grep -F " $address/"
test "$(getent ahosts "$first" | awk '{print $1}' | sort -u)" = "$address"
for v in 8.5 8.4; do keelstead php install "$v"; done
keelstead php list | tee "$W/php"
test "$(awk '($1=="8.4" || $1=="8.5") && $2=="installed"' "$W/php" | wc -l)" = 2
inventory
idle paused
survivors with-images
reloads 0
watched
echo "The backup for the upgrade: $id"
```

One warning is right here: *Composer cannot run on this server*. Step 10 ends it. **The owner may start step 9 only after `PASSED: host 8`.** `go upgrade` asks the server for that itself.

### 9. Owner · The one-way upgrade

`bash ~/ks045-live/go upgrade`

If it says *Not yet*, step 8 has not passed: nothing was changed, tell the operator. Otherwise it shows the backup that you opened in step 7, then *Verified full backup* with the same ID and *Upgrade inventory from schema 32 to
33?* Compare the ID, then type `yes`. Any other answer changes nothing. **At the end you see** *Inventory upgraded from schema 32
to 33.* and `PASSED: upgrade`.

If the connection breaks here, do not repeat it. Step 10 finds out what happened.

### 10. Host · Operator proves the upgrade and adds the network rules

First the proof: nine new empty tables, one changed table, `purge_audit`, with one more line for the upgrade itself, **no Caddy reload since step 4**, and every
original site, container and server process as before.

Then Composer and its network rules. **All rules that were there before must be the same afterwards,** those of the sites and those of Docker. `keelstead doctor` must be clean. Last, dispatch and management go on, with one Caddy reload. If this block stops, read [its own stop rule](#a-stop-in-step-10).

```bash
# host 10
if pgrep -x keelstead; then echo 'The upgrade is still running. Wait, then run this block again.'; exit 1; fi
if test -e "$D/keelstead.db-journal"; then echo 'Unfinished write. See the stop rules.'; exit 1; fi
if test "$(db keelstead 'pragma user_version')" = 32; then echo 'Still 32, nothing changed. The owner may repeat step 9.'; exit 1; fi
if test "$schema" = 32; then keep schema 33; fi
# A second run can come after dispatch has started, but only if the first one got that far.
state=paused
if test -e "$W/resumed" && test "$(db queue 'select paused from control')" = 0; then state=running; fi
witness "$state" >"$W/upgraded.state"
tables >"$W/tables.after"
python3 - "$W/tables.before" "$W/tables.after" <<'PY'
import sys
a,b=({k:(int(n),h) for k,n,h in map(str.split,open(p))} for p in sys.argv[1:])
new={k:b[k][0] for k in set(b)-set(a)}; changed={k for k in a if b.get(k)!=a[k]}
print("new tables",*sorted(new)); print("changed",*changed)
if len(new)!=9 or any(new.values()): raise SystemExit("new tables")
if changed!={"purge_audit"} or b["purge_audit"][0]!=a["purge_audit"][0]+1: raise SystemExit("changed rows")
PY
survivors after-upgrade
health 'Composer cannot run on this server'
quiet
if test ! -e "$W/rules.before"; then
  rules >"$W/rules.tmp"
  mv "$W/rules.tmp" "$W/rules.before"
fi
install -D -o root -g root -m 0644 "$W/rc/composer.phar" /usr/local/lib/keelstead/composer.phar
keelstead network protect >"$W/protect.plan"
keelstead network protect --apply
rules >"$W/rules.after"
diff "$W/rules.before" "$W/rules.after"
nft list table inet keelstead_composer
test "$(systemctl is-active keelstead-composer.service keelstead-network.service | sort -u)" = active
health
survivors with-rules
if test ! -e "$W/resumed"; then
  reloads 0
elif test "$(cat /etc/keelstead/api.state)" = off; then
  # Management did not start in an earlier run. Keelstead switched it off again, which also reloads Caddy.
  reloads
  keep extra "$(wc -l <"$W/reloads")"
fi
touch "$W/resumed"
keelstead agent resume
idle running
keelstead api enable | tee "$W/enable"
test "$(ss -H -ltn 'sport = :9443' | awk '{print $4}')" = '127.0.0.1:9443'
reloads 1
watched
```

### 11. Mac · Operator opens the tunnel and checks its certificate

**This comes before the owner types a password.** The dashboard uses a certificate of the server's own Caddy, which no browser knows. The block
proves three things: the certificate file came over SSH with the fingerprint that the server printed, the only listener on port 9443 of the Mac is this SSH tunnel, and
the page behind it holds a certificate of exactly this authority.

```bash
# mac 11
scp "$H:/root/ks045/enable" "$M/"
printed=$(sed -n 's/^Caddy root SHA-256 //p' "$M/enable")
found=$(openssl x509 -in "$M/review.crt" -outform DER | shasum -a 256 | cut -d' ' -f1)
echo "printed by the server $printed"
echo "in review.crt         $found"
grep -Eqx '[a-f0-9]{64}' <<<"$printed"
test "$printed" = "$found"
ssh -f -N -o ExitOnForwardFailure=yes -o ServerAliveInterval=30 -L 127.0.0.1:9443:127.0.0.1:9443 "$H" >/dev/null 2>&1
tunnel=$(lsof -t -nP -iTCP:9443 -sTCP:LISTEN)
test "$(wc -w <<<"$tunnel")" -eq 1
ps -o args= -p "$tunnel" | grep -F '127.0.0.1:9443:127.0.0.1:9443'
origin=$(grep -oE 'https://ks-[a-z0-9-]+\.localhost:9443' "$M/enable" | head -n 1)
test "$(curl -sS --noproxy '*' --max-time 10 --cacert "$M/review.crt" --resolve "${origin#https://}:127.0.0.1" -o /dev/null -w '%{http_code}' "$origin/")" = 200
public=$(dig +short @1.1.1.1 A "$first")
test -n "$public"
test "$public" = "$(dig +short @1.1.1.1 A hello.keelstead.dev)"
none dig +short @1.1.1.1 AAAA "$first"
echo "The certificate of the tunnel is right. The owner may sign in: $origin"
```

The operator sends the owner the address in the last line.

## Files · Two sites, a new version, another PHP version, a rollback

### 12. Owner · Sign in and add the site from GitHub

1. **Only after `PASSED: mac 11`.** In the separate Firefox profile open **Settings** → **Privacy & Security** → **Certificates** → **View Certificates** →
   **Authorities** → **Import**. Choose `~/ks045-live/review.crt` and tick only websites. If it is there from the last run, Firefox says so. Never trust it in macOS.
2. Open the address of step 11. **If Firefox warns about the certificate, stop and tell the operator.** Type nothing.
3. Sign in with your **Password** and an **Authentication code** from the phone. Leave **Email address** empty.
4. **Add site** → **PHP** → **Repository**. In the field **Repository** type `keelstead/keelstead`. Leave **Branch** empty. Open **Advanced** and type `templates/examples/php` as **Project folder**.
5. Press **Check files** and wait for *Files checked*. It shows the newest commit and *PHP packages · Installed by Composer: 0*, because the example needs none.
6. **Who can open this site?** *Everyone*. **Domain** `rehearsal-045.keelstead.dev`.
7. Remove the tick at *Create a private PostgreSQL database*. Under **Advanced settings** remove the tick at *Back up daily at 02:00 UTC*. **PHP version** stays *8.5*.
8. Press **Create site and put it online**.

**At the end you see** *Your site is online.* Go straight on.

### 13. Owner · Add the site from a ZIP

1. **Sites** → **Add site** → **PHP** → **Upload files**. Choose `~/ks045-live/rehearsal-1.zip`.
2. Press **Check files** and wait for *Files checked*. It must say *PHP packages · Installed by Composer: 1*, with no yellow notice below it.
3. **Domain** `rehearsal-045.keelstead.test`. Remove the tick at *Create a private PostgreSQL database*.
4. Under **Advanced settings** press **Add folder**: **Folder** `data`, **Kind** *Kept*. Remove the tick at *Back up daily at 02:00 UTC*.
5. Press **Create site and put it online**.

**At the end you see** *Your site is online.* This one answers only on the server, so you cannot open it. **Tell the operator.**

### 14. Host · Operator checks both sites

The public one must answer with a public certificate and PHP 8.5. The other one must have its package, must not be able to change its own code, and counts two visits in the kept folder.
Composer has left nothing behind, and its network rules are closed again.

```bash
# host 14
mine
note 'setup succeeded' 'setup succeeded'
site_is "$first" 1 8.5
grep -E '^Keelstead PHP 8\.5\.[0-9]+$' "$W/page"
keelstead site domain "$first" --list | tee "$W/names"
awk -v n="$first" '$1==n && $2=="main" && $4=="issued" && $NF~/^(letsencrypt|zerossl)$/{ok=1} END{exit !ok}' "$W/names"
keelstead site files list "$first" | tee "$W/source"
grep -F 'keelstead/keelstead' "$W/source"
site_is "$second" 1 8.5
says 1 8.5 0
page "$second" /count
page "$second" /count
says 1 8.5 2
no_composer
rules_closed
survivors with-sites
health
reloads 3
watched
```

### 15. Owner · A new version, and another PHP version

1. **Sites** → `rehearsal-045.keelstead.test` → **Deploy**. Choose `~/ks045-live/rehearsal-2.zip`, press **Check files**, wait for *Files checked*, press **Deploy**. It says *Revision r2 is online.*
2. **Sites** → `rehearsal-045.keelstead.dev` → tab **Settings** → **Runtime** → **Change PHP version**. Choose *8.4*, press **Check files**, wait for *Files checked*, press **Deploy**. It says *PHP 8.4 is online.*

**Tell the operator.**

### 16. Host · Operator checks both changes

The new version runs and still has the two visits. The other site has the same files with another PHP.

```bash
# host 16
note 'update succeeded' 'update succeeded'
site_is "$second" 2 8.5
says 2 8.5 2
page "$second" /count
says 2 8.5 3
site_is "$first" 2 8.4
grep -E '^Keelstead PHP 8\.4\.[0-9]+$' "$W/page"
keelstead php list
no_composer
rules_closed
reloads 3
watched
```

### 17. Owner · Roll back, and say yes to retiring both sites

1. **Sites** → `rehearsal-045.keelstead.test` → **Roll back**. It shows both versions and says *It runs no data commands.*
2. Press **Confirm rollback**. **Overview** then shows revision r3.
3. Your picture at the top right → **Sign out**. The sites disappear from the page.
4. **Say yes to retiring exactly these two sites:** `rehearsal-045.keelstead.dev` and `rehearsal-045.keelstead.test`. Their files, history and backups stay on the server.

**Leave the DNS record alone until step 20.** You are free for about six minutes.

## Close

### 18. Host · Operator retires both sites, compares everything and takes the last backup

It checks the rollback first: version 1 is back, and the three visits are still there. Then it retires the two sites.
Every earlier job must be as at the start, and only the jobs of this run may be new. `keelstead doctor` comes after the last backup and must be clean.

```bash
# host 18
cd "$W"
if test -e early; then
  fresh >jobs.new
  mapfile -t rows < <(awk '{print $2" succeeded"}' jobs.new)
  if test "${#rows[@]}" -gt 0; then note "${rows[@]}"; fi
else
  note 'rollback succeeded'
fi
if test ! -e retired; then
  mine
  if test ! -e early; then
    test "$(wc -l <targets)" = 2
    site_is "$second" 3 8.5
    says 1 8.5 3
    site_is "$first" 2 8.4
  fi
  test "$(db queue 'select count(*) from sessions')" = 0
  if test ! -e retired.before; then keelstead site retired | awk 'NR>1{print $1,$2}' >retired.before; fi
  while read -r name id; do
    if keelstead site retired | grep "^$id "; then continue; fi
    keelstead site delete "$name" </dev/null >delete.plan
    keelstead site delete "$name" "$(grep -oE -- '--confirm=[^ ]+' delete.plan | head -n 1)" </dev/null
    rm delete.plan
  done <targets
  keelstead site retired | awk 'NR>1{print $1,$2}' | sort | cmp - <({ cat retired.before; awk '{print $2,$1}' targets; } | sort)
  touch retired
fi
while read -r name id; do none docker ps -aq --filter "label=dev.keelstead.site=$id"; done <targets
no_composer
if test "$(cat /etc/keelstead/api.state)" != off; then keelstead api disable; fi
closed
quiet
idle running
installed rc
survivors final-state
none fresh
witness running >jobs.now
grep '^job ' jobs.now | grep -vFf <(cut -d' ' -f1 actions; echo none) | cmp - <(grep '^job ' initial.state)
test "$(db queue "select count(*) from requests where finished='' or payload is not null")" = 0
cut -d' ' -f2- actions | sort | uniq -c | tee ledger
absent grep -v ' succeeded$' ledger
capture final running
{ cat pre/coverage.new; cut -d' ' -f2 targets; } | sort | cmp - final/coverage.new
idle running
witness running >final.state
grep -E '^(requests|api_actions|audit |operator|keelstead |queue )' final.state
jobs=$(wc -l <actions) sites=$(wc -l <targets) requests=$(db queue 'select count(*) from requests') covered=$(wc -l <final/coverage.new)
echo "$sites test sites retired, $covered retired sites covered, $jobs new jobs, $requests requests"
test "$requests" = $((535 + jobs))
test "$covered" = $((56 + sites))
timers >expected.timers
keelstead audit export >final.audit
if test -e early; then
  health 'Composer cannot run on this server'
  reloads
else
  health
  test "$sites $covered $jobs $requests" = '2 58 5 540'
  reloads 6
fi
watched
```

It ends with 2 test sites retired, 58 retired sites covered, 5 new jobs, 540 requests, inventory 33, queue 7 and 6 Caddy reloads. After an [early close](#closing-early) it compares only what must hold for any
number of sites and jobs, and prints the rest.

### 19. Mac · Operator closes the tunnel and copies the last set

Four minutes again.

```bash
# mac 19
p=$(lsof -t -nP -iTCP:9443 -sTCP:LISTEN || true)
if test -n "$p"; then
  ps -o args= -p "$p" | grep -F '127.0.0.1:9443:127.0.0.1:9443'
  kill "$p"
  sleep 2
fi
absent lsof -nP -iTCP:9443 -sTCP:LISTEN
fetch final
```

### 20. Owner · Delete the DNS record and open the last backup

1. At Cloudflare delete the **A** record `rehearsal-045`. Leave `hello` alone.
2. `bash ~/ks045-live/go verify final`

**At the end you see** *Verified manifest* and `PASSED: verify final`. That was your last task.

### 21. Mac · Operator stops the monitors and writes the report

Each monitor is stopped by its process number. The block first runs a small one of its own on the server, `host 21`. Then it waits until the name is gone from public DNS.

```bash
# mac 21
bash "$M/go" host 21
cd "$M"
p=$(cat public.log.pid)
ps -o args= -p "$p" | grep -F 'monitor public.log'
kill "$p"
sleep 6
absent pgrep -fl 'bash .*monitor'
scp "$H:/root/ks045/"{edge.log,local.log,reloads,final.state,ledger} "$M/"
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
for i in {1..30}; do if none dig +short @1.1.1.1 A "$first"; then break; fi; sleep 5; done
none dig +short @1.1.1.1 A "$first"
echo "the name is gone from public DNS"
```

```bash
# host 21
sleep 6
watched
for name in edge local; do
  p=$(cat "$W/$name.log.pid")
  tr '\0' ' ' <"/proc/$p/cmdline" | grep -F "monitor $name.log"
  kill "$p"
done
sleep 6
absent pgrep -fa 'bash monitor'
reloads
```

A failure in `public.log` alone points at the network between the Mac and the server. Record every failure, also an accepted one.

The operator writes the result with UTC times, job counts, revisions, the commit from GitHub, the names and checksums of both recovery
sets, the monitor report and every decision of the owner. Recovery sets, the PHP images on the server and both `ks045` folders
stay until the owner decides about them.

## Closing early

Possible at any point after step 10 and up to step 17, with the owner's yes to closing and to retiring the test sites that exist. If step 10 itself stopped, read
[its own stop rule](#a-stop-in-step-10) first, because dispatch must run again before step 18.

1. If the dashboard is open, the owner signs out.
2. `bash ~/ks045-live/go look 'touch /root/ks045/early'`
3. Run steps 18 to 21 as written. Step 18 then records the jobs that did run, and retires the sites with whatever they have. It still stops if one of them failed.

The server then has inventory 33. **Before step 9** there is a way back to v0.4.4-rc.1, in the [stop rules](#way-back).
After an early close a later run needs a new baseline and new folder names. Never delete or reuse the evidence of this run.

## Stop rules

- At the first surprise start nothing new. Keep the monitors and all sites running. Record the time, the step and the last lines. The owner decides.
- Never use `--force`, purge or edit a database to get past a stop.
- **Before `go host N again`** find out how far the block came, with `go look`. Blocks 4 and 5 create things and may need a shorter
  block of their own, which the owner approves. Blocks 14 and 16 count visits, so after a stop in the middle the numbers can differ.
- **Block 8 can run again as it is,** as long as step 9 has not begun, for example after a failed download. `go upgrade` refuses until block 8 has passed.
- **The new name is missing or has a wrong address in step 8.** The owner corrects the record. The server can remember the old answer for up to half an hour, so the operator waits until
  `go look 'getent ahosts rehearsal-045.keelstead.dev'` shows the right address. Only then `go host 8 again`.
- **A stop at `sha256sum -c "$p/live.sha256"` in step 8 or on the way back.** A database or the Caddy file is no longer, byte for byte, the one of step 5. Nothing was installed, and all sites stay online. If Keelstead still runs, its dispatch stays
  paused. If the block had already stopped it, it stays stopped. Start nothing, and the owner decides.
- **Block 18 can run again as it is,** also after a failed last backup. If a complete backup of its first run exists, it goes on with that one. Otherwise it takes a new one.
- **The last backup is complete, but its check fails again and again.** With the owner's yes put its record aside, `go look 'mv /root/ks045/final /root/ks045/final.bad'`, and then `go host 18 again`, which takes a new backup.
  Nobody deletes the bad one.
- **A number differs and the owner accepts it.** Later numbers can then differ too. Finish with an [early close](#closing-early): step 18 then prints these numbers and does not compare them.
- **An unfinished write.** A check says *journal left*. Never delete that file. With the owner's yes, keep `keelstead-agent.service` and
  `keelstead-password.socket` stopped and follow [Recover an interrupted SQLite write](CLI.md#recover-an-interrupted-sqlite-write).
- **After step 9 never install v0.4.4.** It cannot open inventory 33. Prefer a repair of rc.1. Going back means an offline restore of
  `pre` and its `control.tar`, with a plan of its own. It loses every later job, record and change.
- **More than 24 hours** between steps 5 and 9, or any change of the inventory in between: the upgrade refuses the backup.
  A new one needs a new set, a new copy and the owner's decision.
- **The network rules differ in step 10.** The block prints the lines: `<` was there before, `>` is there now. Sites may be reachable from each other, so start no test site. Never restart `nftables.service` or Docker to
  repair it: Docker's restart interrupts all sites. If `/root/ks045/firewalls` shows an active tool and every line is its own, for example an address that `fail2ban` blocked in this minute, Keelstead is not the cause. With the
  owner's yes give `go look 'mv /root/ks045/rules.before /root/ks045/rules.first'` and then `go host 10 again`, which compares with the rules of now.
- **A check of files is refused.** The site is unchanged, or does not exist yet. Write down the text and the code. *GitHub accepts no more requests for now* names a time: wait for it. Do not add a token to get past it.
- **A yellow notice says that nobody could check the packages.** Packagist did not answer. It is not harmful for this test, but it is a result: write it down, and the owner decides whether to check again.
- **The name gets no certificate.** Check the record: right address, grey cloud, no AAAA record. Do not delete and create the site
  again and again, because Let's Encrypt limits the number of certificates.
- **An update that fails** leaves the old version online. Do not try other values to get past it. *A job is still running* means: wait a minute, then press the same button.
- **A code that is refused.** *This code was already used* means: wait for the next one. After five wrong codes the page waits 15 minutes.
  If the phone is lost, `keelstead operator two-factor --remove` on the server lets the owner in again.
- **A failed monitor check.** Tell the owner. If they accept it, the operator adds the accepted number, for example
  `go look 'echo accepted=1 >>/root/ks045/vars'`, and records it.
- **The tunnel is lost.** Jobs and checks on the server go on. Do not repeat a click. Stop the old tunnel by its process number, open it with the `ssh -f` line of step 11 and look
  in **Activity** first. An upload goes on with **Continue**. If the page offers **Retry same request**, use only that.

`control.tar` holds keys and stays on the server, readable only by root. Never open or copy it. It helps after a failed installation, not after the loss of the server.

### A stop in step 10

If the block says *Still 32*, nothing has changed: the owner may repeat step 9, or choose the [way back](#way-back). Everything below is for a stop after the upgrade.

The upgrade is one-way, so there is no way back to v0.4.4. **On** are all sites, as before, with rc.1 and inventory 33. No test site exists yet, and nobody deploys. **Off** are dispatch, which is paused, and management, unless
the block had already started them at its end. `go look 'keelstead agent status; keelstead doctor; cat /etc/keelstead/api.state'` shows it.

1. **The cause is gone:** with the owner's yes give `go host 10 again`. The block can run again as it is, wherever it stopped. It keeps the network rules from before its first run for the comparison.
   Starting dispatch and management a second time changes nothing. If management did not start in the first run, Keelstead switched it off again, and Caddy reloaded for both. The block prints how many reloads that were,
   and all later steps expect them on top.
2. **The cause stays:** the run ends here. With the owner's yes start dispatch, `go look 'keelstead agent resume'`, and [close early](#closing-early). Step 18 then has no site to retire. It turns management off, takes the last backup
   and proves that dispatch runs and all sites are as before. Without the network rules `keelstead doctor` keeps its warning about Composer, and nobody can check files that need packages. All else works as before.
3. **Dispatch cannot run:** do not close and try nothing else. All sites stay online with rc.1, inventory 33, dispatch paused and management off, and nobody deploys until a repair, which gets a plan of its own. The owner deletes the DNS
   record, because no site uses it. The operator stops the monitors with `go host 21` and by hand on the Mac, and writes down what happened.

### Way back

**Only before step 9, and only with the owner's yes,** for example when step 8 fails. It installs the programs of v0.4.4-rc.1 again and removes the two new units, also after an installation
that stopped in the middle. It stops if either database is not, byte for byte, the one of step 5. PHP images that step 8 has downloaded stay on the disk. v0.4.4 does not use them.

```bash
# host 30
swap old
quiet
keelstead agent resume
idle running
reloads 0
watched
```

The run is over then. The operator stops the monitors with `go host 21` and by hand on the Mac, the owner deletes the DNS record, and the operator writes down what happened.

## Lab check of this guide

On 28 December 2026 all 21 steps ran in order from this text, with **the ARM64 package of v0.4.5-rc.1**, built from `308d83f`, and **the published PHP images** with the digests of step 1. The run began on a fresh offline ARM64
guest like the server: v0.4.4-rc.1, inventory 32, queue 7, two-factor login on, MySQL, the network setting, 56 covered retired sites, one disabled test timer and Caddy 2.11.9.

The other runs used packages built for this check, with local builds of the PHP images and the dashboard files of v0.4.4-rc.1. The blocks were the same. Only the values of the release and the GitHub address of the project were different.

| Run on a fresh guest | Package | New jobs | Caddy reloads | Failed monitor checks | Time in the lab |
| --- | --- | ---: | ---: | ---: | --- |
| **All 21 steps** | **v0.4.5-rc.1** | 5 | 6 | 0 | 2 min 3 s |
| Step 10 stops twice after dispatch has started, step 18 stops twice on a damaged last backup, all run again, closed early after step 12 | from `ab6330e3` | 1 | 6 | 0 | 2 min 4 s |
| Step 8, 1 hour 14 minutes without any work, step 8 again, way back | from `ab6330e3` | 0 | 0 | 0 | 1 h 15 min |

In the second run two of the six reloads came from a start of management that failed. The third run used the text before the last corrections up to its first step 8, and this text from there on.

An earlier text with a package from `5219c96b` also passed three runs: steps 8, 10 and 18 stop once and run again, closed early after step 12; step 10 stops before the network rules, closed early from there; way back right
after step 8.

**Step 1 also ran once for real** on a Mac, unchanged, with the AMD64 packages and in a folder of its own. Without an account it found both PHP images on ghcr.io with exactly these digests, and the example on the public `main`.

**Corrected after the live run:** step 18 now looks only at a site's own line in the list of retired sites. The live run used the corrected line, no lab did.

**Changed for the lab:** ARM64 packages and checksums, revision 1 for the two hello sites, and 1 request at the start instead of 535. GitHub, Packagist, the registry, DNS and the certificate authority were stand-ins inside the guest.
So the check of the issuer also accepted the lab's own, and after step 8 the lab added its authority to the list of trusted ones in the unpacked files of both PHP images, because Composer runs in them. The container program replaced
SSH, and a small relay replaced the tunnel. The check for the public commit in step 3 was answered by the lab.

**Only the real server can prove:** the AMD64 package and images in use, the real GitHub and Packagist through the new network rules, public DNS, a certificate of Let's Encrypt, a real SSH tunnel, the
monitor over the internet, Firefox and the phone.

**The owner's clicks were API calls,** the same ones that the dashboard sends, with codes computed from the key. Every label was
read in the source of the new dashboard. No browser ran this guide.

**Stops that were tried:**

- `go upgrade` before step 8, and after a step 8 that found no address for the new name. Both times it said *Not yet* and changed nothing. With the record in place step 8 ran again and passed, and so did the upgrade.
- Another tool added a network rule during step 10. The block stopped and printed exactly these lines. With the rules of now as the new comparison it ran again and passed.
- Composer could not be installed in step 10. The way back refused and changed nothing. Dispatch was started again and the early close passed.
- The last backup failed. Step 18 ran again and took a new one. In another run the backup was complete but its check failed. Step 18 ran again and went on with the same backup.
- Management did not start in step 10, after dispatch had started. Keelstead switched it off again. The block ran again and stopped at the check of the port, now with management on. The third run passed with the same start of
  management and no further reload.
- One byte of the complete last backup was changed. Its check failed in step 18 and again in the second run. With its record put aside step 18 took a new backup and passed. The damaged one stayed.
- rc.1 stood on inventory 32 with dispatch paused for 1 hour 14 minutes. Both databases kept every byte and even their time, step 8 passed again and so did the way back. With a wrong checksum in `live.sha256` the way back stopped and
  Keelstead went on.
- After the way back both PHP images were still there, v0.4.4-rc.1 ran on inventory 32 and `keelstead doctor` was clean.

An earlier version of this guide also passed early closes after steps 10, 12 and 15, the way back after step 5 and after a *no* at the upgrade question. In it step 18 refused an early close while somebody was still signed in.

**Corrected on the way:** the ZIPs had no folder `data`, so the setup refused it as a kept folder. The old package lacks Composer, so the package check of v0.4.5 does not know it, and step 1 now
compares its checksum. The upgrade adds nine tables, not eight. The page says *Installed by Composer: 0* for the example, not *None*. The way back stopped Keelstead before it noticed that the inventory was already 33. Now it looks first.
