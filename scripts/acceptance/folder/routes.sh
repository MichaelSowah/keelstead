#!/bin/bash
# SPDX-License-Identifier: AGPL-3.0-only
# v0.3.14 Step D. Run the isolated Caddy routing test, including folder
# switches under traffic, against both Caddy versions in the disposable ARM64
# guests: 2.11.9 from the Caddy repository and 2.6.2 from Ubuntu. No host network.
set -euo pipefail
cd "$(dirname "$0")/../../.."
g=$(mktemp -d)
trap 'rm -rf "$g"' EXIT
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go test -c -o "$g/routing.test" ./internal/routing
chmod 0755 "$g" "$g/routing.test"
for image in localhost/keelstead-step-a:lab localhost/ks0313-ci-guest:lab; do
  echo "== $image: Caddy $(podman run --rm --network=none --pull=never --entrypoint= "$image" caddy version)"
  podman run --rm --network=none --pull=never --user 65534:65534 --entrypoint= --sysctl net.ipv4.ip_unprivileged_port_start=0 \
    -e KEELSTEAD_TEST_CADDY=1 -e TMPDIR=/tmp -v "$g:/lab:ro" "$image" \
    /lab/routing.test -test.run '^TestIsolatedCaddy$' -test.v
done
