// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package sitefiles

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"os/user"
	"runtime"
	"strconv"
	"sync"
	"syscall"

	"golang.org/x/sys/unix"
)

// Connect starts a helper. It gets each folder as a mount of its own that is
// attached nowhere, so that nothing above or beside it can be reached. The mount
// translates the user number of the site to that of the helper.
func Connect(ctx context.Context, places ...Place) (*Session, error) {
	st, err := os.Lstat(socket)
	if err != nil || st.Mode() != os.ModeSocket|0600 || st.Sys().(*syscall.Stat_t).Uid != 0 {
		return nil, ErrHelper
	}
	var fds []int
	defer func() {
		for _, fd := range fds {
			unix.Close(fd)
		}
	}()
	for _, p := range places {
		fd, err := detach(p)
		if err != nil {
			return nil, err
		}
		fds = append(fds, fd)
	}
	c, err := (&net.Dialer{}).DialContext(ctx, "unix", socket)
	if err != nil {
		return nil, ErrHelper
	}
	if _, _, err = c.(*net.UnixConn).WriteMsgUnix([]byte{byte(len(fds))}, unix.UnixRights(fds...), nil); err != nil {
		c.Close()
		return nil, errors.Join(ErrHelper, err)
	}
	return &Session{conn: c}, nil
}

// rootGroup stands for the group of root, which the folder of the uploads has.
// The kernel lets nobody write into a folder whose group has no number. No
// program has this one, so nobody gets a right.
const rootGroup = 65533

func detach(p Place) (int, error) {
	tree, err := unix.OpenTree(int(p.Dir.Fd()), "", unix.OPEN_TREE_CLONE|unix.OPEN_TREE_CLOEXEC|unix.AT_EMPTY_PATH)
	if err != nil {
		return -1, fmt.Errorf("the folder for the file helper: %w", err)
	}
	a := unix.MountAttr{Attr_set: unix.MOUNT_ATTR_NOSUID | unix.MOUNT_ATTR_NODEV | unix.MOUNT_ATTR_NOEXEC | unix.MOUNT_ATTR_NOSYMFOLLOW}
	if p.Fixed {
		a.Attr_set |= unix.MOUNT_ATTR_RDONLY
	}
	if p.Owner != 0 {
		users, e := translation(p.Owner)
		if e != nil {
			unix.Close(tree)
			return -1, e
		}
		a.Attr_set |= unix.MOUNT_ATTR_IDMAP
		a.Userns_fd = uint64(users)
	}
	if err = unix.MountSetattr(tree, "", unix.AT_EMPTY_PATH, &a); err != nil {
		unix.Close(tree)
		return -1, fmt.Errorf("the translation of the user number: %w", err)
	}
	return tree, nil
}

// numbers are the user and the group of the helper.
func numbers() (uid, gid int, err error) {
	u, err := user.Lookup(Account)
	if err != nil {
		return 0, 0, ErrHelper
	}
	uid, e := strconv.Atoi(u.Uid)
	gid, err = strconv.Atoi(u.Gid)
	if e != nil || err != nil || uid == 0 || gid == 0 {
		return 0, 0, ErrHelper
	}
	return uid, gid, nil
}

var translations struct {
	sync.Mutex
	fds map[[3]int]int
}

// translation is a user namespace in which the site has the number of the
// helper.
func translation(owner int) (int, error) {
	uid, gid, err := numbers()
	if err != nil {
		return -1, err
	}
	translations.Lock()
	defer translations.Unlock()
	key := [3]int{owner, uid, gid}
	if fd, ok := translations.fds[key]; ok {
		return fd, nil
	}
	fd, err := namespace(owner, uid, gid)
	if err != nil {
		return -1, err
	}
	if translations.fds == nil {
		translations.fds = map[[3]int]int{}
	}
	translations.fds[key] = fd
	return fd, nil
}

// namespace makes a user namespace in which owner has another number. The
// program that brings it to life never runs: it is stopped before its first step.
func namespace(owner, uid, gid int) (int, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	c := exec.Command("/proc/self/exe", "version")
	users := []syscall.SysProcIDMap{{ContainerID: owner, HostID: uid, Size: 1}}
	groups := []syscall.SysProcIDMap{{ContainerID: owner, HostID: gid, Size: 1}, {ContainerID: 0, HostID: rootGroup, Size: 1}}
	c.SysProcAttr = &syscall.SysProcAttr{Cloneflags: syscall.CLONE_NEWUSER, UidMappings: users, GidMappings: groups, Ptrace: true}
	if err := c.Start(); err != nil {
		return -1, fmt.Errorf("the translation of the user number: %w", err)
	}
	fd, err := unix.Open(fmt.Sprintf("/proc/%d/ns/user", c.Process.Pid), unix.O_RDONLY|unix.O_CLOEXEC, 0)
	_ = c.Process.Kill()
	_ = c.Wait()
	return fd, err
}

// Show puts a folder of a site at another place, where it belongs to the user
// number uid. It stays there until it is unmounted or the server restarts.
func Show(dir *os.File, owner, uid int, target string) error {
	users, err := namespace(owner, uid, uid)
	if err != nil {
		return err
	}
	defer unix.Close(users)
	tree, err := unix.OpenTree(int(dir.Fd()), "", unix.OPEN_TREE_CLONE|unix.OPEN_TREE_CLOEXEC|unix.AT_EMPTY_PATH)
	if err != nil {
		return fmt.Errorf("the folder for %s: %w", target, err)
	}
	defer unix.Close(tree)
	a := unix.MountAttr{Attr_set: unix.MOUNT_ATTR_NOSUID | unix.MOUNT_ATTR_NODEV | unix.MOUNT_ATTR_NOEXEC | unix.MOUNT_ATTR_IDMAP, Userns_fd: uint64(users)}
	if err = unix.MountSetattr(tree, "", unix.AT_EMPTY_PATH, &a); err != nil {
		return fmt.Errorf("the translation of the user number: %w", err)
	}
	if err = unix.MoveMount(tree, "", unix.AT_FDCWD, target, unix.MOVE_MOUNT_F_EMPTY_PATH); err != nil {
		return fmt.Errorf("the folder at %s: %w", target, err)
	}
	return nil
}

// Serve runs once in the unit, never as root and never from a terminal.
func Serve() error {
	if os.Geteuid() == 0 || os.Getenv("INVOCATION_ID") == "" {
		return errors.New("only systemd starts the file helper")
	}
	// Another helper with the same number cannot look into this one.
	if err := unix.Prctl(unix.PR_SET_DUMPABLE, 0, 0, 0, 0); err != nil {
		return err
	}
	unix.Umask(0)
	head, rights := make([]byte, 1), make([]byte, unix.CmsgSpace(4*2))
	n, k, _, _, err := unix.Recvmsg(0, head, rights, unix.MSG_CMSG_CLOEXEC)
	if err != nil || n != 1 {
		return errors.Join(errors.New("no folder came"), err)
	}
	messages, err := unix.ParseSocketControlMessage(rights[:k])
	if err != nil || len(messages) != 1 {
		return errors.New("no folder came")
	}
	fds, err := unix.ParseUnixRights(&messages[0])
	if err != nil || len(fds) == 0 || len(fds) != int(head[0]) {
		return errors.New("no folder came")
	}
	var places []*os.File
	for _, fd := range fds {
		places = append(places, os.NewFile(uintptr(fd), "place"))
	}
	return serve(places, os.Stdin, os.Stdout)
}

func syncAll(dir *os.File) error { return unix.Syncfs(int(dir.Fd())) }
