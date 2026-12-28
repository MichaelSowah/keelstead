#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
# Disposable lab only. Use two baseline digests or all four pins from hotfix-ci.sh.
set -euo pipefail
if [[ ( $# != 2 && $# != 4 ) || $1 != *@sha256:* || $2 != *@sha256:* || ${1%@*} != "${2%@*}" || $1 == "$2" ]]; then
    echo "usage: promotion.sh PHP84_IMAGE PHP85_IMAGE [FIXED84_IMAGE FIXED85_IMAGE]" >&2
    exit 2
fi
old=$1
new=$2
repo=${old%@*}
fixed=${3:-$old}
candidate85=${4:-$new}
source_fix=false
if [[ $# == 4 ]]; then
    source_fix=true
    for image in "$@"; do [[ $image == "$repo"@sha256:* ]] || exit 2; done
    test "$(printf '%s\n' "$@" | sort -u | wc -l)" -eq 4
fi
live=orders-live.test
stage=orders-stage.test
ca=/var/lib/caddy/.local/share/caddy/pki/authorities/local/root.crt
inventory=$(keelstead site list)
if [[ $inventory == *"$live"* || $inventory == *"$stage"* ]]; then
    echo "fixture names already in use" >&2
    exit 1
fi

# Observe the actual phase before terminating only the child CLI for this drill.
interrupt() {
    python3 -c '
import pathlib, subprocess, sys, time
phase, marker = sys.argv[1:3]
child = subprocess.Popen(sys.argv[3:])
proc = pathlib.Path("/proc") / str(child.pid)
deadline = time.monotonic() + 480
while child.poll() is None:
    if phase == "clone":
        ready = any(p.read_text().strip() for p in proc.glob("task/*/children") if p.exists())
    elif phase == "migration":
        ready = pathlib.Path(marker).is_file()
    else:
        ready = any(pathlib.Path(marker).glob("*-3.live"))
    if ready:
        child.kill()
        if child.wait() != -9:
            sys.exit("missed interruption")
        print("Interrupted", phase, "at", marker)
        break
    if time.monotonic() > deadline:
        child.terminate()
        child.wait()
        sys.exit("phase timeout")
    time.sleep(0.02)
else:
    sys.exit("did not reach " + phase)
' "$@"
}
reconcile_twice() {
    keelstead site reconcile
    keelstead site reconcile
}
pdo='$db=new PDO("pgsql:host=".getenv("PGHOST").";dbname=".getenv("PGDATABASE"),getenv("PGUSER"),getenv("PGPASSWORD"));'
base=$pdo'$db->exec("CREATE TABLE orders (id int PRIMARY KEY)");'
expand=$pdo'$db->exec("ALTER TABLE orders ADD COLUMN note text");'
backup() {
    local id
    id=$(keelstead site backup "$1" | awk '/^Backup:/ {print $2}')
    keelstead backup verify "$id"
}
migrate() {
    keelstead site run "$1" --image="$2" --migration --migration-id="$3" --backup-confirmed -- php -r "$4"
}
deploy() {
    local candidate
    candidate=$(keelstead site deploy "$1" --image="$2" --private --expected-revision="${3:-0}" | awk '/^Candidate:/ {print $2}')
    keelstead site activate "$1" --candidate="$candidate" --local --expected-revision="${3:-0}"
}
# Run a temporary, loopback-only SSH endpoint with just this disposable site grant.
ci_deploy() (
    local work daemon receipt
    work=$(mktemp -d /root/keelstead-ci.XXXXXXXX)
    cleanup_ci() {
        if [[ -n ${daemon:-} ]]; then kill "$daemon" || true; wait "$daemon" || true; fi
        rm -f "$work"/{deploy,deploy.pub,authorized,hosts,sshd.pid}
        rmdir "$work"
    }
    trap cleanup_ci EXIT
    ssh-keygen -q -t ed25519 -N '' -f "$work/deploy"
    keelstead ci key "$1" --local < "$work/deploy.pub" > "$work/authorized"
    printf '[127.0.0.1]:22252 %s\n' "$(cat /etc/ssh/ssh_host_ed25519_key.pub)" > "$work/hosts"
    /usr/sbin/sshd -D -f /dev/null -p 22252 -h /etc/ssh/ssh_host_ed25519_key \
        -o ListenAddress=127.0.0.1 -o AuthenticationMethods=publickey -o PermitRootLogin=forced-commands-only \
        -o UsePAM=yes -o PidFile="$work/sshd.pid" -o AuthorizedKeysFile="$work/authorized" &
    daemon=$!
    for attempt in {1..50}; do
        [[ -s $work/sshd.pid ]] && break
        sleep 0.1
    done
    test -s "$work/sshd.pid"
    receipt=$(ssh -nT -p 22252 -o BatchMode=yes -o IdentitiesOnly=yes -o StrictHostKeyChecking=yes \
        -o UserKnownHostsFile="$work/hosts" -i "$work/deploy" root@127.0.0.1 "deploy $3 $2")
    echo "$receipt"
    python3 -c 'import json,sys
r=json.loads(sys.argv[1])
if r["image"]!=sys.argv[2] or r["revision"]!=int(sys.argv[3])+1 or not r["job"]: sys.exit(1)' "$receipt" "$2" "$3"
)
check_php() {
    local body
    body=$(curl --noproxy '*' --cacert "$ca" --resolve "$1:8443:127.0.0.1" -fsS "https://$1:8443/")
    grep -F "Keelstead PHP $2." <<<"$body"
    keelstead site status "$1" | grep -Fx "Active image: $3"
    if $source_fix && [[ $3 == "$fixed" || $3 == "$candidate85" ]]; then
        grep -Fx source-hotfix-B <<<"$body"
    else
        [[ $body != *source-hotfix-B* ]] || return 1
    fi
}
check_owner() {
    local active report container attempt
    active=$(keelstead site status "$live" | awk '/^Active deployment:/ {print $3}')
    test -n "$active"
    report=$(keelstead site scheduler "$live" --status)
    grep -Fx "Scheduler owner: $active" <<<"$report"
    grep -F "scheduler: running enabled=true draining=false" <<<"$report" | grep -F "deployment=$active"
    container=$(docker ps -q --filter "label=dev.keelstead.site=$site_id" --filter label=dev.keelstead.role=scheduler)
    test -n "$container" && [[ $container != *$'\n'* ]] || return 1
    for attempt in {1..10}; do
        if docker logs --tail 3 "$container" | grep -F "tick $1."; then return 0; fi
        sleep 1
    done
    echo "scheduler failed to tick on PHP $1" >&2
    return 1
}
check_record() {
    keelstead site run "$1" -- php -r "$pdo"'$rows=$db->query("SELECT id,note FROM orders")->fetchAll();if(count($rows)!==1||$rows[0]["id"]!=$argv[1]||file_get_contents("/uploads/order")!==$argv[1])exit(11);' "$2"
}

keelstead site create "$live" --type=php --port=8080 --health=/ --database=postgresql
keelstead site uploads "$live" --enable
keelstead site authorize "$live" --repository="$repo"
backup "$live"
migrate "$live" "$old" base "$base"
deploy "$live" "$old"
check_php "$live" 8.4 "$old"
site_id=$(keelstead site status "$live" | awk '/^ID:/ {print $2}')
test -n "$site_id"
# Run actual PHP CLI ticks. Use the shell only to handle TERM on images without pcntl.
timer='trap "exit 0" TERM; while :; do php -r "echo \"tick \", PHP_VERSION, PHP_EOL;" || exit 1; sleep 3; done'
keelstead site scheduler "$live" --enable -- /bin/sh -c "$timer"
check_owner 8.4

# A production hotfix invalidates a real, running preview.
stale=$(keelstead site clone "$live" "$stage" --prepare --expected-revision=1 | awk '/^Baseline:/ {print $2}')
if $source_fix; then
    interrupt clone postgres-child keelstead site clone "$live" "$stage" --allocate="$stale"
    sleep 2
    reconcile_twice
fi
keelstead site clone "$live" "$stage" --allocate="$stale"
keelstead site authorize "$stage" --repository="$repo"
deploy "$stage" "$new"
check_php "$stage" 8.5 "$new"
if keelstead site scheduler "$stage" --enable -- /bin/sh -c "$timer"; then exit 1; fi
keelstead site env set "$live" HOTFIX=applied
if $source_fix; then ci_deploy "$live" "$fixed" 1; else deploy "$live" "$fixed" 1; fi
check_php "$live" 8.4 "$fixed"
check_owner 8.4
if keelstead site promote "$stage" "$live" --baseline="$stale" --stage-revision=1 --check; then exit 1; fi
retire=$(keelstead site delete "$stage" | awk -F'--confirm=' '/^keelstead site delete / {print $2}')
test -n "$retire"
keelstead site delete "$stage" --confirm="$retire"
baseline=$(keelstead site clone "$live" "$stage" --prepare --expected-revision=2 | awk '/^Baseline:/ {print $2}')
keelstead site clone "$live" "$stage" --allocate="$baseline"
keelstead site authorize "$stage" --repository="$repo"
backup "$stage"
migrate "$stage" "$old" base "$base"
backup "$stage"
if $source_fix; then
    stage_id=$(keelstead site status "$stage" | awk '/^ID:/ {print $2}')
    test -n "$stage_id"
    marker=/srv/keelstead/sites/$site_id/$stage_id/uploads/expanded
    test ! -e "$marker"
    expand+='if(getenv("KEELSTEAD_ENVIRONMENT")==="staging"){touch("/uploads/expanded");sleep(15);}'
    interrupt migration "$marker" keelstead site run "$stage" --image="$candidate85" --migration \
        --migration-id=expand --backup-confirmed -- php -r "$expand"
    if report=$(keelstead site reconcile 2>&1); then exit 1; fi
    grep -F 'still running' <<<"$report"
    sleep 16
    reconcile_twice
fi
migrate "$stage" "$candidate85" expand "$expand"
test "$(keelstead site migrations "$stage" | grep -c ' expand exit-0 ')" = 1
if $source_fix; then ci_deploy "$stage" "$candidate85" 0; else deploy "$stage" "$candidate85"; fi
check_php "$stage" 8.5 "$candidate85"
keelstead site migrations "$stage" --compare="$live"
promote=(keelstead site promote "$stage" "$live" --baseline="$baseline" --stage-revision=1)
token=$("${promote[@]}" --check | awk '/^Confirmation:/ {print $2}')
test -n "$token"
# These writes after clone and preview must stay in their own environment.
for name in "$live" "$stage"; do
    value=101
    if [[ $name == "$stage" ]]; then value=202; fi
    keelstead site run "$name" -- php -r "$pdo"'$db->prepare("INSERT INTO orders(id) VALUES (?)")->execute([$argv[1]]);if(!file_put_contents("/uploads/order",$argv[1]))exit(9);' "$value"
done
if echo '[["php","-r","exit(1);"]]' | "${promote[@]}" --confirm="$token" --schema=expand --commands-stdin; then
    echo "accepted untested migration" >&2
    exit 1
fi
commands=$(python3 -c 'import json,sys; print(json.dumps([["php","-r",sys.argv[1]]]))' "$expand")
apply=("${promote[@]}" --confirm="$token" --schema=expand --commands-stdin)
if $source_fix; then
    interrupt switch "/etc/caddy/keelstead/$live" "${apply[@]}" <<<"$commands"
    reconcile_twice
    check_php "$live" 8.4 "$fixed"
    check_owner 8.4
    token=$("${promote[@]}" --check | awk '/^Confirmation:/ {print $2}')
    test -n "$token"
    "${promote[@]}" --confirm="$token" --schema=unchanged
else
    "${apply[@]}" <<<"$commands"
fi
check_php "$live" 8.5 "$candidate85"
check_owner 8.5
check_record "$live" 101
check_record "$stage" 202
if "${promote[@]}" --check; then exit 1; fi
test "$(keelstead site migrations "$live" | grep -c ' expand exit-0 ')" = 1
keelstead site rollback "$live" --expected-revision=3
check_owner 8.4
keelstead site run "$live" -- php -r 'if(getenv("HOTFIX")!=="applied")exit(12);'
check_php "$live" 8.4 "$fixed"
check_record "$live" 101
check_php "$stage" 8.5 "$candidate85"
if $source_fix; then echo "PASS restricted CI receipts and source hotfix across promotion and rollback"; fi
echo "PASS scheduler handoff, configuration hotfix, promotion, stale baseline refusal, independent records and uploads, compatible rollback"
