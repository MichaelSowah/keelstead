// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inspect

import "golang.org/x/sys/unix"

func openAt(fd int, name string, flags int, sameFS bool) (int, error) {
	return unix.Openat(fd, name, flags, 0)
}
