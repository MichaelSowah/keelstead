// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package wordpress

import (
	"regexp"
	"slices"
	"strings"
	"testing"
)

func rule(t *testing.T, name string) *regexp.Regexp {
	t.Helper()
	for line := range strings.Lines(Rules(true)) {
		f := strings.Fields(line)
		if at := slices.Index(f, "path_regexp"); at >= 0 && (f[0] == "@"+name || f[at+1] == name) {
			return regexp.MustCompile(f[len(f)-1])
		}
	}
	t.Fatal("no rule", name)
	return nil
}

func TestClosedFolders(t *testing.T) {
	r := rule(t, "ksclosed")
	for path, closed := range map[string]bool{
		"/wp-content/uploads/woocommerce_uploads/2026/12/book.pdf": true,
		"/wp-content/uploads/woocommerce_uploads":                  true,
		"/WP-Content/Uploads/WooCommerce_Uploads/book.pdf":         true,
		"/wp-content/uploads/sites/2/woocommerce_uploads/a.zip":    true,
		"/shop/wp-content/uploads/edd/2026/a.zip":                  true,
		"/wp-content/uploads/wc-logs/a.log":                        true,
		"/wp-content/uploads/2026/12/photo.jpg":                    false,
		"/wp-content/uploads/2026/edd.jpg":                         false,
		"/edd/":                                                    false,
		"/product/woocommerce_uploads/":                            false,
	} {
		if r.MatchString(path) != closed {
			t.Error(path)
		}
	}
}

func TestNetworkRules(t *testing.T) {
	r := rule(t, "ksnetwork")
	for path, want := range map[string]string{
		"/shop/wp-admin/":                "wp-admin/",
		"/shop/wp-admin/post.php":        "wp-admin/post.php",
		"/shop/wp-includes/js/a.js":      "wp-includes/js/a.js",
		"/shop/wp-login.php":             "wp-login.php",
		"/shop/wp-content/uploads/a.png": "wp-content/uploads/a.png",
		"/wp-admin/post.php":             "",
		"/wp-login.php":                  "",
		"/shop/about/":                   "",
		"/a/b/wp-login.php":              "",
	} {
		got := ""
		own := slices.ContainsFunc([]string{"/wp-admin/", "/wp-includes/", "/wp-content/"}, func(s string) bool { return strings.HasPrefix(path, s) })
		if m := r.FindStringSubmatch(path); m != nil && !own {
			got = m[1]
		}
		if got != want {
			t.Error(path, got)
		}
	}
	if !strings.Contains(Rules(true), "not path /wp-admin/* /wp-includes/* /wp-content/*\n") {
		t.Error("the folders of WordPress itself")
	}
	if strings.Contains(Rules(false), "ksnetwork") || !strings.HasPrefix(Rules(true), Rules(false)) {
		t.Error("the rules of a single site")
	}
}

func TestProgram(t *testing.T) {
	if Program.Version == "" || !regexp.MustCompile("^[0-9a-f]{64}$").MatchString(Program.SHA256) || !strings.HasSuffix(Program.Address, "/wp-cli-"+Program.Version+".phar") {
		t.Fatal(Program)
	}
}

// Neither file may ever hold a value of a site.
func TestFilesReadVariables(t *testing.T) {
	for _, name := range []string{"DB_PASSWORD", KeyVariable, ModeVariable, NetworkVariable} {
		if !strings.Contains(string(Config), "$keelstead('"+name+"')") {
			t.Error("not read:", name)
		}
	}
	if !strings.Contains(string(Guard), "'update_core'") {
		t.Error("the guard")
	}
}
