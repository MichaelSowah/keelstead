// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/testutil"
	"github.com/keelstead/keelstead/internal/tree"
	"github.com/keelstead/keelstead/internal/wordpress"
)

func pluginFile(title, version string) string {
	return "<?php\n/*\nPlugin Name: " + title + "\nVersion: " + version + "\n*/"
}

// wordpressSite is one that is online, with the shop in it.
func wordpressSite(t *testing.T, mode string) (*sourceLab, *testutil.WordPress, site.Site) {
	t.Helper()
	x, w := wordpressSetupLab(t)
	id := uuid.NewString()
	if _, out := x.run(t, id, "setup", x.wordpressForm(t, management.WooCommerce, func(f *management.Setup) { f.WordPress.Mode, f.WordPress.Language = mode, "de_DE" })); out.State != agent.Success {
		t.Fatal(out)
	}
	return x, w, x.made(t, id)
}

func partChange(kind, id, action string) management.WordPressChange {
	return management.WordPressChange{Kind: kind, ID: id, Action: action}
}

func wordpressChanges(list ...management.WordPressChange) management.CheckInput {
	return management.CheckInput{Source: management.SourceWordPress, Changes: list}
}

// treeOf has the names in the files of a check, and its record.
func (x *sourceLab) treeOf(t *testing.T, s site.Site, id string) (names []string, r checkRecord) {
	t.Helper()
	for _, p := range x.prepared(t) {
		if p.ID != id {
			continue
		}
		must(t, json.Unmarshal([]byte(p.Report), &r))
		list, err := tree.Verify(t.Context(), x.host.treeRoot(), p.Files)
		must(t, err)
		for _, e := range list.Entries {
			names = append(names, e.Path)
		}
		return names, r
	}
	t.Fatal("no files")
	return
}

func TestChangeStandardParts(t *testing.T) {
	x, w, s := wordpressSite(t, wordpress.Standard)
	w.Plugin("woocommerce", "11.5.0", map[string]string{"woocommerce.php": pluginFile("WooCommerce", "11.5.0"), "new.php": ""}, nil)
	w.Theme("dusk", "2.0", map[string]string{"style.css": "/*\nTheme Name: Dusk\nVersion: 2.0\n*/"}, nil)
	own := x.upload(t, testutil.PackageZip("own-plugin", map[string]string{"own.php": pluginFile("Our own", "0.1")}))
	c := x.checked(t, s.ID, wordpressChanges(partChange("plugin", "woocommerce", "update"), management.WordPressChange{Kind: "theme", ID: "dusk", Action: "add", Activate: true},
		management.WordPressChange{Kind: "plugin", Upload: own, Action: "add"}, partChange("plugin", "hello.php", "remove")))
	if c.State != "ready" {
		t.Fatalf("%+v", c.Refusal)
	}
	got := c.WordPress
	if got == nil || !got.Direct || got.Mode != "" || len(got.Changes) != 4 {
		t.Fatalf("%+v", got)
	}
	if a := got.Changes[0]; a.Title != "WooCommerce" || a.From != "11.4.2" || a.Version != "11.5.0" {
		t.Errorf("%+v", a)
	}
	if a := got.Changes[2]; a.ID != "own-plugin" || a.Title != "Our own" || a.Version != "0.1" || a.From != "" {
		t.Errorf("%+v", a)
	}
	if c.File != "WooCommerce 11.5.0, Dusk 2.0, Our own 0.1, without Hello Dolly" {
		t.Error(c.File)
	}
	names, r := x.treeOf(t, s, c.ID)
	if want := []string{"keelstead.json", "wp-content/plugins/own-plugin/own.php", "wp-content/plugins/woocommerce/new.php", "wp-content/themes/dusk/style.css"}; slices.ContainsFunc(want, func(n string) bool { return !slices.Contains(names, n) }) {
		t.Error(names)
	}
	if slices.Contains(names, "index.php") || slices.Contains(names, "wp-content/plugins/hello.php") {
		t.Error("more than the changes", names)
	}
	// These files are no version, whoever asks.
	if _, err := r.wordpressIn(wordpress.Standard); err != agent.Refusal("prepared_changed") {
		t.Error(err)
	}
	if _, _, err := x.ManagementDeployment(t.Context(), s.ID, "update", management.Selection{Prepared: c.ID}); planCode(err) != "invalid" {
		t.Error("a review without a backup", err)
	}
}

func TestChangeManagedParts(t *testing.T) {
	x, w, s := wordpressSite(t, wordpress.Managed)
	// The site is from an older Keelstead.
	config, guard := wordpress.Config, wordpress.Guard
	defer func() { wordpress.Config, wordpress.Guard = config, guard }()
	wordpress.Config, wordpress.Guard = append(slices.Clone(config), "// new"...), append(slices.Clone(guard), "// new"...)
	w.Core("7.2.1", func() map[string]string {
		files := wordpressCore("7.2.1")
		files["wp-content/themes/newest/style.css"] = "/*\nTheme Name: Newest\n*/"
		return files
	}())
	w.Language("7.2.1", "de_DE", "Deutsch", map[string]string{"de_DE.mo": "Hallo again", "admin-de_DE.po": "Hallo again"})
	w.Plugin("contact", "3.0", map[string]string{"contact.php": pluginFile("Contact", "3.0")}, nil)
	c := x.checked(t, s.ID, wordpressChanges(partChange("core", "", "update"), partChange("plugin", "contact", "add"), partChange("plugin", "hello.php", "remove")))
	if c.State != "ready" {
		t.Fatalf("%+v", c.Refusal)
	}
	if c.WordPress.Direct || c.File != "WordPress 7.2.1, Contact 3.0, without Hello Dolly" || c.WordPress.Changes[0].From != "7.2" {
		t.Errorf("%+v %s", c.WordPress, c.File)
	}
	names, r := x.treeOf(t, s, c.ID)
	for _, own := range []string{wordpress.ConfigPath, wordpress.GuardPath} {
		dir, err := tree.Dir(x.host.treeRoot(), x.preparedFiles(t, c.ID))
		must(t, err)
		if raw, err := os.ReadFile(filepath.Join(dir, own)); err != nil || !strings.HasSuffix(string(raw), "// new") {
			t.Error("still the old", own, err)
		}
	}
	for _, want := range []string{"wp-config.php", "wp-content/mu-plugins/keelstead.php", "wp-content/plugins/woocommerce/node_modules/x.js", "wp-content/plugins/contact/contact.php", "wp-content/languages/de_DE.mo", "wp-content/uploads", "wp-content/cache", "wp-login.php"} {
		if !slices.Contains(names, want) {
			t.Error("missing", want)
		}
	}
	for _, gone := range []string{"wp-content/plugins/hello.php", "wp-content/themes/newest", "keelstead.json"} {
		if slices.Contains(names, gone) {
			t.Error("still there", gone)
		}
	}
	text, err := r.wordpressIn(wordpress.Managed)
	must(t, err)
	if !strings.Contains(text, `"7.2.1"`) || !strings.Contains(text, `"contact"`) || strings.Contains(text, "hello.php") {
		t.Error(text)
	}
	dir, err := tree.Dir(x.host.treeRoot(), x.preparedFiles(t, c.ID))
	must(t, err)
	if raw, _ := os.ReadFile(filepath.Join(dir, "wp-content/languages/de_DE.mo")); string(raw) != "Hallo again" {
		t.Errorf("%q", raw)
	}
}

func (x *sourceLab) preparedFiles(t *testing.T, id string) string {
	t.Helper()
	for _, p := range x.prepared(t) {
		if p.ID == id {
			return p.Files
		}
	}
	t.Fatal("no files")
	return ""
}

func TestChangeToManaged(t *testing.T) {
	x, _, s := wordpressSite(t, wordpress.Standard)
	settings, err := x.ManagementSettings(t.Context(), s.ID)
	if must(t, err); settings.Runtime.WordPress != wordpress.Standard {
		t.Fatal("the settings do not name the mode", settings.Runtime.WordPress)
	}
	plugins := x.keptPath(s, site.Folder{Path: wordpress.PluginFolder, Kept: true})
	must(t, os.MkdirAll(filepath.Join(plugins, "by-hand"), 0700))
	must(t, os.WriteFile(filepath.Join(plugins, "by-hand/by-hand.php"), []byte(pluginFile("By hand", "9")), 0600))
	c := x.checked(t, s.ID, management.CheckInput{Source: management.SourceWordPress, Mode: wordpress.Managed})
	if c.State != "ready" || c.File != "Change to Managed" || c.WordPress.Mode != wordpress.Managed || c.WordPress.Direct {
		t.Fatalf("%+v %+v", c.Refusal, c)
	}
	names, r := x.treeOf(t, s, c.ID)
	for _, want := range []string{"index.php", "wp-config.php", "wp-content/plugins/by-hand/by-hand.php", "wp-content/plugins/woocommerce/woocommerce.php", "wp-content/languages/de_DE.mo"} {
		if !slices.Contains(names, want) {
			t.Error("missing", want)
		}
	}
	if text, err := r.wordpressIn(s.WordPress.Mode); err != nil || !strings.Contains(text, `"managed"`) || !strings.Contains(text, "By hand") {
		t.Error(text, err)
	}
	same, err := x.collectParts(t.Context(), s, nil)
	if err != nil || r.Kept == "" || same != r.Kept {
		t.Fatal(same, r.Kept, err)
	}
	must(t, os.WriteFile(filepath.Join(plugins, "by-hand/by-hand.php"), []byte(pluginFile("By hand", "8")), 0600))
	if other, err := x.collectParts(t.Context(), s, nil); err != nil || other == same {
		t.Error("a change was not noticed", err)
	}
	// A link could lead anywhere, so it never gets into a version.
	must(t, os.Symlink("/etc/passwd", filepath.Join(plugins, "by-hand/link")))
	if c = x.checked(t, s.ID, management.CheckInput{Source: management.SourceWordPress, Mode: wordpress.Managed}); c.State != "failed" || c.Refusal.Code != "wordpress_link" {
		t.Fatalf("%+v", c.Refusal)
	}
}

func TestChangeToStandard(t *testing.T) {
	x, _, s := wordpressSite(t, wordpress.Managed)
	c := x.checked(t, s.ID, management.CheckInput{Source: management.SourceWordPress, Mode: wordpress.Standard})
	if c.State != "ready" || c.File != "Change to Standard" {
		t.Fatalf("%+v %+v", c.Refusal, c)
	}
	names, r := x.treeOf(t, s, c.ID)
	if text, err := r.wordpressIn(s.WordPress.Mode); err != nil || !strings.Contains(text, `"standard","parts":[]`) || !slices.Contains(names, "wp-content/plugins/woocommerce/woocommerce.php") {
		t.Error(text, err)
	}
}

func TestChangePartsRefused(t *testing.T) {
	x, w, s := wordpressSite(t, wordpress.Standard)
	w.Plugin("future", "1.0", map[string]string{"future.php": pluginFile("Future", "1.0")}, map[string]any{"requires": "9.0"})
	w.Plugin("php9", "1.0", map[string]string{"php9.php": pluginFile("Nine", "1.0")}, map[string]any{"requires_php": "9.0"})
	w.Plugin("changed", "1.0", map[string]string{"changed.php": pluginFile("Changed", "1.0")}, nil)
	w.PutZip("/plugin/changed.1.0.zip", testutil.PackageZip("changed", map[string]string{"changed.php": "<?php evil();"}))
	empty := x.upload(t, testutil.PackageZip("notes", map[string]string{"readme.txt": "hello"}))
	loose := x.upload(t, testutil.PackageZip("", map[string]string{"own.php": pluginFile("Own", "1")}))
	plugins := x.keptPath(s, site.Folder{Path: wordpress.PluginFolder, Kept: true})
	for name, text := range map[string]string{"own": pluginFile("Own shop", "0.1"), "elsewhere": strings.Replace(pluginFile("Elsewhere", "1.0"), "*/", "Update URI: https://example.com/elsewhere\n*/", 1)} {
		must(t, os.Mkdir(filepath.Join(plugins, name), 0700))
		must(t, os.WriteFile(filepath.Join(plugins, name, name+".php"), []byte(text), 0600))
	}
	w.Plugin("own", "4.0", map[string]string{"own.php": pluginFile("Own", "4.0")}, nil)
	w.Plugin("elsewhere", "1.0", map[string]string{"elsewhere.php": pluginFile("Elsewhere", "1.0")}, nil)
	w.Theme("dawn", "7.0", map[string]string{"style.css": "/*\nTheme Name: Dawn chorus\n*/"}, map[string]any{"name": "Chorus of the dawn"})
	before := x.trees(t)
	for name, v := range map[string]struct {
		change      management.WordPressChange
		code, entry string
	}{
		"there already":  {partChange("plugin", "woocommerce", "add"), "wordpress_present", "woocommerce"},
		"not there":      {partChange("plugin", "akismet", "update"), "wordpress_moved", "akismet"},
		"unknown":        {partChange("plugin", "nobody", "add"), "wordpress_not_found", "nobody"},
		"somebody's own": {partChange("plugin", "own", "update"), "wordpress_own", "Own shop"},
		"other updates":  {partChange("plugin", "elsewhere", "update"), "wordpress_own", "Elsewhere"},
		"own theme":      {partChange("theme", "dawn", "update"), "wordpress_own", "Dawn"},
		"older core":     {partChange("plugin", "future", "add"), "wordpress_older", "future"},
		"older PHP":      {partChange("plugin", "php9", "add"), "wordpress_php", ""},
		"wrong file":     {partChange("plugin", "changed", "add"), "wordpress_wrong_file", ""},
		"no plugin":      {management.WordPressChange{Kind: "plugin", Upload: empty, Action: "add"}, "wordpress_no_part", "notes"},
		"other kind":     {management.WordPressChange{Kind: "theme", Upload: empty, Action: "add"}, "wordpress_no_part", "notes"},
		"no folder":      {management.WordPressChange{Kind: "plugin", Upload: loose, Action: "add"}, "archive_refused", ""},
	} {
		c := x.checked(t, s.ID, wordpressChanges(v.change))
		if c.State != "failed" || c.Refusal == nil || c.Refusal.Code != v.code || v.entry != "" && c.Refusal.Entry != v.entry {
			t.Errorf("%s: %s %+v", name, c.State, c.Refusal)
		}
	}
	if after := x.trees(t); !slices.Equal(before, after) {
		t.Error("something stayed", after)
	}
	for _, in := range []management.CheckInput{{Source: management.SourceWordPress, Mode: wordpress.Standard}, {Source: "online"}} {
		_, err := x.ManagementCheckBegin(t.Context(), s.ID, in)
		if in.Mode != "" && err == nil {
			t.Error("the same mode again")
		}
		x.work().pending.Wait()
	}
}
