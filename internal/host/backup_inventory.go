// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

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

// Through schema 26 a queued backup has one inventory write after capture:
// FinishRequest changes its own journal entry from started to succeeded.
// Check for intervening writes under the writer before that commit.
// Only then can its post-commit digest represent the recovery point.
// Schema 27 may also publish historical coverage. Leave that snapshot
// digest unchanged. Coverage authentication excludes this receipt field.
func (m SiteManager) pendingBackupReceipt(ctx context.Context, db *inventory.Store, id string) *Receipt {
	r, err := m.readReceipt(id)
	if err != nil || r.Scope != "host" || checkBackupInventory(ctx, db, r) != nil {
		return nil
	}
	return &r
}

// This is optional upgrade evidence. If interrupted or out of space, the
// original receipt remains valid for verification and restore but its old
// digest cannot authorize a schema upgrade.
func (m SiteManager) finishBackupReceipt(ctx context.Context, db *inventory.Store, r Receipt) error {
	digest, err := db.InventoryDigest(ctx)
	if err != nil {
		return err
	}
	r.InventorySHA256 = digest
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	// Prune requires exactly two files in an archive directory. Stage outside
	// it so even SIGKILL leaves only ordinary recoverable capture scratch.
	tmp, guard, err := m.host.scratch()
	if err != nil {
		return err
	}
	defer guard.Close()
	defer os.RemoveAll(tmp)
	staged := filepath.Join(tmp, "receipt.json")
	if err = writeNew(staged, data); err != nil {
		return err
	}
	dest := filepath.Join(m.host.backups(), r.ID)
	dir, err := lock(dest)
	if err != nil {
		return err
	}
	defer dir.Close()
	if err = os.Rename(staged, filepath.Join(dest, "receipt.json")); err != nil {
		return err
	}
	return dir.Sync()
}
