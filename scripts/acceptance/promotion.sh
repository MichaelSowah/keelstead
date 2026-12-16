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
    candidate=$(keelstead site deploy "$1" --image="$2" --private | awk '/^Candidate:/ {print $2}')
    keelstead site activate "$1" --candidate="$candidate" --local --expected-revision=0
}
check_php() {
    curl --noproxy '*' --cacert "$ca" --resolve "$1:8443:127.0.0.1" -fsS "https://$1:8443/" | grep -F "Keelstead PHP $2."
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
baseline=$(keelstead site clone "$live" "$stage" --prepare --expected-revision=1 | awk '/^Baseline:/ {print $2}')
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
check_record "$live" 101
check_record "$stage" 202
if "${promote[@]}" --check; then exit 1; fi
test "$(keelstead site migrations "$live" | grep -c ' expand exit-0 ')" = 1
keelstead site rollback "$live" --expected-revision=2
check_php "$live" 8.4
check_record "$live" 101
check_php "$stage" 8.5
echo "PASS promotion, stale baseline refusal, independent records and uploads, compatible rollback"
