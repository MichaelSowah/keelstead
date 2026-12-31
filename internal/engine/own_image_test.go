// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package engine

import (
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/client"

	"github.com/keelstead/keelstead/internal/site"
)

// imageSite is a version of a Docker site with a kept folder.
func imageSite(start string) site.Site {
	list := site.Contents{Mounts: []site.Mount{{Source: "/srv/site/kept/+data", Target: "/data", Writable: true}}}
	c := site.Candidate{ID: versionID, Image: ownImage, ImageID: "verified", ContainerID: "web", Port: 20000,
		Tree: site.Tree{Folders: site.EncodeFolders([]site.Folder{{Path: "/data", Kept: true}}), Start: start, Contents: list.Encode()}}
	return site.Site{ID: "site", ServerID: "host", Spec: site.Spec{Type: "docker", Port: 8080}, Repository: "registry.test/php", Candidate: c, Active: c, OwnImage: site.OwnImage{Managed: true}}
}

func TestContentsOfAnImage(t *testing.T) {
	env := site.Environment{Values: []string{"PORT=8080", "NODE_OPTIONS=--import=/data/x.js"}, UploadDir: "/enabled/later"}
	for _, start := range []string{"", `["node","server.js"]`} {
		s := imageSite(start)
		o := createOptions(s, "bridge", "20000")
		applyEnvironment(&o, env)
		if err := applyContents(s, &o); err != nil {
			t.Fatal(err)
		}
		// The image decides about everything that nobody chose.
		if o.Config.WorkingDir != "" || (start == "") != (o.Config.Entrypoint == nil && o.Config.Cmd == nil && o.HostConfig.Init == nil) {
			t.Fatalf("%+v", o.Config)
		}
		good := made("web", o)
		good.Config.WorkingDir = "/app" // As the image says.
		if err := verifyContents(s, good); err != nil {
			t.Fatal(err)
		}
		for name, change := range map[string]func(*container.InspectResponse){
			"a hidden volume": func(c *container.InspectResponse) {
				c.Mounts = append(c.Mounts, container.MountPoint{Type: mount.TypeVolume, Name: "x", Destination: "/data/x", RW: true})
			},
			"another folder":   func(c *container.InspectResponse) { c.Mounts[0].Source = "/etc" },
			"no folder":        func(c *container.InspectResponse) { c.Mounts = nil },
			"a writable image": func(c *container.InspectResponse) { c.HostConfig.ReadonlyRootfs = false },
		} {
			c := made("web", o)
			change(&c)
			if verifyContents(s, c) == nil {
				t.Error("accepted", name)
			}
		}
		if start != "" {
			good.Config.Entrypoint = []string{"/init"}
			if verifyContents(s, good) == nil {
				t.Fatal("accepted another start command")
			}
		}
	}
}

// Docker follows a link in the image and mounts the folder behind it.
func TestKeptPlaces(t *testing.T) {
	f, d := newFolderDocker(t)
	f.image["Config"].(map[string]any)["Volumes"] = map[string]any{"/app/web": struct{}{}}
	f.files["/srv"] = imageEntry{mode: os.ModeDir | 0700}
	for path, want := range map[string]error{"/app/web": nil, "/new/data": nil, "/srv/x": nil, "/srv": nil,
		"/linked": site.FoldersImage, "/linked/x": site.FoldersImage, "/app/out": site.FoldersImage, "/app/out/x": site.FoldersImage, "/app/file": site.FoldersImage, "/app/file/x": site.FoldersImage} {
		s := folderSite("docker", "")
		s.Candidate.Tree.Folders = site.EncodeFolders([]site.Folder{{Path: path, Kept: true}})
		if got, err := d.CheckFolder(t.Context(), s); got != "" || !errors.Is(err, want) || want == nil && err != nil {
			t.Error(path, got, err)
		}
		if len(f.live) != 0 {
			t.Fatal("left a check container behind")
		}
	}
	s := folderSite("docker", "web")
	s.Candidate.Tree.Folders = "[]"
	if got, err := d.CheckFolder(t.Context(), s); got != "/app/web" || err != nil {
		t.Fatal(got, err)
	}
}

func TestKeeping(t *testing.T) {
	s := imageSite("")
	if keptIn(Keeping(t.Context(), s, site.Candidate{})) != nil || keptIn(t.Context()) != nil {
		t.Fatal("an earlier version takes volumes")
	}
	s.Uploads = true
	k := keptIn(Keeping(t.Context(), s, s.Candidate))
	if k == nil || !k.uploads || !slices.Equal(k.folders, []site.Folder{{Path: "/data", Kept: true}}) {
		t.Fatal(k)
	}
}

// Docker gives the user of a site the home /, which is read-only. An image that
// works in a kept folder has its home there.
func TestHomeOfAnImage(t *testing.T) {
	f, d := newFolderDocker(t)
	config := f.image["Config"].(map[string]any)
	for _, c := range []struct {
		dir, start string
		own, given []string
		want       string
	}{
		{dir: "/data", want: "HOME=/data"},
		{dir: "/data/app/", want: "HOME=/data/app"},
		{dir: "/database"},
		{dir: ""},
		{dir: "/data", own: []string{"PATH=/bin", "HOME=/home/app"}},
		{dir: "/data", given: []string{"HOME=/data/mine"}, want: "HOME=/data/mine"},
	} {
		config["WorkingDir"], config["Env"] = c.dir, c.own
		opts := client.ContainerCreateOptions{Config: &container.Config{Env: slices.Clone(c.given)}}
		if err := d.applyHome(t.Context(), imageSite(""), &opts); err != nil {
			t.Fatal(err)
		}
		if got := strings.Join(opts.Config.Env, " "); got != c.want {
			t.Errorf("%+v: %q", c, got)
		}
	}
	// A site from before is as it was.
	s := imageSite("")
	s.Candidate.Tree = site.Tree{}
	config["WorkingDir"], config["Env"] = "/data", nil
	opts := client.ContainerCreateOptions{Config: &container.Config{}}
	if err := d.applyHome(t.Context(), s, &opts); err != nil || opts.Config.Env != nil {
		t.Fatal(opts.Config.Env, err)
	}
}
