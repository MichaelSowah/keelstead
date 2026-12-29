#!/bin/bash
# SPDX-License-Identifier: AGPL-3.0-only
# v0.4.5 Step D. Writable folders and commands that create files in a disposable
# guest without a network: real Docker, a real PostgreSQL and our PHP images,
# driven by TestFoldersDocker. Nothing is downloaded.
#   PHP_IMAGES   local images of packaging/php, 8.4, 8.5 and 8.6 if not given
#   NFT_DEB      as in ../folder/sites.sh, for ARM64
#   ARCH=amd64   needs a native host
#   LAB_KEEP=1   leaves the guest there
set -euo pipefail
cd "$(dirname "$0")/../../.."
arch=${ARCH:-arm64}
images=${PHP_IMAGES-localhost/keelstead-php:8.4 localhost/keelstead-php:8.5 localhost/keelstead-php:8.6}
guest=${GUEST_IMAGE:-localhost/ks0313-ci-guest:lab}
name=${LAB_NAME:-keelstead-folders-lab}
# Checked before the trap: the bash of macOS ends with 0 when an input is
# missing and a trap runs, as if the lab had passed.
[[ -n ${images// /} ]] || { echo 'Supply PHP_IMAGES' >&2; exit 1; }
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
if [[ $arch = arm64 ]]; then
  cp "$NFT_DEB" "$g/lab/nft.deb"
  echo "4ac418d92c740363c948db0cf55ad85a29f450e1f7173c77532cdb4bac2b7a69  $g/lab/nft.deb" | shasum -a 256 -c - >/dev/null
fi
CGO_ENABLED=0 GOOS=linux GOARCH=$arch go test -c -vet=off -o "$g/lab/host.test" ./internal/host
# shellcheck disable=SC2086
podman save -q -m -o "$g/lab/php.tar" $images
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
  docker load -q -i php.tar'
podman exec -e KEELSTEAD_TEST_FOLDER_IMAGES="$images" -e TMPDIR=/srv/lab "$made" /srv/lab/host.test \
  -test.run '^TestFoldersDocker$' -test.v -test.timeout 30m | tee "$g/log"
# A skipped test must not count.
grep -q '^--- PASS: TestFoldersDocker' "$g/log"
echo 'PASS folders lab'
