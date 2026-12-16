// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package engine

import (
	"github.com/keelstead/keelstead/internal/site"
	"github.com/moby/moby/api/types/container"
	"testing"
)

func TestSchedulerSlot(t *testing.T) {
	s := site.Site{ID: "prod"}
	owner := container.Summary{ID: "owner", Labels: map[string]string{"dev.keelstead.site": "prod", "dev.keelstead.role": "scheduler"}}
	other := container.Summary{ID: "other", Labels: map[string]string{"dev.keelstead.site": "other", "dev.keelstead.role": "scheduler"}}
	extra := container.Summary{ID: "renamed", Labels: owner.Labels}
	if schedulerSlot([]container.Summary{owner, other}, s, "owner") != nil || schedulerSlot([]container.Summary{other}, s, "") != nil {
		t.Fatal("unrelated production site interfered")
	}
	if schedulerSlot([]container.Summary{owner, extra}, s, "owner") == nil || schedulerSlot([]container.Summary{extra}, s, "") == nil || schedulerSlot(nil, s, "owner") == nil {
		t.Fatal("uncertain scheduler ownership")
	}
}
