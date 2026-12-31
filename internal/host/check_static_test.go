// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/routing"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/static"
	"github.com/keelstead/keelstead/internal/tree"
)

// staticCheckLab has checks, routes and the store of static files.
type staticCheckLab struct {
	*sourceLab
	routes *testRoutes
}

func newStaticCheckLab(t *testing.T) *staticCheckLab {
	t.Helper()
	x := sourceLabAt(t, 37)
	r := &testRoutes{file: routing.Config{File: []byte(routing.Bootstrap)}}
	x.router = r
	return &staticCheckLab{x, r}
}

// zipped checks files for a new static site, or for one that exists.
func (x *staticCheckLab) zipped(t *testing.T, id string, files map[string]string) management.FileCheck {
	t.Helper()
	in := management.CheckInput{Source: "files", Upload: x.upload(t, zipFiles(t, files))}
	if id == "" {
		in.Type = "static"
	}
	return x.checked(t, id, in)
}

// project is what somebody sends who packs the whole folder.
var viteProject = map[string]string{
	"index.html": `<script type="module" src="/src/main.tsx"></script>`, "package.json": `{"scripts":{"build":"vite build"}}`, "src/main.tsx": "x",
	"node_modules/react/index.js": "x", "node_modules/bad/tool.php": "x", ".env": "SECRET=1", ".git/config": "x", "public/favicon.svg": "x",
	"dist/index.html": `<script type="module" src="/assets/a.js"></script>`, "dist/assets/a.js": "x", "dist/assets/a.js.map": "{}", "dist/.htaccess": "x",
}

func TestStaticCheck(t *testing.T) {
	x := newStaticCheckLab(t)
	c := x.zipped(t, "", viteProject)
	if c.State != "ready" || c.PHP+c.Node != "" || c.Detected != nil || c.Start != nil || c.Folders != nil || states(c) != "get:done unpack:done packages:done" {
		t.Fatalf("%+v %+v", c, c.Refusal)
	}
	if len(c.Public) != 1 || c.Public[0].Path != "dist" || !c.Public[0].SPA || !slices.Equal(c.Public[0].HTML, []string{"index.html"}) {
		t.Fatalf("%+v", c.Public)
	}
	left := slices.Sorted(slices.Values(noticeOf(c, "left_out")))
	if !slices.Equal(left, []string{".env", ".git", "dist/.htaccess", "node_modules"}) || !slices.Equal(noticeOf(c, "source_maps"), []string{"dist/assets/a.js.map"}) || len(c.Notices) != 2 {
		t.Fatalf("%+v", c.Notices)
	}
	raw, err := json.Marshal(c)
	must(t, err)
	if !strings.Contains(string(raw), `"publicFolders":[{"path":"dist","htmlFiles":["index.html"],"spa":true,"digest":"`+c.Public[0].Digest+`"}]`) {
		t.Fatal(string(raw))
	}

	// The digest of the review is the one that goes online.
	all, err := x.host.checks()
	must(t, err)
	list, err := tree.Read(x.host.treeRoot(), all[0].rec.Files)
	must(t, err)
	if m, err := static.Sent(list, "dist"); err != nil || m.Digest() != c.Public[0].Digest || all[0].rec.Image != "" {
		t.Fatal(err)
	}

	// Several finished sites: the operator chooses.
	c = x.zipped(t, "", map[string]string{"index.html": "x", "docs/index.html": "y", "docs/404.html": "z"})
	if len(c.Public) != 2 || c.Public[0].Path != "." || c.Public[1].Path != "docs" || !slices.Contains(c.Public[1].HTML, "404.html") {
		t.Fatalf("%+v", c.Public)
	}
}

func TestStaticCheckRefusals(t *testing.T) {
	x := newStaticCheckLab(t)
	project := map[string]string{}
	for name, text := range viteProject {
		if !strings.HasPrefix(name, "dist/") {
			project[name] = text
		}
	}
	for name, c := range map[string]struct {
		files       map[string]string
		code, entry string
	}{
		"a project":        {project, "static_project", "index.html"},
		"a PHP site":       {map[string]string{"index.html": "x", "contact.PHP": "x"}, "static_program", "contact.PHP"},
		"a link":           {map[string]string{"index.html": "x", "copy.html": "-> index.html"}, "static_link", "copy.html"},
		"a link outside":   {map[string]string{"index.html": "x", "copy.html": "-> /etc/passwd"}, "archive_refused", "copy.html"},
		"a way out":        {map[string]string{"index.html": "x", "../../x.html": "x"}, "archive_refused", "../../x.html"},
		"an absolute name": {map[string]string{"index.html": "x", "/srv/x.html": "x"}, "archive_refused", "/srv/x.html"},
		"capital letters":  {map[string]string{"index.html": "x", "Index.html": "y"}, "archive_refused", ""},
		"nothing":          {map[string]string{".env": "x"}, "archive_refused", ""},
		"too deep":         {map[string]string{"index.html": "x", strings.Repeat("a/", 40) + "b": "x"}, "too_large", ""},
	} {
		before := x.trees(t)
		got := x.zipped(t, "", c.files)
		if r := got.Refusal; got.State != "failed" || r == nil || r.Code != c.code || c.entry != "" && r.Entry != c.entry || got.Public != nil {
			t.Errorf("%s: %s %+v", name, got.State, got.Refusal)
		}
		if after := x.trees(t); !slices.Equal(before, after) {
			t.Errorf("%s: files stay", name)
		}
	}
	upload := x.upload(t, zipFiles(t, map[string]string{"index.html": "x"}))
	for _, in := range []management.CheckInput{{PHP: "8.5"}, {Node: "26"}, {Start: "node a.js"}, {Writable: []management.WritableFolder{{Path: "a", Kind: "kept"}}}, {Source: "online"}} {
		if in.Type = "static"; in.Source == "" {
			in.Source, in.Upload = "files", upload
		}
		if _, err := x.ManagementCheckBegin(t.Context(), "", in); err == nil {
			t.Errorf("took %+v", in)
		}
	}

	old := sourceLabAt(t, 36)
	_, err := old.ManagementCheckBegin(t.Context(), "", management.CheckInput{Type: "static", Source: "files", Upload: old.upload(t, zipFiles(t, map[string]string{"index.html": "x"}))})
	if refusedAs(err) != "static_upgrade" {
		t.Fatal(err)
	}
}

// Finished files can come from a repository. A site that a terminal made takes
// them too, whatever is online.
func TestStaticCheckFromGitHub(t *testing.T) {
	x := newStaticCheckLab(t)
	x.hub.Repo("acme/site", false)
	x.hub.Push("acme/site", "one", map[string]string{"docs/index.html": "one", "readme.md": "x", "src/a.php": "x"})
	c := x.checked(t, "", management.CheckInput{Type: "static", Source: "git", Repository: "acme/site"})
	if c.State != "ready" || len(c.Public) != 1 || c.Public[0].Path != "docs" || c.Commit == nil || c.Branch == "" {
		t.Fatalf("%+v %+v", c, c.Refusal)
	}
	if inside := x.checked(t, "", management.CheckInput{Type: "static", Source: "git", Repository: "acme/site", Folder: "docs"}); inside.State != "ready" || inside.Public[0].Path != "." || inside.Public[0].Digest != c.Public[0].Digest {
		t.Fatalf("%+v %+v", inside, inside.Refusal)
	}

	l := &staticLab{T: t, SiteManager: x.SiteManager, routes: x.routes}
	l.register("old.test", false)
	s := l.online("old.test", DirectRelease{Input: l.folder(map[string]string{"index.html": "old"})})
	must(t, x.SiteManager.withInventory(true, func(db *inventory.Store, _ inventory.Server) error {
		return db.SaveSource(s, site.Source{Repository: "acme/site", Branch: "main"}, site.Source{})
	}))
	c = x.checked(t, s.ID, management.CheckInput{Source: "git"})
	if c.State != "ready" || c.Public[0].Path != "docs" {
		t.Fatalf("%+v %+v", c, c.Refusal)
	}
	rows := x.prepared(t)
	if len(rows) != 1 || rows[0].Image != "" || rows[0].Origin != "github" {
		t.Fatalf("%+v", rows)
	}
	// The same commit again needs no second look, and says the same.
	again := x.checked(t, s.ID, management.CheckInput{Source: "git"})
	if !reflect.DeepEqual(again.Public, c.Public) || !reflect.DeepEqual(again.Notices, c.Notices) || states(again) != states(c) || again.Changed != "" {
		t.Fatalf("%+v", again)
	}
	page, err := x.ManagementFiles(t.Context(), s.ID)
	must(t, err)
	if page.Reason != "" || page.Version != "" || len(page.PHP) != 0 || page.Source.Repository != "acme/site" || len(page.Checks) != 2 || page.Checks[0].Changed != "" {
		t.Fatalf("%+v", page)
	}
	sent := DirectRelease{Sent: &SentFiles{Tree: rows[0].Files, Folder: "docs", Origin: rows[0].Origin, Revision: rows[0].Revision}}
	l.online("old.test", sent)
	if list, err := x.ManagementCommits(t.Context(), s.ID, true); err != nil || len(list.Items) != 0 || list.Online == nil {
		t.Fatal(list, err)
	}
	if c = x.checked(t, s.ID, management.CheckInput{Source: "git"}); !c.Commit.Online {
		t.Fatalf("%+v", c.Commit)
	}
}
