// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package site

import (
	"slices"
	"strings"
	"testing"
)

func TestParseStart(t *testing.T) {
	for line, want := range map[string]error{
		"node server.js":                      nil,
		"node --import ./trace.mjs dist/main": nil,
		"/app/bin/serve --port 3000":          nil,
		"node 'my server.js'":                 nil,
		"":                                    StartInvalid,
		"   ":                                 StartInvalid,
		"node 'open":                          StartInvalid,
		"node a.js\nnode b.js":                StartInvalid,
		"npm start":                           StartPackage,
		"/usr/local/bin/npx next start":       StartPackage,
		"pnpm run start":                      StartPackage,
		"yarn start":                          StartPackage,
		"sh -c 'node server.js'":              StartShell,
		"/bin/bash start.sh":                  StartShell,
		"/usr/bin/env node server.js":         StartShell,
		"node --title x --run start":          StartPackage, "node -C x --run start": StartPackage, "node -r ./a.js --run start": StartPackage,
		"node --run start":                              StartPackage,
		"nodejs --no-warnings --run=start":              StartPackage,
		"node server.js --run":                          nil,          // An option of the program.
		"node -e \"" + strings.Repeat("'", 2000) + "\"": StartInvalid, // Too long once it is written out.
	} {
		words, err := ParseStart(line)
		if err != want {
			t.Fatalf("%q: %v", line, err)
		}
		if err != nil {
			if !FolderCode(string(err.(StartError))) {
				t.Fatalf("%v has no message", err)
			}
			continue
		}
		got, err := Tree{Start: EncodeStart(words)}.StartWords()
		if err != nil || !slices.Equal(got, words) {
			t.Fatalf("%q: %v %v", line, got, err)
		}
	}
	for _, text := range []string{"", "null", "[]", `[""]`, `["npm","start"]`, `["node", "a.js"]`, `{"a":1}`, `["node","a\u0000b"]`, `["node","a\nb"]`, `["node\u0000"]`, `["node","--run","start"]`} {
		if _, err := (Tree{Start: text}).StartWords(); err == nil {
			t.Fatal("accepted", text)
		}
	}
}

// A site must not be able to change what its next start runs.
func TestStartFolders(t *testing.T) {
	for _, c := range []struct {
		start, root, folder string
		want                error
	}{
		{"node server.js", "", "storage", nil},
		{"node server.js --data dist", "", "dist", nil}, // An argument of the program.
		{"node dist/main.js", "", "dist", FoldersStart},
		{"node ./dist/../dist/main.js", "", "dist", FoldersStart},
		{"node DIST/main.js", "", "dist", FoldersStart},
		{"node dist/server/entry.mjs", "", "dist", FoldersStart},
		{"node dist/server/entry.mjs", "", "dist/cache", nil},
		{"node dist", "", "dist", FoldersStart},
		{"node /app/dist/main.js", "", "dist", FoldersStart},
		{"node main.js", "api", "api", FoldersStart},
		{"node main.js", "api", "api/cache", nil},
		{"node ../shared/main.js", "api", "shared", FoldersStart},
		{"node -r ./hooks/a.js main.js", "", "hooks", FoldersStart},
		{"node --import=./hooks/a.js main.js", "", "hooks", FoldersStart},
		{"node --max-old-space-size=300 dist/main.js", "", "dist", FoldersStart},
		{"bin/serve", "", "bin", FoldersStart},
		{"/app/bin/serve", "api", "bin", FoldersStart},
		{"node --title=shop dist/main.js", "", "dist", FoldersStart},
		{"node --title=shop dist/main.js", "", "data", nil},
		{"node --no-warnings --enable-source-maps dist/main.js", "", "data", nil},
		{"nodejs dist/main.js", "", "dist", FoldersStart},
		{"/usr/local/bin/node dist/main.js", "", "dist", FoldersStart},
		{"node --env-file=storage/.env server.js", "", "storage", FoldersStart},
		{"node --env-file-if-exists storage/.env server.js", "", "storage", FoldersStart},
		{"node --experimental-config-file=storage/node.config.json server.js", "", "storage", FoldersStart},
		{"node --openssl-config=storage/openssl.cnf server.js", "", "storage", FoldersStart},
		{"node --env_file=storage/.env server.js", "", "storage", FoldersStart},
		{"node --experimental_loader=./hooks/a.mjs main.js", "", "hooks", FoldersStart},
		{"node --openssl_config=storage/o.cnf server.js", "", "storage", FoldersStart},
		{"node --snapshot_blob=storage/s.blob server.js", "", "storage", FoldersStart},
		{"node /uploads/a.js", "", "data", FoldersStart},
		{"/uploads/server", "", "data", FoldersStart},
		{"/uploads/node a.js", "", "data", FoldersStart},
		{"../../uploads/server", "api", "data", FoldersStart},
		{"/app/../tmp/server", "", "data", FoldersStart},
		{"node -r /tmp/a.js main.js", "", "data", FoldersStart},
		{"node .", "api", "api/build", FoldersUnclear},
		{"node --title app dist/main.js", "", "dist", FoldersUnclear},
		{"node -C production dist/main.js", "", "dist", FoldersUnclear},
		{"node --import file:///app/hooks/a.mjs main.js", "", "hooks", FoldersUnclear},
		{"node --experimental-default-config-file main.js", "", "data", FoldersUnclear},
		{"node .", "", "build", FoldersUnclear},
		{"node /app", "api", "build", FoldersUnclear},
		{"node -e 1", "", "data", FoldersUnclear},
		{"node --eval=1", "", "data", FoldersUnclear},
		{"node", "", "data", FoldersUnclear},
		{"node -r", "", "data", FoldersUnclear},
		{"perl start.pl", "", "data", FoldersUnclear},
		{"node server.js", "", "node_modules", FoldersModules},
		{"node server.js", "", "node_modules/cache", FoldersModules},
		{"node server.js", "", "packages/api/node_modules", FoldersModules},
	} {
		words, err := ParseStart(c.start)
		if err != nil {
			t.Fatal(c.start, err)
		}
		v := Candidate{Folder: c.root, Tree: Tree{Files: "a", Start: EncodeStart(words), Folders: EncodeFolders([]Folder{{Path: c.folder}})}}
		if _, err = v.WritableFolders(); err != c.want {
			t.Errorf("%s in %q with %s: %v", c.start, c.root, c.folder, err)
		}
	}
	// Without a writable folder nothing has to be known.
	if _, err := (Candidate{Tree: Tree{Files: "a", Start: `["node","--title","app","."]`, Folders: "[]"}}).WritableFolders(); err != nil {
		t.Fatal(err)
	}
	// The rule and the container mean the same folder.
	if at := (Candidate{Folder: "api", Tree: Tree{Files: "a", Start: `["node","main.js"]`}}).WorkDir(); at != "/app/api" {
		t.Fatal(at)
	}
	if at := (Candidate{Folder: "public", Tree: Tree{Files: "a"}}).WorkDir(); at != ProjectFolder {
		t.Fatal(at)
	}
	// The rules of PHP stay as they were.
	v := Candidate{Folder: "public", Tree: Tree{Files: "a", Folders: EncodeFolders([]Folder{{Path: "node_modules"}})}}
	if _, err := v.WritableFolders(); err != nil {
		t.Fatal(err)
	}
}

func TestReservesByType(t *testing.T) {
	node := Tree{Files: "a", Start: `["node","server.js"]`}
	for _, c := range []struct {
		kind   string
		v      Candidate
		name   string
		reason bool
	}{
		{"node", Candidate{Tree: node}, "PORT", true},
		{"node", Candidate{Tree: node}, "HOSTNAME", true},
		{"node", Candidate{Tree: node}, "HOST", true},
		{"node", Candidate{Tree: node}, "NODE_ENV", false},
		{"node", Candidate{Tree: node}, "SERVER_NAME", false},
		{"node", Candidate{Folder: "api"}, "PORT", false}, // A finished image.
		{"go", Candidate{Folder: "api"}, "SERVER_ROOT", false},
		{"php", Candidate{Folder: "public"}, "SERVER_ROOT", true},
		{"php", Candidate{}, "SERVER_ROOT", false},
		{"php", Candidate{Folder: "public", Tree: Tree{Files: "a"}}, "PHPRC", true},
		{"php", Candidate{Folder: "public", Tree: Tree{Files: "a"}}, "PORT", false},
	} {
		if got := (Spec{Type: c.kind}).Reserves(c.v, c.name); got != c.reason {
			t.Errorf("%s %s: %v", c.kind, c.name, got)
		}
	}
}

func TestStartBelongsToTheVersion(t *testing.T) {
	a := Candidate{Tree: Tree{Files: "a", Start: `["node","a.js"]`}}
	b := a
	b.Tree.Start = `["node","b.js"]`
	if a.SameRelease(b) || !a.SameCode(b) {
		t.Fatal("another start command is another version of the same files")
	}
	s := Site{Active: a}
	if got := s.Inherit(Release{Tree: Tree{Files: "b"}}); got.Tree.Start != a.Tree.Start {
		t.Fatal("new files lost the start command")
	}
	if got := s.Inherit(b.Release()); got.Tree.Start != b.Tree.Start {
		t.Fatal("a rollback changed the start command")
	}
}

// Only a new Node.js site gets the usual names with PostgreSQL. One from before
// keeps exactly what it had, and one value set by hand still turns all off.
func TestNodeConnectionNames(t *testing.T) {
	own := map[string]Setting{"DB_HOST": {Value: "elsewhere"}}
	for _, c := range []struct {
		kind, engine string
		clients      bool
		settings     map[string]Setting
		want         int
	}{
		{"node", PostgreSQL, false, nil, 0},
		{"node", MySQL, false, nil, 9},
		{"node", PostgreSQL, true, nil, 8},
		{"node", MySQL, true, nil, 9},
		{"node", PostgreSQL, true, own, 0},
		{"php", PostgreSQL, false, nil, 8},
		{"go", PostgreSQL, false, nil, 0},
	} {
		s := Site{Spec: Spec{Type: c.kind}, NodeClients: c.clients}
		if got := len(s.ConnectionNames(c.engine, c.settings)); got != c.want {
			t.Errorf("%+v: %d names", c, got)
		}
		s.Database = Database{ID: "one", Engine: c.engine}
		if got := len(s.DatabaseVariables(s.Database, c.settings)); got != c.want {
			t.Errorf("%+v: %d variables", c, got)
		}
	}
}
