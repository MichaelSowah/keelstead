// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/site"
	"golang.org/x/sys/unix"
)

// uploadRest is how long something in a folder for uploads must be unchanged
// before it can go. The time of a start says nothing about a new upload if the
// clock was set back meanwhile, and none takes this long.
var uploadRest = time.Hour

// keepUploadsShort removes at every tick what uploads left. PHP removes the
// file of an upload at the end of its request, but not when its container is
// killed, and Docker then starts the same container with the same folder.
func (m SiteManager) keepUploadsShort(ctx context.Context, tick <-chan time.Time) {
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-tick:
			m.sweepUnused(ctx)
			_ = m.sweepUploads(ctx, now)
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
	return m.sweepUsed(ctx, list, now)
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

func (m SiteManager) sweepUsed(ctx context.Context, list []site.Site, now time.Time) (err error) {
	var d candidateEngine
	for _, s := range list {
		dir := filepath.Join(m.host.sites, s.ApplicationID, s.ID, temporaries, s.Candidate.ID)
		if entries, e := os.ReadDir(dir); e != nil || len(entries) == 0 {
			continue
		}
		if d == nil {
			if d, err = m.connect(); err != nil {
				return err
			}
			defer d.Close()
		}
		err = errors.Join(err, sweepUsedFolder(ctx, d, s, dir, now))
	}
	return err
}

func sweepUsedFolder(ctx context.Context, d candidateEngine, s site.Site, dir string, now time.Time) error {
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
	fd, err := unix.Open(dir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if errors.Is(err, unix.ENOENT) {
		return nil
	} else if err != nil {
		return err
	}
	return removeBefore(ctx, os.NewFile(uintptr(fd), dir), before, 0)
}

// removeBefore removes what did not change since then. The site can write to
// this folder at any moment, so every step starts at an open folder and follows
// no link, and a folder with something newer in it stays.
func removeBefore(ctx context.Context, dir *os.File, before time.Time, depth int) error {
	defer dir.Close()
	names, err := dir.Readdirnames(-1)
	if errors.Is(err, unix.ENOENT) {
		return nil // A request removed this folder meanwhile.
	}
	if depth > 50 {
		return err // No upload makes this. It goes with its version.
	}
	at := int(dir.Fd())
	for _, name := range names {
		if e := ctx.Err(); e != nil {
			return errors.Join(err, e)
		}
		var st unix.Stat_t
		if e := unix.Fstatat(at, name, &st, unix.AT_SYMLINK_NOFOLLOW); e != nil {
			continue // Gone meanwhile.
		}
		// Every write sets this time. A program can choose the other one.
		old := time.Unix(st.Ctim.Unix()).Before(before)
		flag := 0
		if st.Mode&unix.S_IFMT == unix.S_IFDIR {
			flag = unix.AT_REMOVEDIR
			fd, e := unix.Openat(at, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
			if e != nil {
				continue
			}
			err = errors.Join(err, removeBefore(ctx, os.NewFile(uintptr(fd), name), before, depth+1))
		}
		if !old {
			continue
		}
		if e := unix.Unlinkat(at, name, flag); e != nil && !errors.Is(e, unix.ENOENT) && !errors.Is(e, unix.ENOTEMPTY) && !errors.Is(e, unix.EEXIST) {
			err = errors.Join(err, e)
		}
	}
	return err
}
