// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
)

// A stop between making a folder and giving it to the site leaves one of root.
// The next version gives it away. It does not touch what others left there.
func TestAddFolderAfterStop(t *testing.T) {
	if os.Getenv("KS_ISOLATED_GUEST") != "1" || os.Geteuid() != 0 {
		t.Skip("disposable Linux guest only")
	}
	dir := t.TempDir()
	root, err := os.Open(dir)
	must(t, err)
	defer root.Close()
	owner := func(name string) int {
		t.Helper()
		info, err := os.Lstat(filepath.Join(dir, name))
		must(t, err)
		return int(info.Sys().(*syscall.Stat_t).Uid)
	}
	add := func(want int, name string, parts ...string) {
		t.Helper()
		_ = addFolder(root, parts)
		if got := owner(name); got != want {
			t.Errorf("%s belongs to %d, expected %d", name, got, want)
		}
	}
	must(t, os.Mkdir(filepath.Join(dir, "stopped"), 0700))
	add(siteUser, "stopped", "stopped", "below")
	if owner("stopped/below") != siteUser {
		t.Error("the folder below")
	}
	must(t, os.MkdirAll(filepath.Join(dir, "admin/files"), 0755))
	add(0, "admin", "admin")
	must(t, os.Mkdir(filepath.Join(dir, "sticky"), 0755))
	must(t, os.Chmod(filepath.Join(dir, "sticky"), 0777|os.ModeSticky))
	add(0, "sticky", "sticky")
	must(t, os.Mkdir(filepath.Join(dir, "other"), 0755))
	must(t, os.Chown(filepath.Join(dir, "other"), 1000, 1000))
	add(1000, "other", "other")

	from, to := t.TempDir(), filepath.Join(dir, "mounted")
	must(t, os.Mkdir(to, 0755))
	if err = unix.Mount(from, to, "", unix.MS_BIND, ""); err != nil {
		t.Skip("no mounts here:", err)
	}
	defer unix.Unmount(to, unix.MNT_DETACH)
	add(0, "mounted", "mounted")
}
