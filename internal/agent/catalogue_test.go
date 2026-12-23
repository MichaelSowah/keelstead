// SPDX-License-Identifier: AGPL-3.0-only
package agent

import (
	"context"
	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/management"
	"strings"
	"testing"
)

type catalogueHost struct {
	*readHost
	items []management.CatalogueRow
}

func (h *catalogueHost) ManagementCatalogue(ctx context.Context, id string, keep int) ([]management.CatalogueRow, string, string, error) {
	if h.during != nil {
		h.during()
	}
	return h.items, h.binding.Inventory, "missing", nil
}
func (h *catalogueHost) ManagementBackupCapacity(ctx context.Context) (management.BackupCapacity, error) {
	return management.BackupCapacity{Ready: true}, nil
}
func TestCatalogueReads(t *testing.T) {
	l, h, r := readLab(t)
	backend := &catalogueHost{h, make([]management.CatalogueRow, 26)}
	for i := range backend.items {
		backend.items[i].ID = uuid.NewString()
	}
	l.queue.host = backend
	r.Action = "catalogue"
	r.Target = h.binding.Environment
	page := l.check(r, "catalogue").Catalogue
	if page.Total != 26 || len(page.Items) != 25 || page.NextCursor == "" {
		t.Fatal(page)
	}
	r.Cursor = page.NextCursor
	last := l.check(r, "catalogue").Catalogue
	if len(last.Items) != 1 || last.NextCursor != "" || last.Items[0].ID != backend.items[25].ID {
		t.Fatal(last)
	}
	other := r
	other.Target = uuid.NewString()
	l.check(other, "invalid")
	other.Target = ""
	other.Action = "host_catalogue"
	l.check(other, "invalid")
	other = r
	other.Session = ""
	l.check(other, "session")
	other = r
	other.Origin = "https://elsewhere.test"
	l.check(other, "origin")
	backend.items[0].State = "changed"
	l.check(r, "invalid")
	r.Target, r.Cursor, r.Action = "", "", "backup_capacity"
	if !l.check(r, "backup_capacity").BackupCapacity.Ready {
		t.Fatal("capacity")
	}
	r.Action, r.View = "retention", "2"
	r.Cursor = l.check(r, "retention").Catalogue.NextCursor
	r.View = "3"
	l.check(r, "invalid")
	r.Cursor = ""
	backend.items[0].ID = strings.Repeat("x", management.MaxFrame)
	l.check(r, "unavailable")
	backend.items = nil
	h.during = func() { l.at = l.at.Add(idleLife) }
	l.check(r, "session")
}
