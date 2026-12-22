#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
set -euo pipefail
cd "$(dirname "$0")/../../.."
tmp=$(mktemp -d)
guest=
cleanup(){
  if [[ -n "$guest" ]]; then podman rm -f "$guest" >/dev/null; fi
  rm -rf "$tmp"
}
trap cleanup EXIT
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go test -c ./internal/host -o "$tmp/lab"
guest=$(podman run -d --rm --network=none --systemd=always --pull=never localhost/keelstead-step-a:lab)
podman cp "$tmp/lab" "$guest:/tmp/lab"
podman exec -e KS_ISOLATED_GUEST=1 "$guest" /tmp/lab -test.v -test.run '^Test(DashboardSystemTimer|PrivateUploads|UploadWalkLimits)$' -test.timeout=2m
