// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package sitefiles

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// Split checks a path below a place and returns its parts. Nothing is the place
// itself. No part can lead up, and Parent follows no link.
func Split(path string) ([]string, error) {
	if path == "" {
		return nil, nil
	}
	parts := strings.Split(path, "/")
	for _, p := range parts {
		if p == "" || p == "." || p == ".." || len(p) > 255 || strings.ContainsRune(p, 0) {
			return nil, refuse(Invalid, "", "")
		}
	}
	if len(path) > maxPath || len(parts) > pathLevels {
		return nil, refuse(Invalid, "", "")
	}
	return parts, nil
}

func openAt(dir *os.File, name string, flags int, mode uint32) (*os.File, error) {
	fd, err := unix.Openat(int(dir.Fd()), name, flags|unix.O_NOFOLLOW|unix.O_CLOEXEC, mode)
	for errors.Is(err, unix.EINTR) {
		fd, err = unix.Openat(int(dir.Fd()), name, flags|unix.O_NOFOLLOW|unix.O_CLOEXEC, mode)
	}
	if err != nil {
		return nil, wrong(err, name)
	}
	return os.NewFile(uintptr(fd), name), nil
}

// OpenFolder opens a folder below a place, one step after the other. So a
// folder that somebody replaces with a link meanwhile leads nowhere.
func OpenFolder(root *os.File, path string) (*os.File, error) {
	parts, err := Split(path)
	if err != nil {
		return nil, err
	}
	dir, err := openAt(root, ".", unix.O_RDONLY|unix.O_DIRECTORY, 0)
	for _, p := range parts {
		if err != nil {
			return nil, err
		}
		var next *os.File
		next, err = openAt(dir, p, unix.O_RDONLY|unix.O_DIRECTORY, 0)
		dir.Close()
		dir = next
	}
	return dir, err
}

// Parent opens the folder that an entry is in. The place itself has none.
func Parent(root *os.File, path string) (dir *os.File, name string, err error) {
	parts, err := Split(path)
	if err != nil {
		return nil, "", err
	}
	if len(parts) == 0 {
		return nil, "", refuse(Invalid, "", "")
	}
	last := len(parts) - 1
	dir, err = OpenFolder(root, strings.Join(parts[:last], "/"))
	return dir, parts[last], err
}

// single checks the name of something new in the second place.
func single(name string) error {
	if parts, err := Split(name); err != nil || len(parts) != 1 {
		return refuse(Invalid, "", "")
	}
	return nil
}

func lstat(dir *os.File, name string) (st unix.Stat_t, err error) {
	if err = unix.Fstatat(int(dir.Fd()), name, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		err = wrong(err, name)
	}
	return
}

// Look says what an entry is, without opening it.
func Look(dir *os.File, name string) (Entry, error) {
	st, err := lstat(dir, name)
	return entryOf(name, &st), err
}

// openFile opens a regular file. A pipe does not hold the helper up.
func openFile(root *os.File, path string) (*os.File, *unix.Stat_t, error) {
	dir, name, err := Parent(root, path)
	if err != nil {
		return nil, nil, err
	}
	defer dir.Close()
	return regular(dir, name)
}

func regular(dir *os.File, name string) (*os.File, *unix.Stat_t, error) {
	// The first look is for what must not even be opened.
	st, err := lstat(dir, name)
	if err == nil && st.Mode&unix.S_IFMT != unix.S_IFREG {
		err = refuse(IsSpecial, "", name)
	}
	if err != nil {
		return nil, nil, err
	}
	f, err := openAt(dir, name, unix.O_RDONLY|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, nil, err
	}
	if err = unix.Fstat(int(f.Fd()), &st); err == nil && st.Mode&unix.S_IFMT != unix.S_IFREG {
		err = refuse(IsSpecial, "", name)
	}
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	return f, &st, nil
}

// wrong gives the reasons that a person can do something about a code.
func wrong(err error, name string) error {
	for code, list := range map[string][]unix.Errno{
		NotFound:   {unix.ENOENT},
		Exists:     {unix.EEXIST, unix.ENOTEMPTY},
		Unreadable: {unix.EACCES, unix.EPERM, unix.EROFS, unix.EOVERFLOW},
		NotFolder:  {unix.ENOTDIR, unix.ELOOP},
		DiskFull:   {unix.ENOSPC, unix.EDQUOT},
		Invalid:    {unix.ENAMETOOLONG},
		Inside:     {unix.EINVAL},
	} {
		for _, e := range list {
			if errors.Is(err, e) {
				return refuse(code, "", name)
			}
		}
	}
	return err
}

// Wrong is the same for the agent, which moves entries.
func Wrong(err error, name string) error {
	if err == nil {
		return nil
	}
	return wrong(err, name)
}

func entryOf(name string, st *unix.Stat_t) Entry {
	e := Entry{Name: []byte(name), Kind: Special, Mode: uint32(st.Mode) & 07777, UID: st.Uid, Modified: modified(st)}
	switch st.Mode & unix.S_IFMT {
	case unix.S_IFDIR:
		e.Kind = Folder
	case unix.S_IFREG:
		e.Kind, e.Size, e.Version = File, st.Size, version(st)
	}
	return e
}

// version names what a file is now. A saved file is always another one.
func version(st *unix.Stat_t) string {
	return fmt.Sprintf("%x-%x-%x", st.Ino, st.Size, modified(st).UnixNano())
}

func modified(st *unix.Stat_t) time.Time { return time.Unix(st.Mtim.Unix()) }
