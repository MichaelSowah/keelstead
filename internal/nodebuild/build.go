// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

// Package nodebuild reads a finished build of a Node.js project. It runs
// nothing of it. What it finds fills in a form or explains why a site would not
// start, so it says nothing that it cannot see in the files.
package nodebuild

import (
	"encoding/json"
	"io/fs"
	"iter"
	"path"
	"slices"
	"strings"

	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/tree"
)

// Known layouts of a build.
const (
	Next  = "next"
	Nitro = "nitro"
	Other = "other"
)

// maxText is the largest file that is read as text. A bundled program can have
// some megabytes.
const maxText = 16 << 20

// maxManifest is the largest package.json.
const maxManifest = 1 << 20

// Build is the project.
type Build struct{ *tree.View }

// Found is what the files suggest. Every field can be empty.
type Found struct {
	Layout string
	// Start is one program with its arguments. Script is the line in
	// package.json that it stands for.
	Start  []string
	Script string
	// Node is the version of one of the images.
	Node string
	// Folders are what the framework writes while it runs, for one version.
	Folders []string
	// NoStyles is a build of Next.js without the files for the browser.
	NoStyles bool
}

func New(files fs.FS, list tree.List) *Build { return &Build{tree.NewView(files, list)} }

func (b *Build) text(name string) []byte { return b.Read(name, maxText) }

type manifest struct {
	Main         string            `json:"main"`
	Scripts      map[string]string `json:"scripts"`
	Dependencies map[string]string `json:"dependencies"`
	Bin          json.RawMessage   `json:"bin"`
	Engines      struct {
		Node string `json:"node"`
	} `json:"engines"`
	OS []string `json:"os"`
}

// manifest reads what it can: one field of a wrong type does not hide the rest.
func (b *Build) manifest(name string) (m manifest) {
	var all map[string]json.RawMessage
	if json.Unmarshal(b.Read(name, maxManifest), &all) != nil {
		return m
	}
	for key, to := range map[string]any{"main": &m.Main, "scripts": &m.Scripts, "dependencies": &m.Dependencies, "engines": &m.Engines, "os": &m.OS} {
		_ = json.Unmarshal(all[key], to)
	}
	m.Bin = all["bin"]
	return m
}

// Look reads the project. Versions are the exact Node.js versions of the images,
// such as 26.15.1, the preferred one first.
func (b *Build) Look(versions []string) Found {
	project := b.manifest("package.json")
	f := Found{Layout: Other, Node: b.version(project, versions)}
	app, next := b.next()
	switch {
	case next:
		f.Layout, f.NoStyles = Next, !b.HasFolder(path.Join(app, ".next/static"))
		f.Folders = []string{path.Join(app, ".next/cache"), path.Join(app, ".next/server/route-cache")}
		if b.Has(path.Join(app, "server.js")) {
			f.Start = []string{"node", path.Join(app, "server.js")}
			return f
		}
	case b.Has("server/index.mjs") && b.Has("nitro.json"):
		f.Layout, f.Start = Nitro, []string{"node", "server/index.mjs"}
		return f
	case b.Has(".output/server/index.mjs"):
		f.Layout, f.Start = Nitro, []string{"node", ".output/server/index.mjs"}
		return f
	}
	// NestJS and others keep the line for a server under its own name.
	for _, name := range []string{"start:prod", "start:production", "start"} {
		if words := b.script(project.Scripts[name]); words != nil {
			f.Start, f.Script = words, project.Scripts[name]
			return f
		}
	}
	if next {
		if words := b.program([]string{"next", "start"}); words != nil {
			f.Start = words
			return f
		}
	}
	names := []string{"dist/main.js", "dist/server/entry.mjs", "dist/server.js", "dist/index.js", "dist/index.mjs", "build/server.js", "build/index.js", "server.js", "server.mjs", "index.js", "index.mjs"}
	if main := path.Clean(project.Main); project.Main != "" && !strings.HasPrefix(main, "..") && !path.IsAbs(main) {
		names = append([]string{main}, names...)
	}
	for _, name := range names {
		if real, ok := b.Entry(name); ok {
			f.Start = []string{"node", real}
			return f
		}
	}
	return f
}

// next finds the folder with a build of Next.js. In a repository with several
// projects it is not at the top.
func (b *Build) next() (string, bool) {
	var found []string
	for _, e := range b.List.Entries {
		if e.Kind == "" && strings.HasSuffix("/"+e.Path, "/.next/BUILD_ID") && !strings.Contains("/"+e.Path, "/node_modules/") {
			found = append(found, path.Dir(path.Dir(e.Path)))
		}
	}
	slices.SortStableFunc(found, func(a, b string) int { return tree.FolderLevels(a) - tree.FolderLevels(b) })
	// A whole project can also have its standalone copy. That one is complete
	// only after somebody added its files for the browser.
	found = slices.DeleteFunc(found, func(dir string) bool { return strings.Contains("/"+dir+"/", "/.next/") })
	if len(found) == 0 {
		return "", false
	}
	return found[0], true
}

// script turns a line of package.json into a start command, or returns nil. It
// reads only what needs no shell.
func (b *Build) script(line string) []string {
	words, err := site.CommandWords(line)
	if err != nil {
		return nil
	}
	// Keelstead sets this one itself.
	for len(words) > 0 && (words[0] == "NODE_ENV=production" || words[0] == "cross-env") {
		words = words[1:]
	}
	if len(words) == 0 || strings.ContainsAny(line, "|&;<>$`*") || strings.Contains(words[0], "=") {
		return nil
	}
	return b.program(words)
}

// program replaces the name of a program from a package by its file, because
// only npm finds it by name.
func (b *Build) program(words []string) []string {
	if name := words[0]; name != "node" {
		if strings.Contains(name, "/") {
			return nil
		}
		file := b.bin(name)
		if file == "" {
			return nil
		}
		words = append([]string{"node", file}, words[1:]...)
	}
	words, err := site.ParseStart(site.CommandLine(words))
	if err != nil {
		return nil
	}
	files, err := site.StartFiles(words, site.ProjectFolder)
	if err == nil && b.Find(files[len(files)-1]) == "" {
		return nil
	}
	return words
}

// Find returns the real path, without links, of a file that a start command
// names. It is empty if the project has no such file.
func (b *Build) Find(l site.Loaded) string {
	at := l.Path
	if l.Module {
		at, _ = b.Entry(at)
	}
	if real, ok := b.File(at); ok && at != "" {
		return real
	}
	return ""
}

// Names are the paths that Node.js tries for a name, also those that are links
// to a file that is not in the build.
func (b *Build) Names(l site.Loaded) []string {
	names := []string{l.Path}
	if l.Module {
		names = append(names, l.Path+".js", l.Path+".json", l.Path+".node")
		if at, ok := b.Entry(l.Path); ok {
			names = append(names, at)
		}
	}
	return names
}

// Writes names files in writable folders that Node.js could load as code. Each
// new version starts with them, and the site can change them.
func (b *Build) Writes(folders []string) (names []string) {
	for _, e := range b.List.Entries {
		if e.Kind != "" || !slices.ContainsFunc(folders, func(f string) bool { return strings.HasPrefix(e.Path, f+"/") }) {
			continue
		}
		switch path.Ext(e.Path) {
		case ".js", ".mjs", ".cjs", ".ts", ".mts", ".cts", ".node":
			names = append(names, e.Path)
		default:
			if path.Base(e.Path) == "package.json" {
				names = append(names, e.Path)
			}
		}
	}
	return names
}

func (b *Build) bin(name string) string {
	if strings.HasPrefix(name, ".") || tree.ValidName(name) != nil {
		return ""
	}
	// npm makes a link. pnpm makes a script for a shell, which Node.js cannot
	// read.
	if real, ok := b.File("node_modules/.bin/" + name); ok && real != "node_modules/.bin/"+name && script(real) {
		return real
	}
	dir := "node_modules/" + name
	raw := b.manifest(dir + "/package.json").Bin
	var one string
	var all map[string]string
	if json.Unmarshal(raw, &one) != nil && json.Unmarshal(raw, &all) == nil {
		one = all[name]
	}
	if one = path.Join(dir, one); one != dir && strings.HasPrefix(one, dir+"/") && b.Has(one) {
		return one
	}
	return ""
}

func script(name string) bool {
	switch path.Ext(name) {
	case "", ".js", ".mjs", ".cjs":
		return true
	}
	return false
}

// Entry finds the file that Node.js starts for a name, as Node.js does it: the
// file itself, one with a usual ending, or what a folder names in its
// package.json. The answer has the links of the name and follows none.
func (b *Build) Entry(name string) (string, bool) {
	name = path.Clean(name)
	if path.IsAbs(name) || name == ".." || strings.HasPrefix(name, "../") {
		return "", false
	}
	if found, ok := b.withEnding(name); ok {
		return found, true
	}
	if !b.HasFolder(name) {
		return "", false
	}
	if main := b.manifest(path.Join(name, "package.json")).Main; main != "" {
		if !path.IsAbs(main) {
			main = path.Join(site.ProjectFolder, name, main)
		}
		at, inside := strings.CutPrefix(path.Clean(main)+"/", site.ProjectFolder+"/")
		if !inside {
			return "", false // It would start a file that is not in the build.
		}
		at = path.Clean(at)
		if found, ok := b.withEnding(at); ok {
			return found, true
		}
		if found, ok := b.withEnding(path.Join(at, "index")); ok {
			return found, true
		}
	}
	return b.withEnding(path.Join(name, "index"))
}

func (b *Build) withEnding(name string) (string, bool) {
	for _, ending := range []string{"", ".js", ".json", ".node"} {
		if b.Has(name + ending) {
			return name + ending, true
		}
	}
	return "", false
}

// builtin are the modules of Node.js 24 and 26. It takes its own also if a
// package has the same name.
var builtin = strings.Fields(`assert async_hooks buffer child_process cluster console constants crypto dgram diagnostics_channel dns domain
	events fs http http2 https inspector module net os path perf_hooks process punycode querystring readline repl stream string_decoder sys
	timers tls trace_events tty url util v8 vm wasi worker_threads zlib`)

// maxPackages is far more than a project names in package.json.
const maxPackages = 5000

// Missing names the packages of package.json that the start file asks for and
// the build does not have. A bundled program asks for none, and needs no
// node_modules, whatever package.json says.
func (b *Build) Missing(start string) (names []string) {
	real, ok := b.File(start)
	if !ok {
		return nil
	}
	known := map[string]bool{}
	for dir := path.Dir(real); ; dir = path.Dir(dir) {
		for name := range b.manifest(path.Join(dir, "package.json")).Dependencies {
			if len(known) < maxPackages && !slices.Contains(builtin, name) {
				known[name] = true
			}
		}
		if dir == "." {
			break
		}
	}
	for name := range asked(string(b.text(real))) {
		if known[name] {
			delete(known, name)
			if !b.Installed(path.Dir(real), name) {
				names = append(names, name)
			}
		}
	}
	slices.Sort(names)
	return names
}

// asked lists the packages that a program names after require or import. A name
// can come more than once.
func asked(text string) iter.Seq[string] {
	return func(yield func(string) bool) {
		for i := 0; i < len(text); i++ {
			quote := text[i]
			if quote != '"' && quote != '\'' {
				continue
			}
			before := strings.TrimSuffix(text[max(0, i-10):i], " ")
			if !strings.HasSuffix(before, "require(") && !strings.HasSuffix(before, "from") && !strings.HasSuffix(before, "import") && !strings.HasSuffix(before, "import(") {
				continue
			}
			name := text[i+1 : min(len(text), i+300)]
			end := strings.IndexByte(name, quote)
			if end < 1 {
				continue
			}
			if !yield(site.PackageName(name[:end])) {
				return
			}
		}
	}
}

// Installed looks for a package where Node.js looks: in this folder and in each
// one above.
func (b *Build) Installed(dir, name string) bool {
	if slices.Contains(builtin, name) {
		return true
	}
	for ; ; dir = path.Dir(dir) {
		if at := path.Join(dir, "node_modules", name); b.HasFolder(at) || b.Has(at) || b.Has(at+".js") {
			return true
		}
		if dir == "." {
			return false
		}
	}
}

// Pack says where the parts of this version come from after the next build, as
// lines for the workflow of CI. A slash at the end stands for the contents of a
// folder: Next.js and Nitro write a folder that is the whole program.
func (b *Build) Pack() (list []string) {
	app, next := b.next()
	skip := []string{}
	add := func(name string) { list = append(list, path.Join(app, name)) }
	switch {
	case next && strings.Contains(string(b.Read(path.Join(app, "server.js"), maxManifest)), "__NEXT_PRIVATE_STANDALONE_CONFIG"):
		list = append(list, path.Join(app, ".next/standalone")+"/")
		for _, name := range []string{".next/static", "public"} {
			if b.HasFolder(path.Join(app, name)) {
				add(name)
			}
		}
		if app != "." {
			return list // Its other folders are those of the repository.
		}
		skip = []string{".next", "node_modules", "package.json", "public", "server.js"}
	case b.Has("server/index.mjs") && b.Has("nitro.json"):
		list, skip = []string{".output/"}, []string{"nitro.json", "public", "server"}
	}
	// An empty folder is one that Keelstead made for the data of the site.
	for _, e := range b.List.Entries {
		if top, _, _ := strings.Cut(e.Path, "/"); e.Kind != tree.Folder && !slices.Contains(skip, top) {
			skip, list = append(skip, top), append(list, top)
		}
	}
	return list
}
