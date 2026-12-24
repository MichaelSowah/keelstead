#!/bin/bash
# SPDX-License-Identifier: AGPL-3.0-only
# v0.3.14 Step C. Run the release folder check against a real Docker engine
# in the disposable ARM64 guest used by mechanisms.sh. No host network. On a
# native AMD64 host set ARCH=amd64 and GUEST_IMAGE.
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
export CGO_ENABLED=0 GOOS=linux GOARCH=${ARCH:-arm64}
go build -o "$g/service" "$g/service.go"
go test -c -o "$g/engine.test" ./internal/engine
id=$(podman run -d --rm --network=none --systemd=always --privileged --pull=never "${GUEST_IMAGE:-localhost/keelstead-step-a:lab}")
for _ in {1..60}; do
  state=$(podman exec "$id" systemctl is-system-running 2>/dev/null || true)
  [[ $state == running || $state == degraded ]] && break
  sleep 1
done
podman cp "$g/service" "$id:/root/service"
podman cp "$g/engine.test" "$id:/root/engine.test"
podman exec -i "$id" bash -se <<'GUEST'
# Some guest images start Docker, which adds its own bridge.
[[ $(ls /sys/class/net | grep -vx docker0) == lo ]] || { echo 'offline guest only' >&2; exit 1; }
mkdir -p /etc/docker
# Both image stores. New Docker 29 installations use containerd.
for store in '"vfs","features":{"containerd-snapshotter":false}' '"native","features":{"containerd-snapshotter":true}'; do
  echo "{\"storage-driver\":$store}" > /etc/docker/daemon.json
  systemctl restart docker
  docker info --format 'docker {{.ServerVersion}} {{.Driver}} {{.DriverStatus}}'
  KEELSTEAD_TEST_FOLDER=/root/service /root/engine.test -test.run '^TestFolderDocker$' -test.v
done
GUEST
