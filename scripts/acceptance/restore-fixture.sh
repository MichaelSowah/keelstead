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
keelstead site list
keelstead doctor
pdo='$db=new PDO("pgsql:host=".getenv("PGHOST").";dbname=".getenv("PGDATABASE"),getenv("PGUSER"),getenv("PGPASSWORD"));'
keelstead site run orders-live.test -- php -r "$pdo"'$stamp=(string)time();$db->prepare("UPDATE orders SET note=? WHERE id=101")->execute([$stamp]);if(!file_put_contents("/uploads/stamp",$stamp))exit(1);echo "Stamp ".$stamp.PHP_EOL;'
receipt=$(keelstead backup create)
echo "$receipt"
id=$(awk '/^Backup:/{print $2}' <<<"$receipt")
keelstead backup verify "$id"
