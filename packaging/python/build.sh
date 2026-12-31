#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
# Builds and tests one of Keelstead's Python images for the processor of this
# machine: packaging/python/build.sh 3.14
# It publishes nothing. The result is the local image keelstead-python:3.14.
# SOURCE and REVISION go into its labels, as for the PHP images.
set -euo pipefail
cd "$(dirname "$0")/../.."
python=${1:?expected a Python version such as 3.14}
docker=${DOCKER:-docker}
case ${PROCESSOR:-$(uname -m)} in
  x86_64 | amd64) processor=amd64 ;;
  aarch64 | arm64) processor=arm64 ;;
  *) echo "no image for this processor" >&2; exit 1 ;;
esac
digest=$(awk -v n="$python" -v a="$processor" '$1 == n && $2 == a { print $3 }' packaging/python/bases.txt)
if ! [[ $digest =~ ^sha256:[0-9a-f]{64}$ ]]; then
  echo "packaging/python/bases.txt has no digest for Python $python on $processor" >&2
  exit 1
fi
# The licences of Keelstead's files and of Python, whose LICENSE.txt also names
# those of its parts. The packages of the system have theirs in /usr/share/doc.
"$docker" build --platform "linux/$processor" --file packaging/python/Dockerfile --tag "keelstead-python:$python" \
  --label "org.opencontainers.image.source=${SOURCE:-}" --label "org.opencontainers.image.revision=${REVISION:-}" \
  --label "org.opencontainers.image.licenses=AGPL-3.0-only AND PSF-2.0" \
  --build-arg "BASE=docker.io/library/python@$digest" .
packaging/python/test.sh "keelstead-python:$python" "$python"
