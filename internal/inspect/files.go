// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

// Package inspect provides read-only handles for local maintenance previews.
package inspect

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

// Open walks from / without resolving symlinks. At a managed root switch to
// Child, which also refuses nested mounts.
func Open(path string) (*os.File, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return nil, errors.New("expected clean absolute path")
	}
	f, err := os.Open("/")
	if err != nil || path == "/" {
		return f, err
	}
	for _, name := range strings.Split(path[1:], "/") {
		next, e := child(f, name, false, false)
		f.Close()
		if e != nil {
			return nil, e
		}
		f = next
	}
	return f, nil
}

func Child(parent *os.File, name string) (*os.File, error) { return child(parent, name, true, false) }

// Linked is Child for a file that can have more than one name. Use it only for a
// file system that holds nothing else of value.
func Linked(parent *os.File, name string) (*os.File, error) { return child(parent, name, true, true) }

func child(parent *os.File, name string, sameFS, linked bool) (*os.File, error) {
	if !filepath.IsLocal(name) || filepath.Base(name) != name || name == "." {
		return nil, errors.New("invalid path component")
	}
	fd := int(parent.Fd())
	var st, actual, dir unix.Stat_t
	if err := unix.Fstatat(fd, name, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return nil, err
	}
	typ := st.Mode & unix.S_IFMT
	if typ != unix.S_IFDIR && (typ != unix.S_IFREG || st.Nlink != 1 && !linked) {
		return nil, errors.New("link or special file")
	}
	if sameFS {
		if err := unix.Fstat(fd, &dir); err != nil {
			return nil, err
		}
		if dir.Dev != st.Dev {
			return nil, errors.New("filesystem boundary")
		}
	}
	flags := unix.O_RDONLY | unix.O_NOFOLLOW | unix.O_CLOEXEC | unix.O_NONBLOCK
	if typ == unix.S_IFDIR {
		flags |= unix.O_DIRECTORY
	}
	n, err := openAt(fd, name, flags, sameFS)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(n), filepath.Join(parent.Name(), name))
	// Directory link counts change as unrelated siblings appear under
	// shared ancestors. Regular files must still have exactly one link,
	// unless the caller said otherwise.
	if unix.Fstat(n, &actual) != nil || st.Dev != actual.Dev || st.Ino != actual.Ino || st.Mode != actual.Mode || actual.Nlink == 0 || (typ == unix.S_IFREG && actual.Nlink != 1 && !linked) || st.Uid != actual.Uid {
		f.Close()
		return nil, errors.New("file changed during inspection")
	}
	return f, nil
}

func Read(path string, limit int64) ([]byte, error) {
	f, err := Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return ReadFile(f, limit)
}

func ReadFile(f *os.File, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err == nil && int64(len(data)) > limit {
		return nil, fmt.Errorf("file exceeds %d bytes", limit)
	}
	return data, err
}
