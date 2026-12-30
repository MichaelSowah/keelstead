//go:build linux

// SPDX-License-Identifier: AGPL-3.0-only

// Handover proves how the file service gets its one folder. Root makes a mount
// that translates the user number and is attached nowhere, and hands it over a
// socket to a program with another number, in an empty file system. Usage:
// handover FOLDER OWNER NUMBER
package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"syscall"

	"golang.org/x/sys/unix"
)

func main() {
	var err error
	if len(os.Args) == 2 && os.Args[1] == "inside" {
		err = inside()
	} else if len(os.Args) == 4 {
		owner, _ := strconv.Atoi(os.Args[2])
		number, _ := strconv.Atoi(os.Args[3])
		err = outside(os.Args[1], owner, number)
	} else {
		err = errors.New("handover FOLDER OWNER NUMBER")
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// userNamespace returns a user namespace in which owner is number.
func userNamespace(owner, number int) (int, error) {
	c := exec.Command("/proc/self/exe")
	m := []syscall.SysProcIDMap{{ContainerID: owner, HostID: number, Size: 1}}
	c.SysProcAttr = &syscall.SysProcAttr{Cloneflags: syscall.CLONE_NEWUSER, UidMappings: m, GidMappings: m, Ptrace: true}
	if err := c.Start(); err != nil {
		return -1, err
	}
	defer func() { _ = c.Process.Kill(); _ = c.Wait() }()
	return unix.Open(fmt.Sprintf("/proc/%d/ns/user", c.Process.Pid), unix.O_RDONLY|unix.O_CLOEXEC, 0)
}

func outside(folder string, owner, number int) error {
	users, err := userNamespace(owner, number)
	if err != nil {
		return fmt.Errorf("user namespace: %w", err)
	}
	tree, err := unix.OpenTree(unix.AT_FDCWD, folder, unix.OPEN_TREE_CLONE|unix.OPEN_TREE_CLOEXEC|unix.AT_SYMLINK_NOFOLLOW)
	if err != nil {
		return fmt.Errorf("open_tree: %w", err)
	}
	a := unix.MountAttr{Attr_set: unix.MOUNT_ATTR_IDMAP | unix.MOUNT_ATTR_NOSUID | unix.MOUNT_ATTR_NODEV | unix.MOUNT_ATTR_NOEXEC, Userns_fd: uint64(users)}
	if err := unix.MountSetattr(tree, "", unix.AT_EMPTY_PATH, &a); err != nil {
		return fmt.Errorf("mount_setattr: %w", err)
	}
	pair, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return err
	}
	empty, err := os.MkdirTemp("", "ks-proof-")
	if err != nil {
		return err
	}
	defer os.Remove(empty)
	if err := os.Chmod(empty, 0755); err != nil {
		return err
	}
	c := exec.Command("/proc/self/exe", "inside")
	c.Stdin, c.Stdout, c.Stderr = os.NewFile(uintptr(pair[1]), "socket"), os.Stdout, os.Stderr
	c.Env = []string{"EMPTY=" + empty}
	c.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: uint32(number), Gid: uint32(number)}, Cloneflags: syscall.CLONE_NEWNET | syscall.CLONE_NEWPID}
	if err := c.Start(); err != nil {
		return err
	}
	if err := unix.Sendmsg(pair[0], []byte{1}, unix.UnixRights(tree), nil, 0); err != nil {
		return err
	}
	return c.Wait()
}

func inside() error {
	buf, oob := make([]byte, 1), make([]byte, unix.CmsgSpace(4))
	_, n, _, _, err := unix.Recvmsg(0, buf, oob, unix.MSG_CMSG_CLOEXEC)
	if err != nil {
		return err
	}
	m, err := unix.ParseSocketControlMessage(oob[:n])
	if err != nil || len(m) != 1 {
		return errors.New("no folder came")
	}
	fds, err := unix.ParseUnixRights(&m[0])
	if err != nil {
		return err
	}
	root := fds[0]
	open := func(name string, flags uint64, resolve uint64) (int, error) {
		return unix.Openat2(root, name, &unix.OpenHow{Flags: flags | unix.O_CLOEXEC, Mode: 0640 * ((flags & unix.O_CREAT) / unix.O_CREAT), Resolve: resolve})
	}
	const beneath = unix.RESOLVE_BENEATH | unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_NO_MAGICLINKS
	fd, err := open("own.txt", unix.O_RDONLY, beneath)
	if err != nil {
		return fmt.Errorf("read: %w", err)
	}
	b := make([]byte, 20)
	k, _ := unix.Read(fd, b)
	fmt.Printf("read %q\n", b[:k])
	name := fmt.Sprintf("handed-%d", os.Getppid())
	_ = unix.Unlinkat(root, name, 0)
	fd, err = open(name, unix.O_CREAT|unix.O_EXCL|unix.O_WRONLY, beneath)
	if err != nil {
		return fmt.Errorf("create: %w", err)
	}
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil || int(st.Uid) != os.Getuid() {
		return fmt.Errorf("the new file belongs to %d: %v", st.Uid, err)
	}
	if err := unix.Renameat2(root, name, root, name+"-moved", unix.RENAME_NOREPLACE); err != nil {
		return err
	}
	for _, p := range []string{"link", "../uploads/own.txt", "/etc/passwd"} {
		if fd, err := open(p, unix.O_RDONLY, beneath); err == nil {
			unix.Close(fd)
			return fmt.Errorf("%s opened", p)
		}
	}
	// Even without the careful way of opening, .. of this mount leads nowhere.
	var up, top unix.Stat_t
	if err := unix.Fstatat(root, "../..", &up, 0); err != nil {
		return err
	}
	if err := unix.Fstat(root, &top); err != nil {
		return err
	}
	if up.Ino != top.Ino || up.Dev != top.Dev {
		return errors.New("the folder has a way up")
	}
	fmt.Println("wrote and renamed; nothing else could be opened")
	return unix.Unlinkat(root, name+"-moved", 0)
}
