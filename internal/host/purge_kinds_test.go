// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/inventory"
)

// A started step whose resource is gone counts as done. That holds only for a
// kind that this program searches for. Otherwise nobody looked, and the
// deletion would end with the resource still there.
func TestPurgeKindsNobodySearches(t *testing.T) {
	step := func(kind string) inventory.PurgeStep {
		return inventory.PurgeStep{Kind: kind, Digest: strings.Repeat("1", 64)}
	}
	last := []purgeAction{{step: step("inventory")}}
	for kind, known := range map[string]bool{
		"uploads": true, "static": true, "database": true, "role": true, "hba": true, "schedule": true,
		// The steps that delete these come later in v0.4.7. Whoever adds one
		// searches for the resource and adds the kind to purgeKinds.
		"trash": false, "sftp_user": false, "future": false,
	} {
		state := inventory.PurgeState{Steps: []inventory.PurgeStep{step(kind), step("inventory")}, Count: 2}
		if _, err := alignActions(state, last); err == nil {
			t.Error("passed over a planned step:", kind)
		}
		state.Started = true
		actions, err := alignActions(state, last)
		if known && (err != nil || len(actions) != 2) {
			t.Error(kind, actions, err)
		}
		if !known && (err == nil || !strings.Contains(err.Error(), kind)) {
			t.Error("counted as done:", kind, err)
		}
	}
}
