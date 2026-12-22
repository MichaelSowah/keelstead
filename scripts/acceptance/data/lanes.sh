#!/bin/bash
# SPDX-License-Identifier: AGPL-3.0-only
set -euo pipefail
cd "$(dirname "$0")/../../.."
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
printf '{"Replace":{"%s/internal/agent/executor_lanes_test.go":"%s/scripts/acceptance/data/lanes.txt"}}\n' "$PWD" "$PWD" >"$tmp/test.json"
go test -overlay="$tmp/test.json" -count=1 -run '^TestQueueSixLanes$' -v ./internal/agent
