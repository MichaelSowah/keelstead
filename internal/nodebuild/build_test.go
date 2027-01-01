// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package nodebuild

import (
	"fmt"
	"io/fs"
	"os"
	"path"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/tree"
)

var images = []string{"26.15.1", "24.24.0"}

// project makes a build from names and texts. "-> target" is a link.
func project(files map[string]string) *Build {
	fsys, kinds := fstest.MapFS{}, map[string]tree.Entry{}
	for name, text := range files {
		if target, ok := strings.CutPrefix(text, "-> "); ok {
			kinds[name] = tree.Entry{Path: name, Kind: tree.Link, Target: target}
		} else if text == "folder" {
			kinds[name] = tree.Entry{Path: name, Kind: tree.Folder}
		} else {
			kinds[name] = tree.Entry{Path: name, Bytes: int64(len(text))}
			fsys[name] = &fstest.MapFile{Data: []byte(text)}
		}
		for dir := path.Dir(name); dir != "."; dir = path.Dir(dir) {
			kinds[dir] = tree.Entry{Path: dir, Kind: tree.Folder}
		}
	}
	var list tree.List
	for _, e := range kinds {
		list.Entries = append(list.Entries, e)
	}
	slices.SortFunc(list.Entries, func(a, b tree.Entry) int { return strings.Compare(a.Path, b.Path) })
	return New(fsys, list)
}

func TestLook(t *testing.T) {
	next := []string{".next/cache", ".next/server/route-cache"}
	for name, c := range map[string]struct {
		files map[string]string
		want  Found
	}{
		"empty": {nil, Found{Layout: Other}},
		"next standalone": {map[string]string{"server.js": "", ".next/BUILD_ID": "x", ".next/static/a.css": "", "package.json": `{"scripts":{"start":"next start"}}`},
			Found{Layout: Next, Start: []string{"node", "server.js"}, Folders: next}},
		"next without styles": {map[string]string{"server.js": "", ".next/BUILD_ID": "x"},
			Found{Layout: Next, Start: []string{"node", "server.js"}, Folders: next, NoStyles: true}},
		"next in a repository of many": {map[string]string{"apps/web/server.js": "", "apps/web/.next/BUILD_ID": "x", "apps/web/.next/static/a.css": "", "node_modules/next/package.json": "{}"},
			Found{Layout: Next, Start: []string{"node", "apps/web/server.js"}, Folders: []string{"apps/web/.next/cache", "apps/web/.next/server/route-cache"}}},
		"whole next project": {map[string]string{".next/BUILD_ID": "x", ".next/static/a.css": "", ".next/standalone/server.js": "", ".next/standalone/.next/BUILD_ID": "x", "package.json": `{"scripts":{"start":"next start"}}`,
			"node_modules/.bin/next": "-> ../next/dist/bin/next", "node_modules/next/dist/bin/next": ""},
			Found{Layout: Next, Start: []string{"node", "node_modules/next/dist/bin/next", "start"}, Script: "next start", Folders: next}},
		"whole next project of pnpm": {map[string]string{".next/BUILD_ID": "x", ".next/static/a.css": "", "node_modules/.bin/next": "#!/bin/sh",
			"node_modules/next/package.json": `{"bin":{"next":"./dist/bin/next"}}`, "node_modules/next/dist/bin/next": ""},
			Found{Layout: Next, Start: []string{"node", "node_modules/next/dist/bin/next", "start"}, Folders: next}},
		"nuxt": {map[string]string{"server/index.mjs": "", "nitro.json": "{}", "public/a.js": ""},
			Found{Layout: Nitro, Start: []string{"node", "server/index.mjs"}}},
		"whole nuxt project": {map[string]string{".output/server/index.mjs": "", ".output/nitro.json": "{}"},
			Found{Layout: Nitro, Start: []string{"node", ".output/server/index.mjs"}}},
		"nest": {map[string]string{"dist/main.js": "", "package.json": `{"scripts":{"start":"nest start","start:prod":"node dist/main"},"engines":{"node":"^24.1.0"}}`},
			Found{Layout: Other, Start: []string{"node", "dist/main"}, Script: "node dist/main", Node: "24.24.0"}},
		"script with a variable": {map[string]string{"dist/main.js": "", "server.js": "", "package.json": `{"scripts":{"start":"NODE_ENV=production node --enable-source-maps dist/main.js --port 1"}}`},
			Found{Layout: Other, Start: []string{"node", "--enable-source-maps", "dist/main.js", "--port", "1"}, Script: "NODE_ENV=production node --enable-source-maps dist/main.js --port 1"}},
		"script for a shell": {map[string]string{"dist/main.js": "", "package.json": `{"scripts":{"start":"node migrate.js && node dist/main.js"}}`},
			Found{Layout: Other, Start: []string{"node", "dist/main.js"}}},
		"script for a file that is not there": {map[string]string{"index.js": "", "package.json": `{"scripts":{"start":"node dist/main.js"}}`},
			Found{Layout: Other, Start: []string{"node", "index.js"}}},
		"main": {map[string]string{"lib/app.js": "", "index.js": "", "package.json": `{"main":"./lib/app","scripts":7}`},
			Found{Layout: Other, Start: []string{"node", "lib/app.js"}}},
		"main outside": {map[string]string{"a.txt": "", "package.json": `{"main":"../../etc/passwd"}`}, Found{Layout: Other}},
		"astro":        {map[string]string{"dist/server/entry.mjs": ""}, Found{Layout: Other, Start: []string{"node", "dist/server/entry.mjs"}}},
		"broken":       {map[string]string{"package.json": `{`, ".nvmrc": "v24\n"}, Found{Layout: Other, Node: "24.24.0"}},
	} {
		if got := project(c.files).Look(images); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s:\n got %+v\nwant %+v", name, got, c.want)
		}
	}
}

func TestEntry(t *testing.T) {
	b := project(map[string]string{"dist/main.js": "", "lib/package.json": `{"main":"build"}`, "lib/build/index.js": "", "app/index.js": "", "app/package.json": `{"main":"gone.js"}`,
		"current": "-> dist", "out/package.json": `{"main":"../dist/main.js"}`, "bad/package.json": `{"main":"../../x"}`, "bad/index.js": "", "abs/package.json": `{"main":"/app/dist/main"}`, "mount/package.json": `{"main":"/uploads/x.js"}`, "mount/index.js": "", "none/a.txt": ""})
	for name, want := range map[string]string{"dist/main.js": "dist/main.js", "./dist/main": "dist/main.js", "lib": "lib/build/index.js", "app": "app/index.js", "current/main.js": "current/main.js",
		"out": "dist/main.js", "bad": "", "abs": "dist/main.js", "mount": "", "none": "", "gone.js": "", "../x": "", "/etc/passwd": "", ".": ""} {
		if got, ok := b.Entry(name); got != want || ok != (want != "") {
			t.Errorf("%s: %q", name, got)
		}
	}
}

func TestFind(t *testing.T) {
	b := project(map[string]string{"dist/main.js": "", "apps/web/server.js": "", "current": "-> dist", "bin/api": "", "a.env": ""})
	for line, want := range map[string][]string{
		"node dist/main":                {"", "dist/main.js"},
		"node current/main.js":          {"", "dist/main.js"},
		"node server.js":                {"apps/web", "apps/web/server.js"},
		"/usr/local/bin/node main.js":   {"dist", "dist/main.js"},
		"node ../../dist/main.js":       {"apps/web", "dist/main.js"},
		"node /app/dist/main.js a b":    {"apps/web", "dist/main.js"},
		"./bin/api --port 1":            {"", "bin/api"},
		"node --trace-warnings gone.js": {"", ""},
		"./gone":                        {"", ""},
		"node bin":                      {"", ""},
		"node -r ./dist/main --env-file=a.env current/main.js": {"", "dist/main.js", "a.env", "dist/main.js"},
		"node --env-file a gone.js":                            {"", "", ""},
	} {
		words, err := site.CommandWords(line)
		if err != nil {
			t.Fatal(err)
		}
		files, err := site.StartFiles(words, path.Join(site.ProjectFolder, want[0]))
		var got []string
		for _, l := range files {
			got = append(got, b.Find(l))
		}
		if err != nil || !slices.Equal(got, want[1:]) {
			t.Errorf("%s: %q %v", line, got, err)
		}
	}
}

func TestWrites(t *testing.T) {
	b := project(map[string]string{"data/a.js": "", "data/b.txt": "", "data/x/package.json": "", "database.js": "", "data/x/y.node": ""})
	if got := b.Writes([]string{"data", "other"}); !slices.Equal(got, []string{"data/a.js", "data/x/package.json", "data/x/y.node"}) {
		t.Error(got)
	}
}

func TestMissing(t *testing.T) {
	deps := `{"dependencies":{"express":"5","@nestjs/core":"12","pg":"8","sharp":"1"}}`
	start := `const a = require("express"); import b from '@nestjs/core/x'; import "pg"; // sharp is not asked for`
	for name, c := range map[string]struct {
		files map[string]string
		want  []string
	}{
		"none":    {map[string]string{"package.json": deps, "dist/main.js": start}, []string{"@nestjs/core", "express", "pg"}},
		"some":    {map[string]string{"package.json": deps, "dist/main.js": start, "node_modules/express/index.js": "", "node_modules/@nestjs/core": "-> ../.pnpm/core", "node_modules/.pnpm/core/a.js": ""}, []string{"pg"}},
		"bundled": {map[string]string{"package.json": deps, "dist/main.js": "(()=>{})()"}, nil},
		"nearer":  {map[string]string{"package.json": deps, "dist/main.js": start, "dist/node_modules/express/a.js": "", "dist/node_modules/@nestjs/core/a.js": "", "dist/node_modules/pg/a.js": ""}, nil},
		"no file": {map[string]string{"package.json": deps}, nil},
		// Node.js takes its own modules, whatever package.json says.
		"built in": {map[string]string{"package.json": `{"dependencies":{"events":"3","path":"0.12","url":"1","pg":"8"}}`,
			"dist/main.js": `var e=require("events"),p=require('path');import{a}from"url";import c from 'pg'`}, []string{"pg"}},
		"other words": {map[string]string{"package.json": deps, "dist/main.js": `a("express"); b = 'pg'; from "sharp`}, nil},
		"one file":    {map[string]string{"package.json": deps, "dist/main.js": start, "node_modules/express.js": "", "node_modules/pg/a.js": "", "node_modules/@nestjs/core/a.js": ""}, nil},
	} {
		if got := project(c.files).Missing("dist/main.js"); !slices.Equal(got, c.want) {
			t.Errorf("%s: %q", name, got)
		}
	}
}

// A file that somebody made to keep the check busy.
func TestMissingIsQuick(t *testing.T) {
	var deps, text strings.Builder
	for i := range 60000 {
		fmt.Fprintf(&deps, `"a%d":"1",`, i)
	}
	for i := range 600000 {
		fmt.Fprintf(&text, `require("a%d");`, i)
	}
	text.WriteString(`require("z");`)
	b := project(map[string]string{"package.json": `{"dependencies":{` + deps.String() + `"z":"1"}}`, "main.js": text.String()})
	at := time.Now()
	if got := b.Missing("main.js"); len(got) != maxPackages || time.Since(at) > 20*time.Second {
		t.Error(len(got), time.Since(at))
	}
	b = project(map[string]string{"package.json": `{"dependencies":{"a":"1"}}` + strings.Repeat(" ", maxManifest), "main.js": `require("a")`})
	if got := b.Missing("main.js"); got != nil {
		t.Error("read a package.json without end", got)
	}
}

func TestAllows(t *testing.T) {
	for wanted, want := range map[string][2]bool{ // 26.15.1 and 24.24.0
		">=20": {true, true}, ">= 20.9.0": {true, true}, "^24.1.0": {false, true}, "24": {false, true}, "24.x": {false, true}, "~24.24": {false, true}, "~24.1.0": {false, false},
		">=22 <25": {false, true}, "20 || 26": {true, false}, "24 - 26": {true, true}, "24 - 25": {false, true}, ">24": {true, false}, "<=24": {false, true}, "<24": {false, false},
		"*": {true, true}, "": {false, false}, "latest": {false, false}, "=26.15.1": {true, false}, "v24.24.0": {false, true}, "^18.18.0 || ^20.9.0 || >=21.1.0": {true, true}, ">=30": {false, false},
	} {
		if got := [2]bool{Allows(wanted, images[0]), Allows(wanted, images[1])}; got != want {
			t.Errorf("%q: %v", wanted, got)
		}
	}
}

// parts are the first bytes of a compiled part, and names that are in it.
func parts(kind string, names ...string) string {
	head := map[string]string{"macos": "\xcf\xfa\xed\xfe", "windows": "MZ\x90\x00", "universal": "\xca\xfe\xba\xbe",
		"amd64": "\x7fELF\x02\x01" + strings.Repeat("\x00", 12) + "\x3e\x00", "arm64": "\x7fELF\x02\x01" + strings.Repeat("\x00", 12) + "\xb7\x00"}[kind]
	return head + strings.Repeat("x", 1<<20-30) + strings.Join(names, "\x00") + "\x00" // Across the end of one piece.
}

func TestForeign(t *testing.T) {
	glibc := "libc.so.6"
	for name, c := range map[string]struct {
		files map[string]string
		want  []Foreign
	}{
		"fits": {map[string]string{"node_modules/a/build/a.node": parts("arm64", glibc, "napi_register_module_v1")}, nil},
		"mac":  {map[string]string{"node_modules/a/build/a.node": parts("macos")}, []Foreign{{"a", []string{"macos"}}}},
		"other processor and alpine": {map[string]string{"node_modules/a/a.node": parts("amd64", glibc), "node_modules/a/b.node": parts("arm64", "libc.musl-aarch64.so.1")},
			[]Foreign{{"a", []string{"alpine", "amd64"}}}},
		"parts for every system": {map[string]string{"node_modules/a/prebuilds/darwin.node": parts("universal"), "node_modules/a/prebuilds/win.node": parts("windows"),
			"node_modules/a/prebuilds/linux.node": parts("arm64", glibc)}, nil},
		"a package for each system": {map[string]string{"node_modules/@img/sharp-darwin-arm64/a.node": parts("macos"), "node_modules/@img/sharp-darwin-arm64/package.json": `{"os":["darwin"]}`,
			"node_modules/@img/sharp-linux-arm64/a.node": parts("arm64", glibc)}, nil},
		"only the package for a mac": {map[string]string{"node_modules/@img/sharp-darwin-arm64/a.node": parts("macos"), "node_modules/@img/sharp-darwin-arm64/package.json": `{"os":["darwin"]}`},
			[]Foreign{{"@img/sharp-darwin-arm64", []string{"macos"}}}},
		"only for macs by design": {map[string]string{"node_modules/fsevents/fsevents.node": parts("universal"), "node_modules/fsevents/package.json": `{"os":["darwin"]}`}, nil},
		"other version of node":   {map[string]string{"node_modules/a/a.node": parts("arm64", glibc, "node_register_module_v137")}, []Foreign{{"a", []string{"node-137"}}}},
		"a part for each version": {map[string]string{"node_modules/a/137.node": parts("arm64", glibc, "node_register_module_v137"), "node_modules/a/147.node": parts("arm64", glibc, "node_register_module_v147")}, nil},
		"nested and own":          {map[string]string{"node_modules/b/node_modules/@x/a/a.node": parts("windows"), "build/own.node": parts("macos")}, []Foreign{{"@x/a", []string{"windows"}}, {"build/own.node", []string{"macos"}}}},
		"not a program":           {map[string]string{"node_modules/a/a.node": "hello"}, nil},
		"other programs":          {map[string]string{"node_modules/notifier/a.exe": parts("windows"), "node_modules/notifier/mac": parts("macos")}, nil},
	} {
		got, err := project(c.files).Foreign(t.Context(), Server{Arch: "arm64", ABI: "147"})
		if err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %+v %v", name, got, err)
		}
	}
}

// A package can have thousands of compiled files beside one large package.json.
func TestForeignReadsAPackageOnce(t *testing.T) {
	files := map[string]string{"node_modules/a/package.json": `{"os":["linux"]}`}
	for i := range 50 {
		files["node_modules/a/"+strconv.Itoa(i)+".node"] = "x"
	}
	b := project(files)
	counted := &countingFS{FS: b.Files}
	b.Files = counted
	if _, err := b.Foreign(t.Context(), Server{Arch: "arm64", ABI: "147"}); err != nil || counted.manifests != 1 {
		t.Fatal(counted.manifests, err)
	}
}

type countingFS struct {
	fs.FS
	manifests int
}

func (c *countingFS) Open(name string) (fs.File, error) {
	if path.Base(name) == "package.json" {
		c.manifests++
	}
	return c.FS.Open(name)
}

// Real builds are not part of the repository. With KS_NODE_BUILDS the test
// prints what it finds in each folder there.
func TestRealBuilds(t *testing.T) {
	root := os.Getenv("KS_NODE_BUILDS")
	if root == "" {
		t.Skip("no builds given")
	}
	all, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range all {
		if !d.IsDir() {
			continue
		}
		b, err := folder(path.Join(root, d.Name()))
		if err != nil {
			t.Fatal(err)
		}
		f := b.Look(images)
		var missing []string
		if files, err := site.StartFiles(f.Start, site.ProjectFolder); err == nil {
			missing = b.Missing(b.Find(files[len(files)-1]))
		}
		foreign, err := b.Foreign(t.Context(), Server{Arch: "arm64", ABI: "147"})
		t.Logf("%s: %+v missing %q foreign %+v %v", d.Name(), f, missing, foreign, err)
	}
}

func folder(dir string) (*Build, error) {
	var list tree.List
	var walk func(string) error
	walk = func(at string) error {
		all, err := os.ReadDir(path.Join(dir, at))
		if err != nil {
			return err
		}
		for _, d := range all {
			e := tree.Entry{Path: path.Join(at, d.Name())}
			if d.IsDir() {
				e.Kind = tree.Folder
				if err = walk(e.Path); err != nil {
					return err
				}
			} else if d.Type()&os.ModeSymlink != 0 {
				e.Kind = tree.Link
				if e.Target, err = os.Readlink(path.Join(dir, e.Path)); err != nil {
					return err
				}
			}
			list.Entries = append(list.Entries, e)
		}
		return nil
	}
	err := walk("")
	slices.SortFunc(list.Entries, func(a, b tree.Entry) int { return strings.Compare(a.Path, b.Path) })
	return New(os.DirFS(dir), list), err
}
