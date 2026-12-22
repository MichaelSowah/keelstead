#!/bin/bash
# SPDX-License-Identifier: AGPL-3.0-only
# Use only in the disposable ARM64 Podman lab, no host mounts.
set -euo pipefail
cd "$(dirname "$0")/../../.."
base=$PWD/scripts/acceptance/processes
tmp=$(mktemp -d)
id=
cleanup(){
  if test -n "$id";then podman rm -f "$id" >/dev/null || true;fi
  rm -rf "$tmp"
}
trap cleanup EXIT
printf '{"Replace":{"%s/internal/engine/laravel_test.go":"%s/laravel.txt"}}\n' "$PWD" "$base" >"$tmp/overlay.json"
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go test -c -overlay="$tmp/overlay.json" ./internal/engine -o "$tmp/lab"
echo "4ac418d92c740363c948db0cf55ad85a29f450e1f7173c77532cdb4bac2b7a69  ${NFT_DEB:?}"|shasum -a 256 -c -
id=$(podman run -d --rm --network=none --systemd=always --privileged --pull=never localhost/keelstead-step-a:lab)
podman cp "$tmp/lab" "$id:/tmp/lab"
podman cp "$NFT_DEB" "$id:/tmp/nft.deb"
podman exec -i "$id" bash -se <<'END'
test -f /run/.containerenv
test "$(ls /sys/class/net)" = lo
dpkg-deb -x /tmp/nft.deb /
mkdir -p /etc/docker
echo '{"storage-driver":"vfs","features":{"containerd-snapshotter":false}}' >/etc/docker/daemon.json
systemctl start docker
docker version --format '{{.Server.Version}}'
END
for t in cli pkg;do podman exec -i "$id" docker load <"${LARAVEL_IMAGES:?}/$t.tar";done
podman exec -e KS_ISOLATED_GUEST=1 "$id" /tmp/lab -test.v -test.run '^Test(LaravelCommands|SchedulerTickRace)$'
