// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"errors"

	"golang.org/x/sys/unix"
)

func persistent(dir string) error {
	var stat unix.Statfs_t
	if err := unix.Statfs(dir, &stat); err != nil {
		return err
	}
	if stat.Type == unix.TMPFS_MAGIC || stat.Type == unix.RAMFS_MAGIC || stat.Flags&unix.ST_RDONLY != 0 {
		return errors.New("use persistent, writable off-server storage for recovery")
	}
	return nil
}

func renameNew(from, to string) error {
	return unix.Renameat2(unix.AT_FDCWD, from, unix.AT_FDCWD, to, unix.RENAME_NOREPLACE)
}

func renameAtNew(a int, from string, b int, to string) error {
	return unix.Renameat2(a, from, b, to, unix.RENAME_NOREPLACE)
}

// swapAt exchanges two entries in one step.
func swapAt(a int, one string, b int, other string) error {
	return unix.Renameat2(a, one, b, other, unix.RENAME_EXCHANGE)
}
