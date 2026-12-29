#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
# Tests a built image under the limits that Keelstead gives a site:
# packaging/php/test.sh IMAGE PHP-VERSION [more options for docker run]
set -euo pipefail
cd "$(dirname "$0")/../.."
image=$1 php=$2
shift 2
docker=${DOCKER:-docker}
config=$("$docker" image inspect --format '{{.Config.User}} {{.Config.WorkingDir}} {{len .Config.Volumes}}' "$image")
if [ "$config" != "65532:65532 /app 0" ]; then
  echo "wrong user, folder or volumes: $config" >&2
  exit 1
fi
"$docker" run --rm --pull=never --network none --read-only --user 65532:65532 \
  --cap-drop ALL --security-opt no-new-privileges --memory 256m --pids-limit 128 \
  --tmpfs /tmp:rw,noexec,nosuid,nodev,size=32m,mode=1777 \
  --volume "$PWD/packaging/php:/test:ro" --volume "$PWD/internal/engine:/engine:ro" \
  "$@" --entrypoint bash "$image" /test/inside.sh "$php"
