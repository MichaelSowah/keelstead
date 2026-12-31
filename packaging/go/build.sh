#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
# Builds and tests Keelstead's image for finished programs, for the processor of
# this machine: packaging/go/build.sh
# It publishes nothing. The result is the local image keelstead-go:13. Its test
# needs Go. SOURCE and REVISION go into its labels, as for the PHP images.
set -euo pipefail
cd "$(dirname "$0")/../.."
docker=${DOCKER:-docker}
case ${PROCESSOR:-$(uname -m)} in
  x86_64 | amd64) processor=amd64 ;;
  aarch64 | arm64) processor=arm64 ;;
  *) echo "no image for this processor" >&2; exit 1 ;;
esac
read -r digest debian < <(awk -v a="$processor" '$1 == a { print $2, $3 }' packaging/go/bases.txt) || true
if ! [[ $digest =~ ^sha256:[0-9a-f]{64}$ && $debian =~ ^13\.[0-9]+$ ]]; then
  echo "packaging/go/bases.txt has no digest and version for $processor" >&2
  exit 1
fi
# The packages of the system have their licences in /usr/share/doc.
"$docker" build --platform "linux/$processor" --file packaging/go/Dockerfile --tag keelstead-go:13 \
  --label "org.opencontainers.image.source=${SOURCE:-}" --label "org.opencontainers.image.revision=${REVISION:-}" \
  --label "org.opencontainers.image.licenses=AGPL-3.0-only" \
  --build-arg "BASE=docker.io/library/debian@$digest" --build-arg "DEBIAN=$debian" .
PROCESSOR=$processor packaging/go/test.sh keelstead-go:13
