// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"net"
	"os"
	"path/filepath"
	"testing"
)

// A killed agent can leave its control socket before the owner and mode are
// set. The next agent replaces it, but never another kind of file.
func TestListenAfterKill(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("requires root")
	}
	api := Identity{UID: 4242, GID: 4242}
	for _, c := range []struct {
		left    string
		replace bool
	}{
		{"nothing", true}, {"finished", true}, {"created", true}, {"owned", true},
		{"file", false}, {"link", false}, {"directory", false}, {"foreign", false},
	} {
		t.Run(c.left, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "control")
			for _, e := range []error{os.Mkdir(dir, 0710), os.Chown(dir, 0, int(api.GID)), os.Chmod(dir, 0710)} {
				if e != nil {
					t.Fatal(e)
				}
			}
			path := filepath.Join(dir, "api.sock")
			socket := func(path string) {
				old, e := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
				if e != nil {
					t.Fatal(e)
				}
				old.SetUnlinkOnClose(false)
				old.Close()
			}
			var err error
			switch c.left {
			case "finished":
				socket(path)
				if err = os.Chown(path, 0, int(api.GID)); err == nil {
					err = os.Chmod(path, 0660)
				}
			case "created":
				socket(path)
			case "owned":
				socket(path)
				err = os.Chown(path, 0, int(api.GID))
			case "foreign":
				socket(path)
				err = os.Chown(path, int(api.UID), int(api.GID))
			case "file":
				err = os.WriteFile(path, []byte("kept"), 0660)
			case "link":
				socket(path + "-other")
				err = os.Symlink(path+"-other", path)
			case "directory":
				err = os.Mkdir(path, 0700)
			}
			if err != nil {
				t.Fatal(err)
			}
			before, _ := os.Lstat(path)
			ln, err := listen(path, api)
			if !c.replace {
				after, e := os.Lstat(path)
				if err == nil || e != nil || !os.SameFile(before, after) || before.Mode() != after.Mode() {
					t.Fatal("replaced an unexpected file", err, e)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			defer ln.Close()
			if err = checkNode(path, os.ModeSocket|0660, api.GID); err != nil {
				t.Fatal(err)
			}
			conn, err := net.Dial("unix", path)
			if err != nil {
				t.Fatal(err)
			}
			conn.Close()
		})
	}
}
