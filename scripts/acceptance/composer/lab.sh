#!/bin/bash
# SPDX-License-Identifier: AGPL-3.0-only
# v0.4.5 Step C. Run Composer for hostile projects in a disposable ARM64 guest
# with real Docker, nftables, systemd and file systems. The guest has no network:
# the package hosts are in a network namespace inside it. Nothing is downloaded.
# COMPOSER_PHAR is the pinned program, PHP_IMAGE an image of packaging/php. With
# PYTHON_IMAGE, an image of packaging/python, and UV, the pinned program for this
# processor, the tests that begin with TestPythonLab run too.
# Arguments choose the tests, such as TestPackageLabNetwork.
set -euo pipefail
cd "$(dirname "$0")/../../.."
# Checked before the trap: the bash of macOS ends with 0 when an input is
# missing and a trap runs, as if the lab had passed.
: "${COMPOSER_PHAR:?Supply the pinned composer.phar}"
[[ ${ARCH:-arm64} != arm64 ]] || : "${NFT_DEB:?Supply the lab Ubuntu ARM64 nftables package}"
image=${GUEST_IMAGE:-localhost/ks0313-ci-guest:lab}
php=${PHP_IMAGE:-localhost/ks045-php:8.5}
name=${LAB_NAME:-keelstead-composer-lab}
g=$(mktemp -d)
made=
cleanup(){
  if [[ -n $made && -z ${LAB_KEEP:-} ]]; then podman rm -f -v "$made" >/dev/null || true; fi
  rm -rf "$g"
}
trap cleanup EXIT
arch=${ARCH:-arm64}
mkdir "$g/lab"
if [[ $arch = arm64 ]]; then
  cp "$NFT_DEB" "$g/lab/nft.deb"
  echo "4ac418d92c740363c948db0cf55ad85a29f450e1f7173c77532cdb4bac2b7a69  $g/lab/nft.deb" | shasum -a 256 -c - >/dev/null
fi
cp "$COMPOSER_PHAR" "$g/lab/composer.phar"
cp scripts/acceptance/composer/guest.sh "$g/lab/"
export CGO_ENABLED=0 GOOS=linux GOARCH=$arch
go test -c -vet=off -o "$g/lab/host.test" ./internal/host
go build -trimpath -o "$g/lab/keelstead" ./cmd/keelstead
podman save -q -o "$g/lab/php.tar" "$php"
if [[ -n ${PYTHON_IMAGE:-} ]]; then
  : "${UV:?Supply the pinned uv}"
  podman save -q -o "$g/lab/python.tar" "$PYTHON_IMAGE"
  cp "$UV" "$g/lab/uv"
fi
made=$(podman run -d --name "$name" -v /var/lib/docker -v /var/lib/containerd -v /srv --hostname lab --network=none --systemd=always --privileged --pull=never "$image")
for _ in {1..60}; do
  case $(podman exec "$made" systemctl is-system-running 2>/dev/null || true) in running|degraded) break ;; esac
  sleep 1
done
podman cp "$g/lab" "$made:/root/lab"
podman exec "$made" bash /root/lab/guest.sh "$php" "${PYTHON_IMAGE:-}"
if [[ $# = 0 ]]; then set -- TestPackageLab; fi
for t; do
  podman exec -e KEELSTEAD_TEST_COMPOSER=localhost/keelstead-composer:lab -e KEELSTEAD_TEST_PHP="$php" -e KEELSTEAD_TEST_PYTHON="${PYTHON_IMAGE:+localhost/keelstead-python:lab}" "$made" /root/lab/host.test -test.run "^$t" -test.v -test.timeout 30m
done
echo "PASS composer lab"
