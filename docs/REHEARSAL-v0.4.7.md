# v0.4.7 VPS rehearsal

**This guide is for v0.4.7-rc.1.** Its commit and two checksums stand in [step 1](#1-mac--operator-sets-up-and-checks). [Passed on 29 December 2026](milestones/v0.4.7.md#vps-rehearsal-passed--29-december-2026). Read the [stop rules](#stop-rules) and the [lab check](#lab-check-of-this-guide) first.

The **operator** runs every terminal block, from a Mac over SSH. The **owner** gives one approval, clicks at the provider, at Cloudflare and in the dashboard, types every password, code and confirmation, and opens both recovery sets with the recovery key. Nobody
else uses the server during the run.

## The run in short

**One approval for the live run, in step 2.** It covers all steps. Say this when asking:

> After step 8 the server cannot simply go back to v0.4.6. Going back would mean an offline restore of the backup of step 4
> and loses all later work. The name `rehearsal-047.keelstead.dev` gets a real certificate, so it
> **stays visible in public certificate logs for good**, also after we delete it.
> For about 15 minutes the server listens on **port 2222** for file transfer, for one account that sees one test folder. For the last part the traffic of this one name goes through Cloudflare, which can then read it, with the throwaway password of the test site. No other name changes.

**Only what needs the real server:** the upgrade of this inventory, SFTP on Ubuntu's own AMD64 kernel and through the provider's network, the real Cloudflare, and a schedule that starts by itself.
**Left to the labs:** a way out of the folder, large and damaged files, stolen keys, IP and bot rules, cache commands, deleting old backups, a restart of the server, killed agents, restores, and going back to v0.4.6 after work was done.

| Test site | Files | What it shows |
| --- | --- | --- |
| `rehearsal-047.keelstead.dev`, public | A small ZIP that step 1 makes on the Mac: one PHP page and the writable folder `data`. The page shows the text files in `data` | Files, SFTP, basic authentication, Cloudflare only, logs, a schedule |

**One backup serves twice,** as the baseline and for the upgrade, which wants a full backup of exactly the inventory of now. Dispatch stays paused from step 4 to step 9.

**What comes from outside is tried before the one-way step:** step 5 checks that port 2222 is open on the way to the server, and step 7 looks up the new name.

### The order at Cloudflare

`keelstead.dev` uses Cloudflare's name servers, so one click turns the proxy of a name on. **The order matters:**

1. **DNS only** first (grey cloud). The server gets its certificate directly, and the site opens. (Steps 2 and 11)
2. The password goes on while the name is still grey, so the site is never open without it behind the proxy. (Step 15)
3. **Proxied** (orange cloud) for this one record. Cloudflare then connects to the server over HTTPS and finds the certificate that is there already. (Step 15)
4. Wait until the server itself sees Cloudflare's addresses for the name. (Step 16)
5. Only now **Cloudflare only**. Before that it would refuse every visitor. (Step 17)

**Nobody changes a setting of the whole zone.** Its encryption mode counts for every name of `keelstead.dev` that is orange. Step 2 only looks at it, and has a rule for this one name if the mode does not fit.

## Time table

The minutes of the copies come from earlier live runs. The others are estimates.

| Step | Who | What | Owner | Clock |
| --- | --- | --- | ---: | ---: |
| 1 | Operator | Set up, check the packages, make the ZIP | – | before |
| 2 | **Owner** | Approval, one DNS record, port 2222, one look at Cloudflare | 5 | 0–5 |
| 3–4 | Operator | Copy the files, record the server, backup, during step 2 | – | 1–6 |
| 5 | Operator | Try the port, slow copy to the Mac | – | 6–10 |
| 6 | **Owner** | Open the backup | 1 | 10–11 |
| 7 | Operator | Install the candidate | – | 11–13 |
| 8 | **Owner** | Type `yes` for the upgrade | 1 | 13–14 |
| 9–10 | Operator | Prove the upgrade, check the tunnel | – | 14–16 |
| 11 | **Owner** | Sign in, create the site, save the schedule | 6 | 16–22 |
| 12 | Operator | Check | – | 22–23 |
| 13 | **Owner** | Files, SFTP account, first login | 7 | 23–30 |
| 14 | Operator | Check | – | 30–31 |
| 15 | **Owner** | Password, orange cloud, remove the account | 6 | 31–37 |
| 16 | Operator | Several actions at once, Cloudflare, the scheduled backup | – | 37–40 |
| 17 | **Owner** | Cloudflare only, export the log, remove the schedule, sign out | 5 | 40–45 |
| 18–20 | Operator | Look from outside, retire, compare, last backup, slow copy | – | 45–53 |
| 21 | **Owner** | Delete the DNS record, close the port, open the last backup | 3 | 53–56 |
| 22 | Operator | Stop the monitors, write the report | – | 56–58 |
| | | **Together** | **34** | **58** |

The owner is called three times: for step 2, for steps 6 to 17, about 35 minutes, and for step 21.

**Limits of this run.** Only the test site may change. `hello.keelstead.dev`, `hello.keelstead.test`, `purge-ks037.keelstead.test` and all
retired sites are only compared. No reboot, load test, fault injection, `--force`, purge or cleanup, and no change to the settings of SSH, the network rules or Docker. The folder `/root/ks046` of the last run is only read. Outside the server the owner changes one DNS record and one firewall rule for port 2222, and takes both away again.
F-1 stays open for HTTP/1.1: a new connection can still be dropped at a Caddy reload, and this run reloads 6 times. The monitors use HTTP/2.

**What stays on the server:** v0.4.7-rc.1 on inventory 35, its three units, the system user `keelstead-files`, the settings and the host key of the SFTP service in `/etc/keelstead-sftp`, one unit pair of the removed schedule, which is off, the backups, and the retired test site. The SFTP service itself does not run, and port 2222 is closed.

**Secrets.** Nobody prints, copies or moves recovery keys, passwords or codes. The owner types them only into the dashboard or a password prompt. `/etc/keelstead/key-v1` never leaves the server and nobody opens it. Step 4 puts a second copy
of it into `control.tar`, which also stays on the server, readable only by root.
**Two secrets are made only for this run,** the password of the test site and the private key `rehearsal.key`. Neither goes into a chat. After steps 15 and 19 they open nothing any more.

## How the blocks run

Each block of this guide has a name in its first line, such as `# host 4`. The small program of step 1 cuts it out of a
fixed copy of this file, saves it and runs it with bash:

```text
bash ~/ks047-live/go host 4
```

- **Every block must end with `PASSED:` and its name.** Anything else is a stop. The line `STOP at:` names the check
  that failed. A block that passed does not run twice. The blocks compare all expected numbers themselves.
- A block on the server goes on when the connection breaks. Give the same command again: it shows the same run and does
  not repeat anything.
- After a stop and the owner's yes, `go host N again` runs a server block again. Every block here can run again as it is. A block on the Mac runs again with the same command.
- `go look 'COMMAND'` is for extra reads. It runs in a shell of its own and cannot disturb a block.
- Everything printed is kept in `~/ks047-live/run` and `/root/ks047/run`. That is the record of the run.
- The owner's commands are `go verify pre`, `go upgrade`, `go sftp on`, `go sftp off`, `go log` and `go verify final`, in a terminal window of their own.

## Before the clock

### 1. Mac · Operator sets up and checks

At the root of the reviewed checkout, with the AMD64 package of the candidate and that of the installed v0.4.6 in its `bin/`. The program asks for the SSH destination, which stays in a private file. It
creates `~/ks047-live` and stops if that exists. The Mac is on mains power with the lid open.

```text
mkdir -m 700 ~/ks047-live && awk '/^# go$/{on=1} /^```$/{on=0} on' docs/REHEARSAL-v0.4.7.md >~/ks047-live/go && bash ~/ks047-live/go start
```

It goes straight on to its first block and ends with `PASSED: mac 1`.

```bash
# go
# start | mac N | host N | look 'COMMAND' ............ operator
# verify SET | upgrade | sftp on|off | log ........... owner
set -euo pipefail
umask 077
export LC_ALL=C TZ=UTC
M=$HOME/ks047-live
case $M in *[!A-Za-z0-9/._-]*) echo "STOP: unexpected folder name $M"; exit 1 ;; esac
trap 'echo "STOPPED: $command $what"' ERR
command=${1:-} what=${2:-} mode=${3:-}
part() { awk -v b="# $1" '/^```bash$/{getline; on=($0==b)} /^```$/{on=0} on' "$M/guide.md"; }
remote() { ssh "root@$(cat "$M/host")" "$@"; }
finish() { if test "$1" = 0; then echo "PASSED: $command $what"; else echo "STOPPED: $command $what"; fi; exit "$1"; }
passed() { test "$(remote "cat /root/ks047/run/host-$1.exit" </dev/null)" = 0; }
# Runs on the server. A block goes on when the connection breaks. The same command then shows it again.
runner='umask 077; cd /root/ks047/run || exit 1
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
    test -f docs/REHEARSAL-v0.4.7.md
    mkdir "$M/run"
    pwd >"$M/repo"
    cp docs/REHEARSAL-v0.4.7.md "$M/guide.md"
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
    if ! passed 7; then echo 'Not yet. The server does not say that step 7 has passed. Nothing was changed. Tell the operator.'; exit 1; fi
    id=$(cat "$M/pre/id")
    grep -Eqx '[a-f0-9-]{36}' <<<"$id"
    test "${#id}" = 36
    grep -F "Verified manifest $id " "$M/pre/manifest"
    ssh -t "root@$(cat "$M/host")" "keelstead inventory upgrade --to=35 --backup=$id"
    finish 0 ;;
  sftp)
    # Logs in with the real client of this Mac. `on` must work, `off` must be refused.
    grep -Eqx 'on|off' <<<"$what"
    address=$(cat "$M/address")
    if test "$what" = on; then
      read -r -p 'Path of rehearsal.key on this Mac: ' key </dev/tty
      key=${key/#\~/$HOME}
      if ! grep -qx -- '-----BEGIN OPENSSH PRIVATE KEY-----' "$key"; then echo 'That is not the private key of the page.'; exit 1; fi
      chmod 600 "$key"
      printf '%s\n' "$key" >"$M/key.path"
      # The public keys of both services come over the connection that this Mac knows already.
      remote cat /etc/keelstead-sftp/host_key.pub </dev/null >"$M/door.pub"
      normal=$(remote cat /etc/ssh/ssh_host_ed25519_key.pub </dev/null | cut -d' ' -f1,2)
      port=$(ssh -G "root@$(cat "$M/host")" | awk '$1=="port"{print $2}')
      printf '[%s]:2222 %s\n%s %s\n[%s]:%s %s\n' "$address" "$(cut -d' ' -f1,2 "$M/door.pub")" "$address" "$normal" "$address" "$port" "$normal" >"$M/door"
      echo 'written on the Mac' >"$M/from-the-mac.txt"
      printf 'pwd\nls -l\nget note.txt %s\nput %s\nls -l\n' "$M/note.back" "$M/from-the-mac.txt" >"$M/sftp.batch"
    fi
    key=$(cat "$M/key.path")
    login=(-F /dev/null -i "$key" -o IdentitiesOnly=yes -o IdentityAgent=none -o BatchMode=yes -o StrictHostKeyChecking=yes
      -o UserKnownHostsFile="$M/door" -o ConnectTimeout=20)
    rc=0
    sftp "${login[@]}" -P 2222 -b "$M/sftp.batch" "rehearsal@$address" >"$M/sftp.$what" 2>&1 || rc=$?
    grep -v '^Connecting to ' "$M/sftp.$what" || true
    if test "$what" = on; then
      test "$rc" = 0
      grep -qx 'Remote working directory: /data/\{0,1\}' "$M/sftp.on"
      test "$(cat "$M/note.back")" = 'changed in the dashboard'
      if ssh "${login[@]}" -p "$port" "rehearsal@$address" true >"$M/normal" 2>&1 </dev/null; then echo 'STOP: the key also opens the normal SSH.'; finish 1; fi
      grep -o 'Permission denied.*' "$M/normal"
      echo 'The same key does not open the normal SSH.'
      echo "Fingerprint of this SFTP service: $(ssh-keygen -lf "$M/door.pub" | cut -d' ' -f2)"
    else
      if test "$rc" = 0; then echo 'STOP: the login still works. Tell the operator at once.'; finish 1; fi
      nc -v -z -G 5 "$address" 2222 >"$M/knock" 2>&1 || true
      grep -o 'refused' "$M/knock"
      echo 'The login was refused, and nothing listens on port 2222 any more.'
    fi
    finish 0 ;;
  log)
    read -r -p 'Path of the exported log on this Mac: ' file </dev/tty
    python3 - "${file/#\~/$HOME}" <<'PY'
import collections,re,sys
lines=open(sys.argv[1]).read().splitlines(); found=collections.Counter()
for line in lines:
    m=re.match(r"\d{4}-\d\d-\d\d \d\d:\d\d:\d\d\.\d{3} UTC Access (\d{3}) ",line)
    if not m: sys.exit("A line does not look like an access log.")
    found[m[1]]+=1
print(len(lines),"requests:",", ".join("%s answered with %s"%(n,code) for code,n in sorted(found.items())))
if not found["200"] or not found["401"]: sys.exit("A visit with and one without the password are expected.")
PY
    finish 0 ;;
  *) echo 'unknown command'; exit 1 ;;
esac
```

These helpers are put in front of every block on the Mac. **The four values of the candidate stand here and nowhere else:**

```bash
# lib mac
set -Eeuo pipefail
umask 077
export LC_ALL=C TZ=UTC PYTHONDONTWRITEBYTECODE=1
trap 'echo "STOP at: ${BASH_COMMAND%%$'"'\n'"'*}" >&2' ERR
rc=v0.4.7-rc.1
source=cb82df434204bfd1783ad954bd70003933e34a75
package=10f0a580ba738d8b51cefdcdd439a1db7efdfb8ff5c52882ca58cf72d0c47bf9
dash=273639d07ce15fd214bd8c19202c74264707d52250aa299bc9cd32aee2cf6410
M=$HOME/ks047-live
cd "$(cat "$M/repo")"
H=root@$(cat "$M/host")
site=rehearsal-047.keelstead.dev
# none COMMAND: it works and prints nothing. absent COMMAND: a search that finds nothing, and did not fail
none() { local out; out=$("$@") || { echo "Failed: $*"; return 1; }; if test -n "$out"; then echo "Expected nothing from $*: $out"; return 1; fi; }
absent() { local rc=0; "$@" || rc=$?; if test "$rc" != 1; then echo "Expected no match from $*"; return 1; fi; }
fetch() (
  local p="$M/$1" files=(id SHA256SUMS) id f
  if test "$1" = pre; then files+=(CONTROL.sha256); fi
  mkdir -p "$p"
  for f in "${files[@]}"; do scp "$H:/root/ks047/$1/$f" "$p/"; done
  id=$(cat "$p/id")
  grep -Eqx '[a-f0-9-]{36}' <<<"$id"
  test "${#id}" = 36
  for f in receipt.json archive.tar.age; do
    printf 'get -a %s %s\n' "/var/lib/keelstead/backups/$id/$f" "$p/$f"
  done | sftp -l 5600 -b - "$H"
  cd "$p"
  shasum -a 256 -c SHA256SUMS
)
# port: what port 2222 of the server says to this Mac. open, refused (the way is free, nothing listens) or silent (something blocks it)
port() {
  local out
  out=$(nc -v -z -G 5 "$(cat "$M/address")" 2222 2>&1 || true)
  case "$out" in
    *succeeded*) echo open ;;
    *refused*) echo refused ;;
    *'timed out'*) echo silent ;;
    *) echo unknown ;;
  esac
}
```

The block builds a small `keelstead` for this Mac, which later opens the backups. It checks both packages. The old one is the version that the server runs now, and step 4 compares its programs with the installed ones.
Then it makes the ZIP and the small text file for the owner, and looks at port 2222 from here. **It only knocks.** `refused` means that the way to the server is open already and nothing listens. `silent` means that something on the way blocks it, normally the provider's firewall.

```bash
# mac 1
if ! grep -Eqx '[a-f0-9]{40} [a-f0-9]{64} [a-f0-9]{64}' <<<"$source $package $dash"; then echo 'The values of the candidate are missing in this guide.'; exit 1; fi
git diff --exit-code "$source" HEAD -- ':!docs' ':!README.md' ':!scripts/acceptance' ':!scripts/dashboard-lab' ':!*_test.go'
none git status --porcelain
GOPROXY=off CGO_ENABLED=0 go build -trimpath -o "$M/keelstead-mac" ./cmd/keelstead
"$M/keelstead-mac" version
old=$(ssh -n "$H" keelstead version | cut -d' ' -f2)
grep -Eqx 'v0\.4\.6(-rc\.1)?' <<<"$old"
file="bin/$rc/keelstead-$rc-linux-amd64.tar.gz"
echo "$package  $file" | shasum -a 256 -c -
python3 scripts/package_release.py amd64 verify "$file" "$source" "$package"
test "$(tar xOzf "$file" dashboard.json | shasum -a 256 | cut -d' ' -f1)" = "$dash"
cp "$file" "$M/rc.tgz"
file="bin/$old/keelstead-$old-linux-amd64.tar.gz"
(cd "bin/$old"; shasum -a 256 -c "keelstead-$old-linux-amd64.tar.gz.sha256")
cp "$file" "$M/old.tgz"
for key in old rc; do echo "$key ${!key} $(shasum -a 256 "$M/$key.tgz" | cut -d' ' -f1)"; done | tee "$M/packages"
sed -n 's/.*{PHP: "8.5",.*Image: "\([^"]*\)".*/\1/p' internal/engine/images.go >"$M/image"
grep -Eqx 'ghcr\.io/[a-z0-9/_-]+@sha256:[a-f0-9]{64}' "$M/image"
mkdir -p "$M/site/public" "$M/site/data"
cat >"$M/site/public/index.php" <<'PHP'
<?php
// Shows the text files in the writable folder. It changes nothing.
header('Content-Type: application/json');
$files = [];
foreach (glob(__DIR__ . '/../data/*.txt') as $file) {
    $files[basename($file)] = trim(file_get_contents($file, false, null, 0, 200));
}
echo json_encode(['php' => PHP_MAJOR_VERSION . '.' . PHP_MINOR_VERSION, 'files' => (object) $files]), "\n";
PHP
echo 'Text files in this folder show on the page of the rehearsal.' >"$M/site/data/about.md"
if test ! -e "$M/site.zip"; then (cd "$M/site"; zip -qrX "$M/site.zip" public data); fi
unzip -l "$M/site.zip"
echo 'first line' >"$M/note.txt"
dig +short @1.1.1.1 A hello.keelstead.dev >"$M/address"
grep -Eqx '[0-9.]+' "$M/address"
port | tee "$M/port.before"
grep -Ex 'refused|silent' "$M/port.before"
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

If the block stops at the last `grep` and says `open`, something answers on port 2222 already. The run does not start before that is understood.

## Baseline · Record the server and take the backup

### 2. Owner · Approve, make one DNS record, open port 2222

1. Give the approval with the sentences of [the run in short](#the-run-in-short). The operator starts step 3 now.
2. Open the DNS page of `keelstead.dev` at Cloudflare. Look at the **A** record of `hello` and note its address.
3. Add an **A** record: name `rehearsal-047`, the same address, **DNS only** (grey cloud), TTL **1 min**.
4. Still at Cloudflare, open **SSL/TLS** → **Overview** and read the encryption mode. **Change nothing there.** If it says *Full* or *Full (strict)*, go on. If it says anything else, make a rule for this one name: **Rules** → **Configuration Rules** → new rule, *Hostname* equals `rehearsal-047.keelstead.dev`, **SSL** *Full (strict)*. Tell the operator which mode you saw and whether you made a rule.
5. **Only if step 1 said `silent`:** open the firewall page of the server at your provider and note its rules, for example with a screenshot. Then allow **TCP 2222** in, from everywhere. Change no other rule. If step 1 said `refused`, there is nothing to open.
6. Have ready: the path of the recovery key, the phone with the authenticator app, and the separate Firefox profile of the last rehearsal.

**At the end you see** the record in the list, grey, with the address of `hello`. **Tell the operator.** Nobody looks the name up before that,
because a *does not exist* can stay in a cache for half an hour. Step 7 is the first to look.

### 3. Mac · Operator copies the files, during step 2

The source commit must be on public `dev`, because the dashboard links to it. The block creates `/root/ks047`, with a mark of this run in it, and refuses a folder that another run left there. It also
starts the first of two monitors: `public.log` asks every five seconds from the Mac over the internet, `local.log` from the server itself.

```bash
# mac 3
git merge-base --is-ancestor "$source" "$(git ls-remote --exit-code https://github.com/keelstead/keelstead.git refs/heads/dev | cut -f1)"
from=$(date -u +%s) there=$(ssh -n "$H" date -u +%s) to=$(date -u +%s)
echo "clock of the server $there, of this Mac $from to $to"
test "$there" -ge $((from - 2))
test "$there" -le $((to + 2))
if test ! -e "$M/public.log"; then
  absent pgrep -fl 'bash .*monitor|ssh .*9443'
  absent lsof -nP -iTCP:9443 -sTCP:LISTEN
  if test ! -e "$M/mark"; then uuidgen >"$M/mark"; fi
  ssh "$H" 'umask 077; read -r mark; cd /root
    if test ! -e ks047; then mkdir -p "ks047.$mark/run" && echo "$mark" >"ks047.$mark/mark" && mv -T "ks047.$mark" ks047; fi
    if test "$(cat ks047/mark)" != "$mark"; then echo "/root/ks047 is from another run. Nothing was changed."; exit 1; fi' <"$M/mark"
fi
scp "$H":/var/lib/caddy/.local/share/caddy/pki/authorities/local/root.crt "$M/review.crt"
scp "$M"/{monitor,packages,image,old.tgz,rc.tgz} "$H:/root/ks047/"
cd "$M"
if test ! -e public.log; then
  nohup bash monitor public.log https://hello.keelstead.dev/ >/dev/null 2>&1 </dev/null &
  sleep 12
  nohup caffeinate -ims -w "$(cat public.log.pid)" >/dev/null 2>&1 </dev/null &
fi
cat public.log
test "$(grep -c ' 200/2$' public.log)" -ge 2
```

### 4. Host · Operator records the server and takes the backup

**The first half only reads.** The server must be as the [v0.4.6 rehearsal](REHEARSAL-v0.4.6.md) left it in `/root/ks046`, also after an early close: v0.4.6-rc.1 or v0.4.6, inventory 34, queue 7, two-factor login on, management off, dispatch
running. All sites and their settings must be the same. The numbers of jobs, audit entries and covered sites are written down here, and later steps count from them. **The v0.4.6 rehearsal ended with** 545 requests, 247 dashboard actions, 1,232 audit entries, 60 covered retired sites, and PHP 8.4 and 8.5 installed. If more jobs or backups came since, the block shows them and goes on. A warning of `keelstead doctor`
that is there now may stay. No new one may come.
It also writes down the normal SSH service: a checksum of each of its files and of each line in root's SSH file, and its process. Later steps compare them. It prints whether a program such as `ufw` guards the network, and changes none.

**The second half** pauses dispatch, takes and checks a full backup, stops Keelstead and keeps the programs, settings, keys and both databases of now. All
sites keep running. From here on nobody deploys, changes timers or sends jobs, except as listed in this guide.

```bash
# host 4
cd "$W"
if test ! -e recorded; then
  if test ! -e vars; then keep began "$(date -u '+%Y-%m-%d %H:%M:%S UTC')"; fi
  big=$(find "$D/backups" -name archive.tar.age -printf '%s\n' | sort -n | tail -n 1)
  free=$(df -B1 --output=avail "$D" | tail -n 1)
  echo "largest archive $((big / 1048576)) MiB, free $((free / 1048576)) MiB"
  test "$free" -gt "$((big * 6 + 6 * 1024 ** 3))"
  caddy version | grep '^v2\.11\.9 '
  units >units
  normal >normal
  for u in ufw fail2ban firewalld crowdsec; do echo "$u $(systemctl show -p ActiveState --value "$u")"; done
  if command -v ufw >/dev/null; then ufw status | sed -n 1p; fi
  no_door
  test ! -e /etc/keelstead-sftp
  cp "$prev/expected.timers" expected.timers
  closed
  quiet
  idle running
  test "$(timedatectl show -p NTPSynchronized --value)" = yes
  test "$(db queue 'select count(*) from second_factor')" = 1
  test "$(systemctl is-active keelstead-archive.socket)" = active
  keelstead doctor >doctor.first 2>&1 || test $? = 3
  cat doctor.first
  keelstead site list
  db keelstead 'select domain from sites' >sites
  absent grep '^rehearsal-047' sites
  witness running | tee initial.state
  cmp <(settled "$prev/final.state") <(settled initial.state)
  diff "$prev/final.state" initial.state || echo 'The lines above came after the v0.4.6 rehearsal. They count from here.'
  : >actions
  : >targets
  for key in old rc; do payload "$key"; done
  installed old
  survivors initial
  touch recorded
fi
if test ! -e local.log; then
  nohup bash monitor local.log --cacert "$CA" --resolve hello.keelstead.test:8443:127.0.0.1 \
    https://hello.keelstead.test:8443/ >/dev/null 2>&1 </dev/null &
  sleep 12
fi
watched
if test "$(systemctl is-active keelstead-agent.service)" = active; then
  keelstead agent pause
  idle paused
  capture pre
  none comm -23 <(sort "$prev/final/coverage.new") <(sort pre/coverage.new)
  idle paused
  systemctl stop "${ours[@]}"
fi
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

Dispatch stays paused and Keelstead stopped until step 7.

These helpers are put in front of every block on the server. They only define names, and read the few values saved in
`/root/ks047/vars`.

```bash
# lib host
set -Eeuo pipefail
umask 077
export LC_ALL=C TZ=UTC
trap 'echo "STOP at: ${BASH_COMMAND%%$'"'\n'"'*}" >&2' ERR
W=/root/ks047
prev=/root/ks046
D=/var/lib/keelstead
CA=/var/lib/caddy/.local/share/caddy/pki/authorities/local/root.crt
bins=(keelstead keelstead-agent keelstead-api)
ours=(keelstead-password.socket keelstead-agent.service keelstead-archive.socket)
new=(keelstead-files.socket keelstead-files@.service keelstead-sftp.service)
if test -e /etc/systemd/system/keelstead-files.socket; then ours+=(keelstead-files.socket); fi
site=rehearsal-047.keelstead.dev
schema=34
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
  timers | cmp "$W/expected.timers" -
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
# health: doctor says nothing that it did not say at the start, except about the age of the backup
health() {
  keelstead doctor >"$W/doctor.now" 2>&1 || test $? = 3
  absent grep -vxFf "$W/doctor.first" <(sed -E '/^OK |^WARN +backup attention required|^Recovery export recorded/d' "$W/doctor.now")
  echo 'doctor says nothing new'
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
layouts={34:"0f9eb1d4084fa079c7647d6a2c74fc894384fe640fa7bcdd36141bb77860a473",
         35:"73f8df85d322832570aa8f559264855265babd2fc83cd0742f8b3aeccca708af",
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
        if version==35: show(db,"backup_schedules cloudflare_networks purge_extras sftp_accounts trash visitor_names".split())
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
# settled FILE: the lines of a witness that only a change of a site, a database or the login changes
settled() { grep -vE '^(coverage|purge_audit|purge_coverage|audit|job|requests|api_actions|api_backups|acknowledgements) ' "$1"; }
# normal: the normal SSH service: a checksum of each file and of each line in root's SSH file, never the line itself, and its process
normal() {
  find /etc/ssh -type f -exec sha256sum {} + | sort -k 2
  if test -e /root/.ssh/authorized_keys; then awk 1 /root/.ssh/authorized_keys | while IFS= read -r l; do sha256sum <<<"$l"; done; fi
  systemctl show -p Id,ActiveState,MainPID,NRestarts,ActiveEnterTimestampMonotonic ssh.service ssh.socket
}
# no_door: the SFTP service does not run and nothing listens on port 2222
no_door() {
  test "$(systemctl show -p ActiveState --value keelstead-sftp.service)" = inactive
  none ss -H -ltn 'sport = :2222'
}
# payload KEY: check one package and unpack it. Its units must be the installed ones, except the three new ones and the new user of the candidate.
payload() (
  read -r key v sum < <(awk -v k="$1" '$1==k' "$W/packages")
  cd "$W"
  echo "$sum  $key.tgz" | sha256sum -c -
  mkdir -p "$key"
  tar xzf "$key.tgz" -C "$key"
  cd "$key"
  sha256sum --quiet --strict -c SHA256SUMS
  for b in *.socket *.service; do
    if test "$key" = rc && [[ " ${new[*]} " == *" $b "* ]]; then test ! -e "/etc/systemd/system/$b"; else cmp "$b" "/etc/systemd/system/$b"; fi
  done
  if test "$key" = rc; then
    test "$(comm -13 <(sort /etc/sysusers.d/keelstead-api.conf) <(sort keelstead-api.sysusers) | grep -c '^u keelstead-files ')" = 1
  else
    cmp keelstead-api.sysusers /etc/sysusers.d/keelstead-api.conf
  fi
  cmp keelstead-api.tmpfiles /etc/tmpfiles.d/keelstead-api.conf
  test "$(./keelstead version) $(./keelstead-agent version)" = "keelstead $v keelstead-agent $v"
  cmp composer.phar /usr/local/lib/keelstead/composer.phar || echo 'Composer is not installed.'
)
installed() {
  local b
  for b in "${bins[@]}"; do cmp "$W/$1/$b" "/usr/local/bin/$b"; "$b" version; done
}
# survivors LABEL: the three original sites as in the last run, every other container with its start time, and the Caddy file.
# The Caddy file is compared only while no test site exists and management is off, because both change it.
survivors() {
  local p="$W/$1" name rev mode port opts f
  keelstead site list | awk 'NR>1 && $1 !~ /^rehearsal-047/{print $1,$5,$6}' | sort >"$p.routes"
  cmp "$prev/final-state.routes" "$p.routes"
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
  normal | cmp "$W/normal" -
  if test "$1" != initial; then
    for f in routes ids containers; do cmp "$W/initial.$f" "$p.$f"; done
  fi
  echo "original sites as before: $1"
}
# watched: the monitor runs, is fresh and has no failure that the owner has not accepted
watched() {
  local n
  kill -0 "$(cat "$W/local.log.pid")"
  test "$(($(date +%s) - $(tail -n 1 "$W/local.log" | cut -d' ' -f1)))" -le 12
  n=$(awk '$2!="200/2"{n++} END{print n+0}' "$W/local.log")
  echo "local.log: $(wc -l <"$W/local.log") checks, $n failed"
  test "$n" -le "${accepted:-0}"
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
  for u in "${ours[@]}"; do
    test "$(systemctl show -p ActiveState --value "$u")" = inactive
  done
}
# swap KEY: stop Keelstead if it runs, and install the programs, the units and the system user of KEY. Nothing else may have changed since the set `pre`.
swap() (
  p="$W/pre"
  if test "$(db keelstead 'pragma user_version')" != 34; then echo 'Not possible after step 8. Nothing was changed.'; exit 1; fi
  if test "$(systemctl show -p ActiveState --value keelstead-agent.service)" = active; then
    idle paused
    sha256sum -c "$p/live.sha256"
  fi
  systemctl stop "${ours[@]}"
  offline
  sha256sum -c "$p/live.sha256"
  (cd "$p"; sha256sum --strict -c CONTROL.sha256)
  cd "$W/$1"
  sha256sum --quiet --strict -c SHA256SUMS
  for b in "${bins[@]}"; do install -o root -g root -m 0755 "$b" "/usr/local/bin/$b"; done
  installed "$1"
  if test "$1" = rc; then
    install -o root -g root -m 0644 keelstead-api.sysusers /etc/sysusers.d/keelstead-api.conf
    systemd-sysusers /etc/sysusers.d/keelstead-api.conf
    install -o root -g root -m 0644 "${new[@]}" /etc/systemd/system/
    systemctl daemon-reload
    systemctl enable --now keelstead-files.socket
  else
    if test -e /etc/systemd/system/keelstead-files.socket; then systemctl disable --now keelstead-files.socket; fi
    for b in "${new[@]}"; do rm -f "/etc/systemd/system/$b"; done
    install -o root -g root -m 0644 keelstead-api.sysusers /etc/sysusers.d/keelstead-api.conf
    systemctl daemon-reload
  fi
  systemctl start keelstead-password.socket keelstead-agent.service keelstead-archive.socket
  for n in {1..30}; do if timeout 3 keelstead agent status >/dev/null 2>&1; then break; fi; sleep 1; done
  idle paused
  closed
  for b in *.socket *.service; do cmp "$b" "/etc/systemd/system/$b"; done
  witness paused | cmp "$p/before" -
  survivors "with-$1"
  health
)
# reloads [N]: how often Caddy reloaded since step 4, and that it is exactly N. $extra are those of a failed start of management or a failed setup.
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
# mine: the test site if it exists, with its ID
mine() { db keelstead 'select domain,id from sites where domain=?' "$site" | tee "$W/targets"; }
# timer: the timer of the schedule of the test site
timer() { echo "keelstead-backup-$(cut -d' ' -f2 "$W/targets").timer"; }
# box: the test site runs in one container of exactly the PHP image of the candidate
box() {
  docker ps --no-trunc --filter "label=dev.keelstead.site=$(cut -d' ' -f2 "$W/targets")" --format '{{.ID}}' |
    xargs docker inspect --format '{{.Config.Image}} {{.HostConfig.ReadonlyRootfs}}' | tee "$W/box"
  test "$(cat "$W/box")" = "$(cat "$W/image") true"
}
# site_is REVISION FILES: this revision is online, in its container, and the page shows exactly these files
site_is() {
  test "$(keelstead site status "$site" | awk '/^Revision: /{print $2}')" = "$1"
  box
  test "$(curl -sS --max-time 20 --noproxy '*' --resolve "$site:443:127.0.0.1" -o "$W/page" -w '%{http_code}' "https://$site/")" = 200
  cat "$W/page"
  python3 -c 'import json,sys
if json.load(open(sys.argv[1])) != {"php":"8.5","files":json.loads(sys.argv[2])}: raise SystemExit("expected "+sys.argv[2])' "$W/page" "$2"
}
# clean: no container, network or work file of a check is left
clean() {
  none docker ps -aq --filter label=dev.keelstead.packages
  none docker network ls -q --filter label=dev.keelstead.packages
  test ! -e /srv/keelstead/packages/work.img
}
```

### 5. Mac · Operator tries the port and copies the set

**Port 2222 must now answer `refused`.** That is right: the way is open, and nothing listens yet. Then the copy starts. It is slowed down on purpose, so that it does not disturb the public monitor. Allow four minutes. After an
interruption run the block again: it goes on at the last byte.

```bash
# mac 5
for i in {1..12}; do
  if test "$(port)" = refused; then break; fi
  sleep 5
done
test "$(port)" = refused
echo 'Port 2222: the way to the server is open, and nothing listens.'
fetch pre
```

### 6. Owner · Open the backup

**From here to step 17 stay at the computer,** about 35 minutes. The checks of the operator in between take one to three minutes each.

`bash ~/ks047-live/go verify pre`

Type the path of the recovery key. The archive is only read, never unpacked to disk. A warning of `age` about future quantum computers
is normal. **At the end you see** *Verified manifest* with the ID of the backup and `PASSED: verify pre`.

**Nothing is installed before this has passed.**

## Upgrade · Install the candidate and move the inventory to 35

### 7. Host · Operator installs v0.4.7-rc.1

`swap` replaces the three programs, adds the system user `keelstead-files` and the three new units, starts Keelstead with dispatch still paused, and compares both databases, every site, every container, the normal SSH service and the
Caddy file, byte for byte. The SFTP service must not run. Then the block runs the upgrade without a terminal. It has to accept the backup, refuse to go on without a person and change nothing.

Last, the new name must have exactly the address of `hello`, and the PHP image must be there. It normally is, from the last rehearsal.

```bash
# host 7
swap rc
id keelstead-files
test "$(systemctl is-active keelstead-files.socket)" = active
no_door
tables >"$W/tables.before"
id=$(cat "$W/pre/id")
out=$(setsid --wait keelstead inventory upgrade --to=35 --backup="$id" 2>&1 </dev/null) || true
printf '%s\n' "$out"
grep -Fx 'inventory upgrade requires an interactive terminal' <<<"$out"
address=$(getent ahosts hello.keelstead.dev | awk '{print $1}' | sort -u)
ip -4 -o address | grep -F " $address/"
test "$(getent ahosts "$site" | awk '{print $1}' | sort -u)" = "$address"
keelstead php install 8.5
docker image inspect "$(cat "$W/image")" --format '{{index .RepoDigests 0}}'
grep '/keelstead\.db$' "$W/pre/live.sha256" | sha256sum -c -
idle paused
reloads 0
watched
echo "The backup for the upgrade: $id"
```

**The owner may start step 8 only after `PASSED: host 7`.** `go upgrade` asks the server for that itself.

### 8. Owner · The one-way upgrade

`bash ~/ks047-live/go upgrade`

If it says *Not yet*, step 7 has not passed: nothing was changed, tell the operator. Otherwise it shows the backup that you opened in step 6, then *Verified full backup* with the same ID and *Upgrade inventory from schema 34 to
35?* Compare the ID, then type `yes`. Any other answer changes nothing. **At the end you see** *Inventory upgraded from schema 34
to 35.* and `PASSED: upgrade`.

If the connection breaks here, do not repeat it. Step 9 finds out what happened.

### 9. Host · Operator proves the upgrade

Six new tables, all empty. Of the tables that were there only `purge_audit` changed, with one more line for the upgrade itself. `keelstead doctor` has one new line, *File helper*. **No Caddy reload since step 4,** and every
original site, container and server process as before. Then dispatch and management go on, with one Caddy reload.

```bash
# host 9
if pgrep -x keelstead; then echo 'The upgrade is still running. Wait, then run this block again.'; exit 1; fi
if test -e "$D/keelstead.db-journal"; then echo 'Unfinished write. See the stop rules.'; exit 1; fi
if test "$(db keelstead 'pragma user_version')" = 34; then echo 'Still 34, nothing changed. The owner may repeat step 8.'; exit 1; fi
if test "$schema" = 34; then keep schema 35; fi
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
if set(new)!={"backup_schedules","cloudflare_networks","purge_extras","sftp_accounts","trash","visitor_names"}: raise SystemExit("new tables")
if any(new.values()): raise SystemExit("rows in new tables")
if changed!={"purge_audit"} or b["purge_audit"][0]!=a["purge_audit"][0]+1: raise SystemExit("changed rows")
PY
survivors after-upgrade
health
grep -Ex 'OK +File helper' "$W/doctor.now"
quiet
no_door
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

### 10. Mac · Operator opens the tunnel and checks its certificate

**This comes before the owner types a password.** The dashboard uses a certificate of the server's own Caddy, which no browser knows. The block
proves three things: the certificate file came over SSH with the fingerprint that the server printed, the only listener on port 9443 of the Mac is this SSH tunnel, and
the page behind it holds a certificate of exactly this authority.

```bash
# mac 10
scp "$H:/root/ks047/enable" "$M/"
printed=$(sed -n 's/^Caddy root SHA-256 //p' "$M/enable")
found=$(openssl x509 -in "$M/review.crt" -outform DER | shasum -a 256 | cut -d' ' -f1)
echo "printed by the server $printed"
echo "in review.crt         $found"
grep -Eqx '[a-f0-9]{64}' <<<"$printed"
test "$printed" = "$found"
if ! lsof -t -nP -iTCP:9443 -sTCP:LISTEN >/dev/null; then
  ssh -f -N -o ExitOnForwardFailure=yes -o ServerAliveInterval=30 -L 127.0.0.1:9443:127.0.0.1:9443 "$H" >/dev/null 2>&1
fi
tunnel=$(lsof -t -nP -iTCP:9443 -sTCP:LISTEN)
test "$(wc -w <<<"$tunnel")" -eq 1
ps -o args= -p "$tunnel" | grep -F '127.0.0.1:9443:127.0.0.1:9443'
origin=$(grep -oE 'https://ks-[a-z0-9-]+\.localhost:9443' "$M/enable" | head -n 1)
test "$(curl -sS --noproxy '*' --max-time 10 --cacert "$M/review.crt" --resolve "${origin#https://}:127.0.0.1" -o /dev/null -w '%{http_code}' "$origin/")" = 200
public=$(dig +short @1.1.1.1 A "$site")
test -n "$public"
test "$public" = "$(dig +short @1.1.1.1 A hello.keelstead.dev)"
none dig +short @1.1.1.1 AAAA "$site"
echo "The certificate of the tunnel is right. The owner may sign in: $origin"
soon=$(($(date -u +%s) + 900))
echo "Minute of the schedule in step 11: $((soon / 60 % 60))"
```

The operator sends the owner the last two lines. The minute lies about 15 minutes ahead, so that the backup of step 16 has already run when it is needed.

## The test site

### 11. Owner · Sign in, create the site, save a schedule

1. **Only after `PASSED: mac 10`.** In the separate Firefox profile open **Settings** → **Privacy & Security** → **Certificates** → **View Certificates** →
   **Authorities** → **Import**. Choose `~/ks047-live/review.crt` and tick only websites. If it is there from the last run, Firefox says so. Never trust it in macOS.
2. Open the address of step 10. **If Firefox warns about the certificate, stop and tell the operator.** Type nothing.
3. Sign in with your **Password** and an **Authentication code** from the phone. Leave **Email address** empty.
4. **Add site** → **PHP** → **Upload files**. **Choose ZIP archive**: the file `site.zip` in the folder `ks047-live` of your home folder. Press **Check files** and wait for *Files checked*.
5. **Who can open this site?** *Everyone*, which is chosen already. **Domain** `rehearsal-047.keelstead.dev`.
6. Remove the tick at *Create a private PostgreSQL database*. **PHP version** stays *8.5*.
7. Open **Advanced settings** at the bottom. Press **Add folder**, type `data`, and leave *Kept*. **Public folder** must say `public`. If it does not, type it. Remove the tick at *Back up daily at 02:00 UTC*.
8. Press **Create site and put it online**. Wait for *Your site is online.* If it says *The site didn’t go online*, press nothing there and tell the operator. See [A setup that failed](#a-setup-that-failed).
9. **Sites** → `rehearsal-047.keelstead.dev` → tab **Backups** → **Schedules** → **New schedule**. **Frequency** *Hourly*. **Minute**: the number that the operator sent you. Leave **Retention** *Manual*, **Destination** *Local* and **Status** *Enabled*. Press **Save changes**.

**At the end you see** *Schedule saved.* and a next run a few minutes ahead. **Tell the operator** and wait for the answer.

### 12. Host · Operator checks the site and the schedule

The site must have a public certificate and answer from a container of exactly the PHP image of the candidate. The folder `data` has no text file yet. The timer of the schedule must be on.

```bash
# host 12
mine
note 'setup succeeded' 'site-schedule succeeded'
site_is 1 '{}'
keelstead site domain "$site" --list | tee "$W/names"
awk -v n="$site" '$1==n && $2=="main" && $4=="issued" && $NF~/^(letsencrypt|zerossl)$/{ok=1} END{exit !ok}' "$W/names"
systemctl is-enabled "$(timer)"
systemctl list-timers --no-pager "$(timer)"
systemctl cat "$(timer)" | grep -E '^OnCalendar=\*-\*-\* \*:[0-9]{2}:00 UTC$'
survivors with-site
health
reloads 2
watched
```

### 13. Owner · Change files, then open SFTP

1. Tab **Files & SSH**. In the list on the left press **data**. Press **Upload** and choose `note.txt` in the folder `ks047-live` of your home folder.
2. In the line of `note.txt` open its menu, the button with the dots → **Edit**. Replace the text by exactly `changed in the dashboard`. Press **Save file**.
3. Tick `note.txt` and press **Move to trash**. It leaves the list.
4. On the left press **Trash**. There are two entries `note.txt`: the file, and its old text with 11 bytes. Tick **the larger one** and press **Restore**.
5. Press **data** again. `note.txt` is back.
6. Now SFTP. Further down, **SSH & SFTP** → **Add account**. **Username** `rehearsal`. **Home** stays `/data`.
7. Press **Make a key in this browser**, then **Download**. It saves `rehearsal.key`. **Never paste it into a chat.** Tick **I saved the private key**.
8. **Public key label** `This Mac`. Type your **Operator password** and, if the page asks, a code. Press **Add account**. Wait for *rehearsal added.*
9. In your terminal window: `bash ~/ks047-live/go sftp on`. Type the path of `rehearsal.key`, or drag the file into the window. If macOS asks whether the terminal may read the folder Downloads, allow it. The program logs in as `rehearsal`, reads `note.txt`, writes `from-the-mac.txt`, and checks that the same key does not open the normal SSH.
10. Compare the fingerprint that it prints with **Fingerprint** on the page, under *Connection details*.

**At the end you see** `PASSED: sftp on` and the same fingerprint twice. **Tell the operator** and wait for the answer.

### 14. Host · Operator checks the files and the SSH service

Both files must be on the disk with the owner that the files of every site have, and the page must show both texts. The old text of `note.txt` is still in the trash. The normal SSH service must have the same files and the same process as before. Only port 2222 is new.

```bash
# host 14
mine
note 'sftp-add succeeded'
site_is 1 '{"note.txt":"changed in the dashboard","from-the-mac.txt":"written on the Mac"}'
folder=$(find "/srv/keelstead/sites/$(cut -d' ' -f2 "$W/targets")" -type d -path '*/kept/data')
stat -c '%u:%g %a %s %n' "$folder"/*.txt
test "$(stat -c %u:%g "$folder"/*.txt | sort -u)" = 65532:65532
db keelstead 'select * from trash' | tee "$W/trash"
test "$(wc -l <"$W/trash")" = 1
test "$(systemctl is-active keelstead-sftp.service)" = active
test "$(ss -H -ltn 'sport = :2222' | wc -l)" -ge 1
getent passwd rehearsal | grep ':/usr/sbin/nologin$'
survivors with-sftp
health
reloads 2
watched
```

### 15. Owner · Password on, orange cloud on, account off

1. Tab **Settings** → **Security** → *Traffic restrictions* → **Edit**. Tick **Basic authentication**. **Name** `visitor`. Press **Make one**, then **Copy**. Type your **Operator password** and press **Confirm changes**. Wait for *Traffic restrictions saved.*
2. Open `https://rehearsal-047.keelstead.dev` in a second tab. Firefox asks for a name and a password: `visitor`, and paste the copied one. The page shows `note.txt` and `from-the-mac.txt`. **Do not close Firefox until step 17,** because it remembers the password until then.
3. At Cloudflare, DNS page: the record `rehearsal-047` → **Edit** → switch the grey cloud to orange, **Proxied** → **Save**. Touch no other record.
4. Back in the dashboard, tab **Files & SSH** → **SSH & SFTP**: **Remove** beside `rehearsal` → **Remove**. Wait for *rehearsal removed.*
5. In your terminal window: `bash ~/ks047-live/go sftp off`. It tries the same login again. **This time it must fail,** and nothing may listen on the port any more.

**At the end you see** `PASSED: sftp off`. **Tell the operator** and wait, about three minutes.

### 16. Host · Operator lets several actions wait, then checks Cloudflare and the schedule

**First the corrected waiting fault.** In v0.4.6 two actions that waited for the host at the same time could, rarely, keep each other waiting until one gave up with *admission timed out*. The block starts eight actions at once, twenty times. Each saves a memory limit for the test site, which restarts nothing and makes no job, and the old value comes back at the end. All 160 must succeed, and it prints the longest wait.
**This does not prove that the fault is gone.** It was so rare that v0.4.6 passed the same test in the lab too. The step shows that nobody is left waiting on this server, and how long the longest wait is.

**Then Cloudflare.** The block waits until this server sees other addresses for the name than its own, and until the answer comes from Cloudflare and asks for the password. **Then the schedule:** its first backup must be there, complete and readable.

```bash
# host 16
mine
note 'protection-save succeeded'
no_door
test "$(db keelstead 'select count(*) from sftp_accounts')" = 0
absent grep '^rehearsal:' /etc/passwd
box
docker ps -q --no-trunc | sort >"$W/boxes"
: >"$W/waits"
for r in {1..20}; do
  for i in {1..8}; do
    (
      from=$(date +%s%N) x=0
      keelstead site memory "$site" $((500 + i)) >"$W/wait.$i" 2>&1 || x=$?
      if test "$x" != 0; then cat "$W/wait.$i"; fi
      echo "$x $((($(date +%s%N) - from) / 1000000))" >>"$W/waits"
    ) &
  done
  wait
done
keelstead site memory "$site" 512
echo "actions: $(wc -l <"$W/waits"), failed: $(awk '$1!=0{n++} END{print n+0}' "$W/waits"), longest: $(cut -d' ' -f2 "$W/waits" | sort -n | tail -n 1) ms"
test "$(grep -c '^0 ' "$W/waits")" = 160
docker ps -q --no-trunc | sort | cmp "$W/boxes" -
address=$(getent ahosts hello.keelstead.dev | awk '{print $1}' | sort -u)
for i in {1..60}; do
  getent ahosts "$site" | awk '{print $1}' | sort -u >"$W/edge" || true
  if test -s "$W/edge" && ! grep -qxF "$address" "$W/edge"; then break; fi
  sleep 5
done
test -s "$W/edge"
absent grep -xF "$address" "$W/edge"
code=$(curl -sS --max-time 20 --noproxy '*' -o /dev/null -D "$W/edge.headers" -w '%{http_code}' "https://$site/")
grep -i '^server: cloudflare' "$W/edge.headers"
absent grep -i '^cf-mitigated:' "$W/edge.headers"
test "$code" = 401
echo 'Through Cloudflare the site asks for the password.'
for i in {1..60}; do
  ran=$(keelstead backup history | awk -v s="$(cut -d' ' -f2 "$W/targets")" '$2=="scheduled" && $3==s && $4=="complete"{print $5}')
  if test -n "$ran"; then break; fi
  sleep 5
done
test -n "$ran"
for id in $ran; do keelstead backup verify "$id"; done
survivors with-cloudflare
health
reloads 3
watched
```

### 17. Owner · Cloudflare only, the log, the end of the schedule

1. In the dashboard reload the page. Tab **Settings** → **Security** → *Traffic restrictions* → **Edit**. Under **Cloudflare only** it must say *rehearsal-047.keelstead.dev · Goes through Cloudflare*. **If it says *Does not*, tick nothing and tell the operator.** Otherwise tick **Cloudflare only** and press **Confirm changes**. Wait for *Traffic restrictions saved.*
2. Reload `https://rehearsal-047.keelstead.dev` in the second tab. The page still opens. If it says 403, Firefox still uses its old connection straight to the server. Close this tab, wait a minute and open the address again.
3. Tab **Logs**. Choose the source **Access** and leave the day on *Today*. **Export logs** → **Format** *Text* → **Export**. It says *Logs exported.*
4. In your terminal window: `bash ~/ks047-live/go log`. Type the path of the saved file, or drag it into the window. It counts the lines and prints no address.
5. Tab **Backups** → **Schedules** → **Remove** → your **Operator password** → **Remove**. It says *Schedule removed.*
6. The round button with a letter at the top right → **Sign out**.
7. **Say yes to retiring** `rehearsal-047.keelstead.dev`. Its files, history and backups stay on the server.

**Leave the DNS record and the port alone until step 21.** You are free for about eight minutes.

## Close

### 18. Mac · Operator looks at the site from outside

Through Cloudflare the site asks for the password. Straight to the server, with the same name and past Cloudflare, it refuses with 403.

```bash
# mac 18
address=$(cat "$M/address")
edge=$(dig +short @1.1.1.1 A "$site" | head -n 1)
grep -Eqx '[0-9.]+' <<<"$edge"
test "$edge" != "$address"
code=$(curl -sS --max-time 20 --noproxy '*' --resolve "$site:443:$edge" -o /dev/null -D "$M/edge.headers" -w '%{http_code}' "https://$site/")
grep -i '^server: cloudflare' "$M/edge.headers"
absent grep -i '^cf-mitigated:' "$M/edge.headers"
test "$code" = 401
test "$(curl -sS --max-time 20 --noproxy '*' --resolve "$site:443:$address" -o /dev/null -w '%{http_code}' "https://$site/")" = 403
echo 'Through Cloudflare 401, straight to the server 403.'
```

### 19. Host · Operator retires the site, compares everything and takes the last backup

The schedule and the SFTP account must be gone, and port 2222 closed. Then the block retires the site. Every earlier job must be as at the start, and only the jobs of this run may be new.

```bash
# host 19
cd "$W"
if test -e early; then
  fresh >jobs.new
  mapfile -t rows < <(awk '{print $2, ($2=="setup" ? $3 : "succeeded")}' jobs.new)
  if test "${#rows[@]}" -gt 0; then note "${rows[@]}"; fi
fi
# From here to `retired` a second run goes on where the first one stopped. `mine` finds only a site that is still online.
if test ! -e retired.before; then
  mine
  if test ! -e early; then
    note 'protection-save succeeded' 'site-unschedule succeeded'
    test "$(db keelstead 'select count(*) from backup_schedules')" = 0
    test "$(systemctl show -p UnitFileState --value "$(timer)")" = disabled
    no_door
    box
    test "$(curl -sS --max-time 20 --noproxy '*' --resolve "$site:443:127.0.0.1" -o /dev/null -w '%{http_code}' "https://$site/")" = 403
  elif test -s targets && test -e "/etc/systemd/system/$(timer)"; then
    if test "$(systemctl show -p UnitFileState --value "$(timer)")" = enabled; then keelstead backup unschedule "$(cut -d' ' -f2 targets)"; fi
  fi
  test "$(db queue 'select count(*) from sessions')" = 0
  keelstead site retired | awk 'NR>1{print $1,$2}' >retired.new
  mv retired.new retired.before
fi
if test ! -e retired; then
  while read -r name id; do
    if keelstead site retired | grep "^$id "; then continue; fi
    keelstead site delete "$name" </dev/null >delete.plan
    keelstead site delete "$name" "$(grep -oE -- '--confirm=[^ ]+' delete.plan | head -n 1)" </dev/null
    rm delete.plan
  done <targets
  keelstead site retired | awk 'NR>1{print $1,$2}' | sort | cmp - <({ cat retired.before; awk '{print $2,$1}' targets; } | sort)
  touch retired
fi
# A schedule that was removed leaves its unit files, and they are off.
{ cat "$prev/expected.timers"; while read -r name id; do if test -e "/etc/systemd/system/keelstead-backup-$id.timer"; then echo "keelstead-backup-$id.timer disabled"; fi; done <targets; } | sort >expected.timers
# After an early close the agent needs up to a minute to end the SFTP service.
for i in {1..40}; do if test "$(systemctl show -p ActiveState --value keelstead-sftp.service)" = inactive; then break; fi; sleep 3; done
no_door
if test -e /run/keelstead-sftp; then none ls -A /run/keelstead-sftp; fi
if test -e failed; then cat failed >>targets; mv failed failed.counted; fi
while read -r name id; do none docker ps -aq --filter "label=dev.keelstead.site=$id"; done <targets
clean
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
absent grep -vE ' succeeded$|^ *[0-9]+ setup failed$' ledger
capture final running
{ cat pre/coverage.new; cut -d' ' -f2 targets; } | sort | cmp - <(sort final/coverage.new)
idle running
witness running >final.state
grep -E '^(requests|api_actions|audit |operator|keelstead |queue )' final.state
jobs=$(wc -l <actions) sites=$(wc -l <targets) covered=$(wc -l <final/coverage.new)
first=$(grep -c '^job ' initial.state) requests=$(grep -c '^job ' final.state)
echo "test sites retired: $sites, retired sites covered: $covered, new jobs: $jobs, requests: $requests, at the start: $first"
test "$requests" = $((first + jobs))
keelstead audit export >final.audit
health
if test -e early; then
  reloads
elif test -e failed.counted; then
  test "$((jobs - sites))" = 5
  reloads 6
else
  test "$sites $jobs" = '1 6'
  reloads 6
fi
watched
```

It ends with 1 test site retired, 6 new jobs, inventory 35, queue 7 and 6 Caddy reloads. After an [early close](#closing-early) it compares only what must hold for any
number of jobs, and prints the rest. After a [failed setup](#a-setup-that-failed) there is one more job and one more retired site, and the reloads of that setup are counted too.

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
absent lsof -nP -iTCP:9443 -sTCP:LISTEN
fetch final
```

### 21. Owner · Delete the DNS record, close the port, open the last backup

1. At Cloudflare delete the **A** record `rehearsal-047`, and the Configuration Rule if you made one in step 2. Leave `hello` alone.
2. **If you opened port 2222 in step 2,** take that one rule away at the provider. All other rules must be as you noted them.
3. `bash ~/ks047-live/go verify final`
4. Delete `rehearsal.key` and the exported log from Downloads. The key opens nothing any more. The log has your address in it.

**At the end you see** *Verified manifest* and `PASSED: verify final`. That was your last task.

### 22. Mac · Operator stops the monitors and writes the report

Each monitor is stopped by its process number. The block first runs a small one of its own on the server, `host 22`. Then it waits until the name is gone from public DNS and port 2222 answers as in step 1. A failed check that the owner has to decide about shows at the very end, after all of that.

```bash
# mac 22
test -s "$M/final/manifest" # from `go verify final` of step 21
bash "$M/go" host 22
cd "$M"
p=$(cat public.log.pid)
if ps -o args= -p "$p" | grep -F 'monitor public.log'; then
  kill "$p"
  sleep 6
fi
absent pgrep -fl 'bash .*monitor'
scp "$H:/root/ks047/"{local.log,reloads,final.state,ledger} "$M/"
shasum -a 256 public.log local.log
report=0
python3 - <<'PY' || report=$?
import datetime,os,sys
utc=lambda t:datetime.datetime.fromtimestamp(t,datetime.timezone.utc).strftime("%H:%M:%S")
reloads=[datetime.datetime.fromisoformat(x.split()[0]).timestamp() for x in open("reloads")]
print(len(reloads),"Caddy reloads",*map(utc,reloads))
stop=[]
for name in "public.log","local.log":
    data=[(int(t),code) for t,code in map(str.split,open(name))]
    gap=max(b[0]-a[0] for a,b in zip(data,data[1:]))
    bad=[(t,code) for t,code in data if code!="200/2"]
    print(name,utc(data[0][0]),utc(data[-1][0]),len(data),"checks",len(bad),"failed, longest gap",gap,"s")
    for t,code in bad: print("  ",utc(t),code,"at a reload, F-1" if any(t-2<=r<=t+6 for r in reloads) else "no reload near it")
    if bad or gap>10 or data[0][0]>os.path.getmtime("pre/manifest") or data[-1][0]<os.path.getmtime("final/manifest")-10: stop.append(name)
print("The owner decides about: "+" ".join(stop) if stop else "no failed check")
sys.exit(3 if stop else 0)
PY
for i in {1..30}; do if none dig +short @1.1.1.1 A "$site" >/dev/null; then break; fi; sleep 5; done
none dig +short @1.1.1.1 A "$site"
echo "the name is gone from public DNS"
for i in {1..12}; do if test "$(port)" = "$(cat port.before)"; then break; fi; sleep 5; done
test "$(port)" = "$(cat port.before)"
echo "port 2222 answers as in step 1: $(cat port.before)"
if test "$report" = 3 && test -e accepted; then
  echo 'The owner has accepted what the report above says.'
  report=0
fi
test "$report" = 0
```

```bash
# host 22
if test ! -e "$W/local.stopped"; then
  sleep 6
  watched
  p=$(cat "$W/local.log.pid")
  tr '\0' ' ' <"/proc/$p/cmdline" | grep -F 'monitor local.log'
  kill "$p"
  touch "$W/local.stopped"
  sleep 6
fi
absent pgrep -fa 'bash monitor'
reloads
```

A failure in `public.log` alone points at the network between the Mac and the server. Record every failure, also an accepted one.
**If the block stops at once at `final/manifest`,** the owner has not finished step 21. Nothing has changed, and the monitors go on.
**If the block stops at `test "$report" = 0`,** the owner decides about the monitor that it names. After a yes: `touch ~/ks047-live/accepted`, and then `go mac 22` again. It can run again at any point, also when the monitors are gone already.
**If it stops inside `host 22`,** the failed check is in `local.log`. After the owner's yes the operator adds the accepted number as the [stop rules](#stop-rules) say, gives `go host 22 again` and then `go mac 22` again.

The operator writes the result with UTC times, job counts, the longest wait of step 16, whether the provider had a firewall, the encryption mode at Cloudflare, the names and checksums of both recovery
sets, the monitor report and every decision of the owner. The address of the server does not go into the report. Recovery sets and both `ks047` folders stay until the owner decides about them.

## A setup that failed

Only if point 8 of step 11 failed. A site that never went online has no other use, so it is retired and created again. The owner reads the reason in **Activity**, tells the operator and says yes to retiring this one site. Then the operator runs:

```bash
# host 31
if test ! -e "$W/failing"; then
  mine
  test -s "$W/targets"
  note 'setup failed'
  cp "$W/targets" "$W/failing"
fi
read -r name id <"$W/failing"
if ! keelstead site retired | grep "^$id "; then
  keelstead site delete "$name" </dev/null >"$W/delete.plan"
  keelstead site delete "$name" "$(grep -oE -- '--confirm=[^ ]+' "$W/delete.plan" | head -n 1)" </dev/null
  rm "$W/delete.plan"
fi
keelstead site retired | grep "^$id "
none docker ps -aq --filter "label=dev.keelstead.site=$id"
clean
cat "$W/failing" >>"$W/failed"
rm "$W/failing"
health
# The failed setup and its end reloaded Caddy as well. Later steps count them.
reloads
keep extra "$(($(wc -l <"$W/reloads") - 1))"
echo 'The owner may create the site again.'
```

The owner repeats step 11 from point 4. If the minute of the schedule is less than five minutes ahead by then, the operator names a new one. **What changes in the numbers:** one failed job, one covered retired site and a few Caddy reloads more. The later steps expect exactly that. This works once. If the setup fails again, [close early](#closing-early).

## Closing early

Possible at any point after step 9 and up to step 18, with the owner's yes to closing and to retiring the test site if it exists.

1. **If the dashboard is open,** the owner first removes the SFTP account and the schedule there, if they exist, and signs out. If the dashboard does not work, step 19 does both, and the operator ends the owner's session with `go look 'keelstead operator revoke'`.
2. `bash ~/ks047-live/go look 'touch /root/ks047/early'`
3. Run steps 19 to 22 as written, without step 18. Step 19 then records the jobs that did run, turns the schedule off and retires the site with whatever it has. That also ends the SFTP account, and the block waits until port 2222 is closed. It still stops if a job other than the setup failed.

The server then has inventory 35. **Before step 8** there is a way back to v0.4.6, in the [stop rules](#way-back).
After an early close a later run needs a new baseline and new folder names. Never delete or reuse the evidence of this run.

## Stop rules

- At the first surprise start nothing new. Keep the monitors and all sites running. Record the time, the step and the last lines. The owner decides.
- Never use `--force`, purge or edit a database or a file of SSH to get past a stop.
- **Before `go host N again`** find out how far the block came, with `go look`.
- **Step 3 says that `/root/ks047` is from another run.** Nobody deletes it. The owner decides.
- **The server is not as the last run left it, in step 4.** The block prints the difference: `<` was there after the v0.4.6 rehearsal, `>` is there now. If a site, a database or the login changed, it stops and has changed nothing. The owner decides.
- **Step 4 stops after `keelstead agent pause`.** All sites stay online, but no deployment and no scheduled backup starts while dispatch is paused, or Keelstead stopped. If the cause is clear and small, `go host 4 again` goes on from there. Otherwise do not leave it like that. With the owner's yes give
  `go look 'systemctl start "${ours[@]}"; sleep 5; keelstead agent resume; idle running && echo running'`. It must end with `running`. If not, start nothing more, and the owner decides. After it, the run can still go on with `go host 4 again`, or it ends as the [way back](#way-back) does, from *The run is over then*.
- **Step 5 finds the port `silent`.** The owner looks at the rule of the provider again. Then `go mac 5` again. If it stays `silent`, a firewall on the server may block it: step 4 has printed whether `ufw` runs. **Nobody changes that firewall in this run without a yes of the owner to exactly that change.** Without the port the run ends here, as the rule before this one says.
- **The new name is missing or has a wrong address in step 7.** The owner corrects the record. The server can remember the old answer for up to half an hour, so the operator waits until
  `go look 'getent ahosts rehearsal-047.keelstead.dev'` shows the right address. Only then `go host 7 again`.
- **A stop at `sha256sum -c "$p/live.sha256"` in step 7 or on the way back.** A database or the Caddy file is no longer, byte for byte, the one of step 4. Nothing was installed, and all sites stay online. Start nothing, and the owner decides.
- **The last backup is complete, but its check fails again and again.** With the owner's yes put its record aside, `go look 'mv /root/ks047/final /root/ks047/final.bad'`, and then `go host 19 again`, which takes a new backup.
  Nobody deletes the bad one.
- **A number differs and the owner accepts it.** Finish with an [early close](#closing-early): step 19 then prints these numbers and does not compare them.
- **An unfinished write.** A check says *journal left*. Never delete that file. With the owner's yes, keep `keelstead-agent.service` and
  `keelstead-password.socket` stopped and follow [Recover an interrupted SQLite write](CLI.md#recover-an-interrupted-sqlite-write).
- **After step 8 never install v0.4.6.** It cannot open inventory 35. Prefer a repair of the candidate. Going back means an offline restore of
  `pre` and its `control.tar`, with a plan of its own. It loses every later job, record and change.
- **More than 24 hours** between steps 4 and 8, or any change of the inventory in between: the upgrade refuses the backup.
  A new one needs a new set, a new copy and the owner's decision.
- **Step 9 says *Still 34*:** nothing has changed. The owner may repeat step 8, or choose the [way back](#way-back).
- **Step 9 stops after the upgrade.** All sites stay online, dispatch is paused and management is off, unless the block had started them at its end. Once the cause is gone, `go host 9 again`. If it stays, the owner says yes to `go look 'keelstead agent resume'`, and then [close early](#closing-early).
- **The name gets no certificate.** Check the record: right address, **grey** cloud, no AAAA record. Do not delete and create the site
  again and again, because Let's Encrypt limits the number of certificates.
- **The setup of the site failed.** Follow [A setup that failed](#a-setup-that-failed).
- **The normal SSH service changed.** A check stops at `cmp "$W/normal" -`. Keep the open SSH connection and tell the owner. It may be an update of Ubuntu, but it must be understood first. Once it is, and with the owner's yes, `go look 'normal >"$W/normal"'` makes the new state the one that later steps compare with. Record it.
- **`go sftp on` fails.** *Permission denied (publickey)* means the wrong file, or an account that is off. *Operation timed out* means that the port is closed at the provider again. After *Host key verification failed* do not go on, because something else answered. The program can run again at any time.
- **`go sftp off` says that the login still works.** That is a serious fault. The owner closes port 2222 at the provider at once, or, if there is no firewall there, the operator gives `go look 'systemctl stop keelstead-sftp.service'` with the owner's yes. Then close early.
- **Through Cloudflare the page shows an error.** *525* or *526* points at the encryption mode, and *too many redirects* at the mode *Flexible*. The owner makes the rule of step 2, point 4. If that does not help, the owner sets the record back to **DNS only**, and the run closes early. **Never change the mode of the whole zone.**
- **`cf-mitigated` stops step 16 or 18.** Cloudflare itself holds back programs like `curl`, for example with *Bot Fight Mode*. Nothing is wrong with the server. Do not turn that off. The owner does step 17 as written and says whether the site opens in Firefox. Then close early.
- **Step 16 finds no scheduled backup.** Look at the next run: `go look 'systemctl list-timers --all "keelstead-backup-*"'`. If the minute was missed, the next one comes an hour later. The owner decides between waiting and an early close.
- **An action of step 16 fails with *admission timed out*.** The fault is still there. Record all lines of `/root/ks047/waits`. The site stays online. The owner decides whether the candidate goes on. Then close early.
- **The page says that it could not read something, or a button stays grey.** Reload the page once. It is safe at any point except while the private key is shown.
- **The private key was not saved.** Before **Add account** nothing has happened yet: begin again at point 6 of step 13. After it, close early.
- **A code that is refused.** *This code was already used* means: wait for the next one. After five wrong codes the page waits 15 minutes.
  If the phone is lost, `keelstead operator two-factor --remove` on the server lets the owner in again.
- **A failed monitor check.** Tell the owner. If they accept it, the operator adds the accepted number, for example
  `go look 'echo accepted=1 >>/root/ks047/vars'`, and records it.
- **The tunnel is lost.** Jobs and checks on the server go on. Do not repeat a click. Stop the old tunnel by its process number, open it with the `ssh -f` line of step 10 and look
  in **Activity** first. If the page offers **Retry same request**, use only that.

`control.tar` holds keys and stays on the server, readable only by root. Never open or copy it. It helps after a failed installation, not after the loss of the server.

### Way back

**Only before step 8, and only with the owner's yes,** for example when step 7 fails. It installs the programs of the old version again and takes the three new units away, also after an installation
that stopped in the middle. The system user `keelstead-files` stays and has no work. It stops if either database is not, byte for byte, the one of step 4.

```bash
# host 30
swap old
quiet
no_door
keelstead agent resume
idle running
reloads 0
watched
```

The run is over then. The operator stops the monitors with `go host 22` and by hand on the Mac, the owner deletes the DNS record and takes the rule for port 2222 away, and the operator writes down what happened.

## Lab check of this guide

On 29 December 2026 all 22 steps ran in order from this text, with **a throwaway ARM64 package** named v0.4.7-rc.0, built from commit `f2397825`. Only the version name was changed in it. The later commits up to `3e0ecd31` change the dashboard's *Try in staging*, tests and documents, and no server code. The server was a virtual machine with Ubuntu 24.04, its own kernel 6.8 and its own disk. Before that it went through the complete [v0.4.6 guide](REHEARSAL-v0.4.6.md) with the released ARM64 package of
**v0.4.6**. So this guide started from what the other one really leaves: inventory 34, queue 7, `/root/ks046`, 60 covered retired sites, management off. Every row began on a fresh copy of that machine, except the fourth, which went on after the third.

| Run | New jobs | Caddy reloads | Failed monitor checks | Time in the lab |
| --- | ---: | ---: | ---: | --- |
| **All 22 steps, without a stop.** Port 2222 closed at first, as behind a provider's firewall. The schedule at the minute that step 10 printed | 6 | 6 | 0 of 361 | 16 minutes |
| Closed early right after step 9, without a site. Step 22 first given too soon, before the owner had finished step 21: it stopped and changed nothing | 0 | 2 | 0 of 20 | 1 minute |
| Step 4 stops after the pause, the command of the stop rule starts dispatch again, and the block is repeated. Step 5 finds the port closed. *Not yet* before step 7. Step 7 stops at a wrong address of the new name and is repeated. A *no* in step 8. Step 9 says *Still 34*. Way back to v0.4.6 | 0 | 0 | – | 3 minutes |
| On the same machine after that way back: step 3 refuses the old folder, and the first setup of the site fails | – | – | – | stopped, see below |
| The first setup fails, and the site is created again. Closed early with the SFTP account, the password and the session still there. One failed check, written by the lab, accepted | 5 | 7 | 1, played | 5 minutes |
| All steps with stops: a wrong file as the key, `go sftp on` twice, `go sftp off` while the account still exists, step 16 before the orange cloud, step 22 while the name is still in DNS | 6 | 6 | 0 of 165 | 10 minutes |

The first two rows ran last. The first one has the blocks as they are now, except the first line of the block in step 22, which the second row tried. The other rows ran before a few small corrections, which are listed below. All used the same package.

In the fourth row step 12 stopped because the failed setup had reloaded Caddy too. The guide was corrected, and the fifth row shows it. In the last row step 22 ended with a false report about the monitors, because the lab gave it before the owner had finished step 21. The second row shows the correction.

**The owner's clicks were made by a real browser,** Chromium, which found the buttons and fields of Keelstead by the words of this guide, made the key, and saved the key and the log as files. **The SFTP client was that of the Mac,** with the program `go sftp`. The SFTP service, its user, its folder mount and the normal SSH service were the real ones of Ubuntu.

**A fault of the product was found this way and is fixed** in `79e1f26e`: an account could log in but not enter its own folder. The check of `/data` in `go sftp on` would show it again.

**Played by the lab:** the operator's SSH, which used an entrance of its own. DNS, the certificate authority and the registry, inside the machine, so the check of the issuer also accepted the lab's own. The provider's firewall, a rule that dropped port 2222. **Cloudflare,** a small proxy with one of its addresses. It checked the certificate of the server as *Full (strict)* does and named the visitor as Cloudflare does.
The connection of the SFTP client went through the lab's entrance and not through a network.
**Changed for the lab:** the ARM64 packages and their checksums, the port of the tunnel on the Mac, the name of the monitor file, and in all rows but the first a schedule two minutes ahead. AppArmor was off in the machine.

**What step 16 can show:** its 160 actions passed in every run, and the longest wait was 228 ms. v0.4.6 passed the same test on the same machine, with 2,400 actions and a longest wait of 658 ms. So the lab did not see the old fault, and this step alone would not find it. The correction itself is covered by the test `TestAdmissionPausesDiffer`.

**Only the real run can prove:** the AMD64 package and SFTP on Ubuntu's AMD64 kernel with AppArmor on, the provider's firewall and the way through it, all pages, labels and settings of Cloudflare, how fast its addresses arrive, whether it holds back `curl`, public DNS, a certificate of Let's Encrypt, the monitor over the internet, Firefox, how it asks for the password and keeps it, the phone, and the times in the table of steps.

**The upgrade guide was tried on its own,** with the blocks of [UPGRADE-v0.4.7.md](UPGRADE-v0.4.7.md): install on inventory 34, work there, return to v0.4.6, install again and upgrade to 35. The install, the return and the upgrade restarted no container, no database, no Docker, no Caddy and no SSH service. Every table kept its checksum, except the one new line of the upgrade in `purge_audit`. `keelstead doctor` said the same before and after, and *File helper* came with 35.
A site made from a ZIP on 34 kept working after the return. v0.4.6 refused inventory 35 and a backup of it with the words of the guide. The pages on 34 were looked at with an earlier package, built from `efe5123e`: the search and export of logs worked, and SFTP, basic authentication, IP and bot rules, Cloudflare only and the cache policy showed the command to run.
**Two lines of its table are not exact.** The page **Files** already shows the files of a site on 34, and only changing them needs 35. A daily backup schedule that keeps everything can still be saved on 34, although the page shows the command. The forms for GitHub tokens and private images opened with their warning without two-factor login. No token was saved, because that asks GitHub.
**Not tried:** the sentences about restores on 35, and those about what a schedule and the trash delete later.

**Corrected on the way:** the folder `data` has to be in the ZIP, because Keelstead refuses a writable folder that the files do not have. A failed setup reloads Caddy as well, and the later steps now count that. `go log` only reads the status of a line, because anybody on the internet can send odd requests. After an early close without the dashboard the operator has to end the session of the owner.
