// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

//go:build !standin33

package inventory

import (
	"testing"

	"github.com/google/uuid"
)

func upgradeStandIn(t *testing.T, _ *Store) {
	t.Helper()
	t.Skip("schema 34 needs -tags standin33 until v0.4.5 is joined")
}

// Without the test tag, nothing can reach schema 34.
func TestCIUpgradeWaits(t *testing.T) {
	s, _, _ := setupFixture(t, 32)
	if err := s.UpgradeCISchema(t.Context(), uuid.NewString()); err == nil {
		t.Fatal("skipped schema 33")
	}
	checkNodeVersion(t, s.db, 32)
}
