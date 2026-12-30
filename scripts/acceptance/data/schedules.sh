#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
# The real programs with real systemd timers, in a disposable guest without a
# network: hourly and weekly runs, what a schedule deletes, a skipped run.
set -euo pipefail
cd "$(dirname "$0")/../../.."
tmp=$(mktemp -d)
guest=
cleanup(){
  if [[ -n "$guest" ]]; then podman rm -f "$guest" >/dev/null; fi
  rm -rf "$tmp"
}
trap cleanup EXIT
cat > "$tmp/key.go" <<'GO'
package main

import (
	"fmt"

	"filippo.io/age"
)

func main() {
	id, err := age.GenerateHybridIdentity()
	if err != nil {
		panic(err)
	}
	fmt.Println(id.Recipient())
}
GO
go run "$tmp/key.go" > "$tmp/public"
for name in keelstead keelstead-agent; do
  CGO_ENABLED=0 GOOS=linux GOARCH=${ARCH:-arm64} go build -o "$tmp/$name" "./cmd/$name"
done
guest=$(podman run -d --rm ${GUEST_NAME:+--name "$GUEST_NAME"} --network=none --systemd=always --pull=never "${GUEST_IMAGE:-localhost/keelstead-step-a:lab}")
state=
for _ in {1..60}; do
  state=$(podman exec "$guest" systemctl is-system-running 2>/dev/null || true)
  [[ $state == running || $state == degraded ]] && break
  sleep 1
done
[[ $state == running || $state == degraded ]] || { echo "the guest did not start: $state" >&2; exit 1; }
podman cp "$tmp/keelstead" "$guest:/usr/local/bin/keelstead"
podman cp "$tmp/keelstead-agent" "$guest:/usr/local/bin/keelstead-agent"
podman cp "$tmp/public" "$guest:/root/public"
podman cp scripts/acceptance/data/schedules.py "$guest:/root/schedules.py"
podman exec "$guest" python3 -I /root/schedules.py
