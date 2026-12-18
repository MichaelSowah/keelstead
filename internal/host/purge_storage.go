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
	var s unix.Stat_t
	if err := unix.Fstat(descriptor(f), &s); err != nil {
		return resourceID{}, err
	}
	id := resourceID{Dev: uint64(s.Dev), Ino: s.Ino, Mode: uint32(s.Mode), UID: s.Uid, GID: s.Gid}
	if s.Mode&unix.S_IFMT != unix.S_IFDIR {
		if s.Mode&unix.S_IFMT != unix.S_IFREG || s.Nlink != 1 {
			return id, errPurgeChanged
		}
		id.Size, id.Modified, id.Changed = s.Size, s.Mtim, s.Ctim
	}
	return id, nil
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
		flags := 0
		if want.dir() {
			flags = unix.AT_REMOVEDIR
		}
		if e = unix.Unlinkat(descriptor(p), name, flags); e != nil {
			return e
		}
		return p.Sync()
	}
	return errPurgeChanged
}

type purgeFiles struct {
	moves, files []purgeAction
	entries      []backup.Entry
}

func (z *purgeFiles) walk(ctx context.Context, t purgeTree, f *os.File, rel string, ancestors []resourceID) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	id, err := identify(f)
	if err != nil {
		return err
	}
	if !utf8.ValidString(rel) || len(ancestors) > 68 || len(z.entries) > 250000 {
		return errPurgeChanged
	}
	var content string
	if id.dir() {
		names, e := f.Readdirnames(-1)
		if e != nil {
			return e
		}
		slices.Sort(names)
		parents := append(slices.Clip(ancestors), id)
		for _, name := range names {
			child, e := inspect.Child(f, name)
			if e != nil {
				return e
			}
			e = z.walk(ctx, t, child, filepath.Join(rel, name), parents)
			child.Close()
			if e != nil {
				return e
			}
		}
		content = fmt.Sprintf("%x", sha256.Sum256(nil))
	} else {
		h := sha256.New()
		if _, err = io.CopyN(h, archiveReader{ctx, f}, id.Size); err != nil {
			return err
		}
		content = fmt.Sprintf("%x", h.Sum(nil))
	}
	if after, e := identify(f); e != nil || after != id {
		return errPurgeChanged
	}
	if rel != "" {
		path := rel
		if t.kind == "static" {
			path = "static/" + rel
		}
		z.entries = append(z.entries, backup.Entry{Name: "sites/" + t.id + "/" + path, Directory: id.dir(), Mode: int(id.Mode & 0777), UID: int(id.UID), GID: int(id.GID), Size: id.Size, SHA256: content})
	}
	a := action(t.kind, "remove held entry", []any{t.root, t.id, rel, ancestors, id, content}, func(ctx context.Context) error { return t.unlink(rel, ancestors, id) })
	a.file = true
	z.files = append(z.files, a)
	return nil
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
		if source != nil {
			z.moves = append(z.moves, action(t.kind, "isolate directory", []any{t.root, t.parent, t.tree, t.id, t.op}, t.move))
		}
		if err = z.walk(ctx, t, tree, "", nil); err != nil {
			return err
		}
	}
	if op != nil || source != nil {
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
