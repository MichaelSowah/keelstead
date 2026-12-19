// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inspect

import "golang.org/x/sys/unix"

func openAt(fd int, name string, flags int, sameFS bool) (int, error) {
	how := &unix.OpenHow{Flags: uint64(flags | unix.O_NOATIME), Resolve: unix.RESOLVE_NO_SYMLINKS}
	if sameFS {
		how.Resolve |= unix.RESOLVE_NO_XDEV
	}
	return unix.Openat2(fd, name, how)
}
