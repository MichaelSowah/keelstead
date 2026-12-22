#!/bin/bash
# SPDX-License-Identifier: AGPL-3.0-only
set -euo pipefail
cd "$(dirname "$0")/../../.."
go test -count=1 -run '^Test(QueueSixLanes|DataRecovery|UnfinishedSQL|DataSwap|BackgroundCaptureLimits|ConcurrentClaims|DataAdmission|IndependentLimits)$' -v ./internal/agent
