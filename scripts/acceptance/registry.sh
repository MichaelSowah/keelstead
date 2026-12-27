#!/bin/sh
# Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
# SPDX-License-Identifier: AGPL-3.0-only

# Private registries against a real Docker service, and a credential on its way
# from the dashboard to the registry. Everything runs in containers without a
# network, from an image that is already on this computer. CONTAINERS=docker
# uses Docker for them instead of Podman.
set -eu
cd "$(dirname "$0")/../.."
image=${DOCKER_IMAGE:-docker.io/library/docker:29-dind}
name=${NAME:-ks043b-registry}
containers=${CONTAINERS:-podman}
dir=$(mktemp -d)
trap '"$containers" stop -t 3 "$name" >/dev/null 2>&1 || true; rm -rf "$dir"' EXIT
arch=$("$containers" image inspect "$image" --format '{{.Architecture}}')
CGO_ENABLED=0 GOOS=linux GOARCH=$arch go test -c -vet=off -o "$dir/engine.test" ./internal/engine
CGO_ENABLED=0 GOOS=linux GOARCH=$arch go test -c -vet=off -o "$dir/host.test" ./internal/host
"$containers" run -d --rm --name "$name" --network=none --privileged --pull=never -v /var/lib/docker -v "$dir:/t:ro" \
  "$image" sh -c 'exec dockerd -D -H unix:///var/run/docker.sock >/run/docker.log 2>&1' >/dev/null
n=0
until "$containers" exec "$name" docker version >/dev/null 2>&1; do
  n=$((n + 1))
  [ $n -lt 40 ] || { "$containers" exec "$name" tail -20 /run/docker.log; exit 1; }
  sleep 1
done
"$containers" exec "$name" docker version --format 'Docker {{.Server.Version}}'
"$containers" exec -e KEELSTEAD_REGISTRY_TEST=1 "$name" /t/engine.test -test.run '^TestRegistryAcceptance$' -test.v
"$containers" run --rm --name "$name-host" --network=none --pull=never -v "$dir:/t:ro" -e KEELSTEAD_TEST_BACKUP_LAB=1 --entrypoint /t/host.test \
  "$image" -test.run '^TestCredentialThroughDashboard$' -test.v
