#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
# Run only on a disposable host with an empty inventory and the fixture digest.
set -euo pipefail
kind=${2:-go}
if [[ $# -lt 1 || $# -gt 2 || $1 != *@sha256:* || ( $kind != go && $kind != docker ) ]]; then
    echo "usage: check.sh REGISTRY/REPOSITORY@sha256:DIGEST [go|docker]" >&2
    exit 2
fi
image=$1
repo=${image%@*}
live=delivery-$kind.test
stage=delivery-$kind-stage.test
ca=/var/lib/caddy/.local/share/caddy/pki/authorities/local/root.crt
inventory=$(keelstead site list)
if [[ "$inventory" == *"$live"* || "$inventory" == *"$stage"* ]]; then
    echo "fixture names already in use" >&2
    exit 1
fi
keelstead site create "$live" --type="$kind" --port=8080 --health=/ready
keelstead site authorize "$live" --repository="$repo"
candidate=$(keelstead site deploy "$live" --image="$image" --private | awk '/^Candidate:/ {print $2}')
keelstead site activate "$live" --candidate="$candidate" --local --expected-revision=0
baseline=$(keelstead site clone "$live" "$stage" --prepare --expected-revision=1 | awk '/^Baseline:/ {print $2}')
keelstead site clone "$live" "$stage" --allocate="$baseline"
keelstead site authorize "$stage" --repository="$repo"
if keelstead site env set "$stage" KEELSTEAD_SCHEDULER=enabled; then exit 1; fi
candidate=$(keelstead site clone "$live" "$stage" --launch="$baseline" | awk '/^Candidate:/ {print $2}')
keelstead site activate "$stage" --candidate="$candidate" --local --expected-revision=0
stage_id=$(keelstead site status "$stage" | awk '/^ID:/ {print $2}')
test -n "$stage_id"
tmp=$(mktemp -d)
trap 'rm -f "$tmp/headers"; rmdir "$tmp"' EXIT
check() {
    python3 -c '
import json,sys
stage=sys.argv[1].endswith("-stage.test")
data=json.load(sys.stdin)
want={key: (0 if stage else 1) for key in ["EMAIL","PAYMENTS","WEBHOOKS","QUEUE","SCHEDULER"]}
if data["actions"] != want or data["environment"] != ("staging" if stage else "") or data["namespace"] != ("staging-"+sys.argv[2] if stage else ""):
    sys.exit("unexpected integration actions or queue namespace")
' "$1" "$stage_id"
}
for name in "$live" "$stage"; do
    curl --noproxy '*' --max-time 10 --cacert "$ca" --resolve "$name:8443:127.0.0.1" \
        -fsS -X POST -D "$tmp/headers" "https://$name:8443/exercise" | check "$name"
    grep -qi "frame-ancestors 'none'" "$tmp/headers"
    if [[ "$name" == "$stage" ]]; then
        grep -qi "connect-src 'self'" "$tmp/headers"
        grep -qi "form-action 'self'" "$tmp/headers"
        grep -qi '^cache-control: no-store' "$tmp/headers"
    elif grep -qi "connect-src 'self'" "$tmp/headers"; then
        exit 1
    fi
    keelstead site run "$name" -- /probe exercise | check "$name"
    echo "PASS $name web, browser headers and one-off integration controls"
done
keelstead site clone "$live" "$stage" --check="$baseline"
