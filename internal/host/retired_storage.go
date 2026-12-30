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
	"syscall"

	"github.com/keelstead/keelstead/internal/inspect"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/static"
)

func ownedObject(f *os.File, uid int, mode os.FileMode) error {
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if info.Mode() != mode || int(info.Sys().(*syscall.Stat_t).Uid) != uid {
		return errors.New("unexpected type, mode or owner")
	}
	return nil
}

func onlyEntries(f *os.File, expected ...string) error {
	names, err := f.Readdirnames(-1)
	if err != nil {
		return err
	}
	slices.Sort(names)
	slices.Sort(expected)
	if !slices.Equal(names, expected) {
		return errors.New("missing or untracked directory entries")
	}
	return nil
}

// Each source and its holding directory are reached from the same root
// with Child (st_dev at every hop, plus RESOLVE_NO_XDEV on Linux).
func (p *PurgePreview) holding(root *os.File) error {
	dir, err := inspect.Child(root, ".purge")
	if errors.Is(err, os.ErrNotExist) {
		p.Resources = append(p.Resources, "Holding directory would be needed at "+filepath.Join(root.Name(), ".purge"))
		return nil
	}
	if err != nil {
		return err
	}
	defer dir.Close()
	if err = ownedObject(dir, os.Geteuid(), os.ModeDir|0700); err != nil {
		return err
	}
	if err = onlyEntries(dir); err != nil {
		return errors.New("holding directory is occupied or unreadable")
	}
	p.Resources = append(p.Resources, "Empty private holding directory "+dir.Name())
	return nil
}

func (p *PurgePreview) inspectUploads(ctx context.Context, path string, uid int, proof bool) error {
	root, err := inspect.Open(path)
	if err != nil {
		return err
	}
	defer root.Close()
	if err = ownedObject(root, os.Geteuid(), os.ModeDir|0700); err != nil {
		return err
	}
	if err = p.holding(root); err != nil {
		return err
	}
	dir := root
	for _, part := range []string{p.Application, p.ID} {
		next, e := inspect.Child(dir, part)
		if !p.Uploads && errors.Is(e, os.ErrNotExist) {
			return p.missingFolders(p.Kept, filepath.Join(path, p.Application, p.ID, keptFolders), proof)
		}
		if e != nil {
			return e
		}
		defer next.Close()
		if e = ownedObject(next, os.Geteuid(), os.ModeDir|0700); e != nil {
			return e
		}
		dir = next
	}
	stores, err := p.inspectStores(ctx, dir, proof)
	if err != nil {
		return err
	}
	if !p.Uploads {
		return onlyEntries(dir, stores...)
	}
	if err = onlyEntries(dir, append(stores, "uploads")...); err != nil {
		return err
	}
	uploads, err := inspect.Child(dir, "uploads")
	if err != nil {
		return err
	}
	defer uploads.Close()
	if err = ownedObject(uploads, uid, os.ModeDir|0700); err != nil {
		return err
	}
	if !proof {
		// No backup is compared, so it does not matter what is in there.
		p.addFolder(ctx, "The uploads", uploads.Name())
		return nil
	}
	tree := retiredTree{uid: uid}
	if err = tree.walk(ctx, uploads, "", 0); err != nil {
		return fmt.Errorf("no backup has all of the uploads: %w. Save what you need yourself and use --waive-backup", err)
	}
	p.addSize(uploads.Name(), tree.manifest.Bytes)
	return nil
}

func (p *PurgePreview) inspectStatic(ctx context.Context, path string) error {
	return p.inspectStaticFiles(ctx, path, nil)
}

func (p *PurgePreview) inspectStaticFiles(ctx context.Context, path string, files purgeDigests) error {
	root, err := inspect.Open(path)
	if errors.Is(err, os.ErrNotExist) && len(p.Static) == 0 {
		return nil
	}
	if err != nil {
		return err
	}
	defer root.Close()
	if err = ownedObject(root, os.Geteuid(), os.ModeDir|0755); err != nil {
		return err
	}
	if err = p.holding(root); err != nil {
		return err
	}
	dir, err := inspect.Child(root, p.ID)
	if errors.Is(err, os.ErrNotExist) && len(p.Static) == 0 {
		return nil
	}
	if err != nil {
		return err
	}
	defer dir.Close()
	if err = ownedObject(dir, os.Geteuid(), os.ModeDir|0755); err != nil {
		return err
	}
	var digests []string
	for digest := range p.Static {
		digests = append(digests, digest)
	}
	if err = onlyBundles(dir, digests, p.Removed); err != nil {
		return err
	}
	for _, digest := range digests {
		size, e := inspectBundle(ctx, dir, digest, p.Static[digest], files)
		if e != nil {
			return fmt.Errorf("%s: %w", digest, e)
		}
		p.addSize(filepath.Join(dir.Name(), digest), size)
	}
	return nil
}

// onlyBundles accepts what an interrupted clean-up left, too. No version needs
// it, and it goes before the final removal.
func onlyBundles(dir *os.File, digests, removed []string) error {
	names, err := dir.Readdirnames(-1)
	if err != nil {
		return err
	}
	names = slices.DeleteFunc(names, func(name string) bool { return static.Leftover(name, removed) })
	slices.Sort(names)
	slices.Sort(digests)
	if !slices.Equal(names, digests) {
		return errors.New("missing or untracked directory entries")
	}
	return nil
}

func inspectBundle(ctx context.Context, parent *os.File, digest string, indexes map[string]string, files purgeDigests) (int64, error) {
	dir, err := inspect.Child(parent, digest)
	if err != nil {
		return 0, err
	}
	defer dir.Close()
	if err = ownedObject(dir, os.Geteuid(), os.ModeDir|0755); err != nil {
		return 0, err
	}
	if err = onlyEntries(dir, "manifest.json", "public"); err != nil {
		return 0, err
	}
	manifest, err := inspect.Child(dir, "manifest.json")
	if err != nil {
		return 0, err
	}
	defer manifest.Close()
	if err = ownedObject(manifest, os.Geteuid(), 0600); err != nil {
		return 0, err
	}
	info, err := manifest.Stat()
	if err != nil {
		return 0, err
	}
	if info.Size() > 32<<20 {
		return 0, errManifestLimit
	}
	sum, err := files.staticHash(ctx, manifest, info.Size())
	if err != nil || sum != digest {
		return 0, errors.New("manifest mismatch")
	}
	public, err := inspect.Child(dir, "public")
	if err != nil {
		return 0, err
	}
	defer public.Close()
	if err = ownedObject(public, os.Geteuid(), os.ModeDir|0755); err != nil {
		return 0, err
	}
	tree := retiredTree{uid: os.Geteuid(), bundle: true, files: files}
	if err = tree.walk(ctx, public, "", 0); err != nil {
		return 0, err
	}
	if tree.manifest.Digest() != digest {
		return 0, errors.New("static content mismatch")
	}
	for key, index := range indexes {
		if tree.manifest.FileAt(inventory.IndexPlace(key)) != index {
			return 0, errors.New("static content mismatch")
		}
	}
	return tree.manifest.Bytes + info.Size(), nil
}

const retiredEntryLimit = 100_000
const retiredDepthLimit = 64

var (
	errRetiredDepth   = errors.New("tree exceeds 64 directory levels")
	errRetiredEntries = errors.New("tree exceeds 100,000 entries")
	errStaticLimit    = errors.New("static tree exceeds 1 GiB")
	errManifestLimit  = errors.New("static manifest exceeds 32 MiB")
)

func retiredNames(dir *os.File, remaining *int) ([]string, error) {
	names, err := dir.Readdirnames(*remaining + 1)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	if len(names) > *remaining {
		return nil, errRetiredEntries
	}
	*remaining -= len(names)
	slices.Sort(names)
	return names, nil
}

func (d purgeDigests) staticHash(ctx context.Context, f *os.File, size int64) (string, error) {
	if d == nil {
		return retiredHash(ctx, f, size, nil)
	}
	stamp, err := entryStamp(f)
	if err != nil {
		return "", err
	}
	return d.lookup(f, stamp)
}

type retiredTree struct {
	files     purgeDigests
	uid       int
	bundle    bool
	remaining int
	manifest  static.Manifest
}

func (t *retiredTree) walk(ctx context.Context, dir *os.File, rel string, depth int) error {
	if depth == 0 {
		t.remaining = retiredEntryLimit
	}
	if depth > retiredDepthLimit {
		return errRetiredDepth
	}
	before, err := dir.Stat()
	if err != nil {
		return err
	}
	names, err := retiredNames(dir, &t.remaining)
	if err != nil {
		return err
	}
	for _, name := range names {
		if err = ctx.Err(); err != nil {
			return err
		}
		f, e := inspect.Child(dir, name)
		if e != nil {
			return e
		}
		e = t.entry(ctx, f, filepath.Join(rel, name), depth)
		f.Close()
		if e != nil {
			return e
		}
	}
	after, err := dir.Stat()
	if err != nil || !before.ModTime().Equal(after.ModTime()) {
		return errors.New("tree changed during inspection")
	}
	return nil
}

func (t *retiredTree) entry(ctx context.Context, f *os.File, rel string, depth int) error {
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if int(info.Sys().(*syscall.Stat_t).Uid) != t.uid {
		return errors.New("unexpected content owner")
	}
	if info.IsDir() {
		if t.bundle && info.Mode() != os.ModeDir|0755 {
			return errors.New("unexpected static directory mode")
		}
		return t.walk(ctx, f, rel, depth+1)
	}
	t.manifest.Bytes += info.Size()
	if t.manifest.Bytes < 0 {
		return errors.New("file size overflow")
	}
	if !t.bundle {
		return nil
	}
	if info.Mode() != 0444 {
		return errors.New("unexpected static file mode")
	}
	if t.manifest.Bytes > 1<<30 {
		return errStaticLimit
	}
	sum, err := t.files.staticHash(ctx, f, info.Size())
	if err != nil {
		return err
	}
	t.manifest.Files = append(t.manifest.Files, static.Entry{Path: rel, Bytes: info.Size(), SHA256: sum})
	return nil
}
