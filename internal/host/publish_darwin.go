// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"errors"

	"golang.org/x/sys/unix"
)

// macOS is a development target only.
func persistent(string) error { return errors.New("recovery mounts require Linux") }

func renameNew(from, to string) error {
	return unix.RenamexNp(from, to, unix.RENAME_EXCL)
}

func renameAtNew(a int, from string, b int, to string) error {
	return unix.RenameatxNp(a, from, b, to, unix.RENAME_EXCL)
}

func swapAt(a int, one string, b int, other string) error {
	return unix.RenameatxNp(a, one, b, other, unix.RENAME_SWAP)
}
