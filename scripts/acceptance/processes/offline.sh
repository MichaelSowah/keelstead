#!/bin/bash
# SPDX-License-Identifier: AGPL-3.0-only
# PostgreSQL, export capacity, crash and archive checks on Linux ARM64.
set -euo pipefail
cd "$(dirname "$0")/../../.."
build=$(mktemp -d)
build=$(cd "$build" && pwd -P)
trap 'rm -rf "$build"' EXIT
printf '{"Replace":{"%s/internal/host/lab_secret_test.go":"%s/scripts/acceptance/processes/archive.txt"}}\n' "$PWD" "$PWD" >"$build/archive.json"
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go test -c -overlay="$build/archive.json" ./internal/host -o "$build/host.test"
podman run --rm --init --network=none --pull=never --user root -e KS_MEASURE_HISTORY=1 -e KEELSTEAD_TEST_BACKUP_LAB=1 -e KS_TEST_QUEUE_TMPFS=/queue-export-lab --tmpfs /queue-export-lab:rw,size=32768,mode=700 \
  -v "$build:/build:ro" --entrypoint bash docker.io/library/postgres:16 -ce '
    test -f /run/.containerenv && test "$(ls /sys/class/net)" = lo || exit 1
    export PATH=/usr/lib/postgresql/16/bin:$PATH
    postgres --version
    runuser -u postgres -- initdb -A trust -D /tmp/cluster >/dev/null
    mkdir -p /etc/postgresql/16/main
    cp -p /tmp/cluster/pg_hba.conf /etc/postgresql/16/main/
    runuser -u postgres -- pg_ctl -D /tmp/cluster -l /tmp/pg.log -o "-c hba_file=/etc/postgresql/16/main/pg_hba.conf -c listen_addresses= " -w start
    /build/host.test -test.run "^Test(RollbackDeadWriter|BusyPostgresBackup|BusyUploadPromotion|BackupPreemptionLab|Node|Deployment|SafetyDecisionCrash|QueuedMigrationCrash|QueuedMigrationPromotion|SnapshotPostgresRestore|Purge|HandoffCrash|InventoryRecovery|Dashboard|NodePostgresUpgrade|QueueExportOffline|Retirement)" -test.v
  '
