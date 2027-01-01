// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package site

import (
	"slices"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/wordpress"
)

func wordpressTree(mode string) Tree {
	return Tree{Files: "x", WordPress: wordpress.Contents{Version: "7.2"}.In(mode).Encode()}
}

func TestWordPressAddition(t *testing.T) {
	s := Site{Spec: Spec{Type: "php"}, WordPress: WordPress{Mode: wordpress.Standard, Network: true, Administrator: "ama"}}
	c := Candidate{Tree: wordpressTree(wordpress.Standard)}
	php := WordPressPHP()
	c.Tree.PHP = php.Encode()
	a, err := s.WordPressAddition(c, []byte("program"))
	if err != nil {
		t.Fatal(err)
	}
	if err = a.Validate(); err != nil {
		t.Fatal(err)
	}
	texts := map[string]string{}
	for _, f := range a.All() {
		texts[f.Folder+"/"+f.Name] = string(f.Text)
		if f.Program != (f.Name == "wp" || f.Name == WordPressTasks) {
			t.Error(f.Name, f.Program)
		}
	}
	if texts["/keelstead/wp-cli/wp-cli.phar"] != "program" || texts["/keelstead/cli/memory.ini"] != "memory_limit = 256M\n" || !strings.Contains(texts["/keelstead/bin/wp"], `exec php /keelstead/wp-cli/wp-cli.phar "$@"`) ||
		texts["/keelstead/server/wordpress"] != wordpress.Rules(true) || !slices.Contains(a.Values, "KEELSTEAD_WORDPRESS_NETWORK=1") {
		t.Fatal(texts, a.Values)
	}
	// Somebody who gives the application more gives WP-CLI as much.
	php.ScriptMemory = 384
	c.Tree.PHP = php.Encode()
	if a, err = s.WordPressAddition(c, nil); err != nil || !slices.ContainsFunc(a.All(), func(f AddedFile) bool { return string(f.Text) == "memory_limit = 384M\n" }) {
		t.Fatal(err)
	}
	// A project decides about its own server and modes.
	s.WordPress, c.Tree = WordPress{Mode: wordpress.Project}, wordpressTree(wordpress.Project)
	a, err = s.WordPressAddition(c, []byte("program"))
	if err != nil || slices.ContainsFunc(a.Values, func(v string) bool {
		return strings.HasPrefix(v, "KEELSTEAD_WORDPRESS") || strings.HasPrefix(v, "CADDY_")
	}) || len(a.Files) != 4 {
		t.Fatal(a.Values, len(a.Files), err)
	}
	c.Tree.WordPress = "{}"
	if _, err = s.WordPressAddition(c, nil); err == nil {
		t.Fatal("accepted a broken record")
	}
}

func TestCheckWordPress(t *testing.T) {
	standard := Site{Spec: Spec{Type: "php"}, WordPress: WordPress{Mode: wordpress.Standard, Administrator: "ama"}}
	project := Site{Spec: Spec{Type: "php"}, WordPress: WordPress{Mode: wordpress.Project}}
	plain := Site{Spec: Spec{Type: "php"}}
	static := Site{Spec: Spec{Type: "static"}, WordPress: WordPress{Mode: wordpress.Standard}}
	for _, v := range []struct {
		s  Site
		t  Tree
		ok bool
	}{
		{standard, wordpressTree(wordpress.Standard), true}, {standard, wordpressTree(wordpress.Managed), true}, {standard, wordpressTree(wordpress.Project), false},
		{standard, Tree{Files: "x"}, false}, {standard, Tree{}, true}, {project, wordpressTree(wordpress.Project), true}, {project, wordpressTree(wordpress.Standard), false},
		{plain, wordpressTree(wordpress.Standard), false}, {plain, Tree{Files: "x"}, true}, {static, wordpressTree(wordpress.Standard), false},
	} {
		if err := v.s.CheckWordPress(v.t); (err == nil) != v.ok {
			t.Error(v.s.Type, v.s.WordPress.Mode, v.t.WordPress, err)
		}
	}
}

func TestWordPressRecord(t *testing.T) {
	for w, ok := range map[WordPress]bool{
		{}: true, {Mode: wordpress.Project}: true, {Mode: wordpress.Standard, Network: true, Updates: true, Administrator: "Ama K."}: true, {Mode: wordpress.Managed}: true,
		{Administrator: "ama"}: false, {Mode: wordpress.Project, Updates: true}: false, {Mode: "other"}: false, {Mode: wordpress.Standard, Administrator: "--ama"}: false,
		{Mode: wordpress.Standard, Administrator: "42"}: false, {Mode: wordpress.Standard, Administrator: "a\nb"}: false,
	} {
		if err := w.Validate(); (err == nil) != ok {
			t.Errorf("%+v %v", w, err)
		}
	}
}
