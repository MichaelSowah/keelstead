# v0.4.6 VPS rehearsal

**This guide is for v0.4.6-rc.1.** Its commit and two checksums stand in [step 1](#1-mac--operator-sets-up-and-checks). [Passed on 29 December 2026](milestones/v0.4.6.md#vps-rehearsal-passed--29-december-2026). Read the [stop rules](#stop-rules) and the [lab check](#lab-check-of-this-guide) first.

The **operator** runs every terminal block, from a Mac over SSH. The **owner** gives two approvals, makes and deletes one DNS record, types
every password, code and confirmation, clicks in the dashboard and at GitHub, and opens both recovery sets with the recovery key. Nobody
else uses the server during the run.

## The run in short

**One approval for the live run, in step 3.** It covers steps 4 to 22. Say this when asking:

> After step 9 the server cannot simply go back to v0.4.5. Going back would mean an offline restore of the backup of step 5
> and loses all later work. The name `rehearsal-046.keelstead.dev` gets a real certificate, so it
> **stays visible in public certificate logs for good**, also after we delete it. A public repository of yours gets a key that can deploy this one test site, until we remove the key in step 19.

**One small approval before the clock, in step 2.** It creates the public test repository. See there.

**Only what needs the real server:** the upgrade of this inventory, a real workflow at GitHub that reaches the server's SSH service, and the dashboard in a real browser with a real key.
**Left to the labs:** stolen keys, damaged and oversized archives, lost connections, commands and databases in CI, staging, killed agents, restores, and going back to v0.4.5 after work was done.

| Test site | Files | What it shows |
| --- | --- | --- |
| `rehearsal-046.keelstead.dev`, public | The owner's repository `ks046-rehearsal`: one PHP page that names its commit and three PHP settings, `composer.json` with one test, no packages | PHP settings, a rollback, CI |

**One backup serves twice,** as the baseline and for the upgrade, which wants a full backup of exactly the inventory of now. Dispatch stays paused from step 5 to step 10.

**What comes from outside is tried before the one-way step:** step 2 checks that GitHub reaches the SSH port, and step 8 looks up the new name.

## Time table

The minutes of the copies come from earlier live runs. The others are estimates.

| Step | Who | What | Owner | Clock |
| --- | --- | --- | ---: | ---: |
| 1 | Operator | Set up, check packages | – | before |
| 2 | **Owner**, operator | Yes to the repository. Create it, let GitHub try the SSH port | 1 | before |
| 3 | **Owner** | Approval, one DNS record | 3 | 0–3 |
| 4–5 | Operator | Copy the files, record the server, backup | – | 1–6 |
| 6 | Operator | Slow copy to the Mac | – | 6–10 |
| 7 | **Owner** | Open the backup | 1 | 10–11 |
| 8 | Operator | Install the candidate | – | 11–13 |
| 9 | **Owner** | Type `yes` for the upgrade | 1 | 13–14 |
| 10–11 | Operator | Prove the upgrade, check the tunnel | – | 14–16 |
| 12 | **Owner** | Sign in, create the site, change PHP settings | 7 | 16–23 |
| 13 | Operator | Check | – | 23–24 |
| 14 | **Owner** | Roll back, make the key, install it, values into GitHub | 9 | 24–33 |
| 15 | Operator | Check the rollback, during step 14 | – | – |
| 16 | **Owner** | Add the workflow file, wait for GitHub | 5 | 33–38 |
| 17 | Operator | Check | – | 38–39 |
| 18 | **Owner** | Stop the key, run the workflow again, sign out | 4 | 39–43 |
| 19–20 | Operator | Remove the key, retire, compare, last backup, slow copy | – | 43–50 |
| 21 | **Owner** | Delete the DNS record, open the last backup | 2 | 50–52 |
| 22 | Operator | Stop the monitors, write the report | – | 52–54 |
| | | **Together** | **33** | **54** |

The owner is called three times: for steps 2 and 3, for steps 7 to 18, about 33 minutes, and for step 21.

**Limits of this run.** Only the test site may change. `hello.keelstead.dev`, `hello.keelstead.test`, `purge-ks037.keelstead.test` and all
retired sites are only compared. No reboot, load test, fault injection, `--force`, purge or cleanup, and no change to the settings of SSH, the firewall, the network rules or Docker. Keelstead itself adds one line to root's SSH file in step 14 and takes it out in step 19.
**One exception:** if the owner has to correct **Server address** or **SSH port** in step 14, Keelstead saves both for the whole server. They stay after the run, and the page proposes them for every other site. The report says so.
F-1 stays open for HTTP/1.1: a new connection can still be dropped at a Caddy reload, and this run reloads 4 times. The monitors use HTTP/2.

**Secrets.** Nobody prints, copies or moves recovery keys, passwords or codes. The owner types them only into the dashboard or a password prompt. `/etc/keelstead/key-v1` never leaves the server and nobody opens it. Step 5 puts a second copy
of it into `control.tar`, which also stays on the server, readable only by root.

**The private key of CI** is made in the owner's browser. The owner copies it from the page and pastes it into GitHub, nowhere else. **Never paste it into a chat or a terminal.** No block, log or file of this guide has it, reads it or prints it. The [way from the Mac](#from-the-mac-instead) is the one exception, and it says what
happens there. After step 19 the key opens nothing any more.
The key is in the clipboard of this Mac for a moment. So **every clipboard history is off for the run,** that of Spotlight and of any other program, and also **Handoff**, which gives the clipboard to other devices. Step 3 says where.

## How the blocks run

Each block of this guide has a name in its first line, such as `# host 5`. The small program of step 1 cuts it out of a
fixed copy of this file, saves it and runs it with bash:

```text
bash ~/ks046-live/go host 5
```

- **Every block must end with `PASSED:` and its name.** Anything else is a stop. The line `STOP at:` names the check
  that failed. A block that passed does not run twice. The blocks compare all expected numbers themselves.
- A block on the server goes on when the connection breaks. Give the same command again: it shows the same run and does
  not repeat anything.
- After a stop and the owner's yes, `go host N again` runs a server block again. Every block here can run again as it is. A block on the Mac runs again with the same command.
- `go look 'COMMAND'` is for extra reads. It runs in a shell of its own and cannot disturb a block.
- Everything printed is kept in `~/ks046-live/run` and `/root/ks046/run`. That is the record of the run.
- The owner's commands are `go verify pre`, `go upgrade`, `go install` and `go verify final`, in a terminal window of their own.

## Before the clock

### 1. Mac · Operator sets up and checks

At the root of the reviewed checkout, with the AMD64 package of the candidate and that of the installed v0.4.5 in its `bin/`. The program asks for the SSH destination, which stays in a private file. It
creates `~/ks046-live` and stops if that exists. The Mac is on mains power with the lid open.

```text
mkdir -m 700 ~/ks046-live && awk '/^# go$/{on=1} /^```$/{on=0} on' docs/REHEARSAL-v0.4.6.md >~/ks046-live/go && bash ~/ks046-live/go start
```

It goes straight on to its first block and ends with `PASSED: mac 1`.

```bash
# go
# start | mac N | host N | look 'COMMAND' ............ operator
# verify SET | upgrade | install | key ............... owner
set -euo pipefail
umask 077
export LC_ALL=C TZ=UTC
M=$HOME/ks046-live
case $M in *[!A-Za-z0-9/._-]*) echo "STOP: unexpected folder name $M"; exit 1 ;; esac
trap 'echo "STOPPED: $command $what"' ERR
command=${1:-} what=${2:-} mode=${3:-}
part() { awk -v b="# $1" '/^```bash$/{getline; on=($0==b)} /^```$/{on=0} on' "$M/guide.md"; }
remote() { ssh "root@$(cat "$M/host")" "$@"; }
finish() { if test "$1" = 0; then echo "PASSED: $command $what"; else echo "STOPPED: $command $what"; fi; exit "$1"; }
passed() { test "$(remote "cat /root/ks046/run/host-$1.exit" </dev/null)" = 0; }
# Runs on the server. A block goes on when the connection breaks. The same command then shows it again.
runner='umask 077; cd /root/ks046/run || exit 1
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
    test -f docs/REHEARSAL-v0.4.6.md
    mkdir "$M/run"
    pwd >"$M/repo"
    cp docs/REHEARSAL-v0.4.6.md "$M/guide.md"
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
    if ! passed 8; then echo 'Not yet. The server does not say that step 8 has passed. Nothing was changed. Tell the operator.'; exit 1; fi
    id=$(cat "$M/pre/id")
    grep -Eqx '[a-f0-9-]{36}' <<<"$id"
    test "${#id}" = 36
    grep -F "Verified manifest $id " "$M/pre/manifest"
    ssh -t "root@$(cat "$M/host")" "keelstead inventory upgrade --to=34 --backup=$id"
    finish 0 ;;
  install)
    # Nothing typed here is shown, and only the one command of the page goes on.
    printf 'Paste the command of the page, then press Return. It stays invisible: '
    IFS= read -rs line </dev/tty
    while IFS= read -rs -t 1 rest </dev/tty; do line=several; done
    echo
    if ! grep -Eqx "keelstead ci install rehearsal-046\.keelstead\.dev --key='ssh-ed25519 [A-Za-z0-9+/]{68}'" <<<"$line"; then
      echo 'That is not the one command of the page. Nothing was sent. Copy it again.'
      exit 1
    fi
    remote "$line" </dev/null
    finish 0 ;;
  key)
    # Only for the way from the Mac. The key goes from the clipboard into the memory of its own ssh-agent.
    test "$(cat "$M/way")" = mac
    # Whatever happens from here on, the clipboard is empty at the end.
    trap 'pbcopy </dev/null' EXIT
    export SSH_AUTH_SOCK="$M/agent"
    # 0: the agent of an earlier try has a key. 1: it has none. 2: no agent answers.
    rc=0
    ssh-add -l >/dev/null 2>&1 || rc=$?
    if test "$rc" = 2; then
      rm -f "$M/agent"
      ssh-agent -s -a "$M/agent" -t 7200 | sed -n 's/^SSH_AGENT_PID=\([0-9]*\);.*/\1/p' >"$M/agent.pid"
    fi
    ssh-add -q -D 2>/dev/null
    rc=0
    { pbpaste; echo; } | ssh-add -q - 2>/dev/null || rc=$?
    pbcopy </dev/null
    echo 'The clipboard is empty now.'
    if test "$rc" != 0; then
      echo 'That was not the private key of the page. Press Copy under the private key again, then give this command again.'
      finish 1
    fi
    ssh-add -l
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
rc=v0.4.6-rc.1
source=e88b3d92848e63b344983cdb6279e3c2b8b77138
package=672276a1c7e11d5690daf9727ed300a85e4df7d706c435c72f2f44d579f6d410
dash=6e88509da6e080d46b20ec063250401cf5882b983a7f7d4a6dfe7157a6ecd89f
M=$HOME/ks046-live
cd "$(cat "$M/repo")"
H=root@$(cat "$M/host")
site=rehearsal-046.keelstead.dev
name=ks046-rehearsal
flow=keelstead-$site.yml
if test -e "$M/repository"; then repository=$(cat "$M/repository"); fi
# none COMMAND: it works and prints nothing. absent COMMAND: a search that finds nothing, and did not fail
none() { local out; out=$("$@") || { echo "Failed: $*"; return 1; }; if test -n "$out"; then echo "Expected nothing from $*: $out"; return 1; fi; }
absent() { local rc=0; "$@" || rc=$?; if test "$rc" != 1; then echo "Expected no match from $*"; return 1; fi; }
fetch() (
  local p="$M/$1" files=(id SHA256SUMS) id f
  if test "$1" = pre; then files+=(CONTROL.sha256); fi
  mkdir -p "$p"
  for f in "${files[@]}"; do scp "$H:/root/ks046/$1/$f" "$p/"; done
  id=$(cat "$p/id")
  grep -Eqx '[a-f0-9-]{36}' <<<"$id"
  test "${#id}" = 36
  for f in receipt.json archive.tar.age; do
    printf 'get -a %s %s\n' "/var/lib/keelstead/backups/$id/$f" "$p/$f"
  done | sftp -l 5600 -b - "$H"
  cd "$p"
  shasum -a 256 -c SHA256SUMS
)
# run_of FILE: number, state and result of the newest run of a workflow, once it has ended
run_of() {
  local i found
  for i in {1..120}; do
    found=$(gh run list -R "$repository" --workflow "$1" --limit 1 --json databaseId,status,conclusion --jq '.[]|"\(.databaseId) \(.status) \(.conclusion)"' 2>/dev/null) || found=
    if [[ "$found" == *" completed "* ]]; then echo "$found"; return 0; fi
    sleep 5
  done
  echo "No run of $1 has ended yet. Look at the Actions page of $repository." >&2
  return 1
}
# ask REQUEST: what a workflow does, from this Mac. Only for the way from the Mac. The key is in the memory of its own ssh-agent.
ask() {
  SSH_AUTH_SOCK="$M/agent" ssh -F /dev/null -T -p "$(cut -d' ' -f2 "$M/address")" -o BatchMode=yes -o IdentityFile=none -o StrictHostKeyChecking=yes \
    -o UserKnownHostsFile="$M/hosts" -o ConnectTimeout=20 -o ServerAliveInterval=30 "root@$(cut -d' ' -f1 "$M/address")" "$1"
}
```

The block builds a small `keelstead` for this Mac, which later opens the backups. It checks both packages. The old one is the version that the server runs now, and step 5 compares its programs with the installed ones.
Then it looks whether `gh`, the program of GitHub, is signed in and may write workflow files.

```bash
# mac 1
if ! grep -Eqx '[a-f0-9]{40} [a-f0-9]{64} [a-f0-9]{64}' <<<"$source $package $dash"; then echo 'The values of the candidate are missing in this guide.'; exit 1; fi
git diff --exit-code "$source" HEAD -- ':!docs' ':!README.md' ':!scripts/acceptance' ':!scripts/dashboard-lab' ':!*_test.go'
none git status --porcelain
GOPROXY=off CGO_ENABLED=0 go build -trimpath -o "$M/keelstead-mac" ./cmd/keelstead
"$M/keelstead-mac" version
old=$(ssh -n "$H" keelstead version | cut -d' ' -f2)
grep -Eqx 'v0\.4\.5(-rc\.1)?' <<<"$old"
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
gh auth status 2>&1 | grep -i 'scopes' >"$M/scopes"
grep -F "'repo'" "$M/scopes"
grep -F "'workflow'" "$M/scopes"
echo "$(gh api user --jq .login)/$name" | tee "$M/repository"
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

If the line with `'workflow'` stops the block, the owner gives `gh auth refresh -h github.com -s workflow` once and confirms it in the browser.

### 2. Owner and Mac · Create the test repository and let GitHub try the SSH port

**The owner says yes to exactly this:**

> The operator creates **one public repository `ks046-rehearsal`** in your account and pushes one commit. It has the small PHP page and a workflow that only asks the server for its public SSH key. **The address of the server and its
> SSH port are then readable in the public log of these runs.** The address is public already, in the DNS record of `hello.keelstead.dev`. Later the operator pushes nothing more. You add one file yourself in step 16.
> **The log of the deployment in step 16 also shows what the server answers:** the steps, and the site's name, revision, state, job number, PHP image, commit and checksum. The sent files can be downloaded from that run as `release.zip` for one day. They are the page and the two files of Composer, all public in the repository already.

The name must never be `keelstead`. An account with a repository of that name would break the redirects of the old one.

The block first asks the SSH service of the server for its settings and judges them as Keelstead does later, before it takes a key: may root log in with one Ed25519 key, from any address of the internet, and does no other setting get in the way? **It only reads,** and a refusal shows here, long before the one-way step. Then it creates the repository. The workflow in it runs at once: a computer of GitHub opens the SSH port and must get exactly the public key
of this server. It does not log in.

```bash
# mac 2
grep -Eqx "[A-Za-z0-9-]+/$name" <<<"$repository"
port=$(ssh -G "$H" | awk '$1=="port"{print $2}')
address=$(dig +short @1.1.1.1 A hello.keelstead.dev)
grep -Eqx '[0-9.]+ [0-9]+' <<<"$address $port"
echo "$address $port" >"$M/address"
key=$(ssh -n "$H" cat /etc/ssh/ssh_host_ed25519_key.pub | cut -d' ' -f1,2)
grep -Eqx 'ssh-ed25519 [A-Za-z0-9+/]{68}' <<<"$key"
if test "$port" = 22; then echo "$address $key"; else echo "[$address]:$port $key"; fi >"$M/hosts"
# What Keelstead asks, with an address that stands for any on the internet, and the port that the service has itself
ssh -n "$H" 'echo "rootgroups $(id -Gn root)" && port=$(/usr/sbin/sshd -T | sed -n "s/^port //p" | head -n 1) &&
  /usr/sbin/sshd -T -C "user=root,host=192.0.2.1,addr=192.0.2.1,laddr=192.0.2.2,lport=$port"' >"$M/sshd"
python3 - "$M/sshd" "$port" <<'PY'
import re,sys
v,bad={},[]
for line in open(sys.argv[1]):
    name,_,value=line.strip().partition(" "); v.setdefault(name,[]).append(value)
first=lambda n:v.get(n,[""])[0]
words=lambda n:" ".join(v.get(n,[])).split()
def match(patterns,name): return any(re.fullmatch("".join({"*":".*","?":"."}.get(c,re.escape(c)) for c in p),name) for p in patterns)
# An entry for one address says nothing about GitHub
def root(n): return match([w.partition("@")[0] for w in words(n) if not w.partition("@")[2].strip("*")],"root")
def member(n): return any(match(words(n),g) for g in words("rootgroups"))
def need(ok,*names):
    if not ok: bad.extend(n+" "+(" ".join(v.get(n,[])) or "-") for n in names)
need(first("permitrootlogin") in ("yes","prohibit-password","without-password","forced-commands-only"),"permitrootlogin")
need(first("pubkeyauthentication")=="yes","pubkeyauthentication")
for n in "authorizedkeyscommand","forcecommand","chrootdirectory": need(first(n) in ("","none"),n)
need(not words("authenticationmethods") or {"any","publickey"}&set(words("authenticationmethods")),"authenticationmethods")
for n in "pubkeyacceptedalgorithms","pubkeyacceptedkeytypes": need(not first(n) or match(first(n).split(","),"ssh-ed25519"),n)
need(not root("denyusers") and (not words("allowusers") or root("allowusers")),"allowusers","denyusers")
need(not member("denygroups") and (not words("allowgroups") or member("allowgroups")),"rootgroups","allowgroups","denygroups")
need(all(re.fullmatch("LANG|COLORTERM|NO_COLOR|LC_.*",w) for w in words("acceptenv")),"acceptenv")
files=[f.replace("%%","") for f in words("authorizedkeysfile") if f!="none"]
need(files and not any(re.search("%(?![huU])",f) for f in files),"authorizedkeysfile")
need("/etc/ssh/ssh_host_ed25519_key" in v.get("hostkey",[]),"hostkey")
if bad: sys.exit("Keelstead would refuse CI on this server because of:\n  "+"\n  ".join(bad))
print("The SSH service lets CI in.")
if first("port")!=sys.argv[2]: print("It has port %s, and this Mac uses %s. In step 14 the page proposes the first one, and the owner corrects it."%(first("port"),sys.argv[2]))
PY
if ! git -C "$M/site" rev-parse -q --verify HEAD >/dev/null 2>&1; then
  mkdir -p "$M/site/public" "$M/site/.github/workflows"
  cd "$M/site"
  printf 'The test site of one rehearsal of [Keelstead](https://github.com/keelstead/keelstead). It can be deleted.\n' >README.md
  printf 'commit.txt export-subst\n' >.gitattributes
  printf '$Format:%%H$\n' >commit.txt
  cat >public/index.php <<'PHP'
<?php
// Shows which commit runs and three settings of PHP. It keeps nothing.
header('Content-Type: application/json');
echo json_encode([
    'commit' => trim(file_get_contents(__DIR__ . '/../commit.txt')),
    'php' => PHP_MAJOR_VERSION . '.' . PHP_MINOR_VERSION,
    'upload' => ini_get('upload_max_filesize'),
    'post' => ini_get('post_max_size'),
    'session' => ini_get('session.gc_maxlifetime'),
    'received' => array_sum(array_column($_FILES, 'size')),
]), "\n";
PHP
  cat >composer.json <<'JSON'
{
    "name": "keelstead/rehearsal",
    "description": "The test site of one rehearsal",
    "require": {
        "php": ">=8.4"
    },
    "scripts": {
        "test": "php -l public/index.php"
    }
}
JSON
  cat >composer.lock <<'JSON'
{
    "content-hash": "6f354726663964b67e81925b79363624",
    "packages": [],
    "packages-dev": [],
    "aliases": [],
    "minimum-stability": "stable",
    "stability-flags": {},
    "prefer-stable": false,
    "prefer-lowest": false,
    "platform": {
        "php": ">=8.4"
    },
    "platform-dev": {},
    "plugin-api-version": "2.6.0"
}
JSON
  cat >.github/workflows/ssh-check.yml <<YAML
# Asks the server for its public SSH key. It does not log in.
name: SSH check
on:
  push:
    paths: [.github/workflows/ssh-check.yml]
  workflow_dispatch:
permissions: {}
jobs:
  check:
    runs-on: ubuntu-24.04
    timeout-minutes: 5
    steps:
      - name: Reach the port
        run: |
          ssh-keyscan -T 20 -p $port -t ed25519 hello.keelstead.dev 2>/dev/null | cut -d' ' -f2,3 > found
          test -s found
      - name: Compare the key
        run: grep -Fx '$key' found
YAML
  git init -q -b main
  git add -A
  git -c commit.gpgsign=false commit -q -m 'The test site of the rehearsal'
fi
cd "$M/site"
none git status --porcelain
if ! gh repo view "$repository" --json name >/dev/null 2>&1; then
  gh repo create "$repository" --public --description 'The test site of one rehearsal of Keelstead'
fi
test "$(gh repo view "$repository" --json visibility --jq .visibility)" = PUBLIC
# Only an empty repository gets the push, also when an earlier push failed. git signs in as gh does.
url=https://github.com/$repository.git
hub() { git -c credential.helper= -c credential.helper='!gh auth git-credential' "$@"; }
found=$(hub ls-remote "$url")
if test -z "$found"; then
  hub push -q "$url" main
  found=$(hub ls-remote "$url")
fi
if test "$(awk '$2!="HEAD"' <<<"$found")" != "$(git rev-parse HEAD)"$'\t'refs/heads/main; then
  echo "$repository has something else:"
  echo "$found"
  exit 1
fi
test "$(gh repo view "$repository" --json defaultBranchRef --jq .defaultBranchRef.name)" = main
read -r run _ result < <(run_of ssh-check.yml)
gh run view "$run" -R "$repository" --json jobs --jq '.jobs[0].steps[]|"\(.name): \(.conclusion)"' | tee "$M/ssh-check"
if test "$result" = success; then
  echo github >"$M/way"
  echo 'GitHub reaches the SSH port, and the key is the one of this server. The run goes the usual way.'
elif grep -Fx 'Reach the port: failure' "$M/ssh-check"; then
  echo mac >"$M/way"
  echo 'GitHub does not reach the SSH port. Stop here and ask the owner.'
else
  echo 'Something else answered on this address, or the check itself failed. Do not go on.'
  exit 1
fi
```

**The last line before `PASSED: mac 2` names the way.** If GitHub does not reach the port, for example because the firewall of the provider lets only the owner's address in, nobody changes that. **The run stops here and the owner decides,** as agreed on 29 December 2026. Nothing has changed on the server yet.
Only with a separate yes of the owner do steps 14, 16 and 18 go [from the Mac](#from-the-mac-instead), because a command then handles the private key. The operator writes the decision into the report.

## Baseline · Record the server and take the backup

### 3. Owner · Approve and make one DNS record

1. Give the approval with the sentences of [the run in short](#the-run-in-short). The operator starts step 4 now.
2. Open the DNS page of `keelstead.dev` at Cloudflare. Look at the **A** record of `hello` and note its address.
3. Add an **A** record: name `rehearsal-046`, the same address, **DNS only** (grey cloud), TTL **1 min**.
4. Have ready: the path of the recovery key, the phone with the authenticator app, and the separate Firefox profile of the last rehearsal. **Sign in to GitHub in this profile, with the account that has `ks046-rehearsal` since step 2.** The operator tells you its name.
5. **Turn off every clipboard history on this Mac,** that of Spotlight and of any other program that keeps one. In **System Settings → General → AirDrop & Handoff** turn off **Handoff**. After step 18 you can turn both on again.

**At the end you see** the record in the list, grey, with the address of `hello`. **Tell the operator.** Nobody looks the name up before that,
because a *does not exist* can stay in a cache for half an hour. Step 8 is the first to look.

### 4. Mac · Operator copies the files, during step 3

The source commit must be on public `dev`, because the dashboard links to it. The block creates `/root/ks046`, with a mark of this run in it, and refuses a folder that another run left there. It also
starts the first of two monitors: `public.log` asks every five seconds from the Mac over the internet, `local.log` from the server itself.

```bash
# mac 4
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
    if test ! -e ks046; then mkdir -p "ks046.$mark/run" && echo "$mark" >"ks046.$mark/mark" && mv -T "ks046.$mark" ks046; fi
    if test "$(cat ks046/mark)" != "$mark"; then echo "/root/ks046 is from another run. Nothing was changed."; exit 1; fi' <"$M/mark"
fi
scp "$H":/var/lib/caddy/.local/share/caddy/pki/authorities/local/root.crt "$M/review.crt"
scp "$M"/{monitor,packages,image,repository,old.tgz,rc.tgz} "$H:/root/ks046/"
cd "$M"
if test ! -e public.log; then
  nohup bash monitor public.log https://hello.keelstead.dev/ >/dev/null 2>&1 </dev/null &
  sleep 12
  nohup caffeinate -ims -w "$(cat public.log.pid)" >/dev/null 2>&1 </dev/null &
fi
cat public.log
test "$(grep -c ' 200/2$' public.log)" -ge 2
```

### 5. Host · Operator records the server and takes the backup

**The first half only reads.** The server must be as the [v0.4.5 rehearsal](REHEARSAL-v0.4.5.md) left it in `/root/ks045`, also after an early close: v0.4.5-rc.1 or v0.4.5, inventory 33, queue 7, two-factor login on, management off, dispatch
running. All sites and their settings must be the same. The numbers of jobs, audit entries and covered sites are written down here, and later steps count from them. **The v0.4.5 rehearsal ended with** 541 requests, 243 dashboard actions, 1,208 audit entries, 59 covered retired sites, and PHP 8.4 and 8.5 installed. If more jobs or backups came since, the block shows them and goes on. A warning of `keelstead doctor`
that is there now may stay. No new one may come.

**The second half** pauses dispatch, takes and checks a full backup, stops Keelstead and keeps the programs, settings, keys and both databases of now. All
sites keep running. From here on nobody deploys, changes timers or sends jobs, except as listed in this guide.

```bash
# host 5
cd "$W"
if test ! -e recorded; then
  if test ! -e vars; then keep began "$(date -u '+%Y-%m-%d %H:%M:%S UTC')"; fi
  big=$(find "$D/backups" -name archive.tar.age -printf '%s\n' | sort -n | tail -n 1)
  free=$(df -B1 --output=avail "$D" | tail -n 1)
  echo "largest archive $((big / 1048576)) MiB, free $((free / 1048576)) MiB"
  test "$free" -gt "$((big * 6 + 6 * 1024 ** 3))"
  caddy version | grep '^v2\.11\.9 '
  units >units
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
  absent grep '^rehearsal-046' sites
  witness running | tee initial.state
  cmp <(settled "$prev/final.state") <(settled initial.state)
  diff "$prev/final.state" initial.state || echo 'The lines above came after the v0.4.5 rehearsal. They count from here.'
  if test -e /root/.ssh/authorized_keys; then ssh_lines >ssh.before; else : >ssh.before; fi
  echo "lines in the SSH file of root: $(wc -l <ssh.before)"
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

Dispatch stays paused and Keelstead stopped until step 8.

These helpers are put in front of every block on the server. They only define names, and read the few values saved in
`/root/ks046/vars`.

```bash
# lib host
set -Eeuo pipefail
umask 077
export LC_ALL=C TZ=UTC
trap 'echo "STOP at: ${BASH_COMMAND%%$'"'\n'"'*}" >&2' ERR
W=/root/ks046
prev=/root/ks045
D=/var/lib/keelstead
CA=/var/lib/caddy/.local/share/caddy/pki/authorities/local/root.crt
bins=(keelstead keelstead-agent keelstead-api)
ours=(keelstead-password.socket keelstead-agent.service keelstead-archive.socket)
site=rehearsal-046.keelstead.dev
schema=33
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
layouts={33:"b599ed2dcb14774cdc71bd2955636e5c04988847302ddb70e615aeff46ff99de",
         34:"0f9eb1d4084fa079c7647d6a2c74fc894384fe640fa7bcdd36141bb77860a473",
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
# settled FILE: the lines of a witness that only a change of a site, a database or the login changes
settled() { grep -vE '^(coverage|purge_audit|purge_coverage|audit|job|requests|api_actions|api_backups|acknowledgements) ' "$1"; }
# ssh_lines: a checksum of each line in root's SSH file, never the line itself
ssh_lines() { awk 1 /root/.ssh/authorized_keys | while IFS= read -r l; do sha256sum <<<"$l"; done; }
# payload KEY: check one package and unpack it. Its units must be the installed ones, except the changed one of the candidate.
payload() (
  read -r key v sum < <(awk -v k="$1" '$1==k' "$W/packages")
  cd "$W"
  echo "$sum  $key.tgz" | sha256sum -c -
  mkdir -p "$key"
  tar xzf "$key.tgz" -C "$key"
  cd "$key"
  sha256sum --quiet --strict -c SHA256SUMS
  for b in *.socket *.service; do
    if test "$key $b" != 'rc keelstead-archive.socket'; then cmp "$b" "/etc/systemd/system/$b"; fi
  done
  cmp keelstead-api.sysusers /etc/sysusers.d/keelstead-api.conf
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
  keelstead site list | awk 'NR>1 && $1 !~ /^rehearsal-046/{print $1,$5,$6}' | sort >"$p.routes"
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
# swap KEY: stop Keelstead if it runs, and install the programs and the unit of KEY. Nothing else may have changed since the set `pre`.
swap() (
  p="$W/pre"
  if test "$(db keelstead 'pragma user_version')" != 33; then echo 'Not possible after step 9. Nothing was changed.'; exit 1; fi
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
  install -o root -g root -m 0644 keelstead-archive.socket /etc/systemd/system/
  systemctl daemon-reload
  systemctl start "${ours[@]}"
  for n in {1..30}; do if timeout 3 keelstead agent status >/dev/null 2>&1; then break; fi; sleep 1; done
  idle paused
  closed
  for b in *.socket *.service; do cmp "$b" "/etc/systemd/system/$b"; done
  witness paused | cmp "$p/before" -
  survivors "with-$1"
  health
)
# reloads [N]: how often Caddy reloaded since step 5, and that it is exactly N. $extra are those of a failed start of management.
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
# keys: the state and the fingerprint of every CI key of the test site that was not removed
keys() { db keelstead "select k.state,k.fingerprint from ci_keys k join sites s on s.id=k.site_id where s.domain=? and k.state<>'removed'" "$site"; }
# page: the answer of the test site over HTTPS on this server, after 5 MiB were sent to it. The text goes to "$W/page".
page() {
  head -c 5242880 /dev/zero >"$W/5mib"
  curl -sS --max-time 20 --noproxy '*' --resolve "$site:443:127.0.0.1" -F "f=@$W/5mib" -o "$W/page" -w '%{http_code}\n' "https://$site/"
}
# site_is REVISION UPLOAD POST SESSION RECEIVED: the site answers with this version and these settings, in a container of exactly the PHP image of the candidate
site_is() {
  test "$(keelstead site status "$site" | awk '/^Revision: /{print $2}')" = "$1"
  docker ps --no-trunc --filter "label=dev.keelstead.site=$(awk '{print $2}' "$W/targets")" --format '{{.ID}}' |
    xargs docker inspect --format '{{.Config.Image}} {{.HostConfig.ReadonlyRootfs}}' | tee "$W/box"
  grep -Fx "$(cat "$W/image") true" "$W/box"
  test "$(page)" = 200
  cat "$W/page"
  python3 - "$W/page" "${@:2}" <<'PY'
import json,re,sys
got=json.load(open(sys.argv[1])); want={"php":"8.5","upload":sys.argv[2],"post":sys.argv[3],"session":sys.argv[4],"received":int(sys.argv[5])}
if not re.fullmatch("[a-f0-9]{40}",got.pop("commit")) or got!=want: raise SystemExit("expected %s"%want)
PY
}
# clean: no container, network or work file of a check is left
clean() {
  none docker ps -aq --filter label=dev.keelstead.packages
  none docker network ls -q --filter label=dev.keelstead.packages
  test ! -e /srv/keelstead/packages/work.img
}
```

### 6. Mac · Operator copies the set

The copy is slowed down on purpose, so that it does not disturb the public monitor. Allow four minutes. After an
interruption run the block again: it goes on at the last byte.

```bash
# mac 6
fetch pre
```

### 7. Owner · Open the backup

**From here to step 18 stay at the computer,** about 33 minutes. The checks of the operator in between take one to three minutes each.

`bash ~/ks046-live/go verify pre`

Type the path of the recovery key. The archive is only read, never unpacked to disk. A warning of `age` about future quantum computers
is normal. **At the end you see** *Verified manifest* with the ID of the backup and `PASSED: verify pre`.

**Nothing is installed before this has passed.**

## Upgrade · Install the candidate and move the inventory to 34

### 8. Host · Operator installs v0.4.6-rc.1

`swap` replaces the three programs and the unit `keelstead-archive.socket`, starts Keelstead with dispatch still paused, and compares both databases, every site, every container and the
Caddy file, byte for byte. Then the block runs the upgrade without a terminal. It has to accept the backup, refuse to go on without a person and change nothing.

Last, the new name must have exactly the address of `hello`, and the PHP image must be there. It normally is, from the last rehearsal.

```bash
# host 8
swap rc
test "$(systemctl show -p MaxConnections --value keelstead-archive.socket)" = 3
tables >"$W/tables.before"
id=$(cat "$W/pre/id")
out=$(setsid --wait keelstead inventory upgrade --to=34 --backup="$id" 2>&1 </dev/null) || true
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

**The owner may start step 9 only after `PASSED: host 8`.** `go upgrade` asks the server for that itself.

### 9. Owner · The one-way upgrade

`bash ~/ks046-live/go upgrade`

If it says *Not yet*, step 8 has not passed: nothing was changed, tell the operator. Otherwise it shows the backup that you opened in step 7, then *Verified full backup* with the same ID and *Upgrade inventory from schema 33 to
34?* Compare the ID, then type `yes`. Any other answer changes nothing. **At the end you see** *Inventory upgraded from schema 33
to 34.* and `PASSED: upgrade`.

If the connection breaks here, do not repeat it. Step 10 finds out what happened.

### 10. Host · Operator proves the upgrade

Five new tables. Four are empty. `ci_keys` has one row for each key that has ever deployed on this server, because the upgrade writes them down as old keys. Those of retired sites are marked as removed. Of the tables that were there only
`purge_audit` changed, with one more line for the upgrade itself. **No Caddy reload since step 5,** and every
original site, container and server process as before. Then dispatch and management go on, with one Caddy reload.

```bash
# host 10
if pgrep -x keelstead; then echo 'The upgrade is still running. Wait, then run this block again.'; exit 1; fi
if test -e "$D/keelstead.db-journal"; then echo 'Unfinished write. See the stop rules.'; exit 1; fi
if test "$(db keelstead 'pragma user_version')" = 33; then echo 'Still 33, nothing changed. The owner may repeat step 9.'; exit 1; fi
if test "$schema" = 33; then keep schema 34; fi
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
if set(new)!={"ci_keys","ci_commands","ci_address","release_php","ci_files"}: raise SystemExit("new tables")
if any(n for k,n in new.items() if k!="ci_keys"): raise SystemExit("rows in new tables")
if changed!={"purge_audit"} or b["purge_audit"][0]!=a["purge_audit"][0]+1: raise SystemExit("changed rows")
PY
echo 'old CI keys: state, number'
db keelstead 'select state,count(*) from ci_keys group by state'
test "$(db keelstead "select count(*) from ci_keys where old=0 or state not in ('active','removed')")" = 0
survivors after-upgrade
health
quiet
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
scp "$H:/root/ks046/enable" "$M/"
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
echo "Repository for step 12: $repository"
echo "Values for step 14: server address $(cut -d' ' -f1 "$M/address"), SSH port $(cut -d' ' -f2 "$M/address")"
echo "Page for step 16: https://github.com/$repository/new/main?filename=.github/workflows/$flow"
echo "The way of the CI part: $(cat "$M/way")"
```

The operator sends the owner the last five lines.

## The test site

### 12. Owner · Sign in, create the site, change its PHP settings

1. **Only after `PASSED: mac 11`.** In the separate Firefox profile open **Settings** → **Privacy & Security** → **Certificates** → **View Certificates** →
   **Authorities** → **Import**. Choose `~/ks046-live/review.crt` and tick only websites. If it is there from the last run, Firefox says so. Never trust it in macOS.
2. Open the address of step 11. **If Firefox warns about the certificate, stop and tell the operator.** Type nothing.
3. Sign in with your **Password** and an **Authentication code** from the phone. Leave **Email address** empty.
4. **Add site** → **PHP** → **Repository**. In the field **Repository** type the name from step 11, `YOUR-ACCOUNT/ks046-rehearsal`. Leave **Branch** empty. Directly below it is **Advanced** with **Project folder**. Leave that empty too, because the project is at the top of the repository. Press **Check files** and wait for *Files checked*. It says *PHP packages · Installed by Composer: 0*.
5. **Who can open this site?** *Everyone*, which is chosen already. **Domain** `rehearsal-046.keelstead.dev`.
6. Remove the tick at *Create a private PostgreSQL database*. **PHP version** stays *8.5*. Open **Advanced settings** at the bottom. **Do not press Add folder** there: this site needs no writable folder. **Public folder** must say `public`. If it does not, stop and tell the operator. Remove the tick at *Back up daily at 02:00 UTC*.
7. Press **Create site and put it online**. Wait for *Your site is online.* If it says *The site didn’t go online*, press nothing there and tell the operator. See [A setup that failed](#a-setup-that-failed).
8. Now the settings. **Sites** → `rehearsal-046.keelstead.dev` → tab **Settings**. Under **Runtime** → *PHP settings* press **Edit PHP settings**.
9. **Upload limit** `20`. **POST limit** `25`. Press **Add directive**, choose `session.gc_maxlifetime` and type `7200`.
10. *Review PHP settings* must show exactly three lines: *Upload limit · 2 MiB → 20 MiB*, *POST limit · 8 MiB → 25 MiB*, *session.gc_maxlifetime · Default → 7200*. Press **Save and restart**.

**At the end you see** *PHP settings applied to r2.* **Tell the operator** and wait for the answer.

### 13. Host · Operator checks the site and its settings

The site must have a public certificate. The block sends it a file of 5 MiB. With the old limit of 2 MiB PHP would throw it away. Now it must arrive whole, and the page must name the three new values.

```bash
# host 13
mine
note 'setup succeeded' 'runtime succeeded'
site_is 2 20M 25M 7200 5242880
keelstead site domain "$site" --list | tee "$W/names"
awk -v n="$site" '$1==n && $2=="main" && $4=="issued" && $NF~/^(letsencrypt|zerossl)$/{ok=1} END{exit !ok}' "$W/names"
keelstead site files list "$site"
clean
survivors with-site
health
reloads 2
watched
```

### 14. Owner · Roll back, then set up CI

**Roll back**

1. **Overview** of the site → **Roll back**. The review lists the three settings the other way round.
2. Press **Confirm rollback**. **Overview** then shows revision r3. **Tell the operator, and go on without waiting.**

**Make the key**

3. Tab **Deployments** → **Set up CI**. Under **1. Key** type the **Key name** `github` and press **Make key**.
4. The page shows **Private key · DEPLOY_KEY**, only this once. **Leave this tab open** until the page says *Installed · github*. If you are asked whether to leave, press **Keep showing**. **Do not press *Hide permanently*.**

If the operator said *way: mac*, go on with [from the Mac](#from-the-mac-instead). Otherwise:

**Give the values to GitHub**

5. Under **2. Values for GitHub** leave *GitHub environment (recommended)*. **Server address** and **SSH port** must be the values of step 11. If they are, leave both fields alone. If one differs, correct it there, press Return and tell the operator: Keelstead saves it for the whole server, and it stays there after this run.
6. Press **GitHub environments ↗**. It opens a second tab. **New environment** → name `rehearsal-046.keelstead.dev` → **Configure environment**.
7. Under *Deployment branches and tags* choose **Selected branches and tags** → **Add deployment branch or tag rule** → Ref type **Branch** → `main` → **Add rule**.
8. Copy each value from the first tab with its **Copy** button and add it here, under exactly its name:

   | At GitHub | Name | Value |
   | --- | --- | --- |
   | **Add environment secret** | `DEPLOY_KEY` | The whole private key of point 4. Its **Copy** is the upper one of the two. The clipboard histories and Handoff are off since step 3 |
   | **Add environment secret** | `DEPLOY_KNOWN_HOSTS` | From the table |
   | **Add environment variable** | `DEPLOY_HOST` | From the table |
   | **Add environment variable** | `DEPLOY_PORT` | From the table |

**Install the key**

9. In the first tab press the lower **Copy**, under *Run this once as root on the server*. In your terminal window give `bash ~/ks046-live/go install`, paste and press Return. The terminal does not show what you paste. It sends only this one command, and nothing if you pasted something else.

**At the end you see** *Installed. This key can deploy rehearsal-046.keelstead.dev and nothing else.* and `PASSED: install`. A few seconds later the page says *Installed · github*. **Tell the operator** and wait for the answer.

### 15. Host · Operator checks the rollback, during step 14

Right after the owner says that the rollback is done. The old values are back, and the same file of 5 MiB no longer arrives.

```bash
# host 15
mine
note 'rollback succeeded'
site_is 3 2M 8M 1440 0
clean
reloads 2
watched
```

### 16. Owner · Add the workflow file

**Only after `PASSED: host 15` and `PASSED: install`.** On the way from the Mac the operator runs `go mac 16` instead.

1. In the first tab go down to **3. Workflow file**. Press **Copy**, which is below the file.
2. Open the page for step 16 that the operator sent. The name of the new file is there already: `.github/workflows/keelstead-rehearsal-046.keelstead.dev.yml`. Paste into the large field.
3. **Commit changes…** → **Commit changes**, directly to `main`. **This commit is the push that deploys.**
4. Open **Actions** in the repository. The run of *Deploy to rehearsal-046.keelstead.dev* has two jobs, *build* and *deploy*. Wait about three minutes until both are green.

**At the end you see** two green marks, and in *deploy* the line *This version is online.* If one turns red, open it, copy the last red line and stop. **Tell the operator.**

### 17. Mac and Host · Operator checks what CI deployed

The Mac asks GitHub for the commit on `main`. The site must run exactly this commit as revision 4, with the PHP settings of revision 3. It is one new job. Root's SSH file has exactly one line more than at the start.

```bash
# mac 17
if test "$(cat "$M/way")" = github; then
  run_of "$flow" | tee "$M/first-run"
  grep -E ' completed success$' "$M/first-run"
  gh api "repos/$repository/commits/main" --jq .sha >"$M/sent"
else
  test -e "$M/run/mac-16.ok"
fi
scp "$M/sent" "$H:/root/ks046/"
bash "$M/go" host 17
```

```bash
# host 17
mine
note 'update succeeded'
site_is 4 2M 8M 1440 0
grep -F "\"commit\":\"$(cat "$W/sent")\"" "$W/page"
keys | tee "$W/key"
grep -Ex 'active [a-f0-9]{64}' "$W/key"
# An attempt that was refused before stays in the list.
test "$(db keelstead "select revision from ci_files where state='done'")" = "$(cat "$W/sent")"
db keelstead 'select count(*) from ci_files' | tee "$W/pushes"
ssh_lines | sort >"$W/ssh.now"
none comm -23 <(sort "$W/ssh.before") "$W/ssh.now"
test "$(comm -13 <(sort "$W/ssh.before") "$W/ssh.now" | wc -l)" = 1
clean
survivors with-ci
health
reloads 2
watched
```

### 18. Owner · Stop the key and try again

1. In the first tab, **Set up CI** → **Stop** beside *github* → **Stop key**. It says *github stopped.* → **Done**.
2. At GitHub: **Actions** → *Deploy to rehearsal-046.keelstead.dev* on the left → **Run workflow** → **Run workflow**. Wait about three minutes. On the way from the Mac the operator runs `go mac 18` instead.
3. **This time it must fail.** *build* is green and *deploy* is red, with a line that begins with *stopped_key: This key was stopped in Keelstead.*
4. In the dashboard: the round button with a letter at the top right → **Sign out**.
5. **Say yes to retiring** `rehearsal-046.keelstead.dev`. Its files, history and backups stay on the server.

**Leave the DNS record alone until step 21.** You are free for about seven minutes.

## Close

### 19. Host · Operator removes the key, retires the site, compares everything and takes the last backup

First it proves that the refused run changed nothing: still revision 4 with the same commit, and nothing more from CI. Then the key is removed for good, and root's SSH file must have exactly the lines of the start.
After that it retires the site. Every earlier job must be as at the start, and only the jobs of this run may be new.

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
  if test ! -e early && test ! -e key.removed; then
    none fresh
    site_is 4 2M 8M 1440 0
    grep -F "\"commit\":\"$(cat sent)\"" page
    test "$(keys)" = "$(sed 's/^active/stopped/' key)"
    db keelstead 'select count(*) from ci_files' | cmp pushes -
  fi
  test "$(db queue 'select count(*) from sessions')" = 0
  keys >keys.now
  while read -r state key; do
    keelstead ci remove "$site" --key="SHA256:$(python3 -c 'import base64,sys; print(base64.b64encode(bytes.fromhex(sys.argv[1])).decode().rstrip("="))' "$key")" </dev/null
  done <keys.now
  touch key.removed
  none keys
  if test -s ssh.before || test -e /root/.ssh/authorized_keys; then ssh_lines | cmp ssh.before -; fi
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
timers >expected.timers
keelstead audit export >final.audit
health
if test -e early; then
  reloads
elif test -e failed.counted; then
  test "$((jobs - sites))" = 3
  reloads
else
  test "$sites $jobs" = '1 4'
  reloads 4
fi
watched
```

It ends with 1 test site retired, 4 new jobs, inventory 34, queue 7 and 4 Caddy reloads. After an [early close](#closing-early) it compares only what must hold for any
number of jobs, and prints the rest. After a [failed setup](#a-setup-that-failed) there is one more job and one more retired site for each, and it prints the reloads without a comparison.

### 20. Mac · Operator checks the refused run, closes the tunnel and copies the last set

Four minutes again.

```bash
# mac 20
if test -e "$M/first-run"; then
  run_of "$flow" | tee "$M/second-run"
  grep -E ' completed failure$' "$M/second-run"
  absent cmp -s "$M/first-run" "$M/second-run"
  gh run view "$(cut -d' ' -f1 "$M/second-run")" -R "$repository" --log-failed >"$M/refused.log"
  grep -o 'stopped_key: This key was stopped in Keelstead.*' "$M/refused.log" | head -n 1
fi
if test -e "$M/agent.pid"; then
  p=$(cat "$M/agent.pid")
  if ps -o args= -p "$p" | grep -F 'ssh-agent'; then kill "$p"; fi
  rm "$M/agent.pid"
fi
p=$(lsof -t -nP -iTCP:9443 -sTCP:LISTEN || true)
if test -n "$p"; then
  ps -o args= -p "$p" | grep -F '127.0.0.1:9443:127.0.0.1:9443'
  kill "$p"
  sleep 2
fi
absent lsof -nP -iTCP:9443 -sTCP:LISTEN
fetch final
```

### 21. Owner · Delete the DNS record and open the last backup

1. At Cloudflare delete the **A** record `rehearsal-046`. Leave `hello` alone.
2. `bash ~/ks046-live/go verify final`

**At the end you see** *Verified manifest* and `PASSED: verify final`. That was your last task.

The repository `ks046-rehearsal` can stay or go, as you like. The key in it opens nothing any more. The runs in it are part of the record, so delete it only after the report is written.

### 22. Mac · Operator stops the monitors and writes the report

Each monitor is stopped by its process number. The block first runs a small one of its own on the server, `host 22`. Then it waits until the name is gone from public DNS. A failed check that the owner has to decide about shows at the very end, after all of that.

```bash
# mac 22
bash "$M/go" host 22
cd "$M"
p=$(cat public.log.pid)
if ps -o args= -p "$p" | grep -F 'monitor public.log'; then
  kill "$p"
  sleep 6
fi
absent pgrep -fl 'bash .*monitor'
scp "$H:/root/ks046/"{local.log,reloads,final.state,ledger} "$M/"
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
**If the block stops at `test "$report" = 0`,** the owner decides about the monitor that it names. After a yes: `touch ~/ks046-live/accepted`, and then `go mac 22` again. It can run again at any point, also when the monitors are gone already.
**If it stops inside `host 22`,** the failed check is in `local.log`. After the owner's yes the operator adds the accepted number as the [stop rules](#stop-rules) say, gives `go host 22 again` and then `go mac 22` again.

The operator writes the result with UTC times, job counts, revisions, the way of the CI part, the links to both runs at GitHub, the names and checksums of both recovery
sets, the monitor report and every decision of the owner. Recovery sets and both `ks046` folders stay until the owner decides about them.

**The repository `ks046-rehearsal` is archived after the report,** as the owner decided on 29 December 2026. It stays public and readable, with the address and port in it, and nobody can change it or start its workflow any more. The operator
names the repository and asks for a yes right before. The owner can delete it at any time.

## From the Mac instead

**Only if step 2 ended with this way and the owner has said yes to it.** The same key and the same request, sent by this Mac and not by GitHub. The run then does not prove that a workflow at GitHub reaches this server, and the report says so.

- **Step 14, instead of points 5 to 8.** The clipboard histories and Handoff are off, as step 3 says. Press **Copy** under the private key. In your terminal window give `bash ~/ks046-live/go key` at once. It hands the clipboard to a separate `ssh-agent`, which keeps the key only in memory, for two hours, and
  empties the clipboard in any case. The terminal shows the fingerprint of the key, never the key, and no file has it. Compare it with the one beside *github* on the page. It ends with `PASSED: key`. If it says that this was not the private key, copy it again and repeat the command. Go on with point 9.
- **Step 16.** The operator runs `go mac 16`. It makes one new commit in `~/ks046-live/site`, which goes nowhere, packs the page and sends it to the server with the same request as the workflow. The two files of Composer stay out: they name no packages, and only the workflow installs any.
  If the connection breaks, the operator gives the same command again. It asks first whether exactly these files are online, and then sends nothing.
- **Step 18.** After the owner has stopped the key, the operator runs `go mac 18`. The server must refuse the same key.

```bash
# mac 16
test "$(cat "$M/way")" = mac
cd "$M/site"
if test ! -e "$M/sent"; then
  git -c commit.gpgsign=false commit -q --allow-empty -m 'Sent from the Mac'
  git rev-parse HEAD >"$M/sent"
  git archive --format=zip -o "$M/release.zip" HEAD public commit.txt
fi
ask status </dev/null | tee "$M/status"
test "$(python3 -c 'import json,sys; print(json.load(sys.stdin)["domain"])' <"$M/status")" = "$site"
sum=$(shasum -a 256 "$M/release.zip" | cut -d' ' -f1)
if test "$(python3 -c 'import json,sys; print(json.load(sys.stdin).get("sha256",""))' <"$M/status")" = "$sum"; then
  echo 'These files are online already. Nothing was sent.'
  exit 0
fi
revision=$(python3 -c 'import json,sys; print(json.load(sys.stdin)["revision"])' <"$M/status")
ask "deploy-files $revision $(cat "$M/sent") $(($(wc -c <"$M/release.zip"))) $sum" <"$M/release.zip" | tee "$M/answer"
test "$(python3 -c 'import json,sys; print(json.load(sys.stdin)["sha256"])' <"$M/answer")" = "$sum"
```

```bash
# mac 18
test "$(cat "$M/way")" = mac
if ask status </dev/null 2>"$M/refused"; then echo 'The stopped key still works.'; exit 1; fi
cat "$M/refused"
grep '^stopped_key: ' "$M/refused"
```

## A setup that failed

Only if point 7 of step 12 failed. A site that never went online has no other use, so it is retired and created again. The owner reads the reason in **Activity**, tells the operator and says yes to retiring this one site. Then the operator runs:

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
echo 'The owner may create the site again.'
```

The owner repeats step 12 from point 4. **What changes in the numbers:** one failed job and one covered retired site more. Step 19 expects exactly that. This works once. If the setup fails again, [close early](#closing-early).

## Closing early

Possible at any point after step 10 and up to step 18, with the owner's yes to closing and to retiring the test site if it exists.

1. If the dashboard is open, the owner signs out.
2. `bash ~/ks046-live/go look 'touch /root/ks046/early'`
3. Run steps 19 to 22 as written. Step 19 then removes every key that the site has, records the jobs that did run and retires the site with whatever it has. It still stops if a job other than the setup failed.

A run at GitHub that starts after that is refused. The server then has inventory 34. **Before step 9** there is a way back to v0.4.5, in the [stop rules](#way-back).
After an early close a later run needs a new baseline and new folder names. Never delete or reuse the evidence of this run.

## Stop rules

- At the first surprise start nothing new. Keep the monitors and all sites running. Record the time, the step and the last lines. The owner decides.
- Never use `--force`, purge or edit a database or the SSH file to get past a stop.
- **Before `go host N again`** find out how far the block came, with `go look`.
- **Step 2 says that Keelstead would refuse CI.** It names the settings of the SSH service. Nobody changes them for this run, and the way from the Mac would not work either. No repository was created, and nothing has changed on the server. The run does not start, and the owner decides about the settings.
- **Step 2 stops at the repository.** `go mac 2` can run again: it creates what is missing and pushes only into an empty repository. If it says *has something else*, the owner looks at that repository. Nobody deletes or overwrites it.
- **Step 4 says that `/root/ks046` is from another run.** Nobody deletes it. The owner decides.
- **Step 2 says that something else answered.** Do not go on before this is understood. The SSH key that GitHub saw is not the one of this server.
- **The server is not as the last run left it, in step 5.** The block prints the difference: `<` was there after the v0.4.5 rehearsal, `>` is there now. If a site, a database or the login changed, it stops and has changed nothing. The owner decides.
- **Step 5 stops after `keelstead agent pause`.** All sites stay online, but no deployment and no scheduled backup starts while dispatch is paused, or Keelstead stopped. If the cause is clear and small, `go host 5 again` goes on from there. Otherwise do not leave it like that. With the owner's yes give
  `go look 'systemctl start "${ours[@]}"; sleep 5; keelstead agent resume; idle running && echo running'`. It must end with `running`. If not, start nothing more, and the owner decides. After it, the run can still go on with `go host 5 again`, or it ends as the [way back](#way-back) does, from *The run is over then*.
- **The new name is missing or has a wrong address in step 8.** The owner corrects the record. The server can remember the old answer for up to half an hour, so the operator waits until
  `go look 'getent ahosts rehearsal-046.keelstead.dev'` shows the right address. Only then `go host 8 again`.
- **A stop at `sha256sum -c "$p/live.sha256"` in step 8 or on the way back.** A database or the Caddy file is no longer, byte for byte, the one of step 5. Nothing was installed, and all sites stay online. Start nothing, and the owner decides.
- **The last backup is complete, but its check fails again and again.** With the owner's yes put its record aside, `go look 'mv /root/ks046/final /root/ks046/final.bad'`, and then `go host 19 again`, which takes a new backup.
  Nobody deletes the bad one.
- **A number differs and the owner accepts it.** Finish with an [early close](#closing-early): step 19 then prints these numbers and does not compare them.
- **An unfinished write.** A check says *journal left*. Never delete that file. With the owner's yes, keep `keelstead-agent.service` and
  `keelstead-password.socket` stopped and follow [Recover an interrupted SQLite write](CLI.md#recover-an-interrupted-sqlite-write).
- **After step 9 never install v0.4.5.** It cannot open inventory 34. Prefer a repair of the candidate. Going back means an offline restore of
  `pre` and its `control.tar`, with a plan of its own. It loses every later job, record and change.
- **More than 24 hours** between steps 5 and 9, or any change of the inventory in between: the upgrade refuses the backup.
  A new one needs a new set, a new copy and the owner's decision.
- **Step 10 says *Still 33*:** nothing has changed. The owner may repeat step 9, or choose the [way back](#way-back).
- **Step 10 stops after the upgrade.** All sites stay online, dispatch is paused and management is off, unless the block had started them at its end. Once the cause is gone, `go host 10 again`. If it stays, the owner says yes to `go look 'keelstead agent resume'`, and then [close early](#closing-early).
- **The name gets no certificate.** Check the record: right address, grey cloud, no AAAA record. Do not delete and create the site
  again and again, because Let's Encrypt limits the number of certificates.
- **The setup of the site failed.** Follow [A setup that failed](#a-setup-that-failed).
- **New settings that do not start** leave the old version online. Do not try other values to get past it.
- **The page with the private key is gone,** for example because the tab was closed. If `DEPLOY_KEY` is already saved at GitHub, or `go key` has passed, nothing is lost: go on, the command of point 9 stands beside the key. Otherwise the key cannot be used any more:
  - **Not installed yet:** press **Discard** beside it, and make a new one with the same name `github`. The discarded key is gone from the list, so all later steps stay as they are written.
  - **Installed already:** press **Stop** beside it, and make a new one with the name `github-2`. Step 17 then stops because root's SSH file has two new lines and not one, so finish with an [early close](#closing-early). It removes both.
- **The private key went to a wrong place,** such as a chat. Press **Stop** beside it at once. A stopped key opens nothing.
- **The first run at GitHub is red.** Copy the red line. *DEPLOY_* names a value that is missing or wrong: correct it and press **Re-run jobs** → **Re-run all jobs**. A line with a word and a colon comes from Keelstead and says itself what to do. Never change the workflow file or the server to get past it.
- **The second run is green.** That is a serious fault: a stopped key still deploys. Give `keelstead ci remove` for it at once, as step 19 does, and close early.
- **The page says that it could not read something, or a button stays grey.** Reload the page once. It is safe at any point except while the private key is shown.
- **A code that is refused.** *This code was already used* means: wait for the next one. After five wrong codes the page waits 15 minutes.
  If the phone is lost, `keelstead operator two-factor --remove` on the server lets the owner in again.
- **A failed monitor check.** Tell the owner. If they accept it, the operator adds the accepted number, for example
  `go look 'echo accepted=1 >>/root/ks046/vars'`, and records it.
- **The tunnel is lost.** Jobs and checks on the server go on. Do not repeat a click. Stop the old tunnel by its process number, open it with the `ssh -f` line of step 11 and look
  in **Activity** first. If the page offers **Retry same request**, use only that.

`control.tar` holds keys and stays on the server, readable only by root. Never open or copy it. It helps after a failed installation, not after the loss of the server.

### Way back

**Only before step 9, and only with the owner's yes,** for example when step 8 fails. It installs the programs and the unit of the old version again, also after an installation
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

The run is over then. The operator stops the monitors with `go host 22` and by hand on the Mac, the owner deletes the DNS record, and the operator writes down what happened.

## Lab check of this guide

On 28 December 2026 all 22 steps ran in order from this text, with **a throwaway ARM64 package** named v0.4.6-rc.0, built from `f200f9f8`. Before each fresh run the guest went through the complete [v0.4.5 guide](REHEARSAL-v0.4.5.md) with the ARM64 package of
**v0.4.5-rc.1**. So this guide started from what the other one really leaves: inventory 33, queue 7, `/root/ks045`, 59 covered retired sites, Composer with its network rules, management off. The guest also had a real SSH service and three CI keys from before.
One had deployed, one had not, and one belonged to a site that is retired now.

| Run | New jobs | Caddy reloads | Failed monitor checks | Time in the lab |
| --- | ---: | ---: | ---: | --- |
| **All 22 steps, at GitHub,** with the final text | 4 | 4 | 0 | 1 min 55 s |
| Step 2 finds no way from GitHub. All steps from the Mac. The first setup of the site fails, and the site is created again. Step 19 stops twice and goes on | 5 | – | 0 | in two parts |
| *Not yet* before step 8. Step 8 stops at a wrong address of the new name and runs again. A *no* in step 9. Way back to v0.4.5-rc.1 | 0 | 0 | 0 | 1 min 8 s |
| On the same guest after that way back: a new run from step 1, closed early after the key was installed | 3 | 4 | 0 | 1 min 41 s |
| Closed early right after step 10, without a site | 0 | 2 | 0 | 1 min 17 s |
| **After the review:** all steps on the way from the Mac, with the failures below | 4 | 4 | 1, made by the lab | – |
| **After the review:** a second key after an installed one was lost, closed early | 4 | 4 | 1, made by the lab | 1 min 59 s |

The four rows in the middle ran before the review and not again.

**Changed after these runs,** on 29 December 2026: without a way from GitHub the run now stops for the owner. In the blocks this changed one printed line of `mac 2`.

**The owner's clicks were made by a real browser,** Chromium, which found every button and field of Keelstead by the words of this guide. It copied the key, the command, the values and the workflow with the **Copy** buttons.

**GitHub was played by the lab.** A bare repository stood in for the one at GitHub. The two workflow files, that of step 2 and the one copied from the page, ran step by step with bash, git, zip and the SSH client of the Mac. The jobs reached the
real SSH service of the guest. So the check of the port, the deployment and the refusal of the stopped key came from the real files and the real server program. `gh`, checkout and the artifacts were small stand-ins.

**Changed for the lab:** the ARM64 packages and their checksums, the port of the tunnel on the Mac and the name of the monitor file, because a live rehearsal ran on the same Mac. DNS, the certificate authority, GitHub and Packagist were stand-ins inside the guest,
so the check of the issuer also accepted the lab's own. The container program replaced the operator's SSH.

**Only the real run can prove:** the AMD64 package, the pages and labels of GitHub in steps 14 to 18, real runs with the published actions and the image of Composer, whether GitHub reaches this SSH port, `gh` with the owner's
account, the push with its sign-in, public DNS, a certificate of Let's Encrypt, the monitor over the internet, Firefox and the phone.

**The upgrade guide was tried on its own,** with the blocks of [UPGRADE-v0.4.6.md](UPGRADE-v0.4.6.md): install on inventory 33, work there, return to v0.4.5-rc.1, install again and upgrade to 34. Every table kept its checksum, no site, no Caddy and no SSH service restarted, and `keelstead doctor` said the same before and after each step.
Both old CI keys worked before, on 33 and on 34. One of them was removed for good and then refused, while the other one and the operator could still log in. v0.4.5-rc.1 refused inventory 34 and a backup of it with the words of the guide.

**The blocks that the review corrected were made to fail, and then repeated:**

- **Step 2** refused eight changed settings of the real SSH service, before a repository existed: root login, a changed root folder, a password beside the key, no Ed25519, `AllowUsers` twice, `AllowGroups` and a variable of PHP. The check also gave the same answer as Keelstead in all 36 cases of its own test. A first push that failed was repeated into the empty repository.
- **Step 4** went on after a copy that broke off, and refused the folder of another run.
- **Step 5** stopped after `keelstead agent pause`, because the lab made the backup fail. The command of the stop rule started dispatch again, and then the block passed as a repeat.
- **`go key`** got something else than a key. It stopped and left an empty clipboard. The next try passed, with the same agent and also after that one had ended.
- **Step 16 from the Mac** lost the answer after the files had arrived. The repeat found them online and sent nothing, and step 19 counted no further job.
- **Step 22** first printed its report and stopped because the name was still in DNS. The second try found the name gone and stopped at a failed check of a monitor. With the owner's yes the third one passed. The monitors had ended in the first.
- **A lost page:** after **Discard** and a new key with the same name all later steps passed as written. After **Stop** and a second key step 17 stopped as the stop rule says, and the early close removed both.

**Corrected on the way:** the deployment by CI is a job, so four are expected and not three. The way from the Mac sent `composer.json` without the folder `vendor`, which Keelstead refuses. A refused push stays in the list of CI, so step 17 no longer expects exactly one entry.
From the live v0.4.5 rehearsal come the exact search for a retired site when a name is used again, the repeat of step 19 after the site is retired, and the way for a failed setup.
