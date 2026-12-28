// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"golang.org/x/sys/unix"

	"github.com/keelstead/keelstead/internal/inspect"
)

const (
	// readNames is how many names are read at once. A site can make millions,
	// and all of them at once would fill the memory of the agent.
	readNames = 1024
	// removeDepth is how many folders are open at the same time.
	removeDepth = 48
	// removeBudget is the limit of one pass. The next one goes on.
	removeBudget = 20 * time.Second
	// commandBudget is for all calls of one command together. An operator waits
	// for it, and the agent removes the rest.
	commandBudget = time.Second
	// away is the start of a name that nothing uses any more. Whatever has it can
	// be removed at any time and without a lock.
	away = ".gone-"
)

// eachName reads the names in an open folder in parts.
func eachName(ctx context.Context, dir *os.File, fn func(name string) error) error {
	for {
		names, end := dir.Readdirnames(readNames)
		for _, name := range names {
			if err := errors.Join(ctx.Err(), fn(name)); err != nil {
				return err
			}
		}
		if lastName(end) {
			return nil
		} else if end != nil {
			return end
		}
	}
}

// lastName reports whether there is nothing more to read, also because somebody
// removed the open folder. Linux then has no such folder any more.
func lastName(err error) bool { return err == io.EOF || errors.Is(err, os.ErrNotExist) }

// childOrGone opens a folder, or returns nil if it is not there any more. Another
// pass can remove it at any time, also between two looks. Then its name can stay
// for a moment longer than the folder.
func childOrGone(dir *os.File, name string) (*os.File, error) {
	for try := 0; ; try++ {
		child, err := inspect.Child(dir, name)
		if err == nil {
			return child, nil
		}
		var st unix.Stat_t
		if unix.Fstatat(int(dir.Fd()), name, &st, unix.AT_SYMLINK_NOFOLLOW) == unix.ENOENT {
			return nil, nil
		}
		if try == 2 {
			return nil, err
		}
		time.Sleep(time.Millisecond)
	}
}

// removeFolder removes a folder that a site could write, whatever is in it. Every
// step starts at an open folder and follows no link, and none leads to another
// disk. A context that ends stops it, and the next call goes on with what is
// left. One entry that cannot be removed does not keep the others.
func removeFolder(ctx context.Context, parent *os.File, name string) error {
	dir, err := childOrGone(parent, name)
	if dir == nil {
		return err
	}
	if err = emptyTree(ctx, dir); err != nil {
		return err
	}
	return unlinkAt(parent, name, unix.AT_REMOVEDIR)
}

func unlinkAt(dir *os.File, name string, flags int) error {
	err := unix.Unlinkat(int(dir.Fd()), name, flags)
	if errors.Is(err, unix.ENOENT) {
		return nil
	}
	return err
}

type removeLevel struct {
	dir     *os.File
	name    string
	names   []string // Read, but not looked at yet.
	removed bool     // Something, since the names were read from the start.
}

// emptyTree removes everything in a folder, and closes it.
func emptyTree(ctx context.Context, top *os.File) (failed error) {
	open := []*removeLevel{{dir: top}}
	defer func() {
		for _, l := range open {
			l.dir.Close()
		}
	}()
	fail := func(err error) {
		if failed == nil { // One is enough. There can be millions.
			failed = err
		}
	}
	for len(open) > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		last := len(open) - 1
		l := open[last]
		if len(l.names) == 0 {
			var end error
			if l.names, end = l.dir.Readdirnames(readNames); len(l.names) > 0 {
				continue
			}
			if !lastName(end) {
				fail(end)
			} else if l.removed {
				// Removing can move names to a place that was already read.
				l.removed = false
				if _, err := l.dir.Seek(0, io.SeekStart); err == nil {
					continue
				}
			}
			l.dir.Close()
			if open = open[:last]; last > 0 {
				open[last-1].remove(l.name, unix.AT_REMOVEDIR, fail)
			}
			continue
		}
		name := l.names[0]
		l.names = l.names[1:]
		var st unix.Stat_t
		if err := unix.Fstatat(int(l.dir.Fd()), name, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
			if errors.Is(err, unix.ENOENT) {
				l.removed = true // By another pass, so read again.
			} else {
				fail(err)
			}
			continue
		}
		if st.Mode&unix.S_IFMT != unix.S_IFDIR {
			l.remove(name, 0, fail)
			continue
		}
		if len(open) == removeDepth {
			// Too deep to keep every folder above it open. At the top it is not.
			if err := unix.Renameat(int(l.dir.Fd()), name, int(top.Fd()), away+uuid.NewString()); err != nil && !errors.Is(err, unix.ENOENT) {
				fail(err)
			} else {
				l.removed, open[0].removed = true, true
			}
			continue
		}
		dir, err := childOrGone(l.dir, name)
		if err != nil {
			fail(err)
			continue
		} else if dir == nil {
			l.removed = true
			continue
		}
		open = append(open, &removeLevel{dir: dir, name: name})
	}
	return failed
}

func (l *removeLevel) remove(name string, flags int, fail func(error)) {
	if err := unlinkAt(l.dir, name, flags); err != nil {
		fail(err)
	} else {
		l.removed = true
	}
}

// putAway takes a folder of a site out of use at once. The caller has the lock,
// and removeAway removes it later without one.
func putAway(dir string) error {
	err := os.Rename(dir, filepath.Join(filepath.Dir(dir), away+uuid.NewString()))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// removeAway removes for a limited time what was put away on this server. What
// is left has the same name, so the next pass finds it.
func (l layout) removeAway(ctx context.Context, limit time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	sites, err := inspect.Open(l.sites)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	defer sites.Close()
	var failed error
	// below calls fn for the folders inside one. What is no folder is not ours.
	below := func(dir *os.File, names func(string) bool, fn func(*os.File) error) error {
		return eachName(ctx, dir, func(name string) error {
			if !names(name) {
				return nil
			}
			next, err := inspect.Child(dir, name)
			if err != nil {
				return nil
			}
			defer next.Close()
			return fn(next)
		})
	}
	id := func(name string) bool { return uuid.Validate(name) == nil }
	gone := func(dir *os.File) error {
		return eachName(ctx, dir, func(name string) error {
			if strings.HasPrefix(name, away) {
				failed = errors.Join(failed, removeFolder(ctx, dir, name))
			}
			return nil
		})
	}
	store := func(name string) bool { return name == keptFolders || name == madeFolders || name == temporaries }
	if err = gone(sites); err != nil { // See dropImport.
		return errors.Join(err, failed)
	}
	if _, none := os.Lstat(l.treeRoot()); none != nil {
		return failed // This server has no files.
	}
	if _, err = sites.Seek(0, io.SeekStart); err != nil {
		return errors.Join(err, failed)
	}
	err = below(sites, id, func(app *os.File) error {
		return below(app, id, func(s *os.File) error {
			return below(s, store, gone)
		})
	})
	return errors.Join(err, failed)
}

// removalTime is what is left of a budget.
type removalTime struct {
	sync.Mutex
	left time.Duration
}

var commandRemoval = &removalTime{left: commandBudget}

func (r *removalTime) spend(fn func(limit time.Duration)) {
	r.Lock()
	defer r.Unlock()
	if r.left <= 0 {
		return
	}
	start := time.Now()
	fn(r.left)
	r.left -= time.Since(start)
}

// keepRemoving does so at once and at every tick, for as long as the agent runs.
func (m SiteManager) keepRemoving(ctx context.Context, tick <-chan time.Time) {
	for {
		_ = m.host.removeAway(ctx, removeBudget)
		select {
		case <-ctx.Done():
			return
		case <-tick:
		}
	}
}
