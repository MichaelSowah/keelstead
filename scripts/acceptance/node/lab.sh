#!/bin/bash
# SPDX-License-Identifier: AGPL-3.0-only
# v0.5.1 Step C. Node.js sites from files in a disposable guest without a
# network: real Docker, a real PostgreSQL and our Node.js images, driven by
# TestNodeDocker. Nothing is downloaded.
#   NODE_IMAGES  local images of packaging/node, 24 and 26 if not given
#   NODE_DRIVER  a folder with node_modules/pg and what it needs
#   NODE_NEXT    the folder .next/standalone of a build of Next.js for ARCH
#   NFT_DEB      as in ../folder/sites.sh, for ARM64
#   ARCH=amd64   needs a native host
#   LAB_KEEP=1   leaves the guest there
set -euo pipefail
cd "$(dirname "$0")/../../.."
arch=${ARCH:-arm64}
images=${NODE_IMAGES-localhost/keelstead-node:24 localhost/keelstead-node:26}
guest=${GUEST_IMAGE:-localhost/ks0313-ci-guest:lab}
name=${LAB_NAME:-keelstead-node-lab}
# Checked before the trap: the bash of macOS ends with 0 when an input is
# missing and a trap runs, as if the lab had passed.
[[ -n ${images// /} ]] || { echo 'Supply NODE_IMAGES' >&2; exit 1; }
[[ -d ${NODE_DRIVER:-}/node_modules/pg && -f ${NODE_NEXT:-}/server.js ]] || { echo 'Supply NODE_DRIVER and NODE_NEXT' >&2; exit 1; }
for i in $images $guest; do
  podman image exists "$i" || { echo "missing image $i" >&2; exit 1; }
done
if [[ $arch = arm64 ]]; then
  [[ -f ${NFT_DEB:-} ]] || { echo 'Supply NFT_DEB, the lab Ubuntu ARM64 nftables package' >&2; exit 1; }
fi
g=$(mktemp -d)
made=
cleanup(){
  local result=$?
  if [[ -n $made && -z ${LAB_KEEP:-} ]]; then podman rm -f -v "$made" >/dev/null || true; fi
  rm -rf "$g"
  exit "$result"
}
trap cleanup EXIT
mkdir "$g/lab"
cp -R "$NODE_DRIVER" "$g/lab/driver"
cp -R "$NODE_NEXT" "$g/lab/next"
if [[ $arch = arm64 ]]; then
  cp "$NFT_DEB" "$g/lab/nft.deb"
  echo "4ac418d92c740363c948db0cf55ad85a29f450e1f7173c77532cdb4bac2b7a69  $g/lab/nft.deb" | shasum -a 256 -c - >/dev/null
fi
CGO_ENABLED=0 GOOS=linux GOARCH=$arch go test -c -vet=off -o "$g/lab/host.test" ./internal/host
# shellcheck disable=SC2086
podman save -q -m -o "$g/lab/node.tar" $images
made=$(podman run -d --name "$name" -v /var/lib/docker -v /var/lib/containerd -v /srv --hostname lab --network=none --systemd=always --privileged --pull=never "$guest")
for _ in {1..60}; do
  case $(podman exec "$made" systemctl is-system-running 2>/dev/null || true) in running|degraded) break ;; esac
  sleep 1
done
podman cp "$g/lab" "$made:/srv/lab"
podman exec "$made" bash -euc '
  cd /srv/lab
  if [[ -f nft.deb ]]; then dpkg -i nft.deb >/dev/null; fi
  systemctl start docker postgresql
  docker load -q -i node.tar'
podman exec -e KEELSTEAD_TEST_NODE_IMAGES="$images" -e KEELSTEAD_TEST_NODE_DRIVER=/srv/lab/driver -e KEELSTEAD_TEST_NODE_NEXT=/srv/lab/next -e TMPDIR=/srv/lab "$made" /srv/lab/host.test \
  -test.run '^TestNodeDocker$' -test.v -test.timeout 30m | tee "$g/log"
# A skipped test must not count.
grep -q '^--- PASS: TestNodeDocker' "$g/log"
echo 'PASS node lab'
