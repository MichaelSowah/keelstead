// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package backup

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// Uploads lists each directory once. Later arrivals can wait for the next
// backup. Stage one file at a time because an encrypted tar cannot rewind.
func (w *Writer) Uploads(name, path, tmp string) error {
	root, err := os.OpenFile(path, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_DIRECTORY, 0)
	if err != nil {
		return err
	}
	defer root.Close()
	scratch, err := os.CreateTemp(tmp, "upload-*")
	if err != nil {
		return err
	}
	defer scratch.Close()
	if err = os.Remove(scratch.Name()); err != nil {
		return err
	}
	return w.uploadDir(name, root, struct {
		io.ReadSeeker
		io.Writer
	}{scratch, GuardWrites(w.ctx, tmp, scratch)})
}

func (w *Writer) uploadDir(name string, dir *os.File, scratch io.ReadWriteSeeker) error {
	var st unix.Stat_t
	if err := unix.Fstat(int(dir.Fd()), &st); err != nil {
		return err
	}
	if err := w.add(Entry{Name: name, Directory: true, UID: int(st.Uid), GID: int(st.Gid), Mode: int(st.Mode & 0777)}, dir); err != nil {
		return err
	}
	w.upload(name, 0)
	entries, err := children(dir)
	if err != nil {
		return err
	}
	for _, child := range entries {
		if err := w.uploadChild(name+"/"+child.Name(), dir, child, scratch); err != nil {
			return fmt.Errorf("capture upload %q: %w", child.Name(), err)
		}
	}
	return nil
}

// upload counts an entry of the uploads of a site.
func (w *Writer) upload(name string, bytes int64) {
	if parts := strings.SplitN(name, "/", 3); len(parts) == 3 && parts[0] == "sites" {
		w.sizes.add(parts[1], "", 1, entryText(name), bytes)
	}
}

const uploadAttempts = 3

var errUploadChanged = errors.New("upload changed during copy")

func (w *Writer) uploadChild(name string, dir *os.File, child os.DirEntry, scratch io.ReadWriteSeeker) error {
	if child.IsDir() {
		sub, err := openChild(dir, child)
		if err != nil {
			return err
		}
		defer sub.Close()
		info, err := sub.Stat()
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return errors.New("upload directory replaced")
		}
		if err = w.uploadDir(name, sub, scratch); err != nil {
			return err
		}
		// Membership may grow, but the directory itself must still be
		// the one we traversed. Its tar entries are already committed.
		var after unix.Stat_t
		if err = unix.Fstatat(int(dir.Fd()), child.Name(), &after, unix.AT_SYMLINK_NOFOLLOW); err != nil {
			return err
		}
		st := info.Sys().(*syscall.Stat_t)
		if st.Dev != after.Dev || st.Ino != after.Ino {
			return errors.New("upload directory replaced")
		}
		return nil
	}
	for attempt := 1; ; attempt++ {
		if err := w.ctx.Err(); err != nil {
			return err
		}
		entry, err := stageUpload(w.ctx, dir, child, scratch, func(bytes int64) {
			if attempt == 1 {
				w.upload(name, bytes)
			}
		})
		if err == nil {
			entry.Name = name
			return w.add(entry, scratch)
		}
		if !errors.Is(err, errUploadChanged) && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if attempt == uploadAttempts {
			return fmt.Errorf("after %d attempts: %w", attempt, err)
		}
		select {
		case <-w.ctx.Done():
			return w.ctx.Err()
		case <-time.After(time.Duration(attempt) * 25 * time.Millisecond):
		}
	}
}

func stageUpload(ctx context.Context, dir *os.File, child os.DirEntry, scratch io.ReadWriteSeeker, begins func(bytes int64)) (Entry, error) {
	f, err := openChild(dir, child)
	if err != nil {
		return Entry{}, err
	}
	defer f.Close()
	var before, after unix.Stat_t
	if err = unix.Fstat(int(f.Fd()), &before); err != nil {
		return Entry{}, err
	}
	if before.Nlink == 0 {
		return Entry{}, errUploadChanged
	}
	if before.Mode&unix.S_IFMT != unix.S_IFREG || before.Nlink != 1 {
		return Entry{}, errors.New("backup requires single-link regular uploads")
	}
	begins(takes(&before))
	// Reopen its name on retry so an atomic rename picks up the new inode.
	n, holes, short, err := stageFile(ctx, scratch, f, &before, uploadHoles)
	if err != nil {
		return Entry{}, err
	} else if short {
		return Entry{}, errUploadChanged
	}
	if err := unix.Fstatat(int(dir.Fd()), f.Name(), &after, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return Entry{}, err
	}
	if before.Dev != after.Dev || before.Ino != after.Ino || before.Size != after.Size ||
		before.Mtim != after.Mtim || before.Ctim != after.Ctim || before.Mode != after.Mode ||
		before.Uid != after.Uid || before.Gid != after.Gid || after.Nlink != 1 {
		return Entry{}, errUploadChanged
	}
	return Entry{UID: int(before.Uid), GID: int(before.Gid), Mode: int(before.Mode & 0777), Size: n, Holes: holes}, nil
}
