// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/tree"
)

// A backup has the files of the active version of each site, with what Composer
// installed, and its kept folders. So a restore needs neither GitHub nor a
// package host, only the public PHP image. Earlier versions are not there: their commit can be deployed
// again.

// checkFiles refuses a backup before it writes anything if files are damaged or
// the disk has no room for all of them. They are saved without compression. Known
// this early, a backup of the whole server can still save each other site alone.
// The sites after the first online are retired.
func (l layout) checkFiles(ctx context.Context, db *inventory.Store, sites []site.Site, online int) error {
	var need uint64
	var kept backup.Sizes
	seen := map[string]bool{}
	for i, s := range sites {
		gone := i >= online
		folders, err := keptFoldersOf(db, s.ID)
		if err != nil {
			return err
		}
		for _, f := range folders {
			dir, err := l.keptData(s, f.Path)
			if err == nil {
				err = kept.Kept(ctx, s.ID, f, dir)
			}
			if errors.Is(err, backup.ErrKeptMany) {
				return blamed(kept.Blame(err), sites, online)
			} else if err != nil && gone {
				return fmt.Errorf("the retired site %s: the kept folder %s: %w; %s", s.Domain, f.Path, err, purgeWay(s))
			} else if err != nil {
				return fmt.Errorf("%s: the kept folder %s: %w", s.Domain, f.Path, err)
			}
		}
		name := s.Active.Tree.Files
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		list, err := tree.Verify(ctx, l.treeRoot(), name)
		if err != nil {
			if ctx.Err() != nil || storageError(err) {
				return errors.Join(ctx.Err(), fmt.Errorf("%s: the files of its version: %w", s.Domain, err))
			}
			if gone {
				return fmt.Errorf("the retired site %s: the files of its version are missing or damaged: %w; %s", s.Domain, err, purgeWay(s))
			}
			// The same files get the same name and replace what is there.
			way := "check the same commit"
			if s.Active.Tree.Origin == "zip" {
				way = "upload and check the same ZIP"
			}
			return fmt.Errorf("%s: the files of its version are missing or damaged; %s again, which replaces them, or deploy another version: %w", s.Domain, way, err)
		}
		need += uint64(list.StreamSize())
	}
	if err := kept.Check(); err != nil {
		return blamed(err, sites, online)
	}
	// The largest file is copied once more, see backup.Writer.Kept.
	bytes := uint64(kept.Bytes() + kept.Largest)
	if need+bytes == 0 {
		return nil
	}
	root, err := l.captureRoot()
	if err != nil {
		return err
	}
	need += 1 << 20
	if err = backup.CheckSpace(ctx, backup.SpaceNeed{Path: root, Bytes: need + bytes}); err == nil {
		return nil
	}
	if e := backup.CheckSpace(ctx, backup.SpaceNeed{Path: root, Bytes: need}); e != nil {
		return e // There is no room at all.
	}
	return blamed(kept.Blame(err), sites, online)
}

// blamed gives the site that is to blame its name.
func blamed(err error, sites []site.Site, online int) error {
	var b *backup.Blame
	if errors.As(err, &b) {
		for i, s := range sites {
			if s.ID != b.SiteID {
				continue
			}
			if b.Site = s.Domain; i >= online {
				err = fmt.Errorf("the retired site %w; %s", err, purgeWay(s))
			}
		}
	}
	return err
}

// purgeWay is what is left for a retired site that no backup can save: nobody
// can deploy to it, or change its folders.
func purgeWay(s site.Site) string {
	return "if you no longer need it, delete it for good: keelstead site purge " + s.ID + " --check --waive-backup"
}

// treesFit refuses a restore before it changes anything if the files, uploads
// and kept folders of these sites do not fit on the disk.
func (l layout) treesFit(ctx context.Context, tmp string, sites map[string]backup.Environment, entries []backup.Entry) error {
	var need int64
	for _, e := range entries {
		if parts := strings.SplitN(e.Name, "/", 4); len(parts) == 4 && (parts[2] == keptFolders || parts[2] == "uploads") {
			need += e.Takes() + fileCost
		}
	}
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

// keptFoldersOf returns the kept folders with data of a site, also those that
// are no longer on its list.
func keptFoldersOf(db *inventory.Store, siteID string) (out []backup.KeptFolder, err error) {
	list, err := db.Folders(siteID)
	for _, f := range list {
		if f.Kept && f.Made {
			out = append(out, backup.KeptFolder{Path: f.Path, LeaveOut: f.LeaveOut})
		}
	}
	return
}

// keptData finds the data of a kept folder. It must be there.
func (l layout) keptData(s site.Site, folder string) (string, error) {
	dir := filepath.Join(l.sites, s.ApplicationID, s.ID, keptFolders, site.Folder{Path: folder}.Name())
	there, err := writableFolder(dir)
	if err == nil && !there {
		err = fmt.Errorf("it is missing at %s; if you were deleting it, delete it again", dir)
	}
	return dir, err
}

// saveKept adds the kept folders of a site to a backup.
func (l layout) saveKept(ctx context.Context, tmp string, w *backup.Writer, db *inventory.Store, env *backup.Environment) (err error) {
	if env.Kept, err = keptFoldersOf(db, env.Site.ID); err != nil {
		return err
	}
	for i := range env.Kept {
		f := &env.Kept[i]
		if captureSnapshot(ctx) != nil {
			if err = agent.Waiting(ctx, "copying "+f.Path+" of "+env.Site.Domain); err != nil {
				return err
			}
		}
		dir, err := l.keptData(env.Site, f.Path)
		if err == nil {
			err = w.Kept(env.Site.ID, f, dir, tmp)
		}
		if err != nil {
			return fmt.Errorf("the kept folder %s: %w", f.Path, err)
		}
	}
	return nil
}

// checkKept compares the kept folders of a backup with the inventory. A site
// must never start with an empty folder where its data was.
func checkKept(db *inventory.Store, siteID string, saved []backup.KeptFolder) error {
	want, err := keptFoldersOf(db, siteID)
	if err != nil {
		return err
	}
	same := func(a, b backup.KeptFolder) bool { return a.Path == b.Path }
	if !slices.EqualFunc(want, saved, same) {
		return errors.New("the kept folders in the backup are not those of the site")
	}
	return nil
}

// restoreKept puts the kept folders of a backup in place, each complete or not
// at all. The files of the site source go to s. The archive decides neither the
// owner nor special rights. Verify has checked the names, and only root can
// enter tmp and the place of a draft.
func (l layout) restoreKept(ctx context.Context, tmp string, s site.Site, source string, saved []backup.KeptFolder, entries []backup.Entry) error {
	if len(saved) == 0 {
		return nil
	}
	parent, err := l.siteStore(s, keptFolders)
	if err != nil {
		return err
	}
	for _, f := range saved {
		draft := filepath.Join(parent, unmade+uuid.NewString())
		if err = written(parent, func() error { return copyKept(ctx, tmp, draft, backup.KeptMember(source, f.Path), entries) }); err == nil {
			err = renameNew(draft, filepath.Join(parent, site.Folder{Path: f.Path}.Name()))
		}
		if err != nil {
			return errors.Join(fmt.Errorf("the kept folder %s: %w", f.Path, err), putAway(draft))
		}
	}
	return syncFile(parent)
}

func copyKept(ctx context.Context, tmp, draft, member string, entries []backup.Entry) error {
	var folders []backup.Entry
	for _, e := range entries {
		rel, ok := strings.CutPrefix(e.Name, member)
		if !ok || rel != "" && rel[0] != '/' {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := backup.CheckSpace(ctx, backup.SpaceNeed{Path: filepath.Dir(draft), Bytes: uint64(e.Takes()) + fileCost}); err != nil {
			return err
		}
		if e.Directory {
			if err := os.Mkdir(draft+rel, 0700); err != nil {
				return err
			}
			folders = append(folders, e)
		} else if err := putFile(filepath.Join(tmp, e.Name), draft+rel, os.FileMode(e.Mode)&0777, func(dst, src *os.File) error { return e.Restore(ctx, dst, src) }); err != nil {
			return e.Failed(err)
		}
	}
	for _, e := range slices.Backward(folders) {
		dir := draft + strings.TrimPrefix(e.Name, member)
		if err := errors.Join(os.Chmod(dir, os.FileMode(e.Mode)&0777), os.Lchown(dir, siteUser, siteGroup)); err != nil {
			return err
		}
	}
	return nil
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
// mistake, such as a command that fails, leaves only this site stopped. A full
// disk, the inventory or Docker is an error of the restore.
func (m SiteManager) openRestored(ctx context.Context, db *inventory.Store, s *site.Site, env site.Environment) (*NotStarted, error) {
	err := m.openVersion(ctx, db, s, env)
	if err == nil {
		return nil, nil
	}
	if ctx.Err() != nil || !ownMistake(err) {
		return nil, errors.Join(ctx.Err(), fmt.Errorf("the version of %s: %w", s.Domain, err))
	}
	if e := db.RestoreStopped(*s); e != nil {
		return nil, errors.Join(err, e)
	}
	return &NotStarted{s.Domain, err.Error()}, nil
}

// ownMistake reports a version that this site alone cannot run: one of its
// commands ended badly, or its folders or variables do not fit any more.
func ownMistake(err error) bool {
	var folder site.FolderError
	var folders site.FoldersError
	if storageError(err) || errors.Is(err, errNotRun) || errors.Is(err, site.FoldersSpace) {
		return false
	}
	return errors.Is(err, site.FilesCommand) || errors.Is(err, site.FilesSetting) || errors.As(err, &folder) || errors.As(err, &folders)
}
