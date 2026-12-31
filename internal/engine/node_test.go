// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package engine

import (
	"errors"
	"net/netip"
	"slices"
	"strings"
	"testing"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/client"

	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/templates"
)

// nodeSite is a version of a Node.js site from files, with a writable folder.
func nodeSite() site.Site {
	s := filesSite()
	list := site.Contents{Mounts: []site.Mount{
		{Source: "/srv/files/one/app", Target: "/app"},
		{Source: "/srv/site/made/key/.next+cache", Target: "/app/.next/cache", Writable: true},
	}, Values: site.NodeAddition(3000).Values}
	s.Type, s.Spec.Port, s.MemoryMiB = "node", 3000, 512
	s.Candidate.Folder = ""
	s.Candidate.Tree = site.Tree{Files: strings.Repeat("1", 64), Start: site.EncodeStart([]string{"node", "--enable-source-maps", "dist/main.js"}), Folders: "[]", Contents: list.Encode()}
	s.Active = s.Candidate
	return s
}

func option(o client.ContainerCreateOptions, name string) (values []string) {
	for _, v := range o.Config.Env {
		if value, ok := strings.CutPrefix(v, name+"="); ok {
			values = append(values, value)
		}
	}
	return
}

func TestNodeContainers(t *testing.T) {
	s := nodeSite()
	env := site.Environment{Values: []string{"NODE_ENV=staging"}}
	web := func() client.ContainerCreateOptions {
		o := createOptions(s, "bridge", "20000")
		applyEnvironment(&o, env)
		if err := applyContents(s, &o); err != nil {
			t.Fatal(err)
		}
		return o
	}
	worker := site.Process{Role: "worker", Generation: "one", Args: []string{"node", "worker.js"}, GraceSeconds: 30}
	process := func() client.ContainerCreateOptions {
		o := processOptions(s, worker, env, "bridge")
		if err := applyContents(s, &o); err != nil {
			t.Fatal(err)
		}
		return o
	}
	run := oneRun()
	own := run.own(s)
	own.Candidate.ContainerID = "run"
	command := func() client.ContainerCreateOptions {
		o := runOptions(s, run, env, "bridge")
		if err := applyContents(s, &o); err != nil {
			t.Fatal(err)
		}
		return o
	}
	for name, kind := range map[string]struct {
		id    string
		make  func() client.ContainerCreateOptions
		args  []string
		check func(container.InspectResponse) error
	}{
		"web": {"web", web, []string{"node", "--enable-source-maps", "dist/main.js"}, func(c container.InspectResponse) error {
			c.NetworkSettings = &container.NetworkSettings{Ports: network.PortMap{backend(s): {{HostIP: netip.MustParseAddr("127.0.0.1"), HostPort: "20000"}}}}
			_, err := runtimeState(s, c)
			return err
		}},
		"worker":  {"process", process, worker.Args, func(c container.InspectResponse) error { _, err := processState(s, worker, c); return err }},
		"command": {"run", command, run.Args, func(c container.InspectResponse) error { return verifyRun(own, c, "bridge") }},
	} {
		o := kind.make()
		if got := append(slices.Clone(o.Config.Entrypoint), o.Config.Cmd...); !slices.Equal(got, kind.args) {
			t.Error(name, "starts", got)
		}
		if o.HostConfig.Init == nil || !*o.HostConfig.Init || o.Config.WorkingDir != "/app" {
			t.Error(name, "init or folder", o.HostConfig.Init, o.Config.WorkingDir)
		}
		for variable, want := range map[string]string{"PORT": "3000", "HOST": "0.0.0.0", "HOSTNAME": "0.0.0.0", "NODE_ENV": "staging", "NODE_OPTIONS": "--max-old-space-size=307"} {
			if got := option(o, variable); !slices.Equal(got, []string{want}) {
				t.Errorf("%s: %s is %q, want %q", name, variable, got, want)
			}
		}
		if err := kind.check(made(kind.id, o)); err != nil {
			t.Error(name, err)
		}
		for change, apply := range map[string]func(*container.InspectResponse){
			"no init":           func(c *container.InspectResponse) { c.HostConfig.Init = nil },
			"init off":          func(c *container.InspectResponse) { c.HostConfig.Init = new(false) },
			"another port":      func(c *container.InspectResponse) { c.Config.Env = append(c.Config.Env, "PORT=1") },
			"another host name": func(c *container.InspectResponse) { c.Config.Env = append(c.Config.Env, "HOSTNAME=x") },
			"another folder":    func(c *container.InspectResponse) { c.Config.WorkingDir = "/tmp" },
			"writable files": func(c *container.InspectResponse) {
				i := slices.IndexFunc(c.Mounts, func(m container.MountPoint) bool { return m.Destination == "/app" })
				c.Mounts[i].RW = true
			},
		} {
			c := made(kind.id, kind.make())
			apply(&c)
			if kind.check(c) == nil {
				t.Errorf("%s: accepted %s", name, change)
			}
		}
	}
	for change, apply := range map[string]func(*container.InspectResponse){
		"another program":  func(c *container.InspectResponse) { c.Config.Entrypoint = []string{"/bin/sh"} },
		"another file":     func(c *container.InspectResponse) { c.Config.Cmd = []string{"--enable-source-maps", "other.js"} },
		"one more option":  func(c *container.InspectResponse) { c.Config.Cmd = append([]string{"--inspect"}, c.Config.Cmd...) },
		"nothing to start": func(c *container.InspectResponse) { c.Config.Entrypoint, c.Config.Cmd = nil, nil },
	} {
		c := made("web", web())
		apply(&c)
		if _, err := runtimeState(s, c); !errors.Is(err, ErrContents) {
			t.Errorf("accepted %s: %v", change, err)
		}
	}
}

func TestNodeVariables(t *testing.T) {
	s := nodeSite()
	for _, name := range []string{"PORT", "HOST", "HOSTNAME"} {
		o := createOptions(s, "bridge", "20000")
		applyEnvironment(&o, site.Environment{Values: []string{name + "=x"}})
		if err := applyContents(s, &o); !errors.Is(err, site.FilesSetting) || !strings.Contains(err.Error(), name) {
			t.Error(name, err)
		}
	}
	// Your own value wins, also an empty one.
	for _, own := range []string{"--max-old-space-size=200", ""} {
		o := createOptions(s, "bridge", "20000")
		applyEnvironment(&o, site.Environment{Values: []string{"NODE_OPTIONS=" + own}})
		if err := applyContents(s, &o); err != nil || !slices.Equal(option(o, "NODE_OPTIONS"), []string{own}) {
			t.Error(own, option(o, "NODE_OPTIONS"), err)
		}
	}
	// A start command that nobody can read starts nothing.
	s.Candidate.Tree.Start = `["npm","start"]`
	o := createOptions(s, "bridge", "20000")
	if err := applyContents(s, &o); err == nil {
		t.Error("took npm start")
	}
}

// The same question as for PHP, before commands of a version run. Each type of
// site takes only the images with its own program.
func TestCheckFolderNode(t *testing.T) {
	saved := nodeImages
	t.Cleanup(func() { nodeImages = saved })
	other := "ghcr.io/keelstead/node@sha256:" + strings.Repeat("a", 64)
	nodeImages = []OwnImage{{Node: "26", Image: ownImage}}
	publishImages(t, OwnImage{PHP: "8.5", Image: other})
	for image, want := range map[string]error{ownImage: nil, other: site.FolderUnsupported, "ghcr.io/keelstead/node:26": site.FolderUnsupported} {
		f, d := newFolderDocker(t)
		s := nodeSite()
		s.Candidate.Image = image
		if _, err := d.CheckFolder(t.Context(), s); !errors.Is(err, want) || len(f.live) != 0 {
			t.Error(image, err, len(f.live))
		}
	}
}

// Set up CI builds with the same Node.js version. Each one needs its image.
func TestNodeImagesHaveAWorkflow(t *testing.T) {
	for _, image := range nodeImages {
		for _, processor := range []string{"amd64", "arm64"} {
			if _, ok := (templates.Node{Domain: "shop.example", Version: image.Version, Processor: processor, Pack: []string{"dist"}}).Workflow(); !ok {
				t.Error(image.Version, processor)
			}
		}
	}
}
