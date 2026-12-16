#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
# Disposable lab only. Supply two example PHP image digests in one repository.
set -euo pipefail
if [[ $# != 2 || $1 != *@sha256:* || $2 != *@sha256:* || ${1%@*} != "${2%@*}" || $1 == "$2" ]]; then
    echo "usage: promotion.sh PHP84_IMAGE PHP85_IMAGE" >&2
    exit 2
fi
old=$1
new=$2
repo=${old%@*}
live=orders-live.test
stage=orders-stage.test
ca=/var/lib/caddy/.local/share/caddy/pki/authorities/local/root.crt
inventory=$(keelstead site list)
if [[ $inventory == *"$live"* || $inventory == *"$stage"* ]]; then
    echo "fixture names already in use" >&2
    exit 1
fi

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
check_php() {
    curl --noproxy '*' --cacert "$ca" --resolve "$1:8443:127.0.0.1" -fsS "https://$1:8443/" | grep -F "Keelstead PHP $2."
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
check_php "$live" 8.4
site_id=$(keelstead site status "$live" | awk '/^ID:/ {print $2}')
test -n "$site_id"
# Run actual PHP CLI ticks. Use the shell only to handle TERM on images without pcntl.
timer='trap "exit 0" TERM; while :; do php -r "echo \"tick \", PHP_VERSION, PHP_EOL;" || exit 1; sleep 3; done'
keelstead site scheduler "$live" --enable -- /bin/sh -c "$timer"
check_owner 8.4

# A production configuration hotfix invalidates a real, running preview.
stale=$(keelstead site clone "$live" "$stage" --prepare --expected-revision=1 | awk '/^Baseline:/ {print $2}')
keelstead site clone "$live" "$stage" --allocate="$stale"
keelstead site authorize "$stage" --repository="$repo"
deploy "$stage" "$new"
if keelstead site scheduler "$stage" --enable -- /bin/sh -c "$timer"; then exit 1; fi
keelstead site env set "$live" HOTFIX=applied
deploy "$live" "$old" 1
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
migrate "$stage" "$new" expand "$expand"
deploy "$stage" "$new"
check_php "$stage" 8.5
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
python3 -c 'import json,sys; print(json.dumps([["php","-r",sys.argv[1]]]))' "$expand" |
    "${promote[@]}" --confirm="$token" --schema=expand --commands-stdin
check_php "$live" 8.5
check_owner 8.5
check_record "$live" 101
check_record "$stage" 202
if "${promote[@]}" --check; then exit 1; fi
test "$(keelstead site migrations "$live" | grep -c ' expand exit-0 ')" = 1
keelstead site rollback "$live" --expected-revision=3
check_owner 8.4
keelstead site run "$live" -- php -r 'if(getenv("HOTFIX")!=="applied")exit(12);'
check_php "$live" 8.4
check_record "$live" 101
check_php "$stage" 8.5
echo "PASS scheduler handoff, configuration hotfix, promotion, stale baseline refusal, independent records and uploads, compatible rollback"
