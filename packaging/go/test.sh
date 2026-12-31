#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
# Tests a built image under the limits that Keelstead gives a site:
# packaging/go/test.sh IMAGE
set -euo pipefail
cd "$(dirname "$0")/../.."
image=$1
docker=${DOCKER:-docker}
case ${PROCESSOR:-$(uname -m)} in x86_64 | amd64) processor=amd64 ;; *) processor=arm64 ;; esac
config=$("$docker" image inspect --format '{{.Config.User}} {{.Config.WorkingDir}} {{len .Config.Volumes}} {{len .Config.Entrypoint}} {{.Config.Cmd}}' "$image")
if [ "$config" != "65532:65532 /app 0 0 [/app/app]" ]; then
  echo "wrong user, folder, volumes or program: $config" >&2
  exit 1
fi
app=$(mktemp -d "$PWD/packaging/go/.test-XXXXXX")
trap 'rm -r "$app"' EXIT
chmod 0755 "$app"
CGO_ENABLED=0 GOOS=linux GOARCH=$processor go build -trimpath -o "$app/app" ./packaging/go/inside
limits=(--pull=never --network none --read-only --user 65532:65532 --init --cap-drop ALL --security-opt no-new-privileges
  --memory 256m --pids-limit 128 --tmpfs /tmp:rw,noexec,nosuid,nodev,size=32m,mode=1777 --volume "$app:/app:ro" --env GOMEMLIMIT=230MiB)
"$docker" run --rm "${limits[@]}" "$image" ./app
if ! "$docker" run --rm "${limits[@]}" "$image" ldd --version | grep -q GLIBC; then
  echo "another C library" >&2
  exit 1
fi
if [ "$("$docker" run --rm "${limits[@]}" "$image" cat /etc/debian_version)" != "$("$docker" run --rm "${limits[@]}" "$image" printenv DEBIAN_VERSION)" ]; then
  echo "another version of Debian than in bases.txt" >&2
  exit 1
fi
name=keelstead-go-test-$$
"$docker" run --detach --rm --name "$name" "${limits[@]}" "$image" ./app wait > /dev/null
before=$(date +%s)
"$docker" stop --time 20 "$name" > /dev/null
took=$(($(date +%s) - before))
if [ "$took" -gt 5 ]; then
  echo "stopping took $took seconds" >&2
  exit 1
fi
echo "Programs of Go: tested, stops in $took s"
