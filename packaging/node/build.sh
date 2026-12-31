#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
# Builds and tests one of Keelstead's Node.js images for the processor of this
# machine: packaging/node/build.sh 26
# It publishes nothing. The result is the local image keelstead-node:26.
# SOURCE and REVISION go into its labels, as for the PHP images.
set -euo pipefail
cd "$(dirname "$0")/../.."
node=${1:?expected a Node.js version such as 26}
docker=${DOCKER:-docker}
case ${PROCESSOR:-$(uname -m)} in
  x86_64 | amd64) processor=amd64 ;;
  aarch64 | arm64) processor=arm64 ;;
  *) echo "no image for this processor" >&2; exit 1 ;;
esac
digest=$(awk -v n="$node" -v a="$processor" '$1 == n && $2 == a { print $3 }' packaging/node/bases.txt)
if ! [[ $digest =~ ^sha256:[0-9a-f]{64}$ ]]; then
  echo "packaging/node/bases.txt has no digest for Node.js $node on $processor" >&2
  exit 1
fi
# The licences of Keelstead's files and of Node.js, whose LICENSE also names
# those of its parts. The packages of the system have theirs in /usr/share/doc.
"$docker" build --platform "linux/$processor" --file packaging/node/Dockerfile --tag "keelstead-node:$node" \
  --label "org.opencontainers.image.source=${SOURCE:-}" --label "org.opencontainers.image.revision=${REVISION:-}" \
  --label "org.opencontainers.image.licenses=AGPL-3.0-only AND MIT" \
  --build-arg "BASE=docker.io/library/node@$digest" .
packaging/node/test.sh "keelstead-node:$node" "$node"
