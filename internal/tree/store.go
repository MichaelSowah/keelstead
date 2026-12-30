// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package tree

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/google/uuid"
	"golang.org/x/sys/unix"

	"github.com/keelstead/keelstead/internal/inspect"
)

// A tree is <root>/<digest>/app beside its list. Root and <digest> are closed
// for everybody but root. Below app any user can read, because the container of
// a site is another user and gets only that folder.
const (
	listFile = "list.json"
	draft    = ".new-"
	replaced = ".old-"
	listSize = 32 << 20
)

// Only tests change it.
var flush = Flush

// Dir is the folder that a container gets.
func Dir(root, name string) (string, error) {
	if !digest.MatchString(name) || !filepath.IsAbs(root) {
		return "", errors.New("invalid name of prepared files")
	}
	return filepath.Join(root, name, "app"), nil
}

func closed(dir string) error {
	i, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if i.Mode() != os.ModeDir|0700 || int(i.Sys().(*syscall.Stat_t).Uid) != os.Geteuid() {
		return fmt.Errorf("unsafe owner, type or permissions at %s", dir)
	}
	return nil
}

func syncDir(dir string) error {
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}

// Draft is a tree that is not published. Nothing can use it.
type Draft struct {
	root, dir string
	// open is its folder, locked. The system drops the lock when the program
	// ends, so Sweep knows a draft that nobody works on.
	open    *os.File
	list    List
	seen    map[string]string
	folders map[string]bool
	failed  error
}

// Begin starts a tree. The caller has checked that the disk has room for it.
func Begin(root string) (*Draft, error) {
	if err := os.Mkdir(root, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return nil, err
	}
	if err := closed(root); err != nil {
		return nil, err
	}
	dir := filepath.Join(root, draft+uuid.NewString())
	if err := os.Mkdir(dir, 0700); err != nil {
		return nil, err
	}
	d := &Draft{root: root, dir: dir, seen: map[string]string{}, folders: map[string]bool{}}
	var err error
	if d.open, err = os.Open(dir); err == nil {
		err = unix.Flock(int(d.open.Fd()), unix.LOCK_EX|unix.LOCK_NB)
	}
	if err == nil {
		err = os.Mkdir(filepath.Join(dir, "app"), 0700)
	}
	if err != nil {
		return nil, errors.Join(err, d.Discard())
	}
	return d, nil
}

// Sweep removes the drafts that a stopped program left. It leaves those that
// somebody works on, and new ones, which may have no lock yet.
func Sweep(root string) error {
	_, drafts, err := Trees(root)
	for _, name := range drafts {
		err = errors.Join(err, sweep(filepath.Join(root, name)))
	}
	return err
}

func sweep(dir string) error {
	i, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) || err == nil && (!i.IsDir() || time.Since(i.ModTime()) < time.Minute) {
		return nil
	}
	if err != nil {
		return err
	}
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer f.Close()
	if err = unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); errors.Is(err, unix.EWOULDBLOCK) {
		return nil
	} else if err != nil {
		return err
	}
	// Published in this moment, it has another name and is no draft any more.
	if now, err := os.Lstat(dir); err != nil || !os.SameFile(now, i) {
		return nil
	}
	return os.RemoveAll(dir)
}

// Installed records that Composer made vendor.
func (d *Draft) Installed() { d.list.Installed = true }

// Discard removes what was written. After Publish it does nothing.
func (d *Draft) Discard() error {
	if d.dir == "" {
		return nil
	}
	err := os.RemoveAll(d.dir)
	d.close()
	return err
}

func (d *Draft) close() {
	d.dir = ""
	if d.open != nil {
		d.open.Close()
	}
}

// List is what the draft holds until now, in the order of a published tree.
func (d *Draft) List() List {
	l := d.list
	l.Entries = slices.Clone(l.Entries)
	slices.SortFunc(l.Entries, byPath)
	return l
}

// Open gives the files to somebody who reads them before they are published.
func (d *Draft) Open() (*os.Root, error) {
	if d.failed != nil || d.dir == "" {
		return nil, errors.Join(errors.New("these files are incomplete"), d.failed)
	}
	return os.OpenRoot(filepath.Join(d.dir, "app"))
}

func byPath(a, b Entry) int { return strings.Compare(a.Path, b.Path) }

// Size is what the draft holds until now.
func (d *Draft) Size() (entries int, bytes int64) { return len(d.list.Entries), d.list.Bytes }

// add checks an entry before anything of it is on the disk, and makes the
// folders above it. A failed draft accepts nothing more.
func (d *Draft) add(e Entry) (string, error) {
	if d.failed != nil {
		return "", d.failed
	}
	if d.dir == "" {
		return "", errors.New("these files are already published or discarded")
	}
	if err := ValidName(e.Path); err != nil {
		return "", err
	}
	if other, ok := d.seen[strings.ToLower(e.Path)]; ok {
		if other == e.Path {
			return "", fmt.Errorf("%q is there twice", Shown(e.Path))
		}
		return "", fmt.Errorf("%q and %q differ only in capital letters", Shown(other), Shown(e.Path))
	}
	if dir := path.Dir(e.Path); dir != "." {
		if err := d.Folder(dir); err != nil {
			return "", err
		}
	}
	if len(d.list.Entries) >= MaxFiles {
		return "", fmt.Errorf("more than %d files and folders", MaxFiles)
	}
	d.seen[strings.ToLower(e.Path)] = e.Path
	d.list.Entries = append(d.list.Entries, e)
	return filepath.Join(d.dir, "app", filepath.FromSlash(e.Path)), nil
}

func (d *Draft) fail(err error) error {
	if err != nil && d.failed == nil {
		d.failed = err
	}
	return err
}

// Folder adds a folder and those above it. An empty one stays in the tree. A
// second call for the same folder does nothing.
func (d *Draft) Folder(name string) error {
	if d.seen[strings.ToLower(name)] == name && name != "" {
		if d.folders[name] {
			return nil
		}
		return d.fail(fmt.Errorf("%q is a file and a folder", Shown(name)))
	}
	dir, err := d.add(Entry{Path: name, Kind: Folder})
	if err == nil {
		d.folders[name] = true
		err = os.Mkdir(dir, 0700)
	}
	return d.fail(err)
}

// File adds a file with exactly size bytes from src.
func (d *Draft) File(name string, executable bool, size int64, src io.Reader) error {
	if size < 0 || size > MaxBytes-d.list.Bytes {
		return d.fail(fmt.Errorf("more than %d MiB unpacked", MaxBytes>>20))
	}
	file, err := d.add(Entry{Path: name, Bytes: size, Executable: executable})
	if err != nil {
		return d.fail(err)
	}
	out, err := os.OpenFile(file, os.O_CREATE|os.O_EXCL|os.O_WRONLY|unix.O_NOFOLLOW, 0600)
	if err != nil {
		return d.fail(err)
	}
	defer out.Close()
	hash := sha256.New()
	n, err := io.Copy(io.MultiWriter(out, hash), io.LimitReader(src, size+1))
	if err == nil && n != size {
		err = fmt.Errorf("%q does not have the size that was announced", Shown(name))
	}
	if err == nil {
		err = out.Chmod(mode(executable))
	}
	d.list.Bytes += size
	d.list.Entries[len(d.list.Entries)-1].SHA256 = hex.EncodeToString(hash.Sum(nil))
	return d.fail(err)
}

func mode(executable bool) os.FileMode {
	if executable {
		return 0555
	}
	return 0444
}

// Link adds a link to another place in the project.
func (d *Draft) Link(name, target string) error {
	if err := validTarget(name, target); err != nil {
		return d.fail(err)
	}
	file, err := d.add(Entry{Path: name, Kind: Link, Target: target})
	if err == nil {
		err = os.Symlink(target, file)
	}
	return d.fail(err)
}

// Publish reads everything again and moves the tree to its digest, in one step.
// If the same tree is already there and complete, that one is kept. A damaged
// one is replaced.
func (d *Draft) Publish(ctx context.Context) (string, error) {
	if d.failed != nil || d.dir == "" {
		return "", errors.Join(errors.New("these files are incomplete"), d.failed)
	}
	slices.SortFunc(d.list.Entries, byPath)
	if err := d.list.check(); err != nil {
		return "", d.fail(err)
	}
	name := d.list.Digest()
	complete, there := false, false
	// Another program can publish the same files at the same time.
	for range 5 {
		_, damage := Verify(ctx, d.root, name)
		if damage == nil {
			return name, d.Discard()
		}
		if err := ctx.Err(); err != nil {
			return "", d.fail(err) // It says nothing about the saved files.
		}
		if !complete {
			if err := d.complete(ctx); err != nil {
				return "", d.fail(err)
			}
			complete = true
			continue
		}
		dir := filepath.Join(d.root, name)
		if there || !errors.Is(damage, os.ErrNotExist) {
			if err := setAside(dir); err != nil {
				return "", d.fail(err)
			}
		}
		err := os.Rename(d.dir, dir)
		if err == nil {
			d.close()
			return name, syncDir(d.root)
		}
		if there = errors.Is(err, os.ErrExist); !there {
			return "", d.fail(err)
		}
	}
	return "", d.fail(fmt.Errorf("cannot save the files %s", name))
}

// complete writes the list and the permissions, and compares what is there. All
// of it is on the disk when it returns.
func (d *Draft) complete(ctx context.Context) error {
	data := d.list.encode()
	if len(data) > listSize {
		return errors.New("the names of the files are too long together")
	}
	if err := os.WriteFile(filepath.Join(d.dir, listFile), data, 0600); err != nil {
		return err
	}
	app := filepath.Join(d.dir, "app")
	for _, e := range slices.Backward(d.list.Entries) {
		if e.Kind == Folder {
			if err := os.Chmod(filepath.Join(app, filepath.FromSlash(e.Path)), 0755); err != nil {
				return err
			}
		}
	}
	if err := os.Chmod(app, 0755); err != nil {
		return err
	}
	if err := verify(ctx, d.dir, d.list); err != nil {
		return err
	}
	return flush(d.open)
}

// setAside gives a damaged tree another name. A container that runs with it
// keeps it until it starts anew, so it is not removed here. See Replaced.
func setAside(dir string) error {
	i, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err == nil && i.IsDir() {
		err = os.Chmod(dir, 0700)
	}
	if err == nil {
		err = os.Rename(dir, filepath.Join(filepath.Dir(dir), replaced+filepath.Base(dir)+"-"+uuid.NewString()))
	}
	if errors.Is(err, os.ErrNotExist) {
		return nil // Somebody else was faster.
	}
	return err
}

// Read returns the list of a tree without reading its files again.
func Read(root, name string) (l List, err error) {
	app, err := Dir(root, name)
	if err != nil {
		return l, err
	}
	dir := filepath.Dir(app)
	if err = errors.Join(closed(root), closed(dir)); err != nil {
		return l, err
	}
	f, err := os.OpenFile(filepath.Join(dir, listFile), os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return l, err
	}
	defer f.Close()
	data, err := inspect.ReadFile(f, listSize)
	if err != nil {
		return l, err
	}
	if json.Unmarshal(data, &l) != nil || l.Digest() != name || !bytes.Equal(data, l.encode()) {
		return List{}, errors.New("the list of the prepared files was changed")
	}
	return l, l.check()
}

// Verify reads every file again. A version starts only from a tree that is
// still what was published.
func Verify(ctx context.Context, root, name string) (List, error) {
	l, err := Read(root, name)
	if err != nil {
		return l, err
	}
	return l, verify(ctx, filepath.Join(root, name), l)
}

// Trees lists what is in the store, and drafts that a stopped program left.
func Trees(root string) (trees, drafts []string, err error) {
	entries, err := os.ReadDir(root)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, nil
	}
	for _, e := range entries {
		switch name := e.Name(); {
		case digest.MatchString(name):
			trees = append(trees, name)
		case strings.HasPrefix(name, draft):
			drafts = append(drafts, name)
		case strings.HasPrefix(name, replaced):
		default:
			err = errors.Join(err, fmt.Errorf("unknown entry %q beside the prepared files", name))
		}
	}
	return
}

// Replaced lists trees that lost their name: damaged ones, and those that nobody
// needs. One can go once no container started before that runs any more.
func Replaced(root string) (old []string, err error) {
	entries, err := os.ReadDir(root)
	if errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), replaced) {
			old = append(old, e.Name())
		}
	}
	return
}

// verify compares the disk with the list: nothing missing, nothing more.
func verify(ctx context.Context, dir string, l List) error {
	root, err := os.OpenFile(filepath.Join(dir, "app"), os.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	defer root.Close()
	all, count := l.index(), 0
	var walk func(*os.File, string) error
	walk = func(f *os.File, at string) error {
		if err := same(f, 0755, unix.S_IFDIR); err != nil {
			return changed(at, err)
		}
		entries, err := f.ReadDir(-1)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			if err := ctx.Err(); err != nil {
				return err
			}
			name := path.Join(at, entry.Name())
			want, ok := all[name]
			if !ok {
				return changed(name, errors.New("it is new"))
			}
			count++
			if want.Kind == Link {
				if target, err := readLink(f, entry.Name()); err != nil || target != want.Target {
					return changed(name, err)
				}
				continue
			}
			child, err := inspect.Child(f, entry.Name())
			if err != nil {
				return changed(name, err)
			}
			if want.Kind == Folder {
				err = walk(child, name)
			} else {
				err = sameFile(child, want, io.Discard)
			}
			child.Close()
			if err != nil {
				return err
			}
		}
		return nil
	}
	if err = walk(root, "."); err != nil {
		return err
	}
	if count != len(l.Entries) {
		return errors.New("prepared files are missing")
	}
	return nil
}

func changed(name string, err error) error {
	return errors.Join(fmt.Errorf("the prepared files were changed at %q", Shown(name)), err)
}

func readLink(dir *os.File, name string) (string, error) {
	buf := make([]byte, 1025)
	n, err := unix.Readlinkat(int(dir.Fd()), name, buf)
	if err != nil {
		return "", err
	}
	return string(buf[:n]), nil
}

func same(f *os.File, perm os.FileMode, kind uint32) error {
	var st unix.Stat_t
	if err := unix.Fstat(int(f.Fd()), &st); err != nil {
		return err
	}
	if uint32(st.Mode) != kind|uint32(perm) || int(st.Uid) != os.Geteuid() {
		return errors.New("unexpected owner, type or permissions")
	}
	return nil
}

// sameFile compares a file with its entry and copies it.
func sameFile(f *os.File, e Entry, dst io.Writer) error {
	if err := same(f, mode(e.Executable), unix.S_IFREG); err != nil {
		return changed(e.Path, err)
	}
	hash := sha256.New()
	n, err := io.Copy(io.MultiWriter(dst, hash), io.LimitReader(f, e.Bytes+1))
	if err != nil {
		return err
	}
	if n != e.Bytes || hex.EncodeToString(hash.Sum(nil)) != e.SHA256 {
		return changed(e.Path, nil)
	}
	return nil
}
