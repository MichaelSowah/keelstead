#!/bin/bash
# SPDX-License-Identifier: AGPL-3.0-only
# Only in a disposable guest. No host volumes or host networking. ARCH=amd64
# needs a native host and a GUEST_IMAGE that already contains nftables.
# LAB_CADDY replaces the Caddy of the image.
set -euo pipefail
cd "$(dirname "$0")/../../.."
src=$PWD/scripts/acceptance/staging
g=$(mktemp -d)
id=
cleanup(){
  if [[ -n $id ]]; then podman rm -f "$id" >/dev/null || true; fi
  rm -rf "$g"
}
trap cleanup EXIT
arch=${ARCH:-arm64}
add=()
if [[ $arch = arm64 ]]; then
  cp "${NFT_DEB:?Supply the lab Ubuntu ARM64 nftables package}" "$g/nft.deb"
  echo "4ac418d92c740363c948db0cf55ad85a29f450e1f7173c77532cdb4bac2b7a69  $g/nft.deb" | shasum -a 256 -c -
  add+=(nft.deb)
fi
if [[ -n ${LAB_CADDY:-} ]]; then cp "$LAB_CADDY" "$g/caddy"; add+=(caddy); fi
cp "$src/service.txt" "$g/service.go"
cp "$src/registry.py" "$g/"
export CGO_ENABLED=0 GOOS=linux GOARCH=$arch
go build -o "$g/service" "$g/service.go"
printf '{"Replace":{"%s/internal/host/lab_real_test.go":"%s/real.txt"}}\n' "$PWD" "$src" >"$g/overlay.json"
go test -c -overlay="$g/overlay.json" ./internal/host -o "$g/real.test"
podman run -d --rm --network=none --systemd=always --privileged --pull=never "${GUEST_IMAGE:-localhost/keelstead-step-a:lab}" >"$g/cid"
id=$(cat "$g/cid")
# systemd mounts and cleans /tmp while it starts.
for _ in {1..60}; do
  case $(podman exec "$id" systemctl is-system-running 2>/dev/null || true) in running|degraded) break ;; esac
  sleep 1
done
for file in ${add[@]+"${add[@]}"} service registry.py real.test;do podman cp "$g/$file" "$id:/tmp/$file";done
testname=TestDashboardLiveLab
if [[ ${LARAVEL_LIFECYCLE:-0} = 1 ]]; then
  base=$src/../processes
  testname=TestLaravelLifecycle
  test "$(git rev-parse 'v0.3.11^{}')" = f3e1b726c81bb9eb831b15f752a512efb6947e17
  mkdir "$g/old"
  git archive f3e1b72 | tar xf - -C "$g/old"
  (cd "$g/old"
   printf '{"Replace":{"%s/internal/host/legacy_test.go":"%s/laravel_previous.txt"}}\n' "$PWD" "$base" >"$g/old.json"
   go test -c -overlay="$g/old.json" ./internal/host -o "$g/previous.test")
  podman cp "$g/previous.test" "$id:/tmp/"
  podman cp "$base/laravel_registry.py" "$id:/tmp/"
  for variant in cli pkg; do
    podman exec -i "$id" sh -c "cat >/tmp/$variant.tar" <"$LARAVEL_IMAGES/$variant.tar"
  done
fi
podman exec -i -e TESTNAME="$testname" "$id" bash -se <<'END'
test -f /run/.containerenv
# An image can start its own with other settings. Docker leaves its bridge.
systemctl stop docker.socket docker caddy 2>/dev/null || true
if [ -d /sys/class/net/docker0 ]; then ip link delete docker0; fi
test "$(ls /sys/class/net)" = lo
if [ -f /tmp/nft.deb ]; then dpkg-deb -x /tmp/nft.deb /; fi
if [ -f /tmp/caddy ]; then install -m 0755 /tmp/caddy /usr/bin/caddy; fi
mkdir -p /etc/docker
echo '{"storage-driver":"vfs","features":{"containerd-snapshotter":false}}' >/etc/docker/daemon.json
systemd-run --unit=registry.service /usr/bin/python3 /tmp/registry.py
mkdir -p /etc/caddy/keelstead /var/lib/keelstead
cat >/etc/systemd/system/caddy.service <<'UNIT'
[Service]
User=caddy
ExecStart=/usr/bin/caddy run --config /etc/caddy/Caddyfile
ExecReload=+/usr/bin/touch /run/last-reload
ExecReload=/usr/bin/caddy reload --config /etc/caddy/Caddyfile
UNIT
printf 'http://127.0.0.1:8080 {\n    bind 127.0.0.1\n    respond "Keelstead" 200\n}\n' > /etc/caddy/Caddyfile
systemctl daemon-reload
systemctl start caddy docker postgresql
systemctl is-active caddy registry docker postgresql
curl --retry 12 --retry-delay 2 --retry-connrefused -fsS http://127.0.0.1:5015/v2/
test -s /tmp/digest1
docker version --format '{{.Server.Version}}'
caddy version
systemctl --version|head -1
ip netns add remote
ip link add lab0 type veth peer name lab1
ip link set lab1 netns remote
ip addr add 192.0.2.1/24 dev lab0
ip link set lab0 up
ip -n remote addr add 192.0.2.2/24 dev lab1
ip -n remote link set lab1 up
systemd-run --unit=egress /usr/sbin/ip netns exec remote /usr/bin/python3 -m http.server 8081
curl --retry 4 --retry-connrefused -fsS -o /dev/null http://192.0.2.2:8081
KS_ISOLATED_GUEST=1 /tmp/real.test -test.v -test.run "^${TESTNAME}$"
END
