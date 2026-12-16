#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
# Disposable Ubuntu host only. Supply the before and after fixture images.
set -euo pipefail
if [[ $# != 2 || $1 != *@sha256:* || $2 != *@sha256:* || ${1%@*} != "${2%@*}" || $1 == "$2" ]]; then
    echo "usage: background.sh BEFORE_IMAGE AFTER_IMAGE" >&2
    exit 2
fi
live=jobs-live.test
stage=jobs-stage.test
repo=${1%@*}
ca=/var/lib/caddy/.local/share/caddy/pki/authorities/local/root.crt
inventory=$(keelstead site list)
if [[ $inventory == *"$live"* || $inventory == *"$stage"* ]]; then
    echo "fixture names already in use" >&2
    exit 1
fi

deploy() {
    local candidate
    candidate=$(keelstead site deploy "$1" --image="$2" --private | awk '/^Candidate:/ {print $2}')
    keelstead site activate "$1" --candidate="$candidate" --expected-revision=0 --local
}
check() {
    local deployment scheduler
    curl --noproxy '*' --cacert "$ca" --resolve "$live:8443:127.0.0.1" -fsS "https://$live:8443/" | grep -Fx "Keelstead Go $1"
    deployment=$(keelstead site status "$live" | awk '/^Active deployment:/ {print $3}')
    test -n "$deployment"
    scheduler=$(keelstead site scheduler "$live" --status)
    grep -Fx "Scheduler owner: $deployment" <<<"$scheduler"
    grep -F "scheduler: running enabled=true draining=false" <<<"$scheduler" | grep -F "deployment=$deployment"
    keelstead site worker "$live" --status | grep -F "worker: running enabled=true draining=false" | grep -F "deployment=$deployment"
    test "$(docker ps -aq --filter "label=dev.keelstead.site=$id" --filter label=dev.keelstead.role=scheduler | wc -l)" -eq 1
}

keelstead site create "$live" --type=go --port=8080 --health=/
keelstead site uploads "$live" --enable
keelstead site authorize "$live" --repository="$repo"
deploy "$live" "$1"
id=$(keelstead site status "$live" | awk '/^ID:/ {print $2}')
test -n "$id"
events=/srv/keelstead/sites/$id/$id/uploads/events
keelstead site worker "$live" --enable -- /probe worker
keelstead site scheduler "$live" --enable -- /probe scheduler
check before
baseline=$(keelstead site clone "$live" "$stage" --prepare --expected-revision=1 | awk '/^Baseline:/ {print $2}')
keelstead site clone "$live" "$stage" --allocate="$baseline"
keelstead site authorize "$stage" --repository="$repo"
deploy "$stage" "$2"
for role in worker scheduler; do
    if keelstead site "$role" "$stage" --enable -- /probe "$role"; then exit 1; fi
done
promote=(keelstead site promote "$stage" "$live" --baseline="$baseline" --stage-revision=1)
token=$("${promote[@]}" --check | awk '/^Confirmation:/ {print $2}')
test -n "$token"
"${promote[@]}" --confirm="$token" --schema=unchanged
check after
keelstead site rollback "$live" --expected-revision=2
keelstead site reconcile
keelstead site reconcile
check before
diff -u - "$events" <<'EVENTS'
worker before started
scheduler before started
scheduler before draining
scheduler before finished
worker before draining
worker before finished
worker after started
scheduler after started
scheduler after draining
scheduler after finished
worker after draining
worker after finished
worker before started
scheduler before started
EVENTS
echo "PASS graceful drains, exclusive scheduler, staging refusal, promotion, rollback and retry"
