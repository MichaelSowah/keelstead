// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"errors"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/testutil"
	"github.com/keelstead/keelstead/internal/tree"
	"github.com/keelstead/keelstead/internal/wordpress"
)

// wordpressCore are a few files with the names of the real ones.
func wordpressCore(version string) map[string]string {
	return map[string]string{
		"index.php": "<?php // start", "wp-login.php": "<?php // login", "wp-includes/version.php": "<?php\n$wp_version = '" + version + "';\n",
		"wp-content/index.php": "<?php // Silence is golden.", "wp-content/plugins/hello.php": "<?php\n/*\nPlugin Name: Hello Dolly\nVersion: 1.7.2\n*/",
		"wp-content/themes/dawn/style.css": "/*\nTheme Name: Dawn\nVersion: 1.0\n*/", "wp-config-sample.php": "<?php // sample",
	}
}

func wordpressOrg() *testutil.WordPress {
	w := testutil.NewWordPress()
	w.Core("7.2", wordpressCore("7.2"))
	w.Core("7.1.5", wordpressCore("7.1.5"))
	w.Language("7.2", "de_DE", "Deutsch", map[string]string{"de_DE.mo": "Hallo", "admin-de_DE.po": "Hallo"})
	w.Plugin("woocommerce", "11.4.2", map[string]string{"woocommerce.php": "<?php\n/**\n * Plugin Name: WooCommerce\n * Version: 11.4.2\n */", "node_modules/x.js": "x"}, nil)
	return w
}

func wordpressLab(t *testing.T) (*sourceLab, *testutil.WordPress) {
	t.Helper()
	x, w := sourceLabAt(t, inventory.AppsSchemaVersion), wordpressOrg()
	x.tools.wordpress = w
	return x, w
}

func newWordPress(preset, language string) management.CheckInput {
	return management.CheckInput{Source: management.SourceWordPress, Preset: preset, Language: language}
}

func TestNewWordPressFiles(t *testing.T) {
	x, w := wordpressLab(t)
	c := x.checked(t, "", newWordPress(management.WooCommerce, "de_DE"))
	if c.State != "ready" || c.File != "WordPress 7.2" || c.PHP != "8.5" || c.Refusal != nil || len(c.Notices) != 0 {
		t.Fatalf("%+v %+v", c, c.Refusal)
	}
	d := c.Detected
	if d.Preset != management.WooCommerce || d.Root != "." || d.Health != "/wp-login.php" || len(d.Writable) != 7 {
		t.Fatalf("%+v", d)
	}
	r, err := x.newSiteCheck(c.ID)
	must(t, err)
	list, err := tree.Read(x.host.treeRoot(), r.Files)
	must(t, err)
	var names []string
	for _, e := range list.Entries {
		names = append(names, e.Path)
	}
	for _, want := range []string{"wp-config.php", "wp-content/mu-plugins/keelstead.php", "wp-content/uploads", "wp-content/upgrade", "wp-content/languages/de_DE.mo",
		"wp-content/plugins/woocommerce/woocommerce.php", "wp-content/plugins/woocommerce/node_modules/x.js", "index.php"} {
		if !slices.Contains(names, want) {
			t.Error("missing", want)
		}
	}
	found, err := wordpress.ReadContents(r.WordPress)
	if err != nil || found.Version != "7.2" || len(found.Parts) != 3 || found.Parts[1] != (wordpress.Part{Kind: wordpress.Plugin, ID: "woocommerce", Title: "WooCommerce", Version: "11.4.2"}) {
		t.Fatal(found, err)
	}
	if left, _ := os.ReadDir(filepath.Join(x.host.incoming(), checkPrefix+c.ID)); len(left) != 1 {
		t.Error("packages stayed", left)
	}
	for _, f := range d.Writable {
		if !list.HasFolder(f.Path) {
			t.Error("missing folder", f.Path)
		}
	}
	// Without a language and the shop, nobody asks for them.
	before := len(w.Asked())
	if c = x.checked(t, "", newWordPress(management.WordPress, "")); c.State != "ready" {
		t.Fatalf("%+v", c.Refusal)
	}
	if asked := strings.Join(w.Asked()[before:], " "); strings.Contains(asked, "woocommerce") || strings.Contains(asked, "translation") {
		t.Error(asked)
	}
}

func TestNewWordPressRefusesWrongFiles(t *testing.T) {
	core := "/release/wordpress-7.2.zip"
	changed := func(change func(map[string]string)) []byte {
		files := wordpressCore("7.2")
		change(files)
		return testutil.PackageZip("wordpress", files)
	}
	for name, v := range map[string]struct {
		prepare     func(*testutil.WordPress)
		language    string
		code, entry string
	}{
		"changed file": {func(w *testutil.WordPress) {
			w.PutZip(core, changed(func(f map[string]string) { f["index.php"] = "<?php evil();" }))
		}, "", "wordpress_wrong_file", "index.php"},
		"added file": {func(w *testutil.WordPress) { w.PutZip(core, changed(func(f map[string]string) { f["evil.php"] = "" })) }, "", "wordpress_wrong_file", "evil.php"},
		"missing file": {func(w *testutil.WordPress) {
			w.PutZip(core, changed(func(f map[string]string) { delete(f, "index.php") }))
		}, "", "wordpress_wrong_file", ""},
		"other folder": {func(w *testutil.WordPress) { w.PutZip(core, testutil.PackageZip("other", wordpressCore("7.2"))) }, "", "archive_refused", ""},
		"no archive":   {func(w *testutil.WordPress) { w.PutZip(core, []byte("<html>busy</html>")) }, "", "archive_refused", ""},
		"plugin": {func(w *testutil.WordPress) {
			w.PutZip("/plugin/woocommerce.11.4.2.zip", testutil.PackageZip("woocommerce", map[string]string{"woocommerce.php": "x"}))
		}, "", "wordpress_wrong_file", "woocommerce.php"},
		"no language": {func(*testutil.WordPress) {}, "fr_FR", "wordpress_language", ""},
		"no answer": {func(w *testutil.WordPress) {
			w.Broken[core] = func(*http.Request) (*http.Response, error) { return nil, errors.New("refused") }
		}, "", "wordpress_unreachable", ""},
		"needs newer PHP": {func(w *testutil.WordPress) {
			w.Plugin("woocommerce", "12.0", map[string]string{"woocommerce.php": "x"}, map[string]any{"requires_php": "9.0"})
		}, "", "wordpress_php", ""},
	} {
		t.Run(name, func(t *testing.T) {
			x, w := wordpressLab(t)
			v.prepare(w)
			c := x.checked(t, "", newWordPress(management.WooCommerce, v.language))
			if c.State != "failed" || c.Refusal == nil || c.Refusal.Code != v.code || v.entry != "" && c.Refusal.Entry != v.entry {
				t.Fatalf("%s %+v", c.State, c.Refusal)
			}
			if trees := x.trees(t); len(trees) != 0 {
				t.Error("something stayed", trees)
			}
		})
	}
}

func TestWordPressCheckRequest(t *testing.T) {
	good := `{"source":"wordpress","preset":"wordpress"`
	for body, want := range map[string]bool{
		good + `}`: true,
		good + `,"language":"de_DE_formal","phpVersion":"8.4","type":"php"}`: true,
		good + `,"language":"../x"}`:                                         false,
		good + `,"type":"node"}`:                                             false,
		good + `,"repository":"a/b"}`:                                        false,
		good + `,"writableFolders":[]}`:                                      false,
		`{"source":"wordpress"}`:                                             false,
		`{"source":"wordpress","preset":"laravel"}`:                          false,
		`{"source":"git","repository":"a/b","preset":"wordpress"}`:           false,
	} {
		if _, _, ok := management.ParseCheck([]byte(body), false); ok != want {
			t.Error(body, ok)
		}
		if _, _, ok := management.ParseCheck([]byte(body), true); ok {
			t.Error("a site that exists", body)
		}
	}
}

func TestWordPressFolders(t *testing.T) {
	kept := func(mode string) map[string]bool {
		out := map[string]bool{}
		for _, f := range wordpressFolders(mode) {
			out[f.Path] = f.Kind == management.KeptFolder
			if !slices.Contains(wordpressEmpty, f.Path) {
				t.Error("no tree has", f.Path)
			}
		}
		return out
	}
	if got := kept(wordpress.Managed); !maps.Equal(got, map[string]bool{"wp-content/uploads": true, "wp-content/cache": false}) {
		t.Error(got)
	}
	if got := kept(wordpress.Standard); len(got) != 7 || !got["wp-content/plugins"] || !got["wp-content/languages"] || got["wp-content/upgrade"] {
		t.Error(got)
	}
}
