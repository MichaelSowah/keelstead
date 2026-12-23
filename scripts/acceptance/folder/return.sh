#!/bin/bash
# SPDX-License-Identifier: AGPL-3.0-only
# v0.3.14 on inventory 27 must stay readable by the tagged v0.3.13 programs.
# Inventory 28 must be refused by them without a change.
set -euo pipefail
cd "$(dirname "$0")/../../.."
base=$PWD/scripts/acceptance/folder
tmp=$(mktemp -d)
tmp=$(cd "$tmp" && pwd -P)
trap 'rm -rf "$tmp"' EXIT
mkdir "$tmp"/{old,release,new}
tag=0aa4e3bc91af96381805c4323cfc85bca6efd805
test "$(git rev-parse 'v0.3.13^{}')" = "$tag"
git archive "$tag" | tar xf - -C "$tmp/old"
archive=bin/v0.3.13/keelstead-v0.3.13-linux-arm64.tar.gz
echo "3dfb4f91229641be4913d91549c77ff4e18cc91382e6f2043cd926f491937a63  $archive" | shasum -a 256 -c -
tar xzf "$archive" -C "$tmp/release"
current=$(sed -n 's/^const Version = "\(.*\)"/\1/p' internal/agent/types.go)
upgrade=${FOLDER_UPGRADE:-upgrade_marker}
export GOOS=linux GOARCH=arm64 CGO_ENABLED=0
go build -o "$tmp/new/" ./cmd/keelstead ./cmd/keelstead-agent
overlay(){
  python3 - "$PWD" "$base" "$@" <<'PYTHON'
import json, sys
root, base, *names = sys.argv[1:]
print(json.dumps({'Replace': {f'{root}/internal/host/zz_{n}_test.go': f'{base}/{n}.txt' for n in names}}))
PYTHON
}
overlay facts current "$upgrade" >"$tmp/current.json"
go test -c -overlay="$tmp/current.json" -o "$tmp/current" ./internal/host
(cd "$tmp/old"; overlay facts previous >"$tmp/previous.json"; go test -c -overlay="$tmp/previous.json" -o "$tmp/previous" ./internal/host)
cp "$base/packaged.sh" "$tmp/"
podman run --rm -i --pull=never --network=none -e KS_CURRENT="$current" -v "$tmp:/fixture:ro" --entrypoint bash localhost/keelstead-dashboard-lab -seu <<'LAB'
test -f /run/.containerenv
mkdir -m700 -p /etc/keelstead /var/lib/keelstead /var/log/keelstead /run/keelstead /srv/keelstead/sites /work
chmod 700 /srv/keelstead
groupadd -g 61001 keelstead-api
groupadd -g 61002 caddy
useradd -M -u 61001 -g 61001 keelstead-api 2>/dev/null
useradd -M -u 61002 -g 61002 caddy 2>/dev/null
(cd /fixture/release && sha256sum -c SHA256SUMS >/dev/null)
install /fixture/release/keelstead /usr/local/bin
keelstead version
cd /work
/fixture/current -test.run '^TestFolderReturn$' -test.v -test.timeout 180s
LAB
