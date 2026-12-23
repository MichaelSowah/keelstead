// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/inventory"
)

func checkBackupInventory(ctx context.Context, db *inventory.Store, r Receipt) error {
	if r.InventorySHA256 == "" {
		return fmt.Errorf("backup %s has no inventory digest, take a new full backup", r.ID)
	}
	digest, err := db.InventoryDigest(ctx)
	if err != nil {
		return err
	}
	if digest != r.InventorySHA256 {
		return fmt.Errorf("inventory changed since backup %s was captured, take a new full backup", r.ID)
	}
	return nil
}

// A backup can write to the inventory after its own capture. Publishing
// retirement coverage adds rows from schema 27, and FinishRequest changes a
// queued backup's journal entry from started to succeeded. Before each write,
// check for intervening changes under the writer. Only then can the digest
// after it represent the recovery point. Coverage authentication excludes
// this receipt field.
func (m SiteManager) pendingBackupReceipt(ctx context.Context, db *inventory.Store, id string) *Receipt {
	r, err := m.readReceipt(id)
	if err != nil || r.Scope != "host" || checkBackupInventory(ctx, db, r) != nil {
		return nil
	}
	return &r
}

func (m SiteManager) finishBackupReceipt(ctx context.Context, db *inventory.Store, r Receipt) error {
	dir, err := lock(filepath.Join(m.host.backups(), r.ID))
	if err != nil {
		return err
	}
	defer dir.Close()
	_, err = m.host.refreshReceipt(ctx, db, dir, r)
	return err
}

// The caller holds the writer and has locked dir, the published archive.
// This is optional upgrade evidence. If interrupted or out of space, the
// original receipt remains valid for verification and restore but its old
// digest cannot authorize a schema upgrade.
func (l layout) refreshReceipt(ctx context.Context, db *inventory.Store, dir *os.File, r Receipt) (Receipt, error) {
	digest, err := db.InventoryDigest(ctx)
	if err != nil {
		return r, err
	}
	if digest == r.InventorySHA256 {
		return r, nil
	}
	next := r
	next.InventorySHA256 = digest
	data, err := json.Marshal(next)
	if err != nil {
		return r, err
	}
	// Prune requires exactly two files in an archive directory. Stage outside
	// it so even SIGKILL leaves only ordinary recoverable capture scratch.
	tmp, guard, err := l.scratch()
	if err != nil {
		return r, err
	}
	defer guard.Close()
	defer os.RemoveAll(tmp)
	staged := filepath.Join(tmp, "receipt.json")
	if err = writeNew(staged, data); err != nil {
		return r, err
	}
	if err = os.Rename(staged, filepath.Join(l.backups(), r.ID, "receipt.json")); err != nil {
		return r, err
	}
	// The new receipt is in place even if this sync fails.
	return next, dir.Sync()
}

// Publish retirement coverage and carry a still current digest across it.
func (l layout) publishCoverage(ctx context.Context, m *backup.Manifest, dir *os.File, r Receipt) (Receipt, error) {
	if m.Coverage == nil || len(m.Coverage.Targets) == 0 || r.InventorySHA256 == "" {
		return r, l.recordArchiveCoverage(ctx, m, r)
	}
	db, err := inventory.Open(l.database(), true)
	if err != nil {
		return r, err
	}
	defer db.Close()
	current := checkBackupInventory(ctx, db, r) == nil
	if err = l.recordArchiveCoverage(ctx, m, r); err != nil || !current {
		return r, err
	}
	// A missing freshness proof only disqualifies the backup for upgrade.
	r, _ = l.refreshReceipt(ctx, db, dir, r)
	return r, nil
}
