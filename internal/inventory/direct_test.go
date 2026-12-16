// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"os"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/site"
)

func TestMixedRoutes(t *testing.T) {
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	path := t.TempDir() + "/db"
	must(os.WriteFile(path, nil, 0600))
	db, err := Open(path, false)
	must(err)
	defer db.Close()
	must(db.Create("ubuntu", "test", ""))
	h, err := db.Server()
	must(err)
	legacy, err := db.Register(h.ID, site.Spec{Domain: "old.test", Type: "docker", Port: 80, Health: "/"})
	must(err)
	stored, err := db.Register(h.ID, site.Spec{Domain: "static.test", Type: "static", Health: "/", SPA: true})
	must(err)
	old, err := db.Site(legacy.Domain)
	must(err)
	if legacy != old || !stored.SPA || stored.Port != 0 {
		t.Fatal(old, stored)
	}
	c, err := db.StageArtifact(stored, site.Candidate{Digest: strings.Repeat("a", 64), IndexHash: strings.Repeat("b", 64)})
	must(err)
	stored, err = db.Site(stored.Domain)
	must(err)
	if stored.Candidate != c {
		t.Fatal(stored)
	}
	p, err := db.BeginRoute(stored, "local", "site.activate")
	must(err)
	must(db.CommitRoute(p))
	must(db.FinishRoute(p.ID, true))
	stored, err = db.Site(stored.Domain)
	must(err)
	if stored.Active.Digest != c.Digest || stored.Revision != 1 || stored.Candidate.Open() {
		t.Fatal(stored)
	}
	proxy, err := db.Register(h.ID, site.Spec{Domain: "proxy.test", Type: "proxy", Health: "/ready"})
	must(err)
	o := site.Origin{URL: "http://127.0.0.1:15100", Address: "127.0.0.1:15100"}
	must(db.ApproveOrigin(proxy, o))
	must(db.ApproveOrigin(proxy, o))
	if _, err = db.Approved(stored, o.URL); err == nil {
		t.Fatal("approval applied to other site")
	}
	_, err = db.StageArtifact(proxy, site.Candidate{Origin: o, Digest: o.Digest(proxy.Health)})
	must(err)
	proxy, err = db.Site(proxy.Domain)
	must(err)
	must(db.DiscardArtifact(proxy))
	proxy, err = db.Site(proxy.Domain)
	must(err)
	if proxy.Candidate.Open() {
		t.Fatal(proxy)
	}
}
