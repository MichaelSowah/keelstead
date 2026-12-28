// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package tree

import (
	"errors"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/unix"
)

// Use keeps a tree where it is while somebody reads it outside the locks that a
// deployment has. The caller runs done at the end.
func Use(root, name string) (done func(), err error) {
	app, err := Dir(root, name)
	if err != nil {
		return nil, err
	}
	f, err := hold(filepath.Dir(app), unix.LOCK_SH)
	if err != nil {
		return nil, err
	}
	return func() { f.Close() }, nil
}

// hold locks a folder and makes sure that it still has its name.
func hold(dir string, how int) (*os.File, error) {
	f, err := os.OpenFile(dir, os.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	for {
		if err = unix.Flock(int(f.Fd()), how); err != unix.EINTR {
			break
		}
	}
	if err == nil {
		var was, now os.FileInfo
		if was, err = f.Stat(); err == nil {
			if now, err = os.Lstat(dir); err == nil && !os.SameFile(was, now) {
				err = os.ErrNotExist
			}
		}
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

// TakeAway gives a tree that no version needs the name of a replaced one, so it
// is gone at once and can be removed without any lock. It does nothing while
// somebody uses the tree. The caller has the lock of the store.
func TakeAway(root, name string) (gone bool, err error) {
	app, err := Dir(root, name)
	if err != nil {
		return false, err
	}
	dir := filepath.Dir(app)
	f, err := hold(dir, unix.LOCK_EX|unix.LOCK_NB)
	if errors.Is(err, unix.EWOULDBLOCK) || errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer f.Close()
	return true, setAside(dir)
}

// ReplacedTree is the name that a tree from Replaced had, and when it lost it.
func ReplacedTree(root, old string) (name string, at time.Time, err error) {
	if len(old) < len(replaced)+64 || !digest.MatchString(old[len(replaced):len(replaced)+64]) {
		return "", at, errors.New("not a replaced tree")
	}
	var st unix.Stat_t
	if err = unix.Lstat(filepath.Join(root, old), &st); err == nil {
		at = time.Unix(st.Ctim.Unix())
	}
	return old[len(replaced) : len(replaced)+64], at, err
}
