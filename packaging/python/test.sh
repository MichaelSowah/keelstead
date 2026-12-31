#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
# Tests a built image under the limits that Keelstead gives a site:
# packaging/python/test.sh IMAGE PYTHON-VERSION
set -euo pipefail
cd "$(dirname "$0")/../.."
image=$1 python=$2
docker=${DOCKER:-docker}
config=$("$docker" image inspect --format '{{.Config.User}} {{.Config.WorkingDir}} {{len .Config.Volumes}} {{len .Config.Entrypoint}} {{.Config.Cmd}}' "$image")
if [ "$config" != "65532:65532 /app 0 0 [python3]" ]; then
  echo "wrong user, folder, volumes or program: $config" >&2
  exit 1
fi
app=$(mktemp -d "$PWD/packaging/python/.test-XXXXXX")
trap 'rm -r "$app"' EXIT
chmod 0755 "$app"
mkdir -p "$app/python_packages/bin" "$app/python_packages/from_pth"
cp packaging/python/inside.py "$app/"
echo 'x = 1' > "$app/python_packages/keelstead_sample.py"
echo from_pth > "$app/python_packages/sample.pth"
printf '#!/usr/local/bin/python3\nprint("sample")\n' > "$app/python_packages/bin/sample"
chmod -R a+rX "$app"
chmod 0755 "$app/python_packages/bin/sample"
limits=(--pull=never --network none --read-only --user 65532:65532 --init --cap-drop ALL --security-opt no-new-privileges
  --memory 512m --pids-limit 128 --tmpfs /tmp:rw,noexec,nosuid,nodev,size=32m,mode=1777 --volume "$app:/app:ro")
"$docker" run --rm "${limits[@]}" "$image" python3 inside.py "$python"
if [ "$("$docker" run --rm "${limits[@]}" "$image" sample)" != sample ]; then
  echo "a program of a package does not start by its name" >&2
  exit 1
fi
# Python stops at once, because the init program is the first one.
name=keelstead-python-test-$$
"$docker" run --detach --rm --name "$name" "${limits[@]}" "$image" python3 -c 'import time; time.sleep(1000)' > /dev/null
before=$(date +%s)
"$docker" stop --time 20 "$name" > /dev/null
took=$(($(date +%s) - before))
if [ "$took" -gt 5 ]; then
  echo "stopping took $took seconds" >&2
  exit 1
fi
echo "Python $python: tested, stops in $took s"
