// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"syscall"

	"github.com/keelstead/keelstead/internal/inspect"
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

func (p *PurgePreview) inspectUploads(ctx context.Context, path string, uid int) error {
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
			return nil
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
	if !p.Uploads {
		return onlyEntries(dir)
	}
	if err = onlyEntries(dir, "uploads"); err != nil {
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
	tree := retiredTree{uid: uid}
	if err = tree.walk(ctx, uploads, "", 0); err != nil {
		return err
	}
	p.addSize(uploads.Name(), tree.manifest.Bytes)
	return nil
}

func (p *PurgePreview) inspectStatic(ctx context.Context, path string) error {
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
	if err = onlyEntries(dir, digests...); err != nil {
		return err
	}
	for _, digest := range digests {
		size, e := inspectBundle(ctx, dir, digest, p.Static[digest])
		if e != nil {
			return fmt.Errorf("%s: %w", digest, e)
		}
		p.addSize(filepath.Join(dir.Name(), digest), size)
	}
	return nil
}

func inspectBundle(ctx context.Context, parent *os.File, digest, index string) (int64, error) {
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
	raw, err := inspect.ReadFile(manifest, 32<<20)
	if err != nil || fmt.Sprintf("%x", sha256.Sum256(raw)) != digest {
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
	tree := retiredTree{uid: os.Geteuid(), bundle: true}
	if err = tree.walk(ctx, public, "", 0); err != nil {
		return 0, err
	}
	if tree.manifest.Digest() != digest || tree.manifest.Index() != index {
		return 0, errors.New("static content mismatch")
	}
	return tree.manifest.Bytes + int64(len(raw)), nil
}

type retiredTree struct {
	uid      int
	bundle   bool
	entries  int
	manifest static.Manifest
}

func (t *retiredTree) walk(ctx context.Context, dir *os.File, rel string, depth int) error {
	if depth > 64 {
		return errors.New("excessive directory depth")
	}
	before, err := dir.Stat()
	if err != nil {
		return err
	}
	names, err := dir.Readdirnames(100001 - t.entries)
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	t.entries += len(names)
	if t.entries > 100000 {
		return errors.New("too many files to verify")
	}
	slices.Sort(names)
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
	if info.Mode() != 0444 || t.manifest.Bytes > 1<<30 {
		return errors.New("unexpected static file mode or size")
	}
	h := sha256.New()
	if _, err = io.CopyN(h, f, info.Size()); err != nil {
		return err
	}
	t.manifest.Files = append(t.manifest.Files, static.Entry{Path: rel, Bytes: info.Size(), SHA256: fmt.Sprintf("%x", h.Sum(nil))})
	return nil
}
