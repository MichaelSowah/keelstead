// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package site

import "testing"

func TestPreviewHost(t *testing.T) {
	seen := map[string]bool{}
	for range 64 {
		name := NewPreviewHost()
		if !PreviewHost(name) || seen[name] {
			t.Fatal(name)
		}
		if got, err := Domain(name); err != nil || got != name {
			t.Fatal(name, err)
		}
		seen[name] = true
	}
	for _, name := range []string{"", "site-3f9a1c2.localhost", "site-3f9a1c200.localhost", "site-3F9A1C20.localhost", "site-3f9a1c2g.localhost",
		"site-3f9a1c20.localhost.", "site-3f9a1c20.localhost:9443", "a.site-3f9a1c20.localhost", "site-3f9a1c20.test", "site-3f9a1c20.localhost\n", "shop.test"} {
		if PreviewHost(name) {
			t.Fatal(name)
		}
	}
}

// Nobody can register a preview address, or a name that looks like one.
func TestPreviewNamesAreReserved(t *testing.T) {
	for _, name := range []string{"site-3f9a1c20.localhost", "SITE-3F9A1C20.LOCALHOST", "site-3f9a1c20.localhost.", "site-x.localhost", "site-.localhost", "site-a.b.localhost"} {
		if CheckCustomerDomain(name) == nil {
			t.Fatal(name)
		}
	}
	for _, name := range []string{"site-3f9a1c20.test", "site-3f9a1c20.example.com", "site.localhost", "mysite-1.localhost", "site-1.localhost.example.com"} {
		if err := CheckCustomerDomain(name); err != nil {
			t.Fatal(name, err)
		}
	}
}

func TestTemporaryHost(t *testing.T) {
	const name = "site-3f9a1c20.localhost"
	if TemporaryHost(PreviewURL(name)) != name || PreviewURL(name) != "https://site-3f9a1c20.localhost:9443" {
		t.Fatal(PreviewURL(name))
	}
	// Anything the operator wrote stays as it is.
	for _, value := range []string{"", "https://", "https://" + name, "http://" + name + ":9443", "https://" + name + ":9443/", "https://" + name + ":9443/shop",
		"https://shop.example.org", "https://shop.example.org:9443", "https://site-3f9a1c20.localhost.example.org:9443"} {
		if TemporaryHost(value) != "" {
			t.Error(value)
		}
	}
}
