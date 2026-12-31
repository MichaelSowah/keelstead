#!/bin/bash
# SPDX-License-Identifier: AGPL-3.0-only
# v0.7.1. The real WordPress with WooCommerce in a disposable guest without a
# network: our PHP image, real Docker and a real MySQL, driven by
# TestWordPressDocker. Nothing is downloaded.
#   WP_PACKAGES    a folder with files of wordpress.org: wordpress-V.zip and
#                  core-V.json with its checksums for 7.1.5 and 7.2,
#                  NAME.V.zip, plugin-NAME.json or theme-NAME.json, and
#                  sums-NAME-V.json for woocommerce, contact-form-7, storefront
#   WP_CLI         the pinned wp-cli.phar
#   PHP_IMAGE      a local image of packaging/php 8.5
#   MYSQL_DEBS     as in ../mysql/run.sh
#   NFT_DEB        as in ../folder/sites.sh, for ARM64
#   ARCH=amd64     needs a native host
#   LAB_KEEP=1     leaves the guest there
set -euo pipefail
cd "$(dirname "$0")/../../.."
arch=${ARCH:-arm64}
image=${PHP_IMAGE:-localhost/keelstead-php:8.5}
guest=${GUEST_IMAGE:-localhost/ks0313-ci-guest:lab}
name=${LAB_NAME:-keelstead-wordpress-lab}
# Checked before the trap, as in ../node/lab.sh.
[[ -d ${WP_PACKAGES:-} && -f ${WP_CLI:-} && -d ${MYSQL_DEBS:-} ]] || { echo 'Supply WP_PACKAGES, WP_CLI and MYSQL_DEBS' >&2; exit 1; }
for i in "$image" "$guest"; do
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
cp -R "$WP_PACKAGES" "$g/lab/wordpress"
cp "$WP_CLI" "$g/lab/wordpress/wp-cli.phar"
cp -R "$MYSQL_DEBS" "$g/lab/debs"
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
  chmod -R a+rX /srv/lab
  rm -f /etc/apt/sources.list.d/* /usr/sbin/policy-rc.d
  echo "deb [trusted=yes] file:/srv/lab/debs ./" > /etc/apt/sources.list
  apt-get -qq update
  DEBIAN_FRONTEND=noninteractive apt-get -qq install -y mysql-server-8.0 >/dev/null
  systemctl start docker mysql'
podman save -q "$image" | podman exec -i "$made" docker load -q
podman exec -e KEELSTEAD_TEST_WORDPRESS=/srv/lab/wordpress -e KEELSTEAD_TEST_PHP_IMAGE="$image" -e KEELSTEAD_TEST_MYSQL_LAB=1 -e TMPDIR=/srv/lab "$made" /srv/lab/host.test \
  -test.run '^TestWordPressDocker$' -test.v -test.timeout 40m | tee "$g/log"
# A skipped test must not count.
grep -q '^--- PASS: TestWordPressDocker' "$g/log"
echo 'PASS wordpress lab'
