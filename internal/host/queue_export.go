// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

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

// Called under both the agent and exclusive writer locks. Sweep only our
// host's private scratch directories. Never recursively remove unknown data.
func sweepQueueExports(parent, prefix string) error {
	entries, err := os.ReadDir(parent)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		suffix, ok := strings.CutPrefix(entry.Name(), prefix)
		if !ok || suffix == "" || len(suffix) > 10 || strings.Trim(suffix, "0123456789") != "" || !entry.IsDir() {
			continue
		}
		dir := filepath.Join(parent, entry.Name())
		if private(dir, true) != nil {
			continue
		}
		files, err := os.ReadDir(dir)
		if err != nil {
			return err
		}
		known := true
		for _, file := range files {
			switch file.Name() {
			case "queue.db", "queue.db-journal", "api_actions.jsonl", "SHA256SUMS":
				if private(filepath.Join(dir, file.Name()), false) != nil {
					known = false
				}
			default:
				known = false
			}
		}
		if !known {
			continue
		}
		for _, file := range files {
			if err = os.Remove(filepath.Join(dir, file.Name())); err != nil {
				return err
			}
		}
		if err = os.Remove(dir); err != nil {
			return err
		}
	}
	return nil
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
	if strings.HasPrefix(filepath.Base(out), ".queue-export-") {
		return errors.New("reserved staging name")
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
		prefix := ".queue-export-" + h.ID + "-"
		if e = sweepQueueExports(parent, prefix); e != nil {
			return e
		}
		tmp, e := os.MkdirTemp(parent, prefix)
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
