#!/bin/bash
# SPDX-License-Identifier: AGPL-3.0-only
# A2 signed fixture, or REAL=1 to repeat with actual dashboard jobs.
set -euo pipefail
cd "$(dirname "$0")/../../.."
base=$PWD/scripts/acceptance/processes
tmp=$(mktemp -d)
tmp=$(cd "$tmp" && pwd -P)
trap 'rm -rf "$tmp"' EXIT
mkdir "$tmp"/{old,release}
test "$(git rev-parse 'v0.3.11^{}')" = f3e1b726c81bb9eb831b15f752a512efb6947e17
git archive f3e1b72 | tar xf - -C "$tmp/old"
archive=bin/v0.3.11/keelstead-v0.3.11-linux-arm64.tar.gz
echo "c1ff342549e2aade5df1fc42f4aa491844b25e01c358cdb092443ac1a66e5038  $archive" | shasum -a 256 -c -
tar xzf "$archive" -C "$tmp/release"
export GOOS=linux GOARCH=arm64 CGO_ENABLED=0
cp "$base/../queue-six/socket.txt" "$tmp/socket.go"
cp "$base/../queue-six/probe.sh" "$tmp/"
go build -o "$tmp/lab" "$tmp/socket.go"
build(){
  printf '{"Replace":{"%s/internal/%s/six_return_test.go":"%s/%s.txt"}}\n' "$PWD" "$1" "$base" "$2" >"$tmp/$2.json"
  go test -c -overlay="$tmp/$2.json" -o "$tmp/$2" "./internal/$1"
}
if [[ ${REAL:-0} = 1 ]]; then build host real; else build agent current; fi
(cd "$tmp/old"; build host previous)
podman run --rm -i --pull=never --network=none -v "$tmp:/fixture:ro" --entrypoint bash localhost/keelstead-dashboard-lab -seu <<'LAB'
test -f /run/.containerenv
mkdir -m700 -p /etc/keelstead /var/lib/keelstead /var/log/keelstead /run/keelstead /srv/keelstead/sites /work
chmod 700 /srv/keelstead
groupadd -g 61001 keelstead-api
groupadd -g 61002 caddy
useradd -M -u 61001 -g 61001 keelstead-api
useradd -M -u 61002 -g 61002 caddy
install -d -g caddy -m710 /run/keelstead-http
install -d -g keelstead-api -m710 /run/keelstead-control
cd /fixture/release
sha256sum -c SHA256SUMS >/dev/null
for p in keelstead keelstead-agent keelstead-api;do install "$p" /usr/local/bin; "$p" version;done
install /fixture/lab /usr/local/bin
cd /work
if test -x /fixture/real; then
  KEELSTEAD_TEST_BACKUP_LAB=1 /fixture/real -test.run '^TestProcessReturn$' -test.v -test.timeout 90s
else
  /fixture/previous -test.run '^TestOldSix$' -test.v -test.timeout 90s
fi
LAB
