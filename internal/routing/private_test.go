// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package routing

import (
	"bytes"
	"testing"

	"github.com/keelstead/keelstead/internal/site"
)

// A private site has no address in Caddy, whatever else is recorded for it.
func TestPrivateSiteHasNoAddress(t *testing.T) {
	online := site.Site{ID: "a", Spec: site.Spec{Domain: "shop.test", Type: "docker", Health: "/", Port: 8080}, Mode: "local", Revision: 1, Active: site.Candidate{Port: 30001}}
	want, err := Render([]site.Site{online})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"site-3f9a1c20.localhost", "blog.test", "blog.example.com"} {
		for _, mode := range []string{"local", "public"} {
			hidden := online
			hidden.ID, hidden.Domain, hidden.Mode, hidden.Private = "b", name, mode, true
			got, err := Render([]site.Site{online, hidden})
			if err != nil {
				t.Fatal(name, mode, err)
			}
			if !bytes.Equal(got.File, want.File) || len(got.Targets) != 1 || len(got.pins) != 0 || len(got.roots) != 0 {
				t.Fatal(name, mode, string(got.File))
			}
		}
	}
}
