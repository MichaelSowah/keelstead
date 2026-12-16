#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
# Disposable lab only. Run the PHP promotion rehearsal before preparing the source.
set -euo pipefail
if [[ $# == 2 && $1 == source && $2 == *@sha256:* ]]; then
    image=$2
    repo=${image%@*}
    keelstead site status orders-live.test | grep -Fx 'Revision: 4'
    keelstead site scheduler orders-live.test --status | grep -F 'scheduler: running enabled=true draining=false'
    index="recovered homepage"
elif [[ $# == 1 && $1 == target ]]; then
    index="independent proxy"
else
    echo "usage: restore-fixture.sh source GO_IMAGE | target" >&2
    exit 2
fi
dir=$(mktemp -d)
mkdir "$dir/assets"
echo "$index" >"$dir/index.html"
echo "exact asset" >"$dir/assets/a.txt"
systemd-run --unit=fixture-web /usr/bin/python3 -m http.server 18220 --bind 127.0.0.1 --directory "$dir"
if [[ ${EXTENDED:-0} == 1 ]]; then
    for port in 18221 18222; do
        mkdir "$dir/$port"
        echo "origin $port" > "$dir/$port/index.html"
        systemd-run --unit="fixture-web-$port" /usr/bin/python3 -m http.server "$port" --bind 127.0.0.1 --directory "$dir/$port"
    done
fi
if [[ $1 == target ]]; then exit 0; fi

deploy() {
    local candidate
    candidate=$(keelstead site deploy "$1" "$2" --private | awk '/^Candidate:/ {print $2}')
    test -n "$candidate"
    keelstead site activate "$1" --candidate="$candidate" --local --expected-revision=0
}
for kind in go docker; do
    name=go-live.test
    if [[ $kind == docker ]]; then name=image.test; fi
    keelstead site create "$name" --type="$kind" --port=8080 --health=/
    keelstead site authorize "$name" --repository="$repo"
    deploy "$name" --image="$image"
done
keelstead site create docs.test --type=static --spa
deploy docs.test --dir="$dir"
url=http://127.0.0.1:18220
keelstead site create proxy.test --type=proxy --health=/
keelstead site authorize proxy.test --upstream="$url"
deploy proxy.test --upstream="$url"
if [[ ${EXTENDED:-0} == 1 ]]; then
    # Leave a working but stale preview in the same archive as unrelated sites.
    baseline=$(keelstead site clone proxy.test preview.test --prepare --expected-revision=1 | awk '/^Baseline:/ {print $2}')
    test -n "$baseline"
    keelstead site clone proxy.test preview.test --allocate="$baseline"
    test_url=http://127.0.0.1:18221
    next_url=http://127.0.0.1:18222
    keelstead site authorize preview.test --test-upstream="$test_url"
    deploy preview.test --upstream="$test_url"
    keelstead site authorize proxy.test --upstream="$next_url"
    promote=(keelstead site promote preview.test proxy.test --baseline="$baseline" --stage-revision=1 --upstream="$next_url")
    token=$("${promote[@]}" --check | awk '/^Confirmation:/ {print $2}')
    test -n "$token"
    "${promote[@]}" --confirm="$token"
    if "${promote[@]}" --check; then exit 1; fi

    # The Go background fixture appends one line for every web process start.
    keelstead site create paused.test --type=docker --port=8080 --health=/
    keelstead site uploads paused.test --enable
    keelstead site env set paused.test RECORD_START=1
    keelstead site authorize paused.test --repository="$repo"
    deploy paused.test --image="$image"
    keelstead site stop paused.test
    paused_id=$(keelstead site status paused.test | awk '/^ID:/ {print $2}')
    test -n "$paused_id"
    diff -u <(echo before) "/srv/keelstead/sites/$paused_id/$paused_id/uploads/starts"
fi
keelstead site list
keelstead doctor
pdo='$db=new PDO("pgsql:host=".getenv("PGHOST").";dbname=".getenv("PGDATABASE"),getenv("PGUSER"),getenv("PGPASSWORD"));'
keelstead site run orders-live.test -- php -r "$pdo"'$stamp=(string)time();$db->prepare("UPDATE orders SET note=? WHERE id=101")->execute([$stamp]);if(!file_put_contents("/uploads/stamp",$stamp))exit(1);echo "Stamp ".$stamp.PHP_EOL;'
receipt=$(keelstead backup create)
echo "$receipt"
id=$(awk '/^Backup:/{print $2}' <<<"$receipt")
keelstead backup verify "$id"
