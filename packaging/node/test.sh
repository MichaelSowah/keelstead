#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
# Tests a built image under the limits that Keelstead gives a site:
# packaging/node/test.sh IMAGE NODE-VERSION
set -euo pipefail
cd "$(dirname "$0")/../.."
image=$1 node=$2
docker=${DOCKER:-docker}
config=$("$docker" image inspect --format '{{.Config.User}} {{.Config.WorkingDir}} {{len .Config.Volumes}} {{len .Config.Entrypoint}} {{.Config.Cmd}}' "$image")
if [ "$config" != "65532:65532 /app 0 0 [node]" ]; then
  echo "wrong user, folder, volumes or program: $config" >&2
  exit 1
fi
limits=(--pull=never --network none --read-only --user 65532:65532 --init --cap-drop ALL --security-opt no-new-privileges
  --memory 512m --pids-limit 128 --tmpfs /tmp:rw,noexec,nosuid,nodev,size=32m,mode=1777 --volume "$PWD/packaging/node:/app:ro")
"$docker" run --rm "${limits[@]}" "$image" node inside.mjs "$node"
# A program that ignores the signal to stop still stops at once, because the
# init program is the first one and not Node.js.
name=keelstead-node-test-$$
"$docker" run --detach --rm --name "$name" "${limits[@]}" "$image" node -e 'setInterval(() => {}, 1000)' > /dev/null
before=$(date +%s)
"$docker" stop --time 20 "$name" > /dev/null
took=$(($(date +%s) - before))
if [ "$took" -gt 5 ]; then
  echo "stopping took $took seconds" >&2
  exit 1
fi
echo "Node.js $node: tested, stops in $took s"
