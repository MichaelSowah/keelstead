// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

//go:build !standin31

package host

import (
	"context"
	"testing"
)

// upgradeInventory takes one step, as an operator does.
func upgradeInventory(t *testing.T, ctx context.Context, m SiteManager, to int, backup string) error {
	t.Helper()
	if to > 30 {
		t.Skip("schema 32 needs -tags standin31 until v0.4.3 is joined")
	}
	_, err := m.UpgradeInventoryTo(ctx, to, backup, nil, acceptUpgrade)
	return err
}
