// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/inspect"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/tree"
)

// A retired site from files has more folders than its uploads, see versions.go.
// The site wrote in some of them, so what is in there can be anything. The
// removal goes through them with removeFolder, one folder in each step.

// folderStores says what the folders of a site are, for the owner.
var folderStores = map[string]string{
	keptFolders:   "what is left of its kept folders",
	madeFolders:   "the folders of its versions",
	addedFiles:    "the files that Keelstead added to its versions",
	temporaries:   "the temporary files of its versions",
	keptDownloads: "what Composer downloaded for it",
	trashFolder:   "its trash, which no backup has",
	workingFolder: "its working copy, which no backup has",
	partsFolder:   "what a change of its plugins, themes or address left",
}

// purgeSlice is how long one step removes until others can use the server. Only
// tests change it.
var purgeSlice = 2 * time.Second

// errPurgeMore says that a folder still has files after that time.
var errPurgeMore = errors.New("the folder is not empty yet")

// removeHeld removes a folder and everything in it. Interrupted, it goes on
// with what is left.
func (t purgeTree) removeHeld(ctx context.Context, rel string, ancestors []resourceID, want resourceID) error {
	return t.held(rel, ancestors, want, func(p *os.File, name string) error {
		short, stop := context.WithTimeout(ctx, purgeSlice)
		defer stop()
		err := removeFolder(short, p, name)
		if ctx.Err() == nil && errors.Is(err, context.DeadlineExceeded) {
			return errPurgeMore
		}
		return err
	})
}

// store plans the removal of one of folderStores, each kept folder by itself.
func (z *purgeFiles) store(ctx context.Context, t purgeTree, f *os.File, name string, ancestors []resourceID) error {
	if err := ownedObject(f, os.Geteuid(), os.ModeDir|0700); err != nil {
		return err
	}
	id, err := identify(f)
	if err != nil {
		return err
	}
	if name == keptFolders {
		inside, err := keptNames(f)
		if err != nil {
			return err
		}
		for _, child := range inside {
			if err = z.kept(ctx, t, f, child, append(slices.Clip(ancestors), id)); err != nil {
				return err
			}
		}
	}
	if name == trashFolder {
		t.kind = "trash"
	}
	z.folder(t, name, ancestors, id, folderStores[name])
	return nil
}

// keptNames lists the kept folders on the disk. Other names there are what
// nobody uses any more.
func keptNames(f *os.File) ([]string, error) {
	names, err := f.Readdirnames(-1)
	names = slices.DeleteFunc(names, func(name string) bool { return strings.HasPrefix(name, ".") })
	slices.Sort(names)
	return names, err
}

func (z *purgeFiles) folder(t purgeTree, rel string, ancestors []resourceID, id resourceID, shown string) {
	if z.collect {
		return
	}
	z.files = append(z.files, t.removal(rel, ancestors, id, shown))
}

func (t purgeTree) folderAction(f *os.File, rel string, ancestors []resourceID, shown string) (purgeAction, error) {
	id, err := identify(f)
	return t.removal(rel, ancestors, id, shown), err
}

func (t purgeTree) removal(rel string, ancestors []resourceID, id resourceID, shown string) purgeAction {
	a := action(t.kind, "remove held folder", []any{t.root, t.id, rel, ancestors, id}, func(ctx context.Context) error { return t.removeHeld(ctx, rel, ancestors, id) })
	a.file, a.shown = true, shown
	return a
}

func (z *purgeFiles) kept(ctx context.Context, t purgeTree, parent *os.File, name string, ancestors []resourceID) error {
	f, err := inspect.Child(parent, name)
	if err != nil {
		return err
	}
	defer f.Close()
	id, err := identify(f)
	if err != nil {
		return err
	}
	if !id.dir() {
		return errPurgeChanged
	}
	i := slices.IndexFunc(z.site.Kept, func(k inventory.SiteFolder) bool { return k.Name() == name })
	shown := "a kept folder that no version used: " + name
	if i >= 0 {
		shown = "the kept folder " + z.site.Kept[i].Path
		if z.proof {
			if err = z.saved(ctx, f, z.site.Kept[i]); err != nil {
				return err
			}
		}
	}
	z.folder(t, filepath.Join(keptFolders, name), ancestors, id, shown)
	return nil
}

// saved lists what a backup has of a kept folder, for the comparison with the
// record of the backup. It hashes only before the lock, as for every other file.
func (z *purgeFiles) saved(ctx context.Context, dir *os.File, k inventory.SiteFolder) error {
	f := backup.KeptFolder{Path: k.Path, LeaveOut: k.LeaveOut}
	entries, err := backup.KeptEntries(ctx, z.site.ID, &f, dir.Name(), func(file *os.File) (e backup.Entry, err error) {
		stamp, err := entryStamp(file)
		if err != nil {
			return e, err
		}
		e.Size = stamp.ID.Size
		if !z.collect {
			z.seen++
			e.SHA256, err = z.digests.lookup(file, stamp)
			if holes := z.digests[file.Name()].holes; holes != nil {
				e = *holes
			}
			return e, err
		}
		holes, err := backup.HashKept(ctx, file)
		if err != nil {
			return e, err
		}
		if holes != nil {
			e = *holes
		} else if e.SHA256, err = z.hash(ctx, file, e.Size); err != nil {
			return e, err
		}
		z.digests[file.Name()] = purgeDigest{stamp, e.SHA256, holes}
		return e, sameStamp(file, stamp)
	})
	if err != nil {
		return fmt.Errorf("the kept folder %s: %w", k.Path, err)
	}
	if f.Count > 0 {
		return fmt.Errorf("no backup has all of the kept folder %s: %s is %s (%d in all). Save it yourself and use --waive-backup", k.Path, f.Named[0].Path, f.Named[0].Text(), f.Count)
	}
	z.entries = append(z.entries, entries...)
	return nil
}

// inspectStores checks the folders of a site from files, shows their sizes and
// returns which there are. With proof, a backup must have all kept data.
func (p *PurgePreview) inspectStores(ctx context.Context, dir *os.File, proof bool) (stores []string, err error) {
	if p.Schema < inventory.FilesSchemaVersion {
		return nil, nil
	}
	names, err := dir.Readdirnames(-1)
	if err != nil {
		return nil, err
	}
	if _, err = dir.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	slices.Sort(names)
	var kept []string
	at := filepath.Join(dir.Name(), keptFolders)
	for _, name := range names {
		if folderStores[name] == "" {
			continue
		}
		stores = append(stores, name)
		f, err := inspect.Child(dir, name)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		if err = ownedObject(f, os.Geteuid(), os.ModeDir|0700); err != nil {
			return nil, err
		}
		if name != keptFolders {
			p.addFolder(ctx, folderStores[name], f.Name())
		} else if kept, err = keptNames(f); err != nil {
			return nil, err
		}
	}
	var missing []inventory.SiteFolder
	for _, k := range p.Kept {
		i := slices.Index(kept, k.Name())
		if i < 0 {
			missing = append(missing, k)
			continue
		}
		kept = slices.Delete(kept, i, i+1)
		what := "The kept folder " + k.Path
		if len(k.LeaveOut) > 0 {
			what += ", without a copy of " + strings.Join(k.LeaveOut, ", ") + " in any backup"
		}
		p.addFolder(ctx, what, filepath.Join(at, k.Name()))
	}
	if err = p.missingFolders(missing, at, proof); err != nil {
		return nil, err
	}
	for _, name := range kept {
		// Without Owned nobody could write there, so it has only files of a
		// version that was never used.
		if proof && p.Owned {
			return nil, fmt.Errorf("no backup has the folder %s, because the site does not list it as a kept folder with data", filepath.Join(at, name))
		}
		p.addFolder(ctx, "A kept folder that no version used", filepath.Join(at, name))
	}
	return stores, nil
}

func (p *PurgePreview) missingFolders(list []inventory.SiteFolder, at string, proof bool) error {
	for _, k := range list {
		text := fmt.Sprintf("the kept folder %s is missing at %s", k.Path, filepath.Join(at, k.Name()))
		if proof {
			return errors.New(text)
		}
		p.Resources = append(p.Resources, "Already gone: "+text)
	}
	return nil
}

func (p *PurgePreview) addFolder(ctx context.Context, what, dir string) {
	if size := measured(ctx, measureBudget, dir)[0]; size != nil {
		p.addSize(what+", "+dir, *size)
		return
	}
	p.Resources = append(p.Resources, what+", "+dir+" (size unknown)")
}

// forgetFiles removes what a site that is gone left outside its own folder: its
// checks, and the files of its versions. Files that a version, a check, a setup
// or a container still needs stay. If this does not end, the hourly clean-up
// finds the same, because nothing in the inventory names them any more.
func (m SiteManager) forgetFiles(ctx context.Context, id string, files []string) error {
	l := m.host
	checks, err := l.checks()
	if err != nil {
		return err
	}
	mine := func(c checkFile) bool { return c.rec.View.Site == id && !c.live }
	if len(files) == 0 && !slices.ContainsFunc(checks, mine) {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, removeBudget)
	defer cancel()
	done, err := l.openIncoming(ctx)
	if err != nil {
		return err
	}
	defer done()
	if checks, err = l.checks(); err != nil {
		return err
	}
	checks = slices.DeleteFunc(checks, func(c checkFile) bool { return !mine(c) })
	for _, c := range checks {
		files = append(files, c.rec.Files)
	}
	if err = m.forgetTrees(ctx, checks, files); err != nil {
		return err
	}
	for _, c := range checks {
		err = errors.Join(err, os.RemoveAll(c.dir))
	}
	return err
}

func (m SiteManager) forgetTrees(ctx context.Context, gone []checkFile, files []string) error {
	root := m.host.treeRoot()
	if _, err := os.Lstat(root); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	done, err := m.host.lockTrees(ctx)
	if err != nil {
		return err
	}
	defer done()
	named, err := m.namedTrees(ctx, gone)
	if err != nil {
		return err
	}
	d, err := m.connect()
	if err != nil {
		return err
	}
	defer d.Close()
	var n needed
	if n.used, err = d.UsedFolders(ctx); err != nil {
		return err
	}
	slices.Sort(files)
	for _, name := range slices.Compact(files) {
		if name == "" || slices.Contains(named, name) || n.has(filepath.Join(root, name)) {
			continue
		}
		if _, e := os.Lstat(filepath.Join(root, name)); e != nil {
			continue
		}
		_, e := tree.TakeAway(root, name) // cleanVersions removes it.
		err = errors.Join(err, e)
	}
	return err
}
