// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/keelstead/keelstead/internal/inventory"
)

// Every test here is one command, so together they need more time.
func init() { commandRemoval.left = time.Hour }

// stopAfter is a context that ends after it was asked so often.
type stopAfter struct {
	context.Context
	asked *int
}

func (c stopAfter) Err() error {
	if *c.asked--; *c.asked < 0 {
		return context.DeadlineExceeded
	}
	return nil
}

// deepFolder makes folders inside each other, with a file in each. Such a path
// is too long for one call, so every step starts at an open folder.
func deepFolder(t *testing.T, top string, levels int) {
	t.Helper()
	fd, err := unix.Open(top, unix.O_RDONLY|unix.O_DIRECTORY, 0)
	must(t, err)
	for range levels {
		file, err := unix.Openat(fd, "f", unix.O_CREAT|unix.O_WRONLY, 0600)
		must(t, err)
		must(t, unix.Close(file))
		must(t, unix.Mkdirat(fd, "d", 0755))
		next, err := unix.Openat(fd, "d", unix.O_RDONLY|unix.O_DIRECTORY, 0)
		must(t, err)
		must(t, unix.Close(fd))
		fd = next
	}
	must(t, unix.Close(fd))
}

func removeIn(t *testing.T, ctx context.Context, parent, name string) error {
	t.Helper()
	dir, err := os.Open(parent)
	must(t, err)
	defer dir.Close()
	return removeFolder(ctx, dir, name)
}

func gone(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("still there:", path, err)
	}
}

func TestRemoveFolder(t *testing.T) {
	parent, outside := t.TempDir(), t.TempDir()
	must(t, os.WriteFile(filepath.Join(outside, "mine"), []byte("x"), 0600))
	top := filepath.Join(parent, "site")

	// Very deep, with fewer files open than levels.
	must(t, os.Mkdir(top, 0755))
	deepFolder(t, top, 1000)
	var limit unix.Rlimit
	must(t, unix.Getrlimit(unix.RLIMIT_NOFILE, &limit))
	low := limit
	low.Cur = 200
	must(t, unix.Setrlimit(unix.RLIMIT_NOFILE, &low))
	err := removeIn(t, t.Context(), parent, "site")
	must(t, unix.Setrlimit(unix.RLIMIT_NOFILE, &limit))
	must(t, err)
	gone(t, top)

	// More names than one part, and links that lead out.
	must(t, os.MkdirAll(filepath.Join(top, "many"), 0755))
	for i := range 2*readNames + 10 {
		must(t, os.WriteFile(filepath.Join(top, "many", fmt.Sprint(i)), nil, 0600))
	}
	must(t, os.Symlink(outside, filepath.Join(top, "folder")))
	must(t, os.Symlink(filepath.Join(outside, "mine"), filepath.Join(top, "file")))
	must(t, unix.Mkfifo(filepath.Join(top, "pipe"), 0600))
	must(t, removeIn(t, t.Context(), parent, "site"))
	gone(t, top)
	must(t, removeIn(t, t.Context(), parent, "site"))
	if string(read(t, filepath.Join(outside, "mine"))) != "x" {
		t.Fatal("followed a link")
	}
	must(t, os.Symlink(outside, top))
	if removeIn(t, t.Context(), parent, "site") == nil {
		t.Fatal("removed through a link")
	}
	must(t, os.Remove(top))

	// A pass that ends early leaves less for the next one, so the last is reached.
	must(t, os.Mkdir(top, 0755))
	deepFolder(t, top, 200)
	for i := range 500 {
		must(t, os.WriteFile(filepath.Join(top, fmt.Sprint(i)), nil, 0600))
	}
	passes := 0
	for ; ; passes++ {
		asked := 300
		if err = removeIn(t, stopAfter{t.Context(), &asked}, parent, "site"); err == nil {
			break
		} else if !errors.Is(err, context.DeadlineExceeded) || passes > 20 {
			t.Fatal(passes, err)
		}
	}
	if gone(t, top); passes < 2 {
		t.Fatal("no limit", passes)
	}

	// One that stays does not keep the others.
	if os.Geteuid() != 0 {
		must(t, os.MkdirAll(filepath.Join(top, "a/closed"), 0755))
		must(t, os.WriteFile(filepath.Join(top, "a/closed/x"), nil, 0600))
		for _, name := range []string{"0", "a/0", "a/z", "z"} {
			must(t, os.WriteFile(filepath.Join(top, name), nil, 0600))
		}
		must(t, os.Chmod(filepath.Join(top, "a/closed"), 0500))
		if err = removeIn(t, t.Context(), parent, "site"); !errors.Is(err, os.ErrPermission) {
			t.Fatal(err)
		}
		for _, name := range []string{"0", "a/0", "a/z", "z"} {
			gone(t, filepath.Join(top, name))
		}
		must(t, os.Chmod(filepath.Join(top, "a/closed"), 0700))
	}
}

// A command and the agent can remove the same folder at the same time. What the
// other one removed is gone, and no failure.
func TestRemoveFolderTwice(t *testing.T) {
	parent := t.TempDir()
	top := filepath.Join(parent, "site")
	for range 10 {
		for i := range 40 {
			must(t, os.MkdirAll(filepath.Join(top, fmt.Sprint(i), "a/b"), 0755))
		}
		start, ends := make(chan struct{}), make(chan error)
		for range 2 {
			dir, err := os.Open(parent)
			must(t, err)
			go func() {
				defer dir.Close()
				<-start
				ends <- removeFolder(t.Context(), dir, "site")
			}()
		}
		close(start)
		if err := errors.Join(<-ends, <-ends); err != nil {
			t.Fatal(err)
		}
		gone(t, top)
	}
}

// What was put away goes without the lock, at whatever pass, and nothing else.
func TestRemoveAway(t *testing.T) {
	h := newFilesLab(t)
	s := h.deploy(commitOf(t, h.SiteManager, "one"))
	base := filepath.Join(h.host.sites, s.ID, s.ID)
	var put []string
	for _, store := range []string{keptFolders, madeFolders, temporaries} {
		dir := filepath.Join(base, store, "old")
		must(t, os.MkdirAll(filepath.Join(dir, "a/b"), 0700))
		put = append(put, dir)
	}
	must(t, os.MkdirAll(filepath.Join(base, "uploads", away+"x"), 0700))
	before := h.mount(s.Active, "/app/storage")
	names := func() (list []string) {
		for _, dir := range put {
			entries, err := filepath.Glob(filepath.Join(filepath.Dir(dir), away+"*"))
			must(t, err)
			list = append(list, entries...)
		}
		return
	}
	for _, dir := range put {
		must(t, putAway(dir))
		must(t, putAway(dir))
		gone(t, dir)
	}
	if len(names()) != 3 {
		t.Fatal(names())
	}
	if err := h.host.removeAway(t.Context(), 0); !errors.Is(err, context.DeadlineExceeded) || len(names()) != 3 {
		t.Fatal(err, names())
	}
	// A command removes it when it has given the lock back, but all its calls
	// together only for a moment.
	write := func() {
		t.Helper()
		must(t, h.withInventory(true, func(*inventory.Store, inventory.Server) error { return nil }))
	}
	if commandBudget > 2*time.Second {
		t.Fatal(commandBudget)
	}
	commandRemoval.left = time.Nanosecond
	write()
	if len(names()) != 3 || commandRemoval.left > 0 {
		t.Fatal(names(), commandRemoval.left)
	}
	write()
	if len(names()) != 3 {
		t.Fatal(names())
	}
	commandRemoval.left = time.Hour
	must(t, h.withInventory(true, func(*inventory.Store, inventory.Server) error {
		if len(names()) != 3 {
			t.Fatal(names())
		}
		return nil
	}))
	if len(names()) != 0 {
		t.Fatal(names())
	}
	for _, dir := range []string{before, filepath.Join(base, "uploads", away+"x")} {
		if _, err := os.Stat(dir); err != nil {
			t.Fatal(err)
		}
	}
	// The agent goes on by itself.
	must(t, os.Mkdir(put[0], 0700))
	must(t, putAway(put[0]))
	ctx, cancel := context.WithCancel(t.Context())
	tick, done := make(chan time.Time), make(chan struct{})
	go func() { defer close(done); h.keepRemoving(ctx, tick) }()
	tick <- time.Now()
	must(t, os.Mkdir(put[1], 0700))
	must(t, putAway(put[1]))
	tick <- time.Now()
	tick <- time.Now()
	cancel()
	<-done
	if len(names()) != 0 {
		t.Fatal(names())
	}
}
