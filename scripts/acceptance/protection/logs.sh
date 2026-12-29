#!/bin/bash
# SPDX-License-Identifier: AGPL-3.0-only
# v0.4.7 Step E. Read the logs of a real Caddy 2.11.9, a real journal and a real
# Docker. Disposable ARM64 guest, no host network or volumes.
set -euo pipefail
cd "$(dirname "$0")/../../.."
nft=${NFT_DEB:-/Volumes/Apps/keelstead-lab-inputs/nft.deb}
echo "4ac418d92c740363c948db0cf55ad85a29f450e1f7173c77532cdb4bac2b7a69  $nft" | shasum -a 256 -c -
g=$(mktemp -d)
id=
cleanup(){
  if [[ -n $id ]]; then podman rm -f "$id" >/dev/null || true; fi
  rm -rf "$g"
}
trap cleanup EXIT
export CGO_ENABLED=0 GOOS=linux GOARCH=arm64
go test -vet=off -c -o "$g/lab" ./internal/host
cp scripts/acceptance/protection/say.txt "$g/say.go"
go build -o "$g/say" "$g/say.go"
id=$(podman run -d --rm --name "ks047b-logs-$$" --cpus=3 --network=none --systemd=always --privileged --pull=never localhost/keelstead-step-a:lab)
for _ in {1..60}; do
  state=$(podman exec "$id" systemctl is-system-running 2>/dev/null || true)
  [[ $state == running || $state == degraded ]] && break
  sleep 1
done
podman cp "$g/lab" "$id:/root/lab"
podman cp "$g/say" "$id:/root/say"
podman cp "$nft" "$id:/root/nft.deb"
podman exec -i "$id" bash -se <<'END'
test -f /run/.containerenv
test "$(ls /sys/class/net)" = lo
dpkg-deb -x /root/nft.deb /
mkdir -p /etc/docker
echo '{"storage-driver":"vfs","features":{"containerd-snapshotter":false}}' >/etc/docker/daemon.json
systemctl start docker
id caddy >/dev/null 2>&1 || useradd --system --home-dir /var/lib/caddy --create-home --shell /usr/sbin/nologin caddy
install -d -o caddy -g caddy -m 0755 /var/log/caddy
cat >/etc/systemd/system/caddy.service <<UNIT
[Service]
Type=notify
User=caddy
Group=caddy
ExecStart=$(command -v caddy) run --environ --config /etc/caddy/Caddyfile
AmbientCapabilities=CAP_NET_ADMIN CAP_NET_BIND_SERVICE
UNIT
systemctl daemon-reload
END
podman exec -w /root -e KEELSTEAD_TEST_LOGS=1 "$id" /root/lab -test.v -test.run "${1:-^TestReal(CaddyLogs|ContainerLogs)$}" -test.timeout=5m
