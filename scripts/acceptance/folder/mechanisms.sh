#!/bin/bash
# SPDX-License-Identifier: AGPL-3.0-only
# v0.3.14 Step A2. Prove the Docker, Caddy and Go image behavior the root
# folder design relies on. Disposable ARM64 guest, no host network or volumes.
set -euo pipefail
cd "$(dirname "$0")/../../.."
src=$PWD/scripts/acceptance/folder
g=$(mktemp -d)
id=
cleanup(){
  if [[ -n $id ]]; then podman rm -f "$id" >/dev/null || true; fi
  rm -rf "$g"
}
trap cleanup EXIT
cp "$src/service.txt" "$g/service.go"
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -o "$g/service" "$g/service.go"
id=$(podman run -d --rm --network=none --systemd=always --privileged --pull=never localhost/keelstead-step-a:lab)
for _ in {1..60}; do
  state=$(podman exec "$id" systemctl is-system-running 2>/dev/null || true)
  [[ $state == running || $state == degraded ]] && break
  sleep 1
done
podman cp "$g/service" "$id:/root/service"
podman cp "$src/mechanisms.py" "$id:/root/mechanisms.py"
podman exec "$id" python3 -I /root/mechanisms.py
