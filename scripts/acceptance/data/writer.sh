#!/bin/bash
# SPDX-License-Identifier: AGPL-3.0-only
set -euo pipefail
cd "$(dirname "$0")/../../.."
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
base=$PWD/scripts/acceptance/data
cat >"$tmp/files.json" <<JSON
{"Replace":{"$PWD/internal/agent/data_lab.go":"$base/bridge.txt","$PWD/internal/host/data_lab_test.go":"$base/writer.txt","$PWD/internal/host/data_schedule_test.go":"$base/schedule.txt"}}
JSON
go test -overlay="$tmp/files.json" -count=1 -run '^TestData(Writer|ExpiryWriter|Schedule)' -v ./internal/host "$@"
