// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

//go:build !standin31

package inventory

import (
	"testing"

	"github.com/google/uuid"
)

func upgradeStandIn(t *testing.T, _ *Store) {
	t.Helper()
	t.Skip("schema 32 needs -tags standin31 until v0.4.3 is joined")
}

// Without the test tag, nothing can reach schema 32.
func TestRoutingUpgradeWaits(t *testing.T) {
	s, _, _ := setupFixture(t, 30)
	if err := s.UpgradeRoutingSchema(t.Context(), uuid.NewString()); err == nil {
		t.Fatal("skipped schema 31")
	}
	checkNodeVersion(t, s.db, 30)
}
