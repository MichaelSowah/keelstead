#!/bin/bash
# SPDX-License-Identifier: AGPL-3.0-only
# v0.6.1. Python and Go sites from files in a disposable guest without a network:
# real Docker, a real PostgreSQL and our own images, driven by TestPythonDocker
# and TestGoDocker. Nothing is downloaded.
#   PYTHON_IMAGES    local images of packaging/python, the oldest first
#   PYTHON_PACKAGES  a folder for each of their versions, such as 3.14, with
#                    django, gunicorn, uvicorn, fastapi, flask, psycopg[binary],
#                    pymysql and sqlalchemy for ARCH
#   GO_IMAGE         a local image of packaging/go
#   GO_PROGRAMS      go-one and go-two: the folder program, built for ARCH with
#                    -ldflags "-X main.version=one" and two
#   NFT_DEB          as in ../folder/sites.sh, for ARM64
#   ARCH=amd64       needs a native host
#   LAB_KEEP=1       leaves the guest there
set -euo pipefail
cd "$(dirname "$0")/../../.."
arch=${ARCH:-arm64}
images=${PYTHON_IMAGES-localhost/keelstead-python:3.13 localhost/keelstead-python:3.14}
go=${GO_IMAGE:-localhost/keelstead-go:13}
guest=${GUEST_IMAGE:-localhost/ks0313-ci-guest:lab}
name=${LAB_NAME:-keelstead-programs-lab}
# Checked before the trap, as in ../node/lab.sh.
[[ -n ${images// /} ]] || { echo 'Supply PYTHON_IMAGES' >&2; exit 1; }
[[ -d ${PYTHON_PACKAGES:-} && -f ${GO_PROGRAMS:-}/go-one && -f $GO_PROGRAMS/go-two ]] || { echo 'Supply PYTHON_PACKAGES and GO_PROGRAMS' >&2; exit 1; }
for i in $images $go $guest; do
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
mkdir -p "$g/lab/python/packages" "$g/lab/go"
for i in $images; do
  cp -R "$PYTHON_PACKAGES/${i##*:}" "$g/lab/python/packages/"
done
cp -R scripts/acceptance/programs/projects "$g/lab/python/"
cp "$GO_PROGRAMS/go-one" "$GO_PROGRAMS/go-two" "$g/lab/go/"
if [[ $arch = arm64 ]]; then
  cp "$NFT_DEB" "$g/lab/nft.deb"
  echo "4ac418d92c740363c948db0cf55ad85a29f450e1f7173c77532cdb4bac2b7a69  $g/lab/nft.deb" | shasum -a 256 -c - >/dev/null
fi
CGO_ENABLED=0 GOOS=linux GOARCH=$arch go test -c -vet=off -o "$g/lab/host.test" ./internal/host
# shellcheck disable=SC2086
podman save -q -m -o "$g/lab/images.tar" $images "$go"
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
  docker load -q -i images.tar'
podman exec -e KEELSTEAD_TEST_PYTHON_IMAGES="$images" -e KEELSTEAD_TEST_PYTHON_PROJECTS=/srv/lab/python -e KEELSTEAD_TEST_GO_IMAGE="$go" -e KEELSTEAD_TEST_GO_PROGRAMS=/srv/lab/go -e TMPDIR=/srv/lab "$made" /srv/lab/host.test \
  -test.run '^(TestPythonDocker|TestGoDocker)$' -test.v -test.timeout 30m | tee "$g/log"
# A skipped test must not count.
grep -q '^--- PASS: TestPythonDocker' "$g/log"
grep -q '^--- PASS: TestGoDocker' "$g/log"
echo 'PASS programs lab'
