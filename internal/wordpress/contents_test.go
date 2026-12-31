// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package wordpress

import (
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

func TestLook(t *testing.T) {
	files := fstest.MapFS{}
	for name, text := range map[string]string{
		"wp-includes/version.php":                "<?php\n/**\n * The version, such as $wp_version = 'x'\n */\n$wp_version = '7.2';\n",
		"wp-content/plugins/index.php":           "<?php\n// Silence is golden.\n",
		"wp-content/plugins/hello.php":           "<?php\n/*\nPlugin Name: Hello Dolly\nVersion: 1.7.2\n*/",
		"wp-content/plugins/shop/readme.txt":     "Plugin Name: Not me",
		"wp-content/plugins/shop/a.php":          "<?php // nothing",
		"wp-content/plugins/shop/shop.php":       "<?php /**\r\n * Plugin Name: <b>Shop</b> \r\n * Version:  2.0-beta \r\n */",
		"wp-content/plugins/shop/inc/deeper.php": "<?php /* Plugin Name: Deeper */",
		"wp-content/plugins/broken/broken.php":   strings.Repeat("x", 9000) + "\nPlugin Name: Too late",
		"wp-content/themes/dawn/style.css":       "/*\nTheme Name: Dawn\nVersion: 4\n*/",
		"wp-content/themes/empty/index.php":      "",
		"wp-content/mu-plugins/keelstead.php":    "<?php /* Plugin Name: Keelstead */",
		"wp-content/plugins/.hidden/hidden.php":  "<?php /* Plugin Name: Hidden */",
	} {
		files[name] = &fstest.MapFile{Data: []byte(text)}
	}
	c, ok, err := Look(files)
	want := []Part{{Plugin, "hello.php", "Hello Dolly", "1.7.2"}, {Plugin, "shop", "Shop", "2.0-beta"}, {Theme, "dawn", "Dawn", "4"}}
	if err != nil || !ok || c.Version != "7.2" || !slices.Equal(c.Parts, want) {
		t.Fatalf("%+v %v %v", c, ok, err)
	}
	text := c.In(Managed).Encode()
	if again, err := ReadContents(text); err != nil || again.Encode() != text || len(again.Parts) != 3 {
		t.Fatal(again, err)
	}
	if got := c.In(Standard).Encode(); got != `{"version":"7.2","mode":"standard","parts":[]}` {
		t.Fatal(got)
	}
	for name, bad := range map[string]string{
		"empty":            "",
		"no mode":          c.Encode(),
		"standard parts":   strings.Replace(text, `"managed"`, `"standard"`, 1),
		"twice":            Contents{Version: "7.2", Mode: Managed, Parts: []Part{want[0], want[0]}}.Encode(),
		"path as ID":       Contents{Version: "7.2", Mode: Managed, Parts: []Part{{Plugin, "../x", "X", "1"}}}.Encode(),
		"another kind":     Contents{Version: "7.2", Mode: Managed, Parts: []Part{{Core, "x", "X", "1"}}}.Encode(),
		"odd version":      Contents{Version: "7.2\n", Mode: Managed}.Encode(),
		"another spelling": " " + text,
	} {
		if _, err := ReadContents(bad); err == nil {
			t.Error("accepted", name)
		}
	}
	delete(files, "wp-includes/version.php")
	if _, ok, err := Look(files); ok || err != nil {
		t.Error("found WordPress without its version", err)
	}
}

func TestValidID(t *testing.T) {
	for id, want := range map[string]bool{"woocommerce": true, "hello.php": true, "a-b": true, "": false, ".git": false, "-all": false, "--exec=x": false, "a/b": false, "a\nb": false} {
		if ValidID(id) != want {
			t.Error(id)
		}
	}
}
