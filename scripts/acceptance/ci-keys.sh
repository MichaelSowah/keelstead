#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
# Try a CI key against a real SSH service, in a throwaway container without a
# network. IMAGE needs Ubuntu 24.04 with openssh-server and openssh-client.
set -euo pipefail
root=$(cd "$(dirname "$0")/../.." && pwd)
engine=${ENGINE:-docker}
image=${IMAGE:?name an Ubuntu 24.04 image with openssh-server and openssh-client}
name=${NAME:-keelstead-ci-keys-$$}
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
arch=$("$engine" image inspect "$image" --format '{{.Architecture}}')
cd "$root"
# The tag goes away with the stand-in for schema 33. See the plan of v0.4.6.
export CGO_ENABLED=0 GOOS=linux GOARCH="$arch"
go build -tags standin33 -o "$work/keelstead" ./cmd/keelstead
go test -c -vet=off -tags standin33 -o "$work/host.test" ./internal/host
"$engine" run --rm --name "$name" --network none --pull=never -e KEELSTEAD_SSHD_LAB=1 -v "$work:/lab:ro" "$image" \
  sh -c 'install -m 0755 /lab/keelstead /usr/local/bin/keelstead && cd /tmp && exec /lab/host.test -test.v -test.run "^(TestCIKeyAgainstARealSSHService|TestRealSSHSettings)$"'
