// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"

	"github.com/keelstead/keelstead/internal/database"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/postgres"
	"github.com/keelstead/keelstead/internal/site"
)

type snapshotKey struct{}
type snapshot struct {
	guard                *admission
	data, path, identity string
	inventorySHA256      string
	settings, hba        []byte
	request              string
	pins                 []*os.File
}

func captureSnapshot(ctx context.Context) *snapshot {
	s, _ := ctx.Value(snapshotKey{}).(*snapshot)
	return s
}

// Never wait in the ordinary ticket line to finish a capture. A waiter
// ahead of us can itself depend on releasing this slot. Only the physical
// writer is needed for scratch creation, publication and journal completion.
func (p *snapshot) takeWriter(ctx context.Context) error {
	if p == nil || p.guard.writer != nil {
		return nil
	}
	f, err := gateLock(ctx, p.data)
	if err == nil {
		p.guard.writer = f
	}
	return err
}
func (p *snapshot) dropWriter() {
	if p != nil && p.guard.writer != nil {
		p.guard.writer.Close()
		p.guard.writer = nil
	}
}
func (p *snapshot) validate() error {
	if p == nil {
		return nil
	}
	file, err := os.Lstat(p.guard.path)
	if err != nil {
		return err
	}
	owned, err := p.guard.owner.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(file, owned) {
		return errors.New("capture ownership changed")
	}
	db, err := inventory.Open((layout{data: p.data}).database(), true)
	if err != nil {
		return err
	}
	defer db.Close()
	id, err := db.InventoryID()
	if err != nil {
		return err
	}
	if id != p.identity {
		return errors.New("capture inventory changed")
	}
	return nil
}

func (l layout) scratch() (string, *os.File, error) {
	tmp, err := os.MkdirTemp(l.backups(), ".capture-")
	if err != nil {
		return "", nil, err
	}
	guard, err := lock(tmp)
	if err != nil {
		os.Remove(tmp)
		return "", nil, err
	}
	return tmp, guard, nil
}

func (m SiteManager) snapshotBackup(ctx context.Context, live *inventory.Store, h inventory.Server, domain, version string) (r Receipt, err error) {
	l := m.host
	owner := ctx.Value(captureKey{}).(*captureOwner)
	if err = l.cleanCaptures(); err != nil {
		return
	}
	if err = l.captureSpace(ctx); err != nil {
		return
	}
	tmp, guard, err := l.scratch()
	if err != nil {
		return
	}
	defer guard.Close()
	defer os.RemoveAll(tmp)
	p := &snapshot{guard: owner.guard, data: l.data, path: filepath.Join(tmp, "inventory.db"), request: live.RequestID()}
	// The live file and VACUUM INTO snapshot have different page layouts.
	// Bind the receipt to the source while the same writer still owns both
	// reads. Changes during the copy must not enter this capture digest.
	if domain == "" {
		p.inventorySHA256, err = live.InventoryDigest(ctx)
		if err != nil {
			return
		}
	}
	if err = live.Snapshot(ctx, p.path); err != nil {
		return
	}
	if err = os.Chmod(p.path, 0600); err != nil {
		return
	}
	db, err := inventory.Open(p.path, true)
	if err != nil {
		return
	}
	defer db.Close()
	if p.identity, err = db.InventoryID(); err != nil {
		return
	}
	var items []site.Site
	if domain != "" {
		s, e := db.Site(domain)
		if e != nil {
			return r, e
		}
		items = []site.Site{s}
	} else {
		if items, err = db.Sites(); err != nil {
			return
		}
		retired, e := db.Retired()
		if e != nil {
			return r, e
		}
		items = append(items, retired...)
		if p.settings, err = os.ReadFile(l.settings()); err != nil {
			return
		}
		if l == production {
			if p.hba, err = os.ReadFile(postgres.HBAPath); err != nil {
				return
			}
		}
	}
	if err = p.guard.detach(ctx, items); err != nil {
		return
	}
	defer func() {
		// FinishRequest uses the live inventory only after reacquiring the writer.
		if p.request != "" {
			err = errors.Join(err, p.takeWriter(context.Background()))
		}
		for _, pin := range p.pins {
			pin.Close()
		}
	}()
	ctx = context.WithValue(ctx, snapshotKey{}, p)
	r, err = m.captureLocked(ctx, db, h, domain, version, "")
	if err != nil && !storageError(err) && domain == "" && ctx.Err() == nil && r.ID == "" && !errors.Is(err, errYield) && !errors.Is(err, database.ErrDumpCleanup) {
		err = m.fallback(ctx, db, h, version, err)
	}
	return
}

func (p *snapshot) protected(s site.Site) bool {
	return slices.Contains(p.guard.scope.IDs, s.ID)
}
