// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/inspect"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/wordpress"
)

// A full copy of a WordPress site has its database as it is and its kept folders.
// The site stays online meanwhile. So the files are read after the database: what
// the database names is there, and an upload of the last moment is only a file more.

// fullFolder is the copy of one kept folder that waits for its place.
type fullFolder struct {
	path, draft string
}

// copyFolders copies the kept folders of a running site below tmp, which only the
// server itself can enter.
func (m SiteManager) copyFolders(ctx context.Context, db *inventory.Store, prod site.Site, tmp string) ([]fullFolder, error) {
	list, err := db.Folders(prod.ID)
	if err != nil {
		return nil, err
	}
	c := runningCopy{ctx: ctx, limits: keptLimits, buf: make([]byte, 256<<10)}
	defer clear(c.buf)
	var made []fullFolder
	for _, f := range list {
		if !f.Kept || !f.Made || !f.Listed {
			continue
		}
		dir, err := m.host.keptData(prod, f.Path)
		if err != nil {
			return nil, errors.Join(agent.Refusal("storage"), err)
		}
		src, err := inspect.Open(dir)
		if err != nil {
			return nil, errors.Join(agent.Refusal("storage"), err)
		}
		defer src.Close()
		out := fullFolder{f.Path, filepath.Join(tmp, "kept-"+f.Name())}
		c.leaveOut = f.LeaveOut
		before, err := c.programs(src)
		if err == nil {
			err = c.folder(src, out.draft, "", 0)
		}
		if err != nil {
			return nil, err
		}
		if after, err := c.programs(src); err != nil {
			return nil, err
		} else if after != before {
			// Half of a plugin would be a copy that cannot start.
			return nil, filesChanging
		}
		made = append(made, out)
	}
	return made, nil
}

// placeCopies gives them to a staging copy that never ran.
func (m SiteManager) placeCopies(db *inventory.Store, stage site.Site, folders []fullFolder) error {
	if len(folders) == 0 {
		return nil
	}
	parent, err := m.host.siteStore(stage, keptFolders)
	if err != nil {
		return err
	}
	for _, f := range folders {
		place := filepath.Join(parent, site.Folder{Path: f.path}.Name())
		// An earlier try can have stopped right after this.
		if err = errors.Join(flushTree(f.draft), putAway(place)); err != nil {
			return err
		}
		if err = os.Rename(f.draft, place); err != nil {
			return err
		}
		if err = db.RecordKeptFolder(stage.ID, f.path); err != nil {
			return err
		}
	}
	return syncFile(parent)
}

func flushTree(dir string) error {
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer f.Close()
	return flushFolder(f)
}

// copySettings are the variables without which the WordPress of Keelstead cannot
// start in a staging copy. The key is a new one, so that a login to one of the two
// sites is worth nothing at the other.
func (m SiteManager) copySettings(db *inventory.Store, prod site.Site, stage *site.Site, key []byte) error {
	if !ownWordPress(prod) {
		return nil
	}
	have, err := db.Settings(*stage, stage.Config, key)
	if err != nil {
		return err
	}
	if _, found := have[wordpress.KeyVariable]; found {
		return nil // This is a repeat.
	}
	add := map[string]site.Setting{wordpress.KeyVariable: {Value: newWordPressKey(), Secret: true}}
	live, err := db.Settings(prod, prod.Active.Config, key)
	if err != nil {
		return err
	}
	if v, found := live[wordpress.PrefixVariable]; found && v.Link == "" {
		add[wordpress.PrefixVariable] = v
	}
	config, err := db.ChangeSettings(*stage, key, add)
	if err == nil {
		stage.Config = config
	}
	return err
}

// runningCopy copies a folder that its site can change at any time. Every step
// starts at an open folder and follows no link. What is no plain file or folder of
// the site stays out, as in a backup.
type runningCopy struct {
	ctx      context.Context
	limits   copyLimits
	leaveOut []string
	entries  int
	bytes    int64
	buf      []byte
}

// each calls fn with every entry that belongs to the copy.
func (c *runningCopy) each(dir *os.File, rel string, depth int, fn func(f *os.File, st *unix.Stat_t, at, name string) error) error {
	var in unix.Stat_t
	if err := unix.Fstat(int(dir.Fd()), &in); err != nil {
		return err
	}
	if _, err := dir.Seek(0, io.SeekStart); err != nil {
		return err
	}
	return eachName(c.ctx, dir, func(name string) error {
		at := filepath.Join(rel, name)
		if slices.Contains(c.leaveOut, at) {
			return nil
		}
		var st unix.Stat_t
		if unix.Fstatat(int(dir.Fd()), name, &st, unix.AT_SYMLINK_NOFOLLOW) != nil || copyCause(&st, uint64(in.Dev), int(st.Uid)) != "" {
			return nil
		}
		if !siteReads(int(st.Uid), int(st.Gid), uint32(st.Mode)) {
			return nil // An operator put it there, and the site cannot read it.
		}
		if depth >= c.limits.depth {
			return refuseCopy(site.FoldersDeep, at)
		}
		f, err := inspect.Child(dir, name)
		if err != nil {
			return nil // The site moved it in this moment.
		}
		defer f.Close()
		if err = unix.Fstat(int(f.Fd()), &st); err != nil {
			return err
		}
		return fn(f, &st, at, name)
	})
}

// siteReads says whether the user that a site runs as can read this.
func siteReads(uid, gid int, mode uint32) bool {
	switch {
	case uid == siteUser:
		return true // It can also give itself the right.
	case gid == siteGroup:
		return mode&unix.S_IRGRP != 0
	}
	return mode&unix.S_IROTH != 0
}

func (c *runningCopy) folder(src *os.File, dst, rel string, depth int) error {
	if err := backup.CheckSpace(c.ctx, backup.SpaceNeed{Path: filepath.Dir(dst), Bytes: fileCost}); err != nil {
		return err
	}
	if err := errors.Join(os.Mkdir(dst, 0700), os.Lchown(dst, siteUser, siteGroup)); err != nil {
		return err
	}
	return c.each(src, rel, depth, func(f *os.File, st *unix.Stat_t, at, name string) error {
		if c.entries++; c.entries > c.limits.entries {
			return refuseCopy(site.FoldersEntries, "")
		}
		to := filepath.Join(dst, name)
		if st.Mode&unix.S_IFMT == unix.S_IFDIR {
			return c.folder(f, to, at, depth+1)
		}
		if st.Size > c.limits.bytes-c.bytes {
			return refuseCopy(site.FoldersLarge, "")
		}
		c.bytes += st.Size
		return c.file(f, to, st.Size)
	})
}

// file copies what a file had when it was opened. A log goes on growing.
func (c *runningCopy) file(src *os.File, to string, size int64) (err error) {
	dst, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL|unix.O_NOFOLLOW, 0600)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, dst.Close()) }()
	if err = dst.Chown(siteUser, siteGroup); err != nil {
		return err
	}
	for left := size; left > 0; {
		if err = c.ctx.Err(); err != nil {
			return err
		}
		n, err := src.Read(c.buf[:min(int64(len(c.buf)), left)])
		if n > 0 {
			if e := backup.CheckSpace(c.ctx, backup.SpaceNeed{Path: filepath.Dir(to), Bytes: uint64(n) + fileCost}); e != nil {
				return e
			}
			if _, e := dst.Write(c.buf[:n]); e != nil {
				return e
			}
			left -= int64(n)
		}
		if err == io.EOF {
			return nil
		} else if err != nil {
			return err
		}
	}
	return nil
}

// programs is a mark of all PHP files of a folder. It changes with an update of a
// plugin, and not with an upload or a log.
func (c *runningCopy) programs(src *os.File) (mark [32]byte, err error) {
	var walk func(dir *os.File, rel string, depth int) error
	walk = func(dir *os.File, rel string, depth int) error {
		return c.each(dir, rel, depth, func(f *os.File, st *unix.Stat_t, at, _ string) error {
			if st.Mode&unix.S_IFMT == unix.S_IFDIR {
				return walk(f, at, depth+1)
			}
			if strings.HasSuffix(strings.ToLower(at), ".php") {
				var b []byte
				for _, n := range []int64{st.Size, st.Mtim.Nano(), st.Ctim.Nano(), int64(st.Ino)} {
					b = binary.BigEndian.AppendUint64(b, uint64(n))
				}
				sum := sha256.Sum256(append(b, at...))
				for i := range mark { // The order of the names does not count.
					mark[i] ^= sum[i]
				}
			}
			return nil
		})
	}
	err = walk(src, "", 0)
	return mark, err
}

// copyRefused is the code of a copy that ended before it changed anything.
func copyRefused(err error) string {
	var code agent.Refusal
	var known *copyRefusal
	switch {
	case errors.As(err, &code):
		return string(code)
	case errors.As(err, &known), errors.Is(err, backup.ErrSpace), errors.Is(err, unix.ENOSPC), errors.Is(err, unix.EDQUOT):
		return "storage"
	}
	return "unavailable"
}
