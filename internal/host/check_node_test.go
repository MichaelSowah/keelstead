// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

func labNodeImages() []engine.OwnImage {
	return []engine.OwnImage{{Node: "26", Version: "26.15.1", ABI: "147", Image: "ghcr.io/keelstead/node@sha256:" + strings.Repeat("6", 64)},
		{Node: "24", Version: "24.24.0", ABI: "137", Image: "ghcr.io/keelstead/node@sha256:" + strings.Repeat("4", 64)}}
}

// nodeCheck checks a build for a new Node.js site.
func (x *sourceLab) nodeCheck(t *testing.T, files map[string]string, in management.CheckInput) management.FileCheck {
	t.Helper()
	in.Type, in.Source, in.Upload = "node", "files", x.upload(t, zipFiles(t, files))
	return x.checked(t, "", in)
}

func newNodeCheckLab(t *testing.T) *sourceLab {
	t.Helper()
	x := sourceLabAt(t, 36)
	x.tools.nodeImages = labNodeImages
	return x
}

func TestNodeCheck(t *testing.T) {
	x := newNodeCheckLab(t)
	next := map[string]string{"server.js": "", ".next/BUILD_ID": "x", ".next/static/a.css": "", "node_modules/next/index.js": "", "node_modules/next/dist/a.js": "",
		".env": "SECRET=1", ".npmrc": "token", ".env.example": "API_URL=", "composer.json": "{}", "prisma/migrations/1_a/migration.sql": "", "node_modules/x/migrations/a.sql": "", ".nvmrc": "24"}
	c := x.nodeCheck(t, next, management.CheckInput{})
	folders := []management.WritableFolder{{Path: ".next/cache", Kind: management.VersionFolder, LeaveOut: []string{}}, {Path: ".next/server/route-cache", Kind: management.VersionFolder, LeaveOut: []string{}}}
	if c.State != "ready" || c.Refusal != nil || c.PHP != "" || c.Node != "24" || c.Command != "node server.js" || c.Start != nil || !reflect.DeepEqual(c.Migrations, []string{"prisma/migrations/1_a/migration.sql"}) ||
		c.Detected == nil || c.Detected.Node != "24" || c.Detected.Start != "node server.js" || !reflect.DeepEqual(c.Detected.Writable, folders) {
		t.Fatalf("%+v %+v", c, c.Detected)
	}
	if !slices.Contains(c.Folders.Folders, ".next/static") && !slices.Contains(c.Folders.Folders, "prisma") || slices.ContainsFunc(c.Folders.Folders, inModules) {
		t.Fatal(c.Folders)
	}
	for _, s := range c.Steps {
		if s.State != "done" {
			t.Fatal(c.Steps)
		}
	}
	notices := map[string][]string{}
	for _, n := range c.Notices {
		slices.Sort(n.Items) // The ZIP has them in any order.
		notices[n.Code] = n.Items
	}
	if !reflect.DeepEqual(notices, map[string][]string{"left_out": {".env", ".npmrc"}, "variables_missing": {"API_URL"}}) {
		t.Fatal(notices)
	}
	all, err := x.host.checks()
	must(t, err)
	if len(all) != 1 || all[0].rec.Image != labNodeImages()[1].Image {
		t.Fatal("the version of the project has another image")
	}
	// A version that somebody chose counts more.
	if c = x.nodeCheck(t, next, management.CheckInput{Node: "26"}); c.State != "ready" || c.Node != "26" || c.Detected.Node != "24" {
		t.Fatalf("%+v", c)
	}
}

func TestNodeCheckRefusals(t *testing.T) {
	x := newNodeCheckLab(t)
	writable := func(name string) []management.WritableFolder {
		return []management.WritableFolder{{Path: name, Kind: management.VersionFolder}}
	}
	api := map[string]string{"dist/main.js": `require("express")`, "package.json": `{"dependencies":{"express":"5"}}`, "node_modules/express/index.js": "", "data/a.txt": "", "uploads/tool.cjs": ""}
	with := func(more map[string]string) map[string]string {
		out := map[string]string{}
		for name, v := range api {
			out[name] = v
		}
		for name, v := range more {
			if out[name] = v; v == "gone" {
				delete(out, name)
			}
		}
		return out
	}
	mac := "\xcf\xfa\xed\xfe" + strings.Repeat("x", 40)
	for name, c := range map[string]struct {
		files map[string]string
		in    management.CheckInput
		code  string
		entry string
		pkgs  []management.BuildPackage
	}{
		"good":                   {api, management.CheckInput{Start: "node dist/main", Writable: writable("data")}, "", "", nil},
		"no start file":          {api, management.CheckInput{Start: "node dist/server.js"}, "start_missing", "dist/server.js", nil},
		"no program":             {api, management.CheckInput{Start: "./bin/api"}, "start_missing", "./bin/api", nil},
		"nothing to say":         {map[string]string{"a.txt": ""}, management.CheckInput{}, "", "", nil},
		"no packages":            {with(map[string]string{"node_modules/express/index.js": "gone"}), management.CheckInput{}, "packages_missing", "", []management.BuildPackage{{Name: "express"}}},
		"from a Mac":             {with(map[string]string{"node_modules/sharp/build/sharp.node": mac}), management.CheckInput{}, "wrong_platform", "", []management.BuildPackage{{Name: "sharp", Systems: []string{"macos"}}}},
		"behind an option":       {with(map[string]string{"node_modules/dotenv/config.js": ""}), management.CheckInput{Start: "node -r dotenv/config dist/server.js"}, "start_missing", "dist/server.js", nil},
		"option with a value":    {api, management.CheckInput{Start: "node --trace-event-categories v8 dist/main.js"}, "", "", nil},
		"no package in front":    {api, management.CheckInput{Start: "node -r dotenv/config dist/main.js"}, "packages_missing", "", []management.BuildPackage{{Name: "dotenv"}}},
		"no env file":            {api, management.CheckInput{Start: "node --env-file=.env dist/main.js"}, "start_missing", ".env", nil},
		"perhaps an env file":    {api, management.CheckInput{Start: "node --env-file-if-exists=.env dist/main.js"}, "", "", nil},
		"start link":             {with(map[string]string{"main.js": "-> data/main.js", "data/main.js": ""}), management.CheckInput{Start: "node main.js", Writable: writable("data")}, "writable_start", "", nil},
		"start link, option":     {with(map[string]string{"main.js": "-> data/main.js", "data/main.js": "", "node_modules/dotenv/config.js": ""}), management.CheckInput{Start: "node -r dotenv/config main.js", Writable: writable("data")}, "writable_start", "", nil},
		"link in front":          {with(map[string]string{"pre.js": "-> data/pre.js", "data/pre.js": ""}), management.CheckInput{Start: "node --require=./pre.js dist/main.js", Writable: writable("data")}, "writable_start", "", nil},
		"main in a writable one": {with(map[string]string{"sub/package.json": `{"main":"/app/data/x.js"}`, "sub/index.js": "", "data/x.js": ""}), management.CheckInput{Start: "node sub", Writable: writable("data")}, "writable_start", "", nil},
		"a program there":        {api, management.CheckInput{Start: "/uploads/server"}, "writable_start", "", nil},
		"the project itself":     {api, management.CheckInput{Start: "node ."}, "start_missing", ".", nil},
		"its main":               {with(map[string]string{"package.json": `{"main":"dist/main.js","dependencies":{"pg":"8"}}`, "dist/main.js": `require("pg")`}), management.CheckInput{Start: "node ."}, "packages_missing", "", []management.BuildPackage{{Name: "pg"}}},
		"unclear, but there":     {api, management.CheckInput{Start: "node -r ./gone.js --strange dist/main.js"}, "start_missing", "./gone.js", nil},
		"from the uploads":       {api, management.CheckInput{Start: "node /uploads/x.js"}, "writable_start", "", nil},
		"built-in names":         {with(map[string]string{"package.json": `{"dependencies":{"events":"3"}}`, "dist/main.js": `require("events")`}), management.CheckInput{}, "", "", nil},
		"writable start":         {api, management.CheckInput{Start: "node dist/main.js", Writable: writable("dist")}, "writable_start", "", nil},
		"writable module":        {api, management.CheckInput{Start: "node dist/main.js", Writable: writable("node_modules/express")}, "writable_modules", "", nil},
		"unclear":                {api, management.CheckInput{Start: "node --strange dist/main.js", Writable: writable("data")}, "writable_unclear", "", nil},
	} {
		before := x.trees(t)
		got := x.nodeCheck(t, c.files, c.in)
		if c.code == "" {
			if got.State != "ready" {
				t.Errorf("%s: %+v", name, got.Refusal)
			}
			continue
		}
		if r := got.Refusal; got.State != "failed" || r == nil || r.Code != c.code || r.Entry != c.entry || !reflect.DeepEqual(r.Packages, c.pkgs) {
			t.Errorf("%s: %+v", name, got.Refusal)
		}
		// The form keeps what the build suggests, so somebody can correct it.
		if got.Detected == nil {
			t.Error(name, "has no suggestions")
		}
		for _, left := range x.trees(t) {
			if !slices.Contains(before, left) {
				t.Error(name, "left its files", left)
			}
		}
	}
	got := x.nodeCheck(t, api, management.CheckInput{Writable: writable("uploads")})
	if at := slices.IndexFunc(got.Notices, func(n management.CheckNotice) bool { return n.Code == "writable_code" }); got.State != "ready" || at < 0 || !slices.Equal(got.Notices[at].Items, []string{"uploads/tool.cjs"}) {
		t.Error("no word about code in a writable folder", got.State, got.Refusal, got.Notices)
	}
}

func TestNodeCheckNeedsItsOwnFields(t *testing.T) {
	x := newNodeCheckLab(t)
	id := x.upload(t, zipFiles(t, map[string]string{"server.js": ""}))
	for _, in := range []management.CheckInput{{Type: "node", PHP: "8.5"}, {Node: "26"}, {Start: "node a.js"}, {Type: "node", Node: "22"}, {Type: "go"}, {Type: "node", Start: "npm start"}} {
		in.Source, in.Upload = "files", id
		_, err := x.ManagementCheckBegin(t.Context(), "", in)
		var code agent.Refusal
		if !errors.As(err, &code) || !slices.Contains([]string{"invalid", "no_node_image", string(site.FilesType), string(site.GoUpgrade), string(site.StartPackage)}, string(code)) {
			t.Error(in, err)
		}
	}
	x.tools.nodeImages = func() []engine.OwnImage { return nil }
	if _, err := x.ManagementCheckBegin(t.Context(), "", management.CheckInput{Type: "node", Source: "files", Upload: id}); !errors.Is(err, agent.Refusal("no_node_image")) {
		t.Error("a Node.js site without a published image", err)
	}
}

// Real builds, made on this computer. KS_NODE_BUILDS is the folder with them.
func TestNodeCheckRealBuilds(t *testing.T) {
	dir := os.Getenv("KS_NODE_BUILDS")
	if dir == "" {
		t.Skip("no builds here")
	}
	x := newNodeCheckLab(t)
	for name, start := range map[string]string{"next/.next/standalone": "node server.js", "nuxt/.output": "node server/index.mjs", "nest": ""} {
		file := filepath.Join(t.TempDir(), "a.zip")
		cmd := exec.Command("zip", "-qry", file, ".")
		cmd.Dir = filepath.Join(dir, name)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatal(name, err, string(out))
		}
		c := x.checked(t, "", management.CheckInput{Type: "node", Source: "files", Upload: x.upload(t, read(t, file))})
		t.Logf("%s: %s %+v\n%+v\n%+v", name, c.State, c.Refusal, c.Detected, c.Notices)
		if start != "" && (c.Detected == nil || c.Detected.Start != start) {
			t.Error(name, "has another start command")
		}
	}
}
