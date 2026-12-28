// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/site"
	"golang.org/x/sys/unix"
)

// uploadRest is how long something in a folder for uploads must be unchanged
// before it can go. The time of a start says nothing about a new upload if the
// clock was set back meanwhile, and none takes this long.
var uploadRest = time.Hour

// sweepWalks are the walks that a pass did not finish, by version.
type sweepWalks map[string]*sweepWalk

// keepUploadsShort removes at every tick what uploads left. PHP removes the
// file of an upload at the end of its request, but not when its container is
// killed, and Docker then starts the same container with the same folder.
func (m SiteManager) keepUploadsShort(ctx context.Context, tick <-chan time.Time) {
	walks := sweepWalks{}
	defer walks.keep(nil)
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-tick:
			m.sweepUnused(ctx)
			_ = m.goOnSweeping(ctx, now, walks)
		}
	}
}

// sweepUnused removes the folders that no version has any more. A busy server
// comes first. The next tick is early enough.
func (m SiteManager) sweepUnused(ctx context.Context) {
	if _, err := os.Lstat(m.host.treeRoot()); err != nil {
		return // This server has no files.
	}
	short, cancel := context.WithTimeout(asCaller(ctx, agentWriter), 5*time.Second)
	defer cancel()
	_ = m.inventoryContext(short, true, func(db *inventory.Store, h inventory.Server) error {
		if ready, err := db.FilesReady(); err != nil || !ready {
			return err
		}
		busy, err := m.host.reservations(short)
		if err != nil {
			return err
		}
		return m.sweepTemporaries(db, h, busy)
	})
}

// sweepUploads empties the folders in use. It needs no lock, because it only
// removes what an earlier run of the same container left.
func (m SiteManager) sweepUploads(ctx context.Context, now time.Time) error {
	walks := sweepWalks{}
	defer walks.keep(nil)
	return m.goOnSweeping(ctx, now, walks)
}

// goOnSweeping does the same and leaves in walks what the next pass goes on
// with.
func (m SiteManager) goOnSweeping(ctx context.Context, now time.Time, walks sweepWalks) error {
	if _, err := os.Lstat(m.host.treeRoot()); err != nil {
		return nil
	}
	var list []site.Site
	if err := m.inventoryContext(ctx, false, func(db *inventory.Store, h inventory.Server) (err error) {
		list, err = withUploads(db, h)
		return err
	}); err != nil {
		return err
	}
	walks.keep(list)
	return m.sweepUsed(ctx, list, now, walks)
}

// withUploads lists the versions with a web container and a folder for uploads.
// Each is the candidate of its site.
func withUploads(db *inventory.Store, h inventory.Server) (list []site.Site, err error) {
	items, err := db.Sites()
	for _, s := range items {
		if s.ServerID != h.ID || !s.Container() {
			continue
		}
		used := []site.Candidate{s.Active}
		if s.Candidate.Open() {
			used = append(used, s.Candidate)
		}
		for _, c := range used {
			if c.Tree.PHP != "" && c.ContainerID != "" {
				s.Candidate = c
				list = append(list, s)
			}
		}
	}
	return list, err
}

// keep ends the walks of all other versions.
func (w sweepWalks) keep(list []site.Site) {
	maps.DeleteFunc(w, func(id string, walk *sweepWalk) bool {
		gone := !slices.ContainsFunc(list, func(s site.Site) bool { return s.Candidate.ID == id })
		if gone {
			walk.close()
		}
		return gone
	})
}

func (m SiteManager) sweepUsed(ctx context.Context, list []site.Site, now time.Time, walks sweepWalks) (err error) {
	var d candidateEngine
	for _, s := range list {
		dir := filepath.Join(m.host.sites, s.ApplicationID, s.ID, temporaries, s.Candidate.ID)
		if !hasEntries(dir) {
			continue
		}
		if d == nil {
			if d, err = m.connect(); err != nil {
				return err
			}
			defer d.Close()
		}
		err = errors.Join(err, sweepUsedFolder(ctx, d, s, dir, now, walks))
	}
	return err
}

func hasEntries(dir string) bool {
	f, err := os.Open(dir)
	if err != nil {
		return false
	}
	defer f.Close()
	names, _ := f.Readdirnames(1)
	return len(names) > 0
}

func sweepUsedFolder(ctx context.Context, d candidateEngine, s site.Site, dir string, now time.Time, walks sweepWalks) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	live, err := d.Inspect(ctx, s)
	if err != nil || live.State != "running" || live.StartedAt.IsZero() {
		return err
	}
	before := now.Add(-uploadRest)
	if live.StartedAt.Before(before) {
		before = live.StartedAt
	}
	walk := walks[s.Candidate.ID]
	if walk == nil {
		fd, err := unix.Open(dir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if errors.Is(err, unix.ENOENT) {
			return nil
		} else if err != nil {
			return err
		}
		walk = &sweepWalk{{dir: os.NewFile(uintptr(fd), dir)}}
		walks[s.Candidate.ID] = walk
	}
	if err = walk.pass(ctx, before); len(*walk) == 0 {
		delete(walks, s.Candidate.ID)
	}
	return err
}

// sweepWalk goes through a folder for uploads: the folder itself, and below it
// the one that the walk is in. A pass has a limit, and the next one goes on
// where it stopped. Otherwise many new files at the beginning would keep old
// ones behind them for good.
type sweepWalk []*sweepLevel

type sweepLevel struct {
	dir   *os.File
	name  string
	names []string // Read, but not looked at yet.
	// old says that this folder can go once it is empty.
	old bool
	// left is its last change when a pass stopped.
	left time.Time
}

// uploadNames is how many names are read at once. A site can have millions.
const uploadNames = 1024

func (w *sweepWalk) close() {
	for _, l := range *w {
		l.dir.Close()
	}
	*w = nil
}

func (l *sweepLevel) changed() time.Time {
	var st unix.Stat_t
	if unix.Fstat(int(l.dir.Fd()), &st) != nil {
		return time.Time{}
	}
	return time.Unix(st.Ctim.Unix())
}

// pass removes what did not change since then. The site can write to this
// folder at any moment, so every step starts at an open folder and follows no
// link, and a folder with something newer in it stays.
func (w *sweepWalk) pass(ctx context.Context, before time.Time) (err error) {
	for _, l := range *w {
		l.old = l.old && l.changed().Equal(l.left)
	}
	for len(*w) > 0 {
		last := len(*w) - 1
		l := (*w)[last]
		if e := ctx.Err(); e != nil {
			for _, l := range *w {
				l.left = l.changed()
			}
			return errors.Join(err, e)
		}
		if len(l.names) == 0 {
			var e error
			if l.names, e = l.dir.Readdirnames(uploadNames); len(l.names) > 0 {
				continue
			}
			// A request can also have removed this folder meanwhile.
			if e != io.EOF && !errors.Is(e, unix.ENOENT) {
				err = errors.Join(err, e)
			}
			l.dir.Close()
			if *w = (*w)[:last]; l.old && last > 0 {
				err = errors.Join(err, (*w)[last-1].remove(l.name, unix.AT_REMOVEDIR))
			}
			continue
		}
		name := l.names[0]
		l.names = l.names[1:]
		var st unix.Stat_t
		if unix.Fstatat(int(l.dir.Fd()), name, &st, unix.AT_SYMLINK_NOFOLLOW) != nil {
			continue // Gone meanwhile.
		}
		// Every write sets this time. A program can choose the other one.
		old := time.Unix(st.Ctim.Unix()).Before(before)
		if st.Mode&unix.S_IFMT != unix.S_IFDIR {
			if old {
				err = errors.Join(err, l.remove(name, 0))
			}
			continue
		}
		if last > 50 {
			continue // No upload makes this. It goes with its version.
		}
		if fd, e := unix.Openat(int(l.dir.Fd()), name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0); e == nil {
			*w = append(*w, &sweepLevel{dir: os.NewFile(uintptr(fd), name), name: name, old: old})
		}
	}
	return err
}

func (l *sweepLevel) remove(name string, flag int) error {
	err := unix.Unlinkat(int(l.dir.Fd()), name, flag)
	if errors.Is(err, unix.ENOENT) || errors.Is(err, unix.ENOTEMPTY) || errors.Is(err, unix.EEXIST) {
		return nil
	}
	return err
}
