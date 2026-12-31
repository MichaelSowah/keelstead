// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package wordpress

import (
	"slices"
	"testing"
)

func TestReadFacts(t *testing.T) {
	f := ReadFacts(map[string]string{FactTitle: "Ama&#039;s \"shop\"\x00\n", FactEmail: "ama@example.test", FactTheme: "child", FactParent: "dawn",
		FactPlugins: `a:3:{i:0;s:9:"hello.php";i:1;s:18:"é";s:1:"/mail.php";i:2;s:14:"shop/start.php";}`,
		FactNetwork: `a:1:{s:9:"net/n.php";i:1767200000;}`})
	if f.Title != `Ama's "shop"` || f.Email != "ama@example.test" || !slices.Equal(f.Plugins, []string{"hello.php", `é";s:1:"/mail.php`, "shop/start.php", "net/n.php"}) {
		t.Fatalf("%q", f)
	}
	f = ReadFacts(map[string]string{FactTheme: "child", FactParent: "dawn", FactPlugins: `a:2:{i:0;s:9:"hello.php";i:1;s:14:"shop/start.php";}`, FactNetwork: `a:1:{s:9:"net/n.php";i:1767200000;}`})
	for p, on := range map[Part]bool{{Kind: Plugin, ID: "hello.php"}: true, {Kind: Plugin, ID: "shop"}: true, {Kind: Plugin, ID: "sho"}: false, {Kind: Plugin, ID: "net"}: true,
		{Kind: Plugin, ID: "child"}: false, {Kind: Theme, ID: "child"}: true, {Kind: Theme, ID: "dawn"}: true, {Kind: Theme, ID: "shop"}: false} {
		if f.Active(p) != on {
			t.Error(p, !on)
		}
	}
	for _, text := range []string{"", "x", "s:", `s:-1:"";`, `s:99:"a";`, `s:9223372036854775807:"a";`, `s:1:"a"`, "a:1:{", `O:3:"Foo":0:{}`, `a:1:{i:0;O:3:"Foo":0:{}}`} {
		if got := phpStrings(text); len(got) != 0 {
			t.Errorf("%q: %q", text, got)
		}
	}
	for value, want := range map[string]string{"": "wp_", "shop_": "shop_", "a`; DROP": "aDROP", "-": "wp_"} {
		if got := TablePrefix(value); got != want {
			t.Errorf("%q: %q", value, got)
		}
	}
}

func TestSearchWords(t *testing.T) {
	for words, ok := range map[string]bool{"contact form": true, "": false, " a": false, "a\nb": false, "\xff": false, "https://wordpress.org/plugins/x/": true} {
		if ValidSearch(words) != ok {
			t.Errorf("%q", words)
		}
	}
	for _, address := range []string{"http://wordpress.org/plugins/x/", "https://wordpress.org.example/plugins/x/", "https://example.com/?https://wordpress.org/plugins/x/", "https://wordpress.org/plugins/x/../y/"} {
		if pageAddress.MatchString(address) {
			t.Error(address)
		}
	}
}
