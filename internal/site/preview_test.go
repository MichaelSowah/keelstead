// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package site

import (
	"strings"
	"testing"
)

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

// A copy is opened at a name that belongs to its ID alone.
func TestGuardedHost(t *testing.T) {
	const id = "22222222-2222-4222-8222-000000000019"
	private := Site{ID: id, Private: true, Spec: Spec{Domain: "site-3f9a1c20.localhost"}, EnvironmentName: "production"}
	restored := Site{ID: id, Recovery: true, Spec: Spec{Domain: "copy.test"}, EnvironmentName: "production"}
	for want, s := range map[string]Site{
		"site-3f9a1c20.localhost":   private,
		"copy-" + id + ".localhost": {ID: id, Spec: Spec{Domain: "stage.test"}, EnvironmentName: "staging"},
		"":                          {ID: id, Spec: Spec{Domain: "shop.test"}, EnvironmentName: "production"},
	} {
		if got := s.GuardedHost(); got != want || want != "" && !GuardedHost(want) {
			t.Fatal(got, want)
		}
	}
	if restored.GuardedHost() != "copy-"+id+".localhost" {
		t.Fatal(restored.GuardedHost())
	}
	for _, name := range []string{"", "shop.test", "copy-" + id + ".test", "copy-22222222.localhost", "copy-" + id + ".localhost:9443", "ks-" + id + ".localhost", "copy-" + strings.ToUpper("a"+id[1:]) + ".localhost"} {
		if GuardedHost(name) {
			t.Fatal(name)
		}
	}
	if CheckCustomerDomain("copy-"+id+".localhost") == nil {
		t.Fatal("a site can have this name")
	}
}

func TestCopyAddress(t *testing.T) {
	s := Site{ID: "22222222-2222-4222-8222-000000000019", Recovery: true, Spec: Spec{Domain: "copy.test"}, EnvironmentName: "production"}
	own := "https://copy-" + s.ID + ".localhost:9443"
	for value, want := range map[string]string{
		"https://copy.test:8443": "https://copy.test:8443", own + "/x": own + "/x", "http://shop.example.org": own,
		"https://shop.example.org:8443/a?b=c": own + "/a?b=c", "": "", "/x": "/x", "shop": "shop",
	} {
		if got := s.CopyAddress(value); got != want {
			t.Errorf("%q: %q instead of %q", value, got, want)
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
