// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/tree"
)

// A backup has the files of the active version of each site, with what Composer
// installed. So a restore needs neither GitHub nor a package host, only the
// public PHP image. Earlier versions are not there: their commit can be deployed
// again.

// checkTrees refuses a backup before it writes anything if files are damaged or
// the disk has no room for all of them. They are saved without compression. Known
// this early, a backup of the whole server can still save each other site alone.
func (l layout) checkTrees(ctx context.Context, sites []site.Site) error {
	var need uint64
	seen := map[string]bool{}
	for _, s := range sites {
		name := s.Active.Tree.Files
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		list, err := tree.Verify(ctx, l.treeRoot(), name)
		if err != nil {
			return fmt.Errorf("%s: the files of its version: %w", s.Domain, err)
		}
		need += uint64(list.StreamSize())
	}
	if need == 0 {
		return nil
	}
	root, err := l.captureRoot()
	if err != nil {
		return err
	}
	return backup.CheckSpace(ctx, backup.SpaceNeed{Path: root, Bytes: need + 1<<20})
}

// treesFit refuses a restore before it changes anything if the files of these
// sites do not fit on the disk.
func (l layout) treesFit(ctx context.Context, tmp string, sites map[string]backup.Environment) error {
	var need int64
	seen := map[string]bool{}
	for _, env := range sites {
		name := env.Files
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		if _, err := tree.Read(l.treeRoot(), name); err == nil {
			continue // It is kept.
		}
		f, err := os.Open(backup.FilesPath(tmp, name))
		if err != nil {
			return err
		}
		list, err := tree.ReadList(f, name)
		f.Close()
		if err != nil {
			return err
		}
		need += list.Bytes + int64(len(list.Entries))*fileCost
	}
	if need == 0 {
		return nil
	}
	return roomFor(ctx, filepath.Dir(l.treeRoot()), need)
}

// loadTree brings files of a backup into the store and keeps the clean-up away
// from them until release. By then the inventory has to name them.
func (l layout) loadTree(ctx context.Context, tmp, name string) (release func(), err error) {
	for range 3 {
		f, err := os.Open(backup.FilesPath(tmp, name))
		if err != nil {
			return nil, err
		}
		err = tree.Load(ctx, l.treeRoot(), f, name)
		f.Close()
		if err != nil {
			return nil, err
		}
		// The clean-up can have removed files that were there already.
		if release, err = tree.Hold(ctx, l.treeRoot(), name); !errors.Is(err, os.ErrNotExist) {
			return release, err
		}
	}
	return nil, errors.New("the restored files were removed again")
}

// NotStarted is a site that a restore of the whole server left stopped, because
// its version could not be made ready.
type NotStarted struct{ Domain, Reason string }

// openRestored makes the version of a site ready on a new server. Its own
// mistake, such as a command that fails, leaves only this site stopped. An
// error is one of the restore.
func (m SiteManager) openRestored(ctx context.Context, db *inventory.Store, s *site.Site, env site.Environment) (*NotStarted, error) {
	err := m.openVersion(ctx, db, s, env)
	if err == nil {
		return nil, nil
	}
	if ctx.Err() != nil {
		return nil, errors.Join(ctx.Err(), err)
	}
	if e := db.RestoreStopped(*s); e != nil {
		return nil, errors.Join(err, e)
	}
	return &NotStarted{s.Domain, err.Error()}, nil
}
