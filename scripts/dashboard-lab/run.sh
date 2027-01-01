#!/bin/bash
# SPDX-License-Identifier: AGPL-3.0-only
# Run from a clean checkout after scripts/dashboard.py on an ARM64 lab machine.
set -euo pipefail
cd "$(dirname "$0")/../.."
lab=$PWD/scripts/dashboard-lab
out=$PWD/bin/dashboard-lab
mkdir -p "$out"
base=$(mktemp -d)
base=$(cd "$base" && pwd -P)
trap 'rm -rf "$base"' EXIT
cp web/test/fixtures/deployment-reads.json "$base/"
cp "$lab"/{browser.cjs,add-site.cjs,create-site.cjs,private-app.cjs,scheduler.cjs,backups.cjs,folders.cjs,updates.cjs,data.cjs,states.cjs,session.cjs,access.cjs,runtime.cjs,ops.cjs,files.cjs,ci.cjs,node.cjs,programs.cjs,admin.cjs,server-pages.cjs,static.cjs,schedules.cjs,protection.cjs,disk.cjs,tabs.cjs,start.sh,server.txt,ops.txt,files.txt,static.txt,ci.txt,schedules.txt,protection.txt,disk.txt,tools.txt} "$base/"
sed -n 's/^const Version = "\(v[0-9.rcdev-]*\)"$/\1/p' internal/agent/types.go > "$base/version"
grep -Eqx 'v[0-9]+\.[0-9]+\.[0-9]+(-(dev|rc)\.[0-9]+)?' "$base/version"
test -f cmd/keelstead-api/dist/manifest.json

# The overlay exists only in this test binary. Use the actual HTTP handlers,
# authorization and SQLite queue, with a deterministic host inspection fixture.
sed 's/package main/package agent/' cmd/keelstead-api/pages.go > "$base/pages.txt"
cp internal/management/session.go "$base/session.txt"
echo 'func LabHandler(f func(*Request)Response,p http.Handler) http.Handler { return previewHTTP(f,managementHTTP(sessionHTTP(f),p)) }' >> "$base/session.txt"
cat > "$base/overlay.json" <<END
{"Replace":{"$PWD/internal/management/session.go":"$base/session.txt","$PWD/internal/agent/lab_pages_test.go":"$base/pages.txt","$PWD/internal/agent/browser_test.go":"$base/server.txt","$PWD/internal/agent/browser_ops_test.go":"$base/ops.txt","$PWD/internal/agent/browser_files_test.go":"$base/files.txt","$PWD/internal/agent/browser_static_test.go":"$base/static.txt","$PWD/internal/agent/browser_ci_test.go":"$base/ci.txt","$PWD/internal/agent/browser_schedules_test.go":"$base/schedules.txt","$PWD/internal/agent/browser_protection_test.go":"$base/protection.txt","$PWD/internal/agent/browser_disk_test.go":"$base/disk.txt","$PWD/internal/agent/browser_tools_test.go":"$base/tools.txt","$PWD/internal/routing/dashboard_lab_test.go":"$lab/routes.txt"}}
END
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go test -c -overlay="$base/overlay.json" -o "$base/fixture" ./internal/agent
OUTPUT="$base/Caddyfile" go test -overlay="$base/overlay.json" -run '^TestLabConfig$' ./internal/routing

(
  cd "$base"
  npm pack playwright-core@1.66.0 --ignore-scripts --silent
  test "$(openssl dgst -sha512 -binary playwright-core-1.66.0.tgz | openssl base64 -A)" = 'VjAtmvoI0E5oNYeas7l4sVNybr2Q0fW67YLQGdXQgYvG4YV2DivtSDRaKnVuJuRYhqE6lBs/Mbq7B0FELupSjA=='
  tar xzf playwright-core-1.66.0.tgz
)
podman build -t localhost/keelstead-dashboard-lab "$lab"
# Each browser creates more than a page of jobs. Give both the same
# initial database so the mixed CLI and dashboard history stays testable.
jobs=()
for browser in ${KS_BROWSERS:-chromium firefox}; do
  podman run --rm --network=none -e KS_BROWSER="$browser" -e KS_ONLY="${KS_ONLY:-}" --shm-size=512m -v "$base:/lab:ro" -v "$out:/results" \
  -v "$PWD/cmd/keelstead-api/dist:/web:ro" localhost/keelstead-dashboard-lab bash /lab/start.sh &
  jobs+=($!)
done
failed=0
for job in "${jobs[@]}"; do wait "$job" || failed=1; done
exit $failed
