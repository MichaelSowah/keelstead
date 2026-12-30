// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/inspect"
	"github.com/keelstead/keelstead/internal/inventory"
	"golang.org/x/sys/unix"
)

type purgeAction struct {
	step        inventory.PurgeStep
	label       string
	shown       string // For the owner, instead of the kind and the label.
	run         func(context.Context) error
	file        bool
	bindHolding func() (purgeAction, error)
}

func digestOf(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return fmt.Sprintf("%x", sha256.Sum256(b))
}
func action(kind, label string, identity any, run func(context.Context) error) purgeAction {
	return purgeAction{step: inventory.PurgeStep{Kind: kind, Digest: digestOf([]any{kind, label, identity})}, label: label, run: run}
}

var errPurgeChanged = errors.New("removal resources changed or ownership uncertain; stop and inspect")

func descriptor(f *os.File) int { return int(f.Fd()) }

// Directory timestamps and link counts change while children are removed.
// Bind the directory itself, and bind every name and child independently.
type resourceID struct {
	Dev, Ino          uint64
	Mode, UID, GID    uint32
	Size              int64
	Modified, Changed unix.Timespec
}

func identify(f *os.File) (resourceID, error) {
	stamp, err := entryStamp(f)
	id := stamp.ID
	if id.dir() {
		id.Size, id.Modified, id.Changed = 0, unix.Timespec{}, unix.Timespec{}
	}
	return id, err
}

// Directory timestamps and link counts are stable between the content
// pass and admission, but change during isolation and child removal.
type purgeStamp struct {
	ID    resourceID
	Links uint64
}

func entryStamp(f *os.File) (purgeStamp, error) {
	var s unix.Stat_t
	if err := unix.Fstat(descriptor(f), &s); err != nil {
		return purgeStamp{}, err
	}
	id := resourceID{Dev: uint64(s.Dev), Ino: s.Ino, Mode: uint32(s.Mode), UID: s.Uid, GID: s.Gid}
	if !id.dir() && (s.Mode&unix.S_IFMT != unix.S_IFREG || s.Nlink != 1) {
		return purgeStamp{}, errPurgeChanged
	}
	id.Size, id.Modified, id.Changed = s.Size, s.Mtim, s.Ctim
	return purgeStamp{id, uint64(s.Nlink)}, nil
}
func (i resourceID) dir() bool { return i.Mode&unix.S_IFMT == unix.S_IFDIR }

func childDir(parent *os.File, name string, create bool) (*os.File, error) {
	f, err := inspect.Child(parent, name)
	if create && errors.Is(err, os.ErrNotExist) {
		if err = unix.Mkdirat(descriptor(parent), name, 0700); err != nil {
			return nil, err
		}
		if err = parent.Sync(); err != nil {
			return nil, err
		}
		f, err = inspect.Child(parent, name)
	}
	if err != nil {
		return nil, err
	}
	if err = ownedObject(f, os.Geteuid(), os.ModeDir|0700); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

type purgeTree struct {
	base, app, id, op, kind string
	root, parent, tree      resourceID
}

func (t purgeTree) open() (*os.File, error) {
	f, err := inspect.Open(t.base)
	if err != nil {
		return nil, err
	}
	if got, e := identify(f); e != nil || got != t.root {
		f.Close()
		return nil, errPurgeChanged
	}
	return f, nil
}
func (t purgeTree) move(ctx context.Context) error {
	root, err := t.open()
	if err != nil {
		return err
	}
	defer root.Close()
	src := root
	if t.app != "" {
		src, err = childDir(root, t.app, false)
		if err != nil {
			return err
		}
		defer src.Close()
	}
	if got, e := identify(src); e != nil || got != t.parent {
		return errPurgeChanged
	}
	hold, err := childDir(root, ".purge", true)
	if err != nil {
		return err
	}
	defer hold.Close()
	dest, err := childDir(hold, t.op, true)
	if err != nil {
		return err
	}
	defer dest.Close()
	if err = onlyEntries(dest); err != nil {
		return err
	}
	f, err := inspect.Child(src, t.id)
	if err != nil {
		return err
	}
	defer f.Close()
	if got, e := identify(f); e != nil || got != t.tree || got.Dev != t.root.Dev {
		return errPurgeChanged
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if err = renameAtNew(descriptor(src), t.id, descriptor(dest), t.id); err != nil {
		return err
	}
	moved, err := inspect.Child(dest, t.id)
	if err != nil {
		return err
	}
	defer moved.Close()
	if got, e := identify(moved); e != nil || got != t.tree {
		return errPurgeChanged
	}
	return errors.Join(src.Sync(), dest.Sync())
}

// The private operation directory is created after intent. Pin it in
// the move checkpoint, before removing the first child. Recheck it
// after a restart, even when the previously held tree is now empty.
func (t purgeTree) cleanupAction() purgeAction {
	a := action(t.kind, "remove empty holding directory", []any{t.root, t.id, t.op}, nil)
	a.bindHolding = func() (purgeAction, error) {
		id, err := t.holdingIdentity("")
		if err != nil {
			return purgeAction{}, err
		}
		return action(t.kind, a.label, id, func(context.Context) error { _, e := t.holdingIdentity(id); return e }), nil
	}
	return a
}
func (t purgeTree) holdingIdentity(remove string) (string, error) {
	root, err := t.open()
	if err != nil {
		return "", err
	}
	defer root.Close()
	hold, err := childDir(root, ".purge", false)
	if err != nil {
		return "", err
	}
	defer hold.Close()
	op, err := childDir(hold, t.op, false)
	if err != nil {
		return "", err
	}
	defer op.Close()
	h, err := identify(hold)
	if err != nil {
		return "", err
	}
	o, err := identify(op)
	if err != nil {
		return "", err
	}
	identity := digestOf([]any{t.root, t.id, t.op, h, o})
	if remove == "" {
		return identity, nil
	}
	if identity != remove {
		return "", errPurgeChanged
	}
	if err = onlyEntries(op); err != nil {
		return "", err
	}
	if err = unix.Unlinkat(descriptor(hold), t.op, unix.AT_REMOVEDIR); err != nil {
		return "", err
	}
	return identity, hold.Sync()
}

// Reopen relative to validated descriptors for every unlink. An unexpected
// child prevents rmdir. No recursive delete, symlink resolution or copy.
func (t purgeTree) unlink(rel string, ancestors []resourceID, want resourceID) error {
	return t.held(rel, ancestors, want, func(p *os.File, name string) error {
		flags := 0
		if want.dir() {
			flags = unix.AT_REMOVEDIR
		}
		return unix.Unlinkat(descriptor(p), name, flags)
	})
}

// held calls remove for one entry of the held tree, once it and every folder
// above it are the reviewed ones.
func (t purgeTree) held(rel string, ancestors []resourceID, want resourceID, remove func(*os.File, string) error) error {
	root, err := t.open()
	if err != nil {
		return err
	}
	defer root.Close()
	hold, err := childDir(root, ".purge", false)
	if err != nil {
		return err
	}
	defer hold.Close()
	p, err := childDir(hold, t.op, false)
	if err != nil {
		return err
	}
	defer p.Close()
	names := strings.Split(filepath.Join(t.id, rel), "/")
	for i, name := range names {
		f, e := inspect.Child(p, name)
		if e != nil {
			return e
		}
		defer f.Close()
		got, e := identify(f)
		if e != nil {
			return e
		}
		if i < len(names)-1 {
			if i >= len(ancestors) || got != ancestors[i] {
				return errPurgeChanged
			}
			p = f
			continue
		}
		if got != want {
			return errPurgeChanged
		}
		if e = remove(p, name); e != nil {
			return e
		}
		return p.Sync()
	}
	return errPurgeChanged
}

type purgeDigest struct {
	stamp   purgeStamp
	content string
	holes   *backup.Entry // What a backup has instead, see backup.HashUpload.
}

type purgeDigests map[string]purgeDigest

// A missing entry is a mismatch. Never fall back to reading payload bytes
// when an admission-time lookup fails.
func (d purgeDigests) lookup(f *os.File, stamp purgeStamp) (string, error) {
	known, ok := d[f.Name()]
	if !ok || known.stamp != stamp {
		return "", errPurgeChanged
	}
	return known.content, nil
}

func retiredHash(ctx context.Context, f *os.File, size int64, buf []byte) (string, error) {
	h := sha256.New()
	n, err := io.CopyBuffer(h, io.LimitReader(archiveReader{ctx, f}, size), buf)
	if err != nil {
		return "", err
	}
	if n != size {
		return "", io.ErrUnexpectedEOF
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

type purgeFiles struct {
	moves, files []purgeAction
	entries      []backup.Entry
	digests      purgeDigests
	collect      bool
	seen         int
	staticBytes  int64
	hashBuffer   []byte
	left         []inventory.PurgeStep // Of a removal that has begun.
	site         *inventory.RetirementPreview
	proof        bool // The entries are compared with a backup.
}

func (z *purgeFiles) scanRoots(ctx context.Context, l layout, app string, state inventory.PurgeState) error {
	if state.Sequence > 0 {
		z.left = state.Steps[state.Next:]
	}
	for _, tree := range []purgeTree{
		{base: l.sites, app: app, id: state.Target, op: state.ID, kind: "uploads"},
		{base: l.publicRoot(), id: state.Target, op: state.ID, kind: "static"},
	} {
		if err := z.scan(ctx, tree, state); err != nil {
			return err
		}
	}
	if !z.collect && z.seen != len(z.digests) {
		return errPurgeChanged
	}
	return nil
}

func (z *purgeFiles) walk(ctx context.Context, t purgeTree, f *os.File, rel string, ancestors []resourceID, remaining *int) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	stamp, err := entryStamp(f)
	if err != nil {
		return err
	}
	id := stamp.ID
	if t.app != "" && z.site.Schema >= inventory.FilesSchemaVersion && folderStores[rel] != "" {
		return z.store(ctx, t, f, rel, ancestors)
	}
	if t.app != "" && rel == "uploads" && !z.proof {
		// Nothing is compared, so a link in it does not matter. A removal that
		// an earlier version began goes on with each file.
		a, err := t.folderAction(f, rel, ancestors, "the uploads")
		if err != nil {
			return err
		}
		if z.left == nil || slices.Contains(z.left, a.step) {
			if !z.collect {
				z.files = append(z.files, a)
			}
			return nil
		}
	}
	var content string
	var holes *backup.Entry
	// JSON has no other bytes than UTF-8, and two names must not look the same.
	var known any = rel
	if !utf8.ValidString(rel) {
		known = []byte(rel)
	}
	identity := func() []any { return []any{t.root, t.id, known, ancestors, id, content} }
	if !z.collect {
		if content, err = z.digests.lookup(f, stamp); err != nil {
			return err
		}
		holes = z.digests[f.Name()].holes
		z.seen++
	}
	if id.dir() {
		id.Size, id.Modified, id.Changed = 0, unix.Timespec{}, unix.Timespec{}
		// Each uploads directory and each static release's public tree
		// has its own budget, excluding the enclosing managed directories.
		offset := 1
		if t.kind == "static" {
			offset = 2
		}
		if len(ancestors) == offset {
			z.staticBytes = 0
			budget := retiredEntryLimit
			remaining = &budget
		}
		if len(ancestors)-offset > retiredDepthLimit {
			return errRetiredDepth
		}
		names, e := retiredNames(f, remaining)
		if e != nil {
			return e
		}
		parents := append(slices.Clip(ancestors), id)
		for _, name := range names {
			child, e := inspect.Child(f, name)
			if e != nil && t.kind == "uploads" && rel != "" && z.proof {
				return fmt.Errorf("no backup has all of the uploads: %q: %w. Save what you need yourself and use --waive-backup", filepath.Join(rel, name), e)
			}
			if e != nil {
				return e
			}
			e = z.walk(ctx, t, child, filepath.Join(rel, name), parents, remaining)
			child.Close()
			if e != nil {
				return e
			}
		}
		content = fmt.Sprintf("%x", sha256.Sum256(nil))
	} else if z.collect {
		if t.kind == "static" && filepath.Base(rel) == "manifest.json" && len(ancestors) == 2 && id.Size > 32<<20 {
			return errManifestLimit
		}
		if t.kind == "static" && len(ancestors) > 2 {
			if id.Size > (1<<30)-z.staticBytes {
				return errStaticLimit
			}
			z.staticBytes += id.Size
		}
		if t.kind == "uploads" {
			if holes, err = backup.HashUpload(ctx, f); err != nil {
				return err
			}
		}
		if holes != nil {
			// The zeros would take hours. Only a removal that an earlier version
			// began knows the file by them.
			content = holes.SHA256
			step := action(t.kind, removeHeldEntry, identity(), nil).step
			if z.left == nil || slices.Contains(z.left, step) {
				z.digests[f.Name()] = purgeDigest{stamp, content, holes}
				return sameStamp(f, stamp)
			}
		}
		if content, err = z.hash(ctx, f, id.Size); err != nil {
			return err
		}
	}
	if err = sameStamp(f, stamp); err != nil {
		return err
	}
	if z.collect {
		z.digests[f.Name()] = purgeDigest{stamp, content, holes}
		return nil
	}
	if rel != "" {
		path := rel
		if t.kind == "static" {
			path = "static/" + rel
		}
		e := backup.Entry{Name: "sites/" + t.id + "/" + path, Directory: id.dir(), Mode: int(id.Mode & 0777), UID: int(id.UID), GID: int(id.GID), Size: id.Size, SHA256: content}
		if holes != nil {
			e.Size, e.SHA256, e.Holes = holes.Size, holes.SHA256, true
		}
		z.entries = append(z.entries, e)
	}
	a := action(t.kind, removeHeldEntry, identity(), func(ctx context.Context) error { return t.unlink(rel, ancestors, id) })
	a.file = true
	z.files = append(z.files, a)
	return nil
}

const removeHeldEntry = "remove held entry"

func sameStamp(f *os.File, stamp purgeStamp) error {
	if after, err := entryStamp(f); err != nil || after != stamp {
		return errPurgeChanged
	}
	return nil
}

// The walk is serial. Reuse a single buffer across all files.
func (z *purgeFiles) hash(ctx context.Context, f *os.File, size int64) (string, error) {
	if z.hashBuffer == nil {
		z.hashBuffer = make([]byte, 32<<10)
	}
	return retiredHash(ctx, f, size, z.hashBuffer)
}

func (z *purgeFiles) scan(ctx context.Context, t purgeTree, state inventory.PurgeState) error {
	resume := state.Sequence != 0
	root, err := inspect.Open(t.base)
	if errors.Is(err, os.ErrNotExist) && t.kind == "static" {
		return nil
	}
	if err != nil {
		return err
	}
	defer root.Close()
	mode := os.ModeDir | 0700
	if t.kind == "static" {
		mode = os.ModeDir | 0755
	}
	if err = ownedObject(root, os.Geteuid(), mode); err != nil {
		return err
	}
	if t.root, err = identify(root); err != nil {
		return err
	}
	var source, held, op *os.File
	parent := root
	if t.app != "" {
		parent, err = childDir(root, t.app, false)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if parent != nil {
			defer parent.Close()
		}
	}
	if parent != nil {
		if t.parent, err = identify(parent); err != nil {
			return err
		}
		source, err = inspect.Child(parent, t.id)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if source != nil {
			defer source.Close()
		}
	}
	hold, err := childDir(root, ".purge", false)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if hold != nil {
		defer hold.Close()
		names, e := hold.Readdirnames(-1)
		if e != nil {
			return e
		}
		if len(names) != 0 {
			if !resume || len(names) != 1 || names[0] != t.op {
				return errors.New("unexpected holding directory")
			}
			op, err = childDir(hold, t.op, false)
			if err != nil {
				return err
			}
			defer op.Close()
			held, err = inspect.Child(op, t.id)
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
			if held != nil {
				defer held.Close()
				err = onlyEntries(op, t.id)
			} else {
				err = onlyEntries(op)
			}
			if err != nil {
				return err
			}
		}
	}
	if source != nil && held != nil {
		return errPurgeChanged
	}
	tree := held
	if source != nil {
		tree = source
	}
	if tree != nil {
		if err = ownedObject(tree, os.Geteuid(), mode); err != nil {
			return err
		}
		if t.tree, err = identify(tree); err != nil {
			return err
		}
		if source != nil && !z.collect {
			z.moves = append(z.moves, action(t.kind, "isolate directory", []any{t.root, t.parent, t.tree, t.id, t.op}, t.move))
		}
		budget := retiredEntryLimit
		if err = z.walk(ctx, t, tree, "", nil, &budget); err != nil {
			return err
		}
	}
	if !z.collect && (op != nil || source != nil) {
		cleanup := t.cleanupAction()
		if resume && !stillDue(state, cleanup.step) {
			if source != nil {
				return errPurgeChanged
			}
			cleanup, err = cleanup.bindHolding()
			if err != nil {
				return err
			}
		}
		z.files = append(z.files, cleanup)
	}
	return nil
}

func abandonHolding(base, target, op string, mode os.FileMode) error {
	root, err := inspect.Open(base)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer root.Close()
	if err = ownedObject(root, os.Geteuid(), os.ModeDir|mode); err != nil {
		return err
	}
	id, err := identify(root)
	if err != nil {
		return err
	}
	t := purgeTree{base: base, root: id, id: target, op: op}
	identity, err := t.holdingIdentity("")
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	_, err = t.holdingIdentity(identity)
	return err
}
