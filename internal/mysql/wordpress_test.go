// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package mysql

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/wordpress"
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
	l := wordpress.Login{Name: "keelstead_login_ab", Value: "1800000060{'"}
	want := "DELETE FROM `shop_options` WHERE option_name LIKE 'keelstead\\_login\\_%' AND LEFT(option_value,10)<'1800000000';\nINSERT INTO `shop_options` (option_name,option_value,autoload) VALUES (CONVERT(X'6b65656c73746561645f6c6f67696e5f6162' USING utf8mb4),CONVERT(X'313830303030303036307b27' USING utf8mb4),'no');\n"
	if q = loginQuery("shop_", l, time.Unix(1_800_000_000, 0)); !strings.HasSuffix(q, want) {
		t.Fatal(q)
	}
	if err := SaveLogin(t.Context(), site.Database{Name: "shop", Engine: site.MySQL}, "x", "a`b", l, time.Now()); err == nil {
		t.Fatal("a strange prefix")
	}
	f, err := readFacts("blogname\t4F75722073686F700A\ntemplate\t6461776E\nstylesheet\t6368696C64\nactive_plugins\t\nuser_email\t61406578616D706C652E74657374")
	if err != nil || f.Title != "Our shop" || f.Stylesheet != "child" || f.Email != "a@example.test" {
		t.Fatalf("%+v %v", f, err)
	}
	f, err = readFacts("stylesheet\t6368696C64\nadministrator\t616D61\nadministrator\t6B6F666940612E74657374\nadministrator\t610A62\n")
	if err != nil || !slices.Equal(f.Administrators, []string{"ama", "kofi@a.test"}) {
		t.Fatalf("%+v %v", f, err)
	}
	for _, out := range []string{"", "blogname\t41", "x", "stylesheet\tzz"} {
		if _, err := readFacts(out); err == nil {
			t.Errorf("%q", out)
		}
	}
}
