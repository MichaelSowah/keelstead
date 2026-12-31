// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package site

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestKeptPaths(t *testing.T) {
	for _, name := range []string{"/data", "/app/data", "/var/lib/gitea", "/etc/gitea", "/home/node", "/var/lib/ghost/content", "/opt/x_1/.cache", "/library", "/srv"} {
		if err := ValidKept([]Folder{{Path: name, Kept: true}}); err != nil {
			t.Error(name, err)
		}
	}
	for _, name := range []string{"", "/", ".", "data", "app/data", "//data", "/data/", "/a//b", "/a/../b", "/a/./b", "/..", "/a b", "/a:b", "/a,b", "/a+b", "/a\nb", "/a\x00b", "/ä",
		"/etc", "/etc/hosts", "/etc/hostname", "/etc/resolv.conf", "/etc/passwd", "/etc/group", "/etc/ssl", "/etc/ssl/certs", "/ETC",
		"/proc", "/proc/1", "/sys", "/dev", "/dev/shm", "/run", "/run/x", "/var", "/var/run", "/var/run/postgresql", "/var/run/mysqld", "/var/lib", "/var/lib/mysql",
		"/tmp", "/tmp/x", "/bin", "/sbin", "/lib", "/lib64", "/usr", "/usr/src/app/data", "/boot", "/root", "/root/.config", "/uploads", "/uploads/x", "/keelstead", "/keelstead/tmp",
		"/data/app.sock", "/a/b/c/d/e/f/g/h/i", "/" + strings.Repeat("a", 65)} {
		if err := ValidKept([]Folder{{Path: name, Kept: true}}); err != FoldersInvalid {
			t.Errorf("%q: %v", name, err)
		}
	}
	list := func(names ...string) (out []Folder) {
		for _, name := range names {
			out = append(out, Folder{Path: name, Kept: true})
		}
		return
	}
	for _, bad := range [][]Folder{list("/data", "/data"), list("/data/a", "/data"), list("/data", "/Data/a")} {
		if err := ValidKept(bad); err != FoldersNested {
			t.Error(bad, err)
		}
	}
	if ValidKept(list("/data", "/data2")) != nil || ValidKept(list("/1", "/2", "/3", "/4", "/5", "/6", "/7", "/8", "/9")) != FoldersMany || ValidKept([]Folder{{Path: "/data"}}) != FoldersInvalid {
		t.Fatal("wrong rule for a list")
	}
	// The two kinds never mix, and neither passes the rule of the other.
	if FoldersFit(list("/data"), "") == nil || KnownFolders(list("/data"), "") != nil || KnownFolders(list("storage"), "public") != nil ||
		KnownFolders(list("/data", "storage"), "") == nil || KnownFolders(list("storage", "/data"), "") == nil {
		t.Fatal("wrong rule for the two kinds of folders")
	}
	if !ValidWritable("/app/data") || !ValidWritable("storage") || ValidWritable("/etc") || ValidWritable("../x") {
		t.Fatal("wrong rule for one name")
	}
	f := Folder{Path: "/app/data", Kept: true}
	if f.Name() != "+app+data" || f.Target() != "/app/data" || (Folder{Path: "app/data"}).Target() != "/app/app/data" {
		t.Fatal(f.Name(), f.Target())
	}
}

func TestVersionOfAnImage(t *testing.T) {
	kept := EncodeFolders([]Folder{{Path: "/data", Kept: true}})
	old, empty, c := Candidate{Image: "a"}, Candidate{Image: "a", Tree: Tree{Folders: "[]"}}, Candidate{Image: "a", Tree: Tree{Folders: kept}}
	if old.Listed() || old.HasContents() || !empty.Listed() || !c.HasContents() || c.FromFiles() || (Candidate{Tree: Tree{Files: "a", Folders: "[]"}}).Listed() {
		t.Fatal("wrong kind of version")
	}
	if list, err := c.WritableFolders(); err != nil || len(list) != 1 || list[0].Path != "/data" {
		t.Fatal(list, err)
	}
	for _, folders := range []string{EncodeFolders([]Folder{{Path: "storage", Kept: true}}), EncodeFolders([]Folder{{Path: "/data"}}), `["/data"]`} {
		if _, err := (Candidate{Tree: Tree{Folders: folders}}).WritableFolders(); err == nil {
			t.Error("accepted", folders)
		}
	}
	// A project never gets a full path, whatever starts it.
	for _, start := range []string{"", EncodeStart([]string{"node", "server.js"})} {
		if _, err := (Candidate{Folder: "public", Tree: Tree{Files: "a", Folders: kept, Start: start}}).WritableFolders(); err == nil {
			t.Error("a project with a full path")
		}
	}
	managed := Site{Spec: Spec{Type: "docker"}, OwnImage: OwnImage{Managed: true}}
	overlap := managed
	overlap.Overlap = true
	if managed.StopsFirst(old) || managed.StopsFirst(empty) || !managed.StopsFirst(c) || overlap.StopsFirst(c) {
		t.Fatal("wrong answer about two versions at once")
	}
	if managed.StartTime() != 5*time.Minute || managed.MoreTime() != 5*time.Minute-ReadyTime || (Site{}).StartTime() != ReadyTime || (Site{}).MoreTime() != 0 {
		t.Fatal("wrong time for a start")
	}
	// Its program can start in the image and set what it likes.
	c.Tree.Start = EncodeStart([]string{"node", "server.js"})
	if err := managed.TakesVariables(c, []string{"NODE_OPTIONS=--import=/data/x.js", "PORT=1"}); err != nil || managed.Reserves(c, "PORT") {
		t.Fatal(err)
	}
	raw, err := json.Marshal(Site{Spec: Spec{Type: "docker"}, Candidate: old})
	if err != nil || strings.Contains(string(raw), "Managed") || strings.Contains(string(raw), "OwnImage") || strings.Contains(string(raw), "Folders") {
		t.Fatal(string(raw), err)
	}
}

func TestSavedContentsOfAnImage(t *testing.T) {
	c := Candidate{Tree: Tree{Folders: "[]", Contents: Contents{}.Encode()}}
	if list, err := c.SavedContents(); err != nil || len(list.Mounts) != 0 {
		t.Fatal(list, err)
	}
	c.Tree.Files = "a"
	if _, err := c.SavedContents(); err == nil {
		t.Fatal("a project without its files")
	}
}

func TestTakesVolumes(t *testing.T) {
	list := []Folder{{Path: "/data", Kept: true}, {Path: "/home/node", Kept: true}}
	for name, want := range map[string]error{
		"/data": nil, "/data/": nil, "/uploads": nil,
		"/data/x": VolumeError{"/data/x", "/data"}, "/home/node/.n8n": VolumeError{"/home/node/.n8n", "/home/node"},
		"/database": VolumeError{Path: "/database"}, "/home": VolumeError{Path: "/home"},
		"/data/../etc": VolumeUnknown, "/etc": VolumeUnknown, "data": VolumeUnknown, "/a\nb": VolumeUnknown, "": VolumeUnknown,
	} {
		if err := TakesVolumes([]string{"/data", name}, list, true); err != want {
			t.Errorf("%q: %v", name, err)
		}
	}
	if TakesVolumes([]string{"/z", "/a"}, nil, false) != (VolumeError{Path: "/a"}) || TakesVolumes(nil, nil, false) != nil || TakesVolumes([]string{"/uploads"}, nil, false) != VolumeUnknown {
		t.Fatal("not the first one, or a volume at /uploads")
	}
}

func TestReadOnlyPath(t *testing.T) {
	for text, want := range map[string]string{
		"Error: EROFS: read-only file system, open '/app/data/kuma.db'":                 "/app/data/kuma.db",
		"mkdir: can't create directory '/var/lib/ghost/content': Read-only file system": "/var/lib/ghost/content",
		"touch: cannot touch '/data/x': Read-only file system":                          "/data/x",
		"open /etc/gitea/app.ini: read-only file system":                                "/etc/gitea/app.ini",
		"Read-only file system (os error 30) at /srv/a.":                                "/srv/a",
		"OSError: [Errno 30] Read-only file system: '/opt/x/y'":                         "/opt/x/y",
	} {
		if got, ok := ReadOnlyPath("first line\n" + text + "\nlast"); got != want || !ok {
			t.Errorf("%s: %q %v", text, got, ok)
		}
	}
	for text, found := range map[string]bool{"read-only file system": true, "EROFS '/a/../../etc'": true, "no space left on /data": false, "": false} {
		if got, ok := ReadOnlyPath(text); got != "" || ok != found {
			t.Errorf("%s: %q %v", text, got, ok)
		}
	}
	if got, _ := ReadOnlyPath("EROFS: open '/" + strings.Repeat("a", 5000) + "'"); got != "" {
		t.Fatal("a path without a limit")
	}
}

func TestNamesOfAnImageSite(t *testing.T) {
	old, s := Site{Spec: Spec{Type: "docker"}}, Site{Spec: Spec{Type: "docker"}, OwnImage: OwnImage{Managed: true, Clients: true}}
	if old.ConnectionNames("", nil) != nil || len(s.ConnectionNames("", nil)) == 0 || len(s.ConnectionNames(MySQL, nil)) != len(old.ConnectionNames(MySQL, nil)) {
		t.Fatal("wrong names")
	}
	d := Database{ID: "1", Name: "shop"}
	got, usual := d.Connection(s.Clients(), "u", "p"), d.Connection(UsualClients, "u", "p")
	if strings.Join(got, "\n") != strings.Join(usual, "\n") {
		t.Fatal("an image gets another address than the usual one")
	}
}

// Ghost sends a visitor without https on, so its health page has to be asked as
// Caddy asks it. Other sites are asked as before.
func TestHealthOfAnImageSite(t *testing.T) {
	asked := make(chan string, 1)
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { asked <- r.Header.Get("X-Forwarded-Proto") }))
	defer server.Close()
	at, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(at.Port())
	if err != nil {
		t.Fatal(err)
	}
	s := Site{Spec: Spec{Domain: "a.test", Type: "docker", Port: 8080, Health: "/"}}
	for want, tree := range map[string]Tree{"": {}, "https": {Folders: "[]"}} {
		s.Candidate = Candidate{Tree: tree}
		if err := s.CheckHTTP(t.Context(), uint16(port)); err != nil {
			t.Fatal(err)
		}
		if got := <-asked; got != want {
			t.Fatalf("%q instead of %q", got, want)
		}
	}
}
