#!/bin/bash
# SPDX-License-Identifier: AGPL-3.0-only
# A2 queue 6 scope proof with the tagged reader and its unmodified programs.
set -euo pipefail
cd "$(dirname "$0")/../../.."
base=$PWD/scripts/acceptance/data
tmp=$(mktemp -d)
tmp=$(cd "$tmp" && pwd -P)
trap 'rm -rf "$tmp"' EXIT
mkdir "$tmp"/{old,release}
test "$(git rev-parse 'v0.3.12^{}')" = c1790129c89521ebc2709610aabd98e7d4731085
git archive c1790129c89521ebc2709610aabd98e7d4731085 | tar xf - -C "$tmp/old"
archive=bin/v0.3.12/keelstead-v0.3.12-linux-arm64.tar.gz
echo "2f1628165b1c46f2da52f0863afb1a925a6a9be8e6c2ef67c46b029237ed425a  $archive" | shasum -a 256 -c -
tar xzf "$archive" -C "$tmp/release"
export GOOS=linux GOARCH=arm64 CGO_ENABLED=0
cp "$base/../queue-six/socket.txt" "$tmp/socket.go"
awk '/^kill -TERM/ && !added++ { print "source /fixture/check-results.sh" } { print }' "$base/../queue-six/probe.sh" >"$tmp/probe.sh"
cp "$base/check-results.sh" "$tmp/"
go build -o "$tmp/cli" ./cmd/keelstead
go build -o "$tmp/lab" "$tmp/socket.go"
build(){
  printf '{"Replace":{"%s/internal/%s/six_return_test.go":"%s/%s.txt"}}\n' "$PWD" "$1" "$base" "$2" >"$tmp/$2.json"
  go test -c -overlay="$tmp/$2.json" -o "$tmp/$2" "./internal/$1"
}
build agent current
go test -c -o "$tmp/host" ./internal/host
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
/fixture/host -test.run '^TestAgentRestoreExcludesQueue$' -test.v -test.timeout 60s
/fixture/previous -test.run '^TestDataScopeReturn$' -test.v -test.timeout 90s
LAB
