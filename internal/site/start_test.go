// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package site

import (
	"errors"
	"os"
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
		"node --run start":                        StartPackage,
		"node --import file:///app/a.mjs main.js": StartAddress, "node --import=./d%61ta/x.mjs main.js": StartAddress, "node --title x --loader ./a.mjs?b main.js": StartAddress,
		"node --import data:text/javascript,1 main.js": StartAddress, "node -r 'a\\b' main.js": StartAddress, "node --experimental_loader=./a#b main.js": StartAddress,
		"node --entry-url ./a.mjs": StartAddress, "node --inspect --entry_url ./a.mjs": StartAddress,
		"node --import node:test --import tsx main.js": nil, "node main.js --import file:///uploads/a.mjs": nil, "node --unknown main.js --import data:x": nil, "node --title a:b%20 main.js": nil,
		"node --title a.js --import data:x main.js": StartAddress, "node --env-file a.js --import data:x main.js": StartAddress, "node --title a.js --run start": StartPackage,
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
		{"node --title app dist/main.js", "", "dist", FoldersStart},
		{"node -C production dist/main.js", "", "data", nil},
		{"node --inspect --watch dist/main.js", "", "dist", FoldersStart},
		{"node -r /proc/self/cwd/data/a.js main.js", "", "data", FoldersStart},
		{"node -r /dev/shm/a.js main.js", "", "data", FoldersStart},
		{"node --cpu-prof-name app dist/main.js", "", "dist", FoldersStart},
		{"node --experimental-sqlite --cpu-prof-name app dist/main.js", "", "data", nil},
		{"node -- dist/main.js", "", "dist", FoldersStart},
		{"node --not-an-option dist/main.js", "", "data", FoldersUnclear},
		{"node --test-reporter ./a.js main.js", "", "data", FoldersUnclear},
		{"node --import node:test main.js", "", "hooks", FoldersUnclear},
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

func TestNodeMemory(t *testing.T) {
	for limit, want := range map[int64]string{128: "64", 256: "128", 511: "255", 512: "307", 1024: "614", 65536: "39321"} {
		if got := NodeMemory(limit); got != "--max-old-space-size="+want {
			t.Error(limit, got)
		}
	}
}

// An option that we do not know does not end the look at the others.
func TestUnclearStartNamesUploads(t *testing.T) {
	for line, want := range map[string]error{
		"node --title app -r /uploads/a.js main.js":            FoldersStart,
		"node --title app /uploads/a.js":                       FoldersStart,
		"node --title app main.js -r /uploads/a.js":            nil,
		"node -C dev --experimental_loader ../uploads/a.mjs .": FoldersStart,
		"node --inspect /uploads/a.js x":                       FoldersStart,
		"node --watch /uploads/a.js x":                         FoldersStart,
		"node --unknown /uploads/a.js x":                       FoldersStart,
		"node --unknown main.js /uploads/a.js":                 nil,
		// A value can look like the program.
		"node --trace-event-categories a.js /uploads/a.js":         FoldersStart,
		"node --trace-event-categories a.js -r /uploads/a.js b.js": FoldersStart,
		"node --title a.js main.js /uploads/a.js":                  nil,
		"node --test-global-setup /uploads/a.js main.js":           FoldersStart,
		"node -e a.js -r /uploads/a.js":                            FoldersStart,
		"node --unknown main /uploads/a":                           FoldersStart, // Which one is the file?
		"node --unknown v --other /uploads/a.js":                   FoldersStart,
		"node --unknown main.js --data /uploads/a.js":              nil,
		"node -r /proc/self/root/uploads/a.js main.js":             FoldersStart,
		"node --title app -r /proc/1/cwd/a.js main.js":             FoldersStart,
		"node --redirect-warnings /uploads/log main.js":            nil,
		"/usr/bin/tini node main.js":                               nil,
		"node --diagnostic-dir /uploads/reports main.js":           nil,
		"node --title app -- /uploads/a.js x":                      FoldersStart,
		"node --title app -r /tmp/a.js main.js":                    FoldersStart,
		"node --title app main.js --data /uploads":                 nil,
		"node . /uploads":                                          nil,
		"node -r":                                                  nil,
		"node":                                                     nil,
	} {
		words, err := ParseStart(line)
		if err != nil {
			t.Fatal(line, err)
		}
		if err := ValidStartFolders(nil, words, "/app"); err != want {
			t.Errorf("%s: %v, want %v", line, err, want)
		}
	}
}

// Node.js in our images names its options itself. Only a word that is no value
// is the program.
func TestStartKnowsEveryOption(t *testing.T) {
	raw, err := os.ReadFile("testdata/node-options.txt")
	if err != nil {
		t.Fatal(err)
	}
	bases, err := os.ReadFile("../../packaging/node/bases.txt")
	if err != nil {
		t.Fatal(err)
	}
	versions := 0
	// They change what the other words mean, or read more than a file by name.
	special := strings.Fields("--run --eval -e --print -p -pe --entry-url --build-snapshot --check -c --test --bench --interactive -i --prof-process --completion-bash " +
		"--help -h --version -v --v8-options --experimental-default-config-file")
	for _, line := range strings.Split(string(raw), "\n") {
		words := strings.Fields(line)
		if len(words) < 2 {
			continue
		}
		if version, ok := strings.CutPrefix(words[1], "v"); words[0] == "#" && ok && strings.Count(version, ".") == 2 {
			if versions++; !strings.Contains(string(bases), version) {
				t.Error("the list is of another Node.js than our image:", version)
			}
		}
		for _, option := range words[1:] {
			if slices.Contains(special, option) {
				continue
			}
			switch words[0] {
			case "value":
				if err := ValidStartFolders(nil, []string{"node", option, "a.js", "/uploads/a.js"}, "/app"); err != FoldersStart {
					t.Errorf("%s takes a value: %v", option, err)
				}
			case "flag":
				if err := ValidStartFolders([]Folder{{Path: "data"}}, []string{"node", option, "a.js", "/uploads/a.js"}, "/app"); err != nil {
					t.Errorf("%s takes no value: %v", option, err)
				}
			}
		}
	}
	if versions != 2 {
		t.Error(versions, "versions")
	}
}

// The site can write in data and .next/cache, and in its uploads.
func TestTakesVariables(t *testing.T) {
	v := Candidate{Folder: "api", Tree: Tree{Files: "a", Start: EncodeStart([]string{"node", "main.js"}), Folders: EncodeFolders([]Folder{{Path: "api/data", Kept: true}, {Path: ".next/cache"}})}}
	for value, want := range map[string]error{
		"NODE_OPTIONS=":                                       nil,
		"NODE_OPTIONS=--max-old-space-size=200":               nil,
		"NODE_OPTIONS=--max-old-space-size=200 -r ./hooks.js": nil,
		"NODE_OPTIONS=--require ./data/a.js":                  NodeSetting,
		"NODE_OPTIONS=--import=/uploads/a.mjs":                NodeSetting,
		"NODE_OPTIONS=--require=/app/.next/cache/a.js":        NodeSetting,
		"NODE_OPTIONS=\"--require=./data/a.js\"":              NodeSetting,
		"NODE_OPTIONS=--title app":                            nil,
		"NODE_OPTIONS=--unknown app":                          NodeUnclear,
		// Node.js knows double quotes only.
		"NODE_OPTIONS=--title='x -r ./data/a.js'":                           NodeSetting,
		"NODE_OPTIONS=-r ./da\"ta/a.js\"":                                   NodeSetting,
		"NODE_OPTIONS=--title=\"x -r ./data/a.js\"":                         nil,
		"NODE_OPTIONS=--title=\"x\\\" -r ./data/a.js\"":                     nil,
		"NODE_OPTIONS=-r ./data/a.js --title=x\\":                           NodeSetting,
		"NODE_OPTIONS=--title=\"x\\":                                        NodeUnclear,
		"NODE_OPTIONS=--import ./d%61ta/x.mjs":                              NodeUnclear,
		"NODE_OPTIONS=--import fi\tle:///uploads/x.mjs":                     NodeUnclear,
		"NODE_OPTIONS=--import data:text/javascript,import'file:///a.mjs'":  NodeUnclear,
		"NODE_PATH=/proc/self/cwd/data":                                     NodeSetting,
		"OPENSSL_CONF=/app/api/data/o.cnf":                                  NodeSetting,
		"OPENSSL_CONF=/etc/ssl/openssl.cnf":                                 nil,
		"OPENSSL_MODULES=/uploads":                                          NodeSetting,
		"GCONV_PATH=/app/api/data":                                          NodeSetting,
		"NODE_OPTIONS=--require ./a.js \"":                                  NodeUnclear,
		"NODE_PATH=/app/lib":                                                nil,
		"NODE_PATH=/app/lib:/app/api/data":                                  NodeSetting,
		"NODE_PATH=data/modules":                                            NodeSetting,
		"NODE_PATH=/app/API/Data/modules":                                   NodeSetting,
		"NODE_COMPILE_CACHE=/tmp/cache":                                     nil,
		"NODE_COMPILE_CACHE=/app/.next/cache/code":                          NodeSetting,
		"NODE_COMPILE_CACHE=/uploads":                                       NodeSetting,
		"PATH=/usr/local/bin:/usr/bin":                                      nil,
		"PATH=/uploads/bin:/usr/bin":                                        NodeSetting,
		"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin": nil,
		"LD_LIBRARY_PATH=/lib64:/usr/lib":                                   nil,
		"OPENSSL_CONF=/dev/null":                                            nil,
		"OPENSSL_CONF=/dev/shm/o.cnf":                                       NodeSetting,
		// Node.js looks for packages in $HOME/.node_modules last.
		"HOME=/uploads":                        NodeSetting,
		"HOME=/app/api/data":                   NodeSetting,
		"HOME=/tmp":                            nil,
		"HOME=/app":                            nil,
		"LD_PRELOAD=/usr/lib/libjemalloc.so.2": nil,
		"LD_PRELOAD=/usr/lib/a.so /app/api/data/b.so": NodeSetting,
		"LD_LIBRARY_PATH=/app/api/../api/data":        NodeSetting,
		"DATA_DIR=/app/api/data":                      nil,
		"UPLOADS=/uploads":                            nil,
	} {
		name, _, _ := strings.Cut(value, "=")
		if err := v.TakesVariables([]string{"A=b", value}); !errors.Is(err, want) || want != nil && !strings.Contains(err.Error(), name) {
			t.Errorf("%s: %v, want %v", value, err, want)
		}
	}
	// Without a writable folder only the uploads are left.
	v.Tree.Folders = "[]"
	for value, want := range map[string]error{"HOME=/uploads": NodeSetting, "NODE_OPTIONS=--trace-event-categories a.js -r /uploads/a.js": NodeSetting, "NODE_OPTIONS=--title app": nil, "NODE_OPTIONS=-r /uploads/a.js": NodeSetting,
		"NODE_OPTIONS=--title app -r /uploads/a.js": NodeSetting, "NODE_OPTIONS=-C dev --import=/uploads/a.mjs": NodeSetting, "NODE_OPTIONS=--import file:///uploads/a.mjs": NodeUnclear, "NODE_OPTIONS=-r /uploads/it's.js": NodeSetting, "NODE_OPTIONS=-r /uploads/a.js --title=\"x": NodeUnclear,
		"NODE_OPTIONS=--diagnostic-dir /uploads/reports": nil, "NODE_OPTIONS=--redirect-warnings=/uploads/log": nil, "NODE_OPTIONS=--import data:text/javascript,1": NodeUnclear, "NODE_OPTIONS=--import /uplo%61ds/a.mjs": NodeUnclear,
		"NODE_PATH=/uploads": NodeSetting, "NODE_PATH=data": nil} {
		if err := v.TakesVariables([]string{value}); !errors.Is(err, want) {
			t.Errorf("%s: %v, want %v", value, err, want)
		}
	}
	// PHP and images have no such rule.
	v.Tree.Start = ""
	if err := v.TakesVariables([]string{"NODE_OPTIONS=-r /uploads/a.js"}); err != nil {
		t.Error(err)
	}
}

// Only the program of a Node.js site may write in hidden folders.
func TestHiddenFolders(t *testing.T) {
	node := Candidate{Tree: Tree{Files: "a", Start: EncodeStart([]string{"node", "server.js"})}}
	php := Candidate{Folder: "public", Tree: Tree{Files: "a"}}
	for name, good := range map[string]bool{".next/cache": true, ".next/server/route-cache": true, ".data": true, "a/.b": true, "..a": true, "a/.home": true, ".homes": true, ".home": false, ".HOME/x": false, ".home.new": false,
		".": false, "..": false, "../a": false, "a/../b": false, "a/.": false, ".git": false, ".GIT/x": false, "a/.git": false, ".next/": false, "/.next": false, ".next//a": false, ".next/ a": false} {
		list := []Folder{{Path: name}}
		if err := node.TakesFolders(list); (err == nil) != good || !good && err != FoldersInvalid {
			t.Errorf("Node.js, %s: %v", name, err)
		}
		if err := php.TakesFolders(list); err != FoldersInvalid {
			t.Errorf("PHP, %s: %v", name, err)
		}
	}
	names := map[string]string{}
	for _, name := range []string{".next/cache", "next/cache", ".new-a", ".next", "ready", ".ready", "a/.b", "a/b"} {
		at := Folder{Path: name}.Name()
		if strings.HasPrefix(at, ".") || strings.Contains(at, "/") || at == "+ready" || at == "+empty" || names[at] != "" {
			t.Errorf("%s is %s on the disk, like %q", name, at, names[at])
		}
		names[at] = name
	}
	if at := (Folder{Path: "bootstrap/cache"}).Name(); at != "bootstrap+cache" {
		t.Error("moved a folder that sites have already", at)
	}
}
