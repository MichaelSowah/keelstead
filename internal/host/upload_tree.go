// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/inspect"
	"golang.org/x/sys/unix"
)

const (
	uploadCount = 10000
	uploadDepth = 32
	uploadBytes = 1 << 30
	uploadUID   = 65532
)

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
	ctx       context.Context
	files     map[string]uploadEntry
	remaining int64
	buf       []byte
	leaveOut  []string // Paths in the source that are not copied.
}

func (w *uploadWalk) visit(src, dst *os.File, name string, depth int) error {
	if w.ctx.Err() != nil || depth > uploadDepth || len(w.files) > uploadCount {
		return errUpload
	}
	st, err := uploadStat(src)
	if err != nil {
		return err
	}
	w.files[name] = st
	var digest [32]byte
	if st.Mode&unix.S_IFMT == unix.S_IFDIR {
		if watch, ok := w.ctx.Value(watchKey{}).(uploadWatch); ok {
			if err = watch.add(src); err != nil {
				return err
			}
		}
		for {
			names, e := src.Readdirnames(64)
			if e == io.EOF {
				break
			}
			if e != nil {
				return e
			}
			for _, child := range names {
				if err = w.child(src, dst, name, child, depth); err != nil {
					return err
				}
			}
		}
	} else {
		if st.Mode&unix.S_IFMT != unix.S_IFREG || st.Size < 0 || st.Size > w.remaining {
			return errUpload
		}
		w.remaining -= st.Size
		h := sha256.New()
		var writer io.Writer = h
		if dst != nil {
			writer = io.MultiWriter(dst, h)
		}
		left := st.Size
		for left > 0 {
			if err = w.ctx.Err(); err != nil {
				return err
			}
			n := min(int64(len(w.buf)), left)
			if dst != nil {
				if err = backup.CheckSpace(w.ctx, backup.SpaceNeed{Path: filepath.Dir(dst.Name()), Bytes: uint64(n)}); err != nil {
					return err
				}
			}
			if _, err = io.ReadFull(src, w.buf[:n]); err != nil {
				return err
			}
			if _, err = writer.Write(w.buf[:n]); err != nil {
				return err
			}
			left -= n
		}
		copy(digest[:], h.Sum(nil))
	}
	if end, e := uploadStat(src); e != nil || st != end {
		return errUpload
	}
	st.Digest = digest
	w.files[name] = st
	if dst != nil {
		return dst.Sync()
	}
	return nil
}

func (w *uploadWalk) child(parent, out *os.File, rel, name string, depth int) error {
	if slices.Contains(w.leaveOut, filepath.Join(rel, name)) {
		return nil
	}
	child, e := inspect.Child(parent, name)
	if e != nil {
		return e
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

func treePass(ctx context.Context, src, dst *os.File, leaveOut []string) (map[string]uploadEntry, error) {
	if _, e := src.Seek(0, 0); e != nil {
		return nil, e
	}
	w := uploadWalk{ctx: ctx, files: map[string]uploadEntry{}, remaining: uploadBytes, buf: make([]byte, 256<<10), leaveOut: leaveOut}
	defer clear(w.buf)
	return w.files, w.visit(src, dst, "", 0)
}
func verifyUpload(ctx context.Context, src, dst *os.File, first map[string]uploadEntry, leaveOut []string) error {
	copied, e := treePass(ctx, dst, nil, nil)
	if e != nil || len(copied) != len(first) {
		return errUpload
	}
	for name, f := range first {
		got, ok := copied[name]
		dir := f.Mode&unix.S_IFMT == unix.S_IFDIR
		if !ok || got.UID != uploadUID || got.GID != uploadUID || got.Digest != f.Digest || (got.Dev == f.Dev && got.Inode == f.Inode) || dir && got.Mode != unix.S_IFDIR|0700 || !dir && (got.Size != f.Size || got.Mode != unix.S_IFREG|0600) {
			return errUpload
		}
	}
	last, e := treePass(ctx, src, nil, leaveOut)
	if e != nil || !maps.Equal(last, first) {
		return errUpload
	}
	return ctx.Err()
}
