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

// TakeAway gives a tree that no version needs the name of a replaced one, so it
// is gone at once and can be removed without any lock. It does nothing while
// somebody uses the tree. The caller has the lock of the store.
func TakeAway(root, name string) (gone bool, err error) {
	app, err := Dir(root, name)
	if err != nil {
		return false, err
	}
	dir := filepath.Dir(app)
	f, err := locked(dir, true)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil || f == nil {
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
