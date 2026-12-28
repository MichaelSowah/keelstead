// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package tree

import (
	"os"

	"golang.org/x/sys/unix"
)

// Flush writes everything on the disk of an open folder, with one request
// instead of one for each file. Open the folder before the first write: the
// system reports only errors since then.
func Flush(dir *os.File) error { return unix.Syncfs(int(dir.Fd())) }
