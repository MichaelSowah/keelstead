// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

//go:build standin33

package inventory

import (
	"testing"

	"github.com/google/uuid"
)

func upgradeStandIn(t *testing.T, s *Store) {
	t.Helper()
	workerCheck(t, s.UpgradeStandIn(t.Context(), uuid.NewString()))
}
