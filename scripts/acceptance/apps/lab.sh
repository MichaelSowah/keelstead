#!/bin/bash
# SPDX-License-Identifier: AGPL-3.0-only
# v0.7.2. Docker sites from one form, with finished images of real applications,
# in a disposable guest without a network: real Docker and a real PostgreSQL,
# driven by TestAppsDocker. Nothing is downloaded.
#   APP_IMAGES     local images, the six below if not given. Any of them may be
#                  left out.
#   NFT_DEB        as in ../folder/sites.sh, for ARM64
#   ARCH=amd64     needs a native host
#   LAB_KEEP=1     leaves the guest there
set -euo pipefail
cd "$(dirname "$0")/../../.."
arch=${ARCH:-arm64}
images=${APP_IMAGES-docker.io/louislam/uptime-kuma:2 docker.io/gitea/gitea:latest-rootless docker.io/vaultwarden/server:latest docker.io/library/ghost:latest docker.io/n8nio/n8n:latest docker.io/umamisoftware/umami:latest}
guest=${GUEST_IMAGE:-localhost/ks0313-ci-guest:lab}
name=${LAB_NAME:-keelstead-apps-lab}
# Checked before the trap, as in ../node/lab.sh.
[[ -n ${images// /} ]] || { echo 'Supply APP_IMAGES' >&2; exit 1; }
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
made=$(podman run -d --name "$name" -v /var/lib/docker -v /var/lib/containerd -v /srv --hostname lab --network=none --systemd=always --privileged --pull=never "$guest")
for _ in {1..60}; do
  case $(podman exec "$made" systemctl is-system-running 2>/dev/null || true) in running|degraded) break ;; esac
  sleep 1
done
podman cp "$g/lab" "$made:/srv/lab"
podman exec "$made" bash -euc '
  cd /srv/lab
  if [[ -f nft.deb ]]; then dpkg -i nft.deb >/dev/null; fi
  systemctl start docker postgresql'
# One at a time and straight into the guest, because together they are large.
for i in $images; do
  podman save -q "$i" | podman exec -i "$made" docker load -q
done
podman exec -e KEELSTEAD_TEST_APP_IMAGES="$images" -e TMPDIR=/srv/lab "$made" /srv/lab/host.test \
  -test.run '^TestAppsDocker$' -test.v -test.timeout 50m | tee "$g/log"
# A skipped test must not count.
grep -q '^--- PASS: TestAppsDocker' "$g/log"
echo 'PASS apps lab'
