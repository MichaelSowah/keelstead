// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"time"

	"golang.org/x/sys/unix"

	"github.com/keelstead/keelstead/internal/agent"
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
			if t.active || t.copying || t.working {
				return fmt.Errorf("inventory upgrade refused: active %s operation", t.kind)
			}
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	return checkInventorySettled(db)
}

func checkInventorySettled(db *inventory.Store) error {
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
	return m.UpgradeInventoryTo(ctx, inventory.NodeSchemaVersion, id, askID, confirm)
}

func (m SiteManager) UpgradeInventoryTo(ctx context.Context, target int, id string, askID func() (string, error), confirm func(Receipt) error) (bool, error) {
	if target < inventory.NodeSchemaVersion || target > inventory.NewestVersion {
		return false, errors.New("unsupported inventory upgrade")
	}
	state := func(db *inventory.Store) (int, error) {
		check := db.NodeUpgradeState
		if target > inventory.NodeSchemaVersion {
			check = func() (int, error) { return db.PurgeUpgradeState(ctx) }
		}
		v, e := check()
		if e == nil && v > target {
			return 0, errors.New("inventory downgrade requires offline recovery")
		}
		if e == nil && target > inventory.PurgeSchemaVersion && v < target-1 {
			return 0, fmt.Errorf("inventory schema %d: run keelstead inventory upgrade --to=%d first", v, target-1)
		}
		return v, e
	}
	var queuePresent bool
	checkQueue := func(fn func() error) error {
		if target == inventory.NodeSchemaVersion {
			return fn()
		}
		path := filepath.Join(m.host.data, "queue.db")
		// A CLI-only installation may never have started the agent.
		if _, err := os.Lstat(path); os.IsNotExist(err) {
			if queuePresent {
				return errors.New("queue disappeared during confirmation")
			}
			return fn()
		}
		queuePresent = true
		return agent.WithIdleQueue(ctx, path, fn)
	}
	fresh := func(r Receipt) error {
		if target > inventory.NodeSchemaVersion {
			age := time.Since(r.Completed)
			if age < 0 || age > 24*time.Hour {
				return fmt.Errorf("schema %d requires a verified full backup from the last 24 hours", target)
			}
		}
		return nil
	}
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
		v, err := state(db)
		if err != nil {
			return err
		}
		if v == target {
			current = true
			return nil
		}
		if err = m.host.checkUpgradeIdle(ctx, db); err != nil {
			return err
		}
		if err = checkQueue(func() error { return nil }); err != nil {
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
	if err = fresh(r); err != nil {
		return false, err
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
		v, err := state(db)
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
		if v == target {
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
		if !reflect.DeepEqual(receipt, r) || file != archive {
			return errors.New("verified backup changed during confirmation")
		}
		if target > inventory.NodeSchemaVersion {
			if err = fresh(r); err != nil {
				return err
			}
			committed := false
			err = checkQueue(func() error {
				upgrade := db.UpgradePurgeSchema
				switch target {
				case inventory.FolderSchemaVersion:
					upgrade = db.UpgradeFolderSchema
				case inventory.SetupSchemaVersion:
					upgrade = db.UpgradeSetupSchema
				case inventory.DatabasesSchemaVersion:
					upgrade = db.UpgradeDatabasesSchema
				case inventory.ServingSchemaVersion:
					upgrade = db.UpgradeServingSchema
				case inventory.RoutingSchemaVersion:
					upgrade = db.UpgradeRoutingSchema
				case inventory.FilesSchemaVersion:
					upgrade = db.UpgradeFilesSchema
				case inventory.CISchemaVersion:
					upgrade = db.UpgradeCISchema
				case inventory.ProtectionSchemaVersion:
					upgrade = db.UpgradeProtectionSchema
				case inventory.NodeFilesSchemaVersion:
					upgrade = db.UpgradeNodeFilesSchema
				case inventory.StaticFilesSchemaVersion:
					upgrade = db.UpgradeStaticFilesSchema
				case inventory.TypesSchemaVersion:
					upgrade = db.UpgradeTypesSchema
				case inventory.AppsSchemaVersion:
					upgrade = db.UpgradeAppsSchema
				case inventory.ServerSchemaVersion:
					upgrade = db.UpgradeServerSchema
				}
				if e := upgrade(ctx, id); e != nil {
					return e
				}
				committed = true
				return nil
			})
			if err != nil && committed {
				return fmt.Errorf("schema %d committed, verify agent queue before resuming: %w", target, err)
			}
			return err
		}
		return db.UpgradeNodeSchema(ctx)
	})
	return err == nil && !current, err
}
