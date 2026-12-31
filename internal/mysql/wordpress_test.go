// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package mysql

import (
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/site"
)

func TestWordPressQuery(t *testing.T) {
	q := factsQuery("shop_", `x' OR 1=1 -- `, true)
	if strings.Contains(q, "OR 1") || !strings.Contains(q, "CONVERT(X'7827204f5220313d31202d2d20' USING utf8mb4) COLLATE utf8mb4_unicode_520_ci") || !strings.Contains(q, "FROM `shop_sitemeta`") || !strings.Contains(q, "max_execution_time=") {
		t.Fatal(q)
	}
	if q = factsQuery("wp_", "", false); strings.Contains(q, "users") || strings.Contains(q, "sitemeta") {
		t.Fatal(q)
	}
	if _, err := WordPress(t.Context(), site.Database{Name: "shop", Engine: site.MySQL}, "x", "a`b", "ama", false); err == nil {
		t.Fatal("a strange prefix")
	}
	f, err := readFacts("blogname\t4F75722073686F700A\ntemplate\t6461776E\nstylesheet\t6368696C64\nactive_plugins\t\nuser_email\t61406578616D706C652E74657374")
	if err != nil || f.Title != "Our shop" || f.Stylesheet != "child" || f.Email != "a@example.test" {
		t.Fatalf("%+v %v", f, err)
	}
	for _, out := range []string{"", "blogname\t41", "x", "stylesheet\tzz"} {
		if _, err := readFacts(out); err == nil {
			t.Errorf("%q", out)
		}
	}
}
