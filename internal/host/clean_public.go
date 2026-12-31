// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"maps"
	"os"
	"slices"

	"github.com/keelstead/keelstead/internal/inspect"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/static"
)

// cleanPublic removes the public files of old versions. Of each static site and
// staging copy the two newest different sets of files stay.
//
// The record comes first, then one rename, then the deletion after the lock. A
// stop in between leaves something that the next clean-up takes away, and that
// holds up nothing until then.
func (m SiteManager) cleanPublic(ctx context.Context) error {
	root := m.host.publicRoot()
	if _, err := os.Lstat(root); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			err = nil
		}
		return err
	}
	short, cancel := context.WithTimeout(ctx, cleanWait)
	defer cancel()
	err := m.inventoryContext(short, true, func(db *inventory.Store, _ inventory.Server) error {
		// A backup that copies at this moment needs the files that it began with.
		busy, err := m.host.reservations(short)
		if err != nil {
			return err
		}
		free := func(s site.Site) bool { return s.Direct() && !busy.has(s.Domain) && !slices.Contains(busy.IDs, s.ID) }
		sites, err := db.Sites()
		if err != nil {
			return err
		}
		for _, s := range sites {
			if free(s) {
				err = errors.Join(err, m.recordOld(short, db, s), m.takeLeft(short, db, s))
			}
		}
		retired, e := db.Retired()
		for _, s := range retired {
			if free(s) {
				e = errors.Join(e, m.takeLeft(short, db, s))
			}
		}
		return errors.Join(err, e)
	})
	return errors.Join(later(ctx, err), static.DeleteAway(root, ctx.Err))
}

// recordOld names the files that go. Only a version from the dashboard or CI
// removes any, because only its review showed which. Going back and Put online
// showed none.
func (m SiteManager) recordOld(ctx context.Context, db *inventory.Store, s site.Site) error {
	if s.Type != "static" || s.Active.Static.Rule != site.UploadRule {
		return nil
	}
	last, err := db.Releases(ctx, s.ID, 1)
	if err != nil || len(last) == 0 || slices.Contains([]string{"site.rollback", "site.publish", "site.cutover"}, last[0].Operation) {
		return err
	}
	old, err := db.OldDigests(ctx, s)
	for _, digest := range old {
		err = errors.Join(err, db.RecordRemoved(s, digest))
	}
	return err
}

func (m SiteManager) takeLeft(ctx context.Context, db *inventory.Store, s site.Site) error {
	recorded, err := db.RecordedFiles(ctx, s)
	if err != nil {
		return err
	}
	return static.TakeAway(m.host.publicRoot(), s.ID, recorded)
}

// clearRetired takes such files of a retired site away before its final removal,
// which refuses everything that it does not know.
func (m SiteManager) clearRetired(ctx context.Context, p inventory.RetirementPreview) error {
	dir, err := inspect.Open(m.host.publicRoot())
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer dir.Close()
	own, err := inspect.Child(dir, p.ID)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer own.Close()
	names, err := own.Readdirnames(-1)
	if err != nil {
		return err
	}
	recorded := slices.Collect(maps.Keys(p.Static))
	for _, name := range names {
		if static.Leftover(name, recorded) {
			return m.inventoryContext(ctx, true, func(*inventory.Store, inventory.Server) error {
				return static.TakeAway(m.host.publicRoot(), p.ID, recorded) // A retired site gets no more versions.
			})
		}
	}
	return nil
}
