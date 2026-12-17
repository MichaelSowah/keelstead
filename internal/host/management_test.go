// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"context"
	"testing"

	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/routing"
)

func TestOffUnitStatus(t *testing.T) {
	for _, tc := range []struct {
		active, file string
		warn         bool
	}{
		{"active", "disabled", true}, {"active", "static", true}, {"inactive", "enabled", true},
		{"inactive", "enabled-runtime", true}, {"activating", "static", true}, {"inactive", "disabled", false},
		{"inactive", "static", false}, {"", "", true},
	} {
		err := offUnitStatus(socketUnit, "LoadState=loaded\nActiveState="+tc.active+"\nUnitFileState="+tc.file+"\n")
		if (err != nil) != tc.warn {
			t.Fatal(tc, err)
		}
	}
}

// Used at the interruption points of the route, lifecycle and one-off
// command tests. The caller then runs normal customer reconciliation.
func disableDuringRepair(t *testing.T, m SiteManager, file []byte, alternatives int) {
	t.Helper()
	must(t, m.withInventory(true, func(db *inventory.Store, h inventory.Server) error {
		if requireSettled(db) == nil {
			t.Fatal("expected pending operation")
		}
		err := disableRoutes(t.Context(), db, h, func(_ context.Context, base routing.Config, id string, on bool, _ func(context.Context) error, pending ...routing.Config) error {
			if id != h.ID || on || len(pending) != alternatives {
				t.Fatalf("wrong recovery options %v %d", on, len(pending))
			}
			for _, c := range append(pending, base) {
				if bytes.Equal(c.File, file) {
					return nil
				}
			}
			t.Fatal("did not recognize interrupted customer file")
			return nil
		})
		if requireSettled(db) == nil {
			t.Fatal("disable completed customer work")
		}
		return err
	}))
}
