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
	"time"

	"github.com/keelstead/keelstead/internal/archive"
	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/inspect"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
	"golang.org/x/sys/unix"
)

const (
	uploadCount = 10000
	uploadDepth = 32
	uploadBytes = 1 << 30
	uploadUID   = 65532
)

// copyLimits are those of one copy to staging. The copy keeps a record of each
// entry in memory, and both sites wait until it ends.
type copyLimits struct {
	entries, depth int
	bytes          int64
	time           time.Duration
	// once writes everything to the disk at the end, and not each file.
	once bool
}

var (
	uploadLimits = copyLimits{uploadCount, uploadDepth, uploadBytes, 30 * time.Minute, false}
	keptLimits   = copyLimits{200_000, uploadDepth, 20 << 30, 2 * time.Hour, true}
)

// copyRefusal says why a tree cannot be copied, and where.
type copyRefusal struct {
	code site.FoldersError
	path string
}

func (r *copyRefusal) Error() string { return fmt.Sprintf("%s (%q)", r.code, r.path) }
func (r *copyRefusal) Unwrap() error { return errUpload }

func refuseCopy(code site.FoldersError, path string) error {
	return &copyRefusal{code, archive.Shown(path)}
}

// copyCause names what makes an entry unfit for a copy, or is empty.
func copyCause(st *unix.Stat_t, dev uint64, uid int) site.FoldersError {
	kind := st.Mode & unix.S_IFMT
	switch {
	case kind == unix.S_IFLNK:
		return site.FoldersLink
	case uint64(st.Dev) != dev:
		return site.FoldersMount
	case kind != unix.S_IFDIR && kind != unix.S_IFREG:
		return site.FoldersSpecial
	case int(st.Uid) != uid:
		return site.FoldersOwner
	case kind == unix.S_IFREG && st.Nlink != 1:
		return site.FoldersHardLink
	}
	return ""
}

// copyFailure is the result of a job that could not copy a kept folder.
func copyFailure(err error) string {
	var known *copyRefusal
	switch {
	case errors.As(err, &known):
		if known.path != "" {
			return string(known.code) + ": " + known.path
		}
		return string(known.code)
	case errors.Is(err, backup.ErrSpace) || errors.Is(err, unix.ENOSPC) || errors.Is(err, unix.EDQUOT):
		return string(site.FoldersSpace)
	case errors.Is(err, context.DeadlineExceeded):
		return string(site.FoldersTime)
	}
	return string(site.FoldersUnsafe)
}

var errUpload = errors.New("unsafe or changed private files")

type uploadEntry struct {
	Dev, Inode         uint64
	Size, Mtime, Ctime int64
	Mode, UID, GID     uint32
	Digest             [32]byte
}

func uploadStat(f *os.File) (uploadEntry, error) {
	return checkedUploadStat(f, false)
}

// Only descendants of a verified private scratch root can have an
// unfinished create/chown. Live and scratch roots always require uploadUID.
func checkedUploadStat(f *os.File, scratchChild bool) (uploadEntry, error) {
	var st unix.Stat_t
	if err := unix.Fstat(int(f.Fd()), &st); err != nil {
		return uploadEntry{}, err
	}
	ownerOK := st.Uid == uploadUID || scratchChild && st.Uid == 0
	kind := st.Mode & unix.S_IFMT
	if !ownerOK || kind != unix.S_IFDIR && (kind != unix.S_IFREG || st.Nlink != 1) {
		return uploadEntry{}, errUpload
	}
	return uploadEntry{Dev: uint64(st.Dev), Inode: st.Ino, Size: st.Size, Mtime: st.Mtim.Nano(), Ctime: st.Ctim.Nano(), Mode: uint32(st.Mode), UID: st.Uid, GID: st.Gid}, nil
}

type watchKey struct{}
type uploadWalk struct {
	ctx      context.Context
	limits   copyLimits
	entries  int
	bytes    int64
	buf      []byte
	leaveOut []string // Paths in the source that are not copied.
	// each gets every entry with its digest, a folder after what is in it.
	each func(name string, e uploadEntry) error
}

func (w *uploadWalk) visit(src, dst *os.File, name string, depth int) error {
	switch {
	case w.ctx.Err() != nil:
		return refuseCopy(site.FoldersTime, "")
	case depth > w.limits.depth:
		return refuseCopy(site.FoldersDeep, name)
	case w.entries > w.limits.entries: // The first one is the folder itself.
		return refuseCopy(site.FoldersEntries, "")
	}
	w.entries++
	st, err := uploadStat(src)
	if err != nil {
		return refuseCopy(site.FoldersChanged, name)
	}
	var digest [32]byte
	if st.Mode&unix.S_IFMT == unix.S_IFDIR {
		if watch, ok := w.ctx.Value(watchKey{}).(uploadWatch); ok {
			if err = watch.add(src); errors.Is(err, unix.ENOSPC) {
				return refuseCopy(site.FoldersWatches, "")
			} else if err != nil {
				return err
			}
		}
		for {
			names, e := src.Readdirnames(64)
			if e == io.EOF {
				break
			}
			if errors.Is(e, unix.ENOENT) {
				return refuseCopy(site.FoldersChanged, name) // Linux says this of a removed folder.
			} else if e != nil {
				return e
			}
			for _, child := range names {
				if err = w.child(src, dst, name, child, depth); err != nil {
					return err
				}
			}
		}
	} else {
		if st.Mode&unix.S_IFMT != unix.S_IFREG || st.Size < 0 {
			return errUpload
		}
		if st.Size > w.limits.bytes-w.bytes {
			return refuseCopy(site.FoldersLarge, "")
		}
		w.bytes += st.Size
		h := sha256.New()
		left := st.Size
		for left > 0 {
			if w.ctx.Err() != nil {
				return refuseCopy(site.FoldersTime, "")
			}
			n := min(int64(len(w.buf)), left)
			if _, err = io.ReadFull(src, w.buf[:n]); err == io.EOF || err == io.ErrUnexpectedEOF {
				return refuseCopy(site.FoldersChanged, name)
			} else if err != nil {
				return err
			}
			_, _ = h.Write(w.buf[:n])
			left -= n
			if dst == nil {
				continue
			}
			if !slices.ContainsFunc(w.buf[:n], func(b byte) bool { return b != 0 }) {
				// A hole reads as zeros, and must not take room in the copy.
				if _, err = dst.Seek(n, io.SeekCurrent); err != nil {
					return err
				}
				continue
			}
			if err = backup.CheckSpace(w.ctx, backup.SpaceNeed{Path: filepath.Dir(dst.Name()), Bytes: uint64(n)}); err != nil {
				return err
			}
			if _, err = dst.Write(w.buf[:n]); err != nil {
				return err
			}
		}
		if dst != nil {
			if err = dst.Truncate(st.Size); err != nil {
				return err
			}
		}
		copy(digest[:], h.Sum(nil))
	}
	if end, e := uploadStat(src); e != nil || st != end {
		return refuseCopy(site.FoldersChanged, name)
	}
	st.Digest = digest
	if dst != nil && !w.limits.once {
		if err = dst.Sync(); err != nil {
			return err
		}
	}
	return w.each(name, st)
}

func (w *uploadWalk) child(parent, out *os.File, rel, name string, depth int) error {
	if slices.Contains(w.leaveOut, filepath.Join(rel, name)) {
		return nil
	}
	var at, in unix.Stat_t
	if e := unix.Fstat(int(parent.Fd()), &in); e != nil {
		return e
	}
	if unix.Fstatat(int(parent.Fd()), name, &at, unix.AT_SYMLINK_NOFOLLOW) != nil {
		return refuseCopy(site.FoldersChanged, filepath.Join(rel, name))
	}
	if cause := copyCause(&at, uint64(in.Dev), uploadUID); cause != "" {
		return refuseCopy(cause, filepath.Join(rel, name))
	}
	child, e := inspect.Child(parent, name)
	if e != nil {
		return refuseCopy(site.FoldersChanged, filepath.Join(rel, name))
	}
	defer child.Close()
	var dst *os.File
	if out != nil {
		if e = backup.CheckSpace(w.ctx, backup.SpaceNeed{Path: out.Name(), Bytes: 8192}); e != nil {
			return e
		}
		st, e := uploadStat(child)
		if e != nil {
			return e
		}
		dir := int(out.Fd())
		if st.Mode&unix.S_IFMT == unix.S_IFDIR {
			if e = unix.Mkdirat(dir, name, 0700); e != nil {
				return e
			}
			dst, e = inspect.Child(out, name)
		} else {
			fd, err := unix.Openat(dir, name, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
			if err != nil {
				return err
			}
			dst = os.NewFile(uintptr(fd), filepath.Join(out.Name(), name))
		}
		if e != nil {
			return e
		}
		defer dst.Close()
		if st.Mode&unix.S_IFMT == unix.S_IFDIR {
			uploadCheckpoint("directory-created")
		} else {
			uploadCheckpoint("file-created")
		}
		if e = dst.Chown(uploadUID, uploadUID); e != nil {
			return e
		}
	}
	return w.visit(child, dst, filepath.Join(rel, name), depth+1)
}

func (l copyLimits) pass(ctx context.Context, src, dst *os.File, leaveOut []string, each func(string, uploadEntry) error) error {
	if _, e := src.Seek(0, 0); e != nil {
		return e
	}
	w := uploadWalk{ctx: ctx, limits: l, buf: make([]byte, 256<<10), leaveOut: leaveOut, each: each}
	defer clear(w.buf)
	return w.visit(src, dst, "", 0)
}

// copyTree copies everything to dst and returns what it read.
func (l copyLimits) copyTree(ctx context.Context, src, dst *os.File, leaveOut []string) (map[string]uploadEntry, error) {
	files := map[string]uploadEntry{}
	err := l.pass(ctx, src, dst, leaveOut, func(name string, e uploadEntry) error {
		files[name] = e
		return nil
	})
	if err == nil && l.once {
		err = flushFolder(dst)
	}
	return files, err
}

// verify reads the copy and then the source again, and compares each entry with
// the first pass.
func (l copyLimits) verify(ctx context.Context, src, dst *os.File, first map[string]uploadEntry, leaveOut []string) error {
	same := func(from *os.File, leaveOut []string, equal func(got, want uploadEntry) bool) error {
		n := 0
		err := l.pass(ctx, from, nil, leaveOut, func(name string, got uploadEntry) error {
			if want, ok := first[name]; !ok || !equal(got, want) {
				return refuseCopy(site.FoldersChanged, name)
			}
			n++
			return nil
		})
		if err == nil && n != len(first) {
			return refuseCopy(site.FoldersChanged, "")
		}
		return err
	}
	err := same(dst, nil, func(got, f uploadEntry) bool {
		mode := uint32(unix.S_IFREG | 0600)
		if f.Mode&unix.S_IFMT == unix.S_IFDIR {
			mode = unix.S_IFDIR | 0700
		} else if got.Size != f.Size {
			return false
		}
		return got.Mode == mode && got.UID == uploadUID && got.GID == uploadUID && got.Digest == f.Digest && (got.Dev != f.Dev || got.Inode != f.Inode)
	})
	if err != nil {
		return err
	}
	return same(src, leaveOut, func(got, f uploadEntry) bool { return got == f })
}

// copyCheck looks for everything that would stop a copy, without reading a file.
// The site can still run and change its folder, so the copy checks it all again.
type copyCheck struct {
	ctx      context.Context
	limits   copyLimits
	leaveOut []string
	uid      int
	dev      uint64
	folders  int
	disk     int64 // What the copy takes, without the holes of files.
	out      management.FolderCopy
}

func (c *copyCheck) below(dir *os.File, rel string, depth int) error {
	c.folders++
	return eachName(c.ctx, dir, func(name string) error {
		name, at := filepath.Join(rel, name), name
		if slices.Contains(c.leaveOut, name) {
			return nil
		}
		var st unix.Stat_t
		if unix.Fstatat(int(dir.Fd()), at, &st, unix.AT_SYMLINK_NOFOLLOW) != nil {
			return nil // It is gone.
		}
		if cause := copyCause(&st, c.dev, c.uid); cause != "" {
			return refuseCopy(cause, name)
		}
		if depth == c.limits.depth {
			return refuseCopy(site.FoldersDeep, name)
		}
		if c.out.Entries++; c.out.Entries > c.limits.entries {
			c.out.Limit = int64(c.limits.entries)
			return refuseCopy(site.FoldersEntries, "")
		}
		if st.Mode&unix.S_IFMT == unix.S_IFREG {
			c.disk += min(st.Size, st.Blocks*512)
			if c.out.Bytes += st.Size; c.out.Bytes > c.limits.bytes {
				c.out.Limit = c.limits.bytes
				return refuseCopy(site.FoldersLarge, "")
			}
			return nil
		}
		next, err := inspect.Child(dir, at)
		if err != nil {
			return nil // The site moved it in this moment.
		}
		defer next.Close()
		return c.below(next, name, depth+1)
	})
}

// check looks at all of src, and at the disk of place that gets the copy.
func (l copyLimits) check(ctx context.Context, src *os.File, place string, leaveOut []string) (management.FolderCopy, error) {
	var st unix.Stat_t
	if err := unix.Fstat(int(src.Fd()), &st); err != nil {
		return management.FolderCopy{}, err
	}
	c := copyCheck{ctx: ctx, limits: l, leaveOut: leaveOut, uid: siteUser, dev: uint64(st.Dev)}
	if _, err := src.Seek(0, 0); err != nil {
		return c.out, err
	}
	if err := c.below(src, "", 0); err != nil {
		return c.out, err
	}
	if most := maxWatches(); most > 0 && c.folders > most {
		c.out.Limit, c.out.Found = int64(most), int64(c.folders)
		return c.out, refuseCopy(site.FoldersWatches, "")
	}
	// Each entry takes a block beside its bytes.
	need := uint64(c.disk) + 8192*uint64(c.out.Entries+1)
	err := backup.CheckSpace(ctx, backup.SpaceNeed{Path: place, Bytes: need})
	if errors.Is(err, backup.ErrSpace) {
		room, _ := backup.Room(ctx, place)
		c.out.Limit, c.out.Found = int64(room), int64(need)
		err = refuseCopy(site.FoldersSpace, "")
	}
	return c.out, err
}

// reviewCopy reports what a copy would take, or why it cannot be made, as far as
// it can see in the time of a request. A slow disk must not keep anybody from
// copying a large folder, so the rest is left to the copy.
func reviewCopy(ctx context.Context, limits copyLimits, src *os.File, place string, leaveOut []string) (management.FolderCopy, error) {
	short, cancel := context.WithTimeout(ctx, copyReview)
	defer cancel()
	out, err := limits.check(short, src, place, leaveOut)
	var known *copyRefusal
	switch {
	case errors.As(err, &known):
		out.Refusal, out.Path = string(known.code), known.path
	case errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil:
		out.Unfinished = true
	default:
		return out, err
	}
	return out, nil
}

// copyReview fits into the time of a request.
var copyReview = 3500 * time.Millisecond
