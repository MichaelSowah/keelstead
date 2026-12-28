// SPDX-License-Identifier: AGPL-3.0-only
package host

import (
	"golang.org/x/sys/unix"
	"os"
	"strconv"
	"strings"
)

// The second walk finishes outside the writer. Keep watching the checked
// descriptors through writer reacquisition, including moves and overflow.
type uploadWatch int

// maxWatches is how many folders one copy can watch, and 0 if nobody knows it.
// Other programs of the same user need some too.
func maxWatches() int {
	text, _ := os.ReadFile("/proc/sys/fs/inotify/max_user_watches")
	n, _ := strconv.Atoi(strings.TrimSpace(string(text)))
	return max(n-1024, 0)
}

func watchUploads() (uploadWatch, error) {
	fd, e := unix.InotifyInit1(unix.IN_CLOEXEC | unix.IN_NONBLOCK)
	return uploadWatch(fd), e
}
func (w uploadWatch) add(dir *os.File) error {
	_, e := unix.InotifyAddWatch(int(w), "/proc/self/fd/"+strconv.Itoa(int(dir.Fd())), unix.IN_ONLYDIR|unix.IN_ATTRIB|unix.IN_CREATE|unix.IN_MODIFY|unix.IN_MOVE|unix.IN_MOVE_SELF|unix.IN_DELETE|unix.IN_DELETE_SELF|unix.IN_CLOSE_WRITE)
	return e
}
func (w uploadWatch) unchanged() bool {
	var buf [4096]byte
	_, e := unix.Read(int(w), buf[:])
	return e == unix.EAGAIN
}
func (w uploadWatch) close() { unix.Close(int(w)) }
