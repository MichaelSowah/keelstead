#!/bin/bash
# SPDX-License-Identifier: AGPL-3.0-only
# The queue stays at schema 6 until inventory 31. Finished update jobs must survive a trip to
# the tagged v0.3.14 agent and back. That agent must refuse a queue with an
# unfinished one, and leave the file as it was.
set -euo pipefail
cd "$(dirname "$0")/../../.."
base=$PWD/scripts/acceptance/update
tmp=$(mktemp -d)
tmp=$(cd "$tmp" && pwd -P)
trap 'rm -rf "$tmp"' EXIT
mkdir "$tmp"/{old,queues}
tag=d8a9dd7
test "$(git rev-parse 'v0.3.14^{}')" = "$(git rev-parse "$tag^{commit}")"
git archive "$tag" | tar xf - -C "$tmp/old"
build(){
  printf '{"Replace":{"%s/internal/agent/zz_return_test.go":"%s/%s.txt"}}\n' "$PWD" "$base" "$1" >"$tmp/$1.json"
  go test -c -overlay="$tmp/$1.json" -o "$tmp/$1" ./internal/agent
}
build current
(cd "$tmp/old"; build previous)
export KS_QUEUES=$tmp/queues
cd "$tmp"
./current -test.run '^TestReturnWrite$'
./previous -test.run '^TestReturnRead$' -test.v
./current -test.run '^TestReturnReopen$' -test.v
