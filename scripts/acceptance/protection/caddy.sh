#!/bin/bash
# SPDX-License-Identifier: AGPL-3.0-only
# v0.4.7 Steps B and E. Run the tests that need a real Caddy, 2.11.9, in a
# disposable ARM64 container without a network. Optional: a pattern of tests.
# KEELSTEAD_STATIC_BUILDS names a folder with next, nuxt and vite, the output of
# these tools. Without it their test is skipped.
set -euo pipefail
cd "$(dirname "$0")/../../.."
g=$(mktemp -d)
trap 'rm -rf "$g"' EXIT
builds=()
if [[ -n ${KEELSTEAD_STATIC_BUILDS:-} ]]; then builds=(-e KEELSTEAD_STATIC_BUILDS=/builds -v "$KEELSTEAD_STATIC_BUILDS:/builds:ro"); fi
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go test -vet=off -c -o "$g/routing.test" ./internal/routing
chmod 0755 "$g" "$g/routing.test"
podman run --rm --name "ks047b-caddy-$$" --network=none --pull=never --cpus=3 --entrypoint= \
  -e KEELSTEAD_TEST_CADDY=1 -e TMPDIR=/tmp -v "$g:/lab:ro" ${builds[@]+"${builds[@]}"} localhost/keelstead-step-a:lab \
  /lab/routing.test -test.run "${1:-^TestCaddy}" -test.v -test.timeout 15m
