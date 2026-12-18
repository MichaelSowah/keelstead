#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
# Run only on a disposable replacement after the whole-host recovery drill.
set -euo pipefail
if [[ $# != 1 || ! $1 =~ ^[0-9]+$ ]]; then
    echo "usage: restore.sh SOURCE_ORDER_TIMESTAMP" >&2
    exit 2
fi
ca=/var/lib/caddy/.local/share/caddy/pki/authorities/local/root.crt
get() {
    local name=$1 path=$2
    shift 2
    curl --noproxy '*' --cacert "$ca" --resolve "$name:8443:127.0.0.1" -sS "$@" "https://$name:8443$path"
}
paused() {
    local containers
    for role in worker scheduler; do
        containers=$(docker ps -q --filter "label=dev.keelstead.role=$role")
        test -z "$containers"
    done
}
for name in orders-live.test orders-stage.test go-live.test image.test docs.test proxy.test; do
    keelstead site status "$name" | grep '^Recovery copy:'
done
paused
keelstead doctor
keelstead site reconcile
paused
keelstead site list
get orders-live.test / -f | grep -F 'Keelstead PHP 8.4.'
get orders-stage.test / -f | grep -F 'Keelstead PHP 8.5.'
get go-live.test / -f | grep -F 'Keelstead Go'
get image.test / -f | grep -F 'Keelstead Go'
get docs.test /deep/link -f | grep -Fx 'recovered homepage'
get docs.test /assets/a.txt -f | grep -Fx 'exact asset'
test "$(get docs.test /assets/missing.js -o /dev/null -w '%{http_code}')" = 404
if [[ ${EXTENDED:-0} == 1 ]]; then
    get proxy.test / -f | grep -Fx 'origin 18222'
    get preview.test / -f | grep -Fx 'origin 18221'
    get orders-live.test / -f | grep -Fx source-hotfix-B
    get orders-stage.test / -f | grep -Fx source-hotfix-B
    paused_id=$(keelstead site status paused.test | awk '/^ID:/ {print $2}')
    test -n "$paused_id"
    starts="/srv/keelstead/sites/$paused_id/$paused_id/uploads/starts"
    test "$(get paused.test / -o /dev/null -w '%{http_code}')" = 503
    diff -u <(echo before) "$starts"
    container=$(docker ps -aq --filter "label=dev.keelstead.site=$paused_id")
    test "$(docker inspect -f '{{.State.Status}}' "$container")" = created
    if [[ ${START_PAUSED:-0} == 1 ]]; then
        keelstead site start paused.test
        get paused.test / -f | grep -Fx 'Keelstead Go before'
        diff -u <(printf 'before\nbefore\n') "$starts"
    fi
else
    get proxy.test / -f | grep -Fx 'independent proxy'
fi
test "$(keelstead site migrations orders-live.test | grep -c ' expand exit-0 ')" = 1
# The database and file writes are reversible and limited to the synthetic fixture.
probe='
$db=new PDO("pgsql:host=".getenv("PGHOST").";dbname=".getenv("PGDATABASE"),getenv("PGUSER"),getenv("PGPASSWORD"));
$rows=$db->query("SELECT id,note FROM orders")->fetchAll();
if(count($rows)!==1 || $rows[0]["id"]!=$argv[1] || file_get_contents("/uploads/order")!==$argv[1])exit(11);
if(getenv("SCHEDULER_ENABLED")!=="false" || getenv("KEELSTEAD_ENVIRONMENT")!=="staging")exit(12);
if($argv[1]==="101"){
    if(getenv("HOTFIX")!=="applied" || $rows[0]["note"]!==$argv[2] || file_get_contents("/uploads/stamp")!==$argv[2])exit(13);
    echo "Recovered order age in seconds ",time()-(int)$argv[2],PHP_EOL;
}
$db->beginTransaction();
if($db->exec("INSERT INTO orders(id) VALUES (303)")!==1)exit(14);
$db->rollBack();
$f=tempnam("/uploads","probe");
if(!$f || dirname($f)!=="/uploads" || file_put_contents($f,"ok")!==2 || file_get_contents($f)!=="ok" || !unlink($f))exit(15);
'
keelstead site run orders-live.test -- php -r "$probe" 101 "$1"
keelstead site run orders-stage.test -- php -r "$probe" 202 "$1"
paused
echo "PASS private recovery, local HTTPS, records, writable uploads and suspended processes"
