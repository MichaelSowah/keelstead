// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package static

import (
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/site"
)

func TestFind(t *testing.T) {
	vite := map[string]string{
		"index.html": `<div id="root"></div><script type="module" src="/src/main.tsx"></script>`, "package.json": `{"scripts":{"build":"vite build"}}`,
		"src/main.tsx": "x", "public/favicon.svg": "x", "api/old.php": "x",
	}
	with := func(files map[string]string, more ...string) map[string]string {
		out := map[string]string{}
		for name, text := range files {
			out[name] = text
		}
		for i := 0; i < len(more); i += 2 {
			out[more[i]] = more[i+1]
		}
		return out
	}
	app := `<!doctype html><script type="module" crossorigin src="/assets/index-a1.js"></script><div id="root"></div>`
	for _, c := range []struct {
		name    string
		files   map[string]string
		folders string // Each with its pages, and + for a single-page application.
		refused site.StaticError
		entry   string
	}{
		{"a page written by hand", map[string]string{"index.html": "hello", "about.html": "a", "style.css": "x"}, ".:index.html,about.html", "", ""},
		{"a project", vite, "", site.StaticProject, "index.html"},
		{"a project with its build", with(vite, "dist/index.html", app, "dist/assets/index-a1.js", "x"), "dist:index.html+", "", ""},
		{"only the build", map[string]string{"index.html": app, "assets/index-a1.js": "x"}, ".:index.html+", "", ""},
		{"a build with its own page for missing addresses", map[string]string{"index.html": app, "404.html": "x", "assets/index-a1.js": "x"}, ".:index.html,404.html", "", ""},
		{"several", map[string]string{"index.html": "x", "docs/index.html": "y", "out/index.html": "z", "other/index.html": "o"}, ".:index.html out:index.html docs:index.html", "", ""},
		{"no page", map[string]string{"readme.md": "x", "content/post.md": "x"}, "", site.StaticProject, ""},
		{"an empty page", map[string]string{"index.html": ""}, "", site.StaticProject, ""},
		{"a template of React", map[string]string{"public/index.html": `<link href="%PUBLIC_URL%/favicon.ico">`, "package.json": "{}"}, "", site.StaticProject, "public/index.html"},
		{"a template of Vue", map[string]string{"public/index.html": `<link href="<%= BASE_URL %>favicon.ico">`}, "", site.StaticProject, "public/index.html"},
		{"JavaScript that needs a build", map[string]string{"index.html": `<script src="./src/main.js"></script>`, "src/main.js": "x", "package.json": `{"scripts":{"build":"x"}}`}, "", site.StaticProject, "index.html"},
		{"the same folder without a build", map[string]string{"index.html": `<script src="./src/main.js"></script>`, "src/main.js": "x"}, ".:index.html+", "", ""},
		{"source only in a comment", map[string]string{"index.html": `<!-- <script src="/src/main.ts"></script> -->hello`}, ".:index.html", "", ""},
		{"a program beside the page", map[string]string{"index.html": "x", "api/mail.php": "x"}, "", site.StaticProgram, "api/mail.php"},
		{"a program in the build", with(vite, "dist/index.html", app, "dist/mail.php", "x"), "", site.StaticProgram, "dist/mail.php"},
		{"names that Caddy cannot take as the index", map[string]string{"index.html": "x", "my page.html": "x", "{a}.html": "x", "empty.html": ""}, ".:index.html", "", ""},
	} {
		dir, list := sentTree(t, c.files)
		got, err := Find(t.Context(), os.DirFS(dir), list)
		var bad *Refused
		if errors.As(err, &bad) != (c.refused != "") || c.refused != "" && (!errors.Is(err, c.refused) || bad.Path != c.entry) {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		var all []string
		for _, f := range got.Folders {
			text := f.Path + ":" + strings.Join(f.HTML, ",")
			if f.SPA {
				text += "+"
			}
			all = append(all, text)
			if m, err := Sent(list, f.Path); err != nil || m.Digest() != f.Digest {
				t.Error(c.name, "another digest", err)
			}
		}
		if err == nil && strings.Join(all, " ") != c.folders {
			t.Errorf("%s: %v", c.name, all)
		}
	}
}

func TestFindWarnings(t *testing.T) {
	key := "-----BEGIN PRIVATE KEY-----"
	dir, list := sentTree(t, map[string]string{
		"dist/index.html": `<base href="/app/"><script src="main.js?v=1"></script><script src='https://cdn.example/x.js'></script><script defer src=/gone.js></script>
 <script src="//cdn.example/y.js"></script><script src="data:text/javascript,1"></script><!-- <script src="old.js"></script> -->
 <a href="http://localhost:5173/x">x</a><img src="https://127.0.0.1/a.png"><p>https://localhost.example</p>`,
		"dist/app/other.js": "const first = '" + key + "'", "dist/a.js.map": "{}", "dist/css/b.css.map": "{}", "dist/site.map": "x",
		"dist/keys.js": `const k = "` + key + `\nMIIEvQIBADANBgkqhkiG9w0BAQEFAASCBKcwggSjAgEAAoIBAQ"`, "dist/pay.js": "x='sk_live_0123456789abcdefgh'",
		"dist/secrets.json": "{}", "dist/tokens.css": "x", "dist/.htaccess": "x", "dist/web.config": "x", "src/secrets.json": "{}",
	})
	got, err := Find(t.Context(), os.DirFS(dir), list)
	if err != nil {
		t.Fatal(err)
	}
	got.Folders = nil
	want := Found{LeftOut: []string{"dist/.htaccess", "dist/web.config"}, SourceMaps: []string{"dist/a.js.map", "dist/css/b.css.map"},
		MissingScripts: []string{"dist/app/main.js", "dist/gone.js"}, Secrets: []string{"dist/keys.js", "dist/pay.js", "dist/secrets.json"},
		Localhost: []string{"http://localhost:5173", "https://127.0.0.1"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%+v", got)
	}
}
