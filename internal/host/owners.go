// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"

	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/inventory"
)

// ManagementOwners says for every site and copy which production site it belongs
// to. Rights are given for production sites only.
//
// A site that was restored beside its original belongs to the original, as the
// inventory says, or the receipt of its backup for one from before schema 40. The
// name of the original is no proof: another site may have it by now. Without
// either, or from another server, the restored one is a site of its own, which
// only people with all sites can see.
func (m SiteManager) ManagementOwners(ctx context.Context) (map[string]string, error) {
	var rows []inventory.Owned
	var server string
	err := m.inventoryContext(ctx, false, func(db *inventory.Store, h inventory.Server) (err error) {
		server = h.ID
		rows, err = db.Owners(ctx)
		return err
	})
	if err != nil {
		return nil, err
	}
	out := make(map[string]string, len(rows))
	for _, r := range rows {
		out[r.ID] = r.Production
	}
	for _, r := range rows {
		if r.ID != r.Production || r.Server != server || r.Backup == "" {
			continue
		}
		from := r.Original
		if from == "" {
			receipt, err := m.readReceipt(r.Backup)
			if err != nil || receipt.ServerID != server || !backup.ValidID(receipt.Scope) {
				continue
			}
			from = receipt.Scope
		}
		if original := out[from]; original != "" {
			out[r.ID] = original
		}
	}
	// A staging copy of a restored site, and a restored site of a restored one.
	for id := range out {
		for range len(out) {
			next := out[out[id]]
			if next == "" || next == out[id] {
				break
			}
			out[id] = next
		}
	}
	return out, nil
}
