// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"

	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/inventory"
)

// Archive hashing and terminal input can take an arbitrarily long time.
// Check the file identities again under the exclusive writer instead of
// holding up an emergency rollback for either step.
type upgradeFile struct {
	dev, ino          uint64
	size              int64
	modified, changed unix.Timespec
}

func upgradeIdentity(path string) (upgradeFile, error) {
	if err := private(path, false); err != nil {
		return upgradeFile{}, err
	}
	var st unix.Stat_t
	if err := unix.Lstat(path, &st); err != nil {
		return upgradeFile{}, err
	}
	return upgradeFile{uint64(st.Dev), uint64(st.Ino), st.Size, st.Mtim, st.Ctim}, nil
}

func (l layout) checkUpgradeIdle(ctx context.Context, db *inventory.Store) error {
	dir := filepath.Join(l.data, ".admission")
	gate, err := gateLock(ctx, dir)
	if err == nil {
		tickets, scanErr := liveTickets(dir)
		gate.Close()
		if scanErr != nil {
			return scanErr
		}
		for _, t := range tickets {
			if t.active || t.copying {
				return fmt.Errorf("inventory upgrade refused: active %s operation", t.kind)
			}
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	if err := db.BackupReady(""); err != nil {
		return err
	}
	pending, err := db.InterruptedRequests()
	if err != nil {
		return err
	}
	if len(pending) > 0 {
		return errors.New("unfinished request journal: inspect agent jobs before upgrading")
	}
	return nil
}

// UpgradeInventory upgrades schema 25 only. Both callbacks run without
// admission or an open inventory. A repeat on 26 needs neither callback.
func (m SiteManager) UpgradeInventory(ctx context.Context, id string, askID func() (string, error), confirm func(Receipt) error) (bool, error) {
	var server, identity string
	var original upgradeFile
	var current bool
	ctx = WithWaitReporter(asCaller(ctx, exclusive), func(reason string) error {
		if reason == "admission" {
			return nil
		}
		return fmt.Errorf("inventory upgrade refused: %s", reason)
	})
	preflight := func(db *inventory.Store, h inventory.Server) error {
		v, err := db.NodeUpgradeState()
		if err != nil {
			return err
		}
		if v == inventory.NodeSchemaVersion {
			current = true
			return nil
		}
		if err = m.host.checkUpgradeIdle(ctx, db); err != nil {
			return err
		}
		server = h.ID
		identity, err = db.InventoryID()
		if err != nil {
			return err
		}
		original, err = upgradeIdentity(m.host.database())
		return err
	}
	err := m.inventoryContext(ctx, false, preflight)
	if inventory.NeedsRollback(err) {
		// A killed rebuild may have spilled pages to disk. Let SQLite undo it
		// under exclusive admission, then start ordinary preflight from scratch.
		if err = m.inventoryContext(ctx, true, func(*inventory.Store, inventory.Server) error { return nil }); err != nil {
			return false, err
		}
		err = m.inventoryContext(ctx, false, preflight)
	}
	if err != nil || current {
		return false, err
	}
	if id == "" && askID != nil {
		id, err = askID()
		if err != nil {
			return false, err
		}
	}
	if !backup.ValidID(id) {
		return false, errors.New("a full host backup UUID is required")
	}
	r, err := m.readReceipt(id)
	if err != nil {
		return false, err
	}
	if r.Scope != "host" || r.ServerID != server || r.Completed.IsZero() {
		return false, errors.New("upgrade requires a complete host backup from this server")
	}
	path := filepath.Join(m.host.backups(), id, backup.Archive)
	archive, err := upgradeIdentity(path)
	if err != nil {
		return false, err
	}
	if err = checkArchive(ctx, path, r); err != nil {
		return false, err
	}
	if err = m.inventoryContext(ctx, false, func(db *inventory.Store, _ inventory.Server) error {
		return checkBackupInventory(ctx, db, r)
	}); err != nil {
		return false, err
	}
	if confirm == nil {
		return false, errors.New("interactive confirmation required")
	}
	if err = confirm(r); err != nil {
		return false, err
	}

	err = m.inventoryContext(ctx, true, func(db *inventory.Store, h inventory.Server) error {
		v, err := db.NodeUpgradeState()
		if err != nil {
			return err
		}
		inv, err := db.InventoryID()
		if err != nil {
			return err
		}
		if h.ID != server || inv != identity {
			return errors.New("host inventory replaced during confirmation")
		}
		if v == inventory.NodeSchemaVersion {
			current = true
			return nil
		}
		now, err := upgradeIdentity(m.host.database())
		if err != nil {
			return err
		}
		if err = checkBackupInventory(ctx, db, r); err != nil {
			return err
		}
		if now != original {
			return errors.New("inventory changed during confirmation, check the recovery point and retry")
		}
		receipt, err := m.readReceipt(id)
		if err != nil {
			return err
		}
		file, err := upgradeIdentity(path)
		if err != nil {
			return err
		}
		if receipt != r || file != archive {
			return errors.New("verified backup changed during confirmation")
		}
		return db.UpgradeNodeSchema(ctx)
	})
	return err == nil && !current, err
}
