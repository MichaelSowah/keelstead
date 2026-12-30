// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/tree"
)

// cleanWait is how long the clean-up waits for the server. The next one comes
// after the next deployment, or an hour later. Only tests change it.
var cleanWait = 5 * time.Second

// needed is what versions and containers can still ask for.
type needed struct {
	files []string
	used  []engine.UsedFolder
}

func (n needed) has(dir string) bool {
	return slices.ContainsFunc(n.used, func(u engine.UsedFolder) bool { return u.Path == dir || strings.HasPrefix(u.Path, dir+"/") })
}

// cleanVersions removes files and folders of old versions. Of each site and
// staging copy it keeps the two newest different sets of files, a version that
// waits, and whatever a container has. A rollback goes to one of these two.
//
// Under the locks it only takes away the names. Removing thousands of files comes
// afterwards, when other work can go on.
func (m SiteManager) cleanVersions(ctx context.Context) error {
	return errors.Join(m.cleanPublic(ctx), m.cleanTreesOfVersions(ctx))
}

func (m SiteManager) cleanTreesOfVersions(ctx context.Context) error {
	l := m.host
	root := l.treeRoot()
	if _, err := os.Lstat(root); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			err = nil
		}
		return err
	}
	short, cancel := context.WithTimeout(ctx, cleanWait)
	defer cancel()
	done, err := l.lockTrees(short)
	if err != nil {
		return later(ctx, err)
	}
	var gone []string
	err = m.inventoryContext(short, true, func(db *inventory.Store, _ inventory.Server) error {
		if ready, err := db.FilesReady(); err != nil || !ready {
			return err
		}
		// Nobody is then between reading which version is online and the
		// container of a cron job.
		starts, err := l.lockRuns(short, true)
		if err != nil {
			return err
		}
		defer starts.Close()
		gone, err = m.takeAway(short, db)
		return err
	})
	done()
	for _, dir := range gone {
		err = errors.Join(err, os.RemoveAll(dir))
	}
	return later(ctx, errors.Join(err, l.removeAway(ctx, removeBudget)))
}

// later forgets that the server had no time.
func later(ctx context.Context, err error) error {
	if ctx.Err() == nil && errors.Is(err, context.DeadlineExceeded) {
		return nil
	}
	return err
}

func (m SiteManager) takeAway(ctx context.Context, db *inventory.Store) (gone []string, err error) {
	d, err := m.connect()
	if err != nil {
		return nil, err
	}
	defer d.Close()
	var n needed
	if n.used, err = d.UsedFolders(ctx); err != nil {
		return nil, err
	}
	sites, err := db.Sites()
	if err != nil {
		return nil, err
	}
	checks, err := m.host.checks()
	if err != nil {
		return nil, err
	}
	// All of them are of this server: the inventory refers to it, and has no other.
	for _, s := range sites {
		if !s.Container() {
			continue
		}
		versions, err := db.NeededVersions(ctx, s.ID)
		if err != nil {
			return nil, err
		}
		versions = append(versions, s.Active, s.Candidate)
		for _, v := range versions {
			n.files = append(n.files, v.Tree.Files)
		}
		if err = m.host.oldDownloads(ctx, s, versions, checks); err != nil {
			return gone, err
		}
		left, err := m.host.oldFolders(s, versions, n)
		if gone = append(gone, left...); err != nil {
			return gone, err
		}
		if err = m.sweepTemporary(ctx, db, s); err != nil {
			return gone, err
		}
	}
	// A backup of the whole server has the files of retired sites as well.
	retired, err := db.Retired()
	if err != nil {
		return gone, err
	}
	for _, s := range retired {
		n.files = append(n.files, s.Active.Tree.Files)
	}
	trees, err := m.oldTrees(ctx, db, checks, n)
	return append(gone, trees...), err
}

// oldTrees takes away the files of versions that nobody needs. Files without any
// version belong to a check, see cleanTrees.
func (m SiteManager) oldTrees(ctx context.Context, db *inventory.Store, checks []checkFile, n needed) (gone []string, err error) {
	root := m.host.treeRoot()
	open, err := db.OpenTrees(ctx)
	if err != nil {
		return nil, err
	}
	n.files = append(n.files, open...)
	for _, c := range checks {
		n.files = append(n.files, c.rec.Files)
	}
	versions, err := db.NamedTrees(ctx)
	if err != nil {
		return nil, err
	}
	for _, name := range versions {
		if dir := filepath.Join(root, name); !slices.Contains(n.files, name) && !n.has(dir) {
			if _, e := tree.TakeAway(root, name); e != nil {
				err = errors.Join(err, e)
			}
		}
	}
	old, e := tree.Replaced(root)
	if err = errors.Join(err, e); err != nil {
		return nil, err
	}
	for _, name := range old {
		was, at, e := tree.ReplacedTree(root, name)
		if e != nil {
			err = errors.Join(err, e)
			continue
		}
		app := filepath.Join(root, was)
		// Docker still shows the old name for the container that has these.
		if !slices.ContainsFunc(n.used, func(u engine.UsedFolder) bool {
			return strings.HasPrefix(u.Path, app+"/") && !u.Created.After(at)
		}) {
			gone = append(gone, filepath.Join(root, name))
		}
	}
	return gone, err
}

// oldFolders takes away the folders per version, and added files, that no
// version of the site can start with. Kept folders are data and stay.
func (l layout) oldFolders(s site.Site, versions []site.Candidate, n needed) (gone []string, err error) {
	var wanted []string
	for _, v := range versions {
		if v.Tree.Key == "" {
			continue
		}
		list, e := v.SavedContents()
		if e != nil {
			return nil, e
		}
		wanted = append(wanted, filepath.Join(l.sites, s.ApplicationID, s.ID, madeFolders, v.Tree.Key))
		for _, mount := range list.Mounts {
			wanted = append(wanted, mount.Source)
		}
	}
	for _, store := range []string{madeFolders, addedFiles} {
		parent := filepath.Join(l.sites, s.ApplicationID, s.ID, store)
		entries, e := os.ReadDir(parent)
		if e != nil && !errors.Is(e, os.ErrNotExist) {
			err = errors.Join(err, e)
		}
		for _, entry := range entries {
			name := entry.Name()
			dir := filepath.Join(parent, name)
			// A start that left a draft is over.
			if strings.HasPrefix(name, away) || !strings.HasPrefix(name, unmade) && (n.has(dir) || slices.ContainsFunc(wanted, func(w string) bool { return w == dir || strings.HasPrefix(w, dir+"/") })) {
				continue
			}
			if store == madeFolders {
				err = errors.Join(err, putAway(dir)) // The site wrote there, see removeAway.
				continue
			}
			aside := filepath.Join(parent, unmade+uuid.NewString())
			if e = os.Rename(dir, aside); e != nil {
				err = errors.Join(err, e)
				continue
			}
			gone = append(gone, aside)
		}
	}
	return gone, err
}

// oldDownloads puts away what Composer kept for the next version of a site, once
// none of its versions and checks has packages from Composer.
func (l layout) oldDownloads(ctx context.Context, s site.Site, versions []site.Candidate, checks []checkFile) error {
	store := filepath.Join(l.sites, s.ApplicationID, s.ID, keptDownloads)
	if _, err := os.Lstat(store); err != nil {
		return nil
	}
	var files []string
	for _, v := range versions {
		files = append(files, v.Tree.Files)
	}
	for _, c := range checks {
		if c.rec.View.Site == s.ID {
			files = append(files, c.rec.Files)
		}
	}
	for _, name := range files {
		if list, err := tree.Read(l.treeRoot(), name); err == nil && list.Installed {
			return nil
		}
	}
	// Composer has this lock for as long as it runs.
	lock, err := lockFile(ctx, l.packageLock(), false)
	if err != nil || lock == nil {
		return err
	}
	defer lock.Close()
	made, err := l.siteStore(s, madeFolders) // removeAway looks there.
	if err != nil {
		return err
	}
	return os.Rename(store, filepath.Join(made, away+uuid.NewString()))
}

// cleanSoon tells the agent that a deployment left something behind.
func (m SiteManager) cleanSoon(op string) {
	if management.StageVerb(op) != op || slices.Contains([]string{"update", "activate", "discard", "rollback", "runtime", "setup", "setup-continue", "retire"}, op) {
		select {
		case m.work().clean <- struct{}{}:
		default:
		}
	}
}
