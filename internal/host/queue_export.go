// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
)

func syncFolder(dir string) error {
	f, e := os.Open(dir)
	if e != nil {
		return e
	}
	return errors.Join(f.Sync(), f.Close())
}
func (m SiteManager) ExportQueue(ctx context.Context, out string) error {
	if err := m.supported(); err != nil {
		return err
	}
	l := m.host
	parent := filepath.Dir(out)
	real, err := filepath.EvalSymlinks(parent)
	if err != nil || real != parent || !filepath.IsAbs(out) || filepath.Clean(out) != out || private(parent, true) != nil {
		return errors.New("choose a new absolute directory inside a private 0700 directory")
	}
	if _, err = os.Lstat(out); !os.IsNotExist(err) {
		return errors.New("output must not exist")
	}
	if l == production {
		if err = checkAPIOff(ctx); err != nil {
			return err
		}
	}
	if err = private(l.run, true); err != nil {
		return err
	}
	singleton, err := lock(l.run)
	if err != nil {
		return errors.New("stop the agent before exporting")
	}
	defer singleton.Close()
	guard, err := l.admitWriter(WithWaitReporter(asCaller(ctx, exclusive), func(reason string) error {
		if reason == "admission" {
			return nil
		}
		return errors.New("host busy")
	}))
	if err != nil {
		return err
	}
	defer guard.Close()
	return m.inventoryContext(ctx, false, func(db *inventory.Store, h inventory.Server) error {
		// We already hold the exclusive writer. A pre-admission scan would
		// mistake our own ticket for a competing operation.
		if err = checkInventorySettled(db); err != nil {
			return err
		}
		id, e := db.InventoryID()
		if e != nil {
			return e
		}
		if err = private(l.key(), false); err != nil {
			return err
		}
		key, e := os.ReadFile(l.key())
		if e != nil {
			return e
		}
		defer clear(key)
		tmp, e := os.MkdirTemp(parent, ".queue-export-")
		if e != nil {
			return e
		}
		defer os.RemoveAll(tmp)
		if e = agent.ExportFour(ctx, filepath.Join(l.data, "queue.db"), tmp, h.ID, id, key); e != nil {
			return e
		}
		if e = syncFolder(tmp); e != nil {
			return e
		}
		if e = renameNew(tmp, out); e != nil {
			return e
		}
		return syncFolder(parent)
	})
}
