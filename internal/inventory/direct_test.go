// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"context"
	"github.com/keelstead/keelstead/internal/vault"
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
	must(createFirst(db, "ubuntu", "test", ""))
	h, err := db.Server()
	must(err)
	legacy, err := db.Register(h.ID, site.Spec{Domain: "old.test", Type: "docker", Port: 80, Health: "/"})
	must(err)
	stored, err := db.Register(h.ID, site.Spec{Domain: "static.test", Type: "static", Health: "/", SPA: true})
	must(err)
	old, err := db.Site(legacy.Domain)
	must(err)
	if !legacy.Equal(old) || !stored.SPA || stored.Port != 0 {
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
	if _, err = db.StageArtifact(proxy, site.Candidate{Origin: o, Digest: o.Digest(proxy.Health)}); err == nil {
		t.Fatal("unapproved proxy candidate accepted")
	}
	approved := site.Origin{URL: "https://backend.example.org", Address: "11.22.33.44:443"}
	must(db.ApproveOrigin(proxy, approved))
	changed := site.Origin{URL: approved.URL, Address: "11.22.33.45:443"}
	if _, err = db.StageArtifact(proxy, site.Candidate{Origin: changed, Digest: changed.Digest(proxy.Health)}); err == nil {
		t.Fatal("changed pin accepted")
	}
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

func TestEnvironmentUpgradeAndIsolation(t *testing.T) {
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	path := t.TempDir() + "/db"
	must(os.WriteFile(path, nil, 0600))
	db, e := Open(path, false)
	must(e)
	defer db.Close()
	must(createFirst(db, "ubuntu", "test", ""))
	h, e := db.Server()
	must(e)
	for _, typ := range []string{"docker", "go", "php", "proxy", "static"} {
		spec := site.Spec{Type: typ, Domain: typ + ".test", Health: "/"}
		if !spec.Direct() {
			spec.Port = 8080
		}
		_, e = db.Register(h.ID, spec)
		must(e)
	}
	prod, e := db.Site("go.test")
	must(e)
	key := vault.Generate()
	_, e = db.ChangeSettings(prod, key, map[string]site.Setting{"APP_KEY": {Secret: true, Value: "example-one"}})
	must(e)
	archived, e := db.Register(h.ID, site.Spec{Domain: "archive.test", Type: "docker", Port: 80, Health: "/"})
	must(e)
	retire, e := db.BeginRetirement(archived)
	must(e)
	must(db.Archive(retire))
	prod, e = db.Site(prod.Domain)
	must(e)
	const repo = "ghcr.io/example/demo"
	must(db.Authorize(prod, repo))
	prod, e = db.Site(prod.Domain)
	must(e)
	for i, digit := range []string{"a", "b"} {
		c, e := db.BeginCI(prod, repo+"@sha256:"+strings.Repeat(digit, 64), "fixture-key", "local")
		must(e)
		must(db.AdvanceCandidate(&c, "creating", "linux/amd64", "local-"+digit))
		c.ContainerID = "container-" + digit
		must(db.AdvanceCandidate(&c, "starting", "", ""))
		c.Port = uint16(32000 + i)
		must(db.AdvanceCandidate(&c, "probing", "", ""))
		must(db.AdvanceCandidate(&c, "ready", "", ""))
		prod, e = db.Site(prod.Domain)
		must(e)
		p, e := db.BeginRoute(prod, "local", "site.activate")
		must(e)
		must(db.CommitRoute(p))
		must(db.FinishRoute(p.ID, true))
		prod, e = db.Site(prod.Domain)
		must(e)
	}
	// Reconstruct the previous inventory and interrupt after the schema DDL.
	_, e = db.db.Exec("DROP TABLE local_images;DROP TABLE migrations;DROP TABLE environments;PRAGMA user_version=11")
	must(e)
	tx, e := db.db.Begin()
	must(e)
	must(upgrade(tx, 11))
	must(tx.Rollback())
	if v, _ := db.schemaVersion(); v != 11 {
		t.Fatal("partial upgrade")
	}
	must(db.Upgrade())
	must(db.Upgrade())
	all, e := db.Sites()
	must(e)
	if len(all) != 5 {
		t.Fatal(all)
	}
	for _, s := range all {
		if s.ID != s.ApplicationID || s.EnvironmentName != "production" {
			t.Fatal(s)
		}
	}
	got, e := db.Site(prod.Domain)
	must(e)
	if !got.Equal(prod) || got.Active.ImageID != "local-b" {
		t.Fatal("active deployment changed")
	}
	earlier, _, e := db.Deployment(got, 1)
	must(e)
	if earlier.ImageID != "local-a" {
		t.Fatal("rollback history lost")
	}
	entries, e := db.CIHistory(got.ID)
	must(e)
	if len(entries) != 2 || entries[0].Actor != "fixture-key" {
		t.Fatal("CI history lost")
	}
	releases, e := db.Releases(context.Background(), got.ID, 25)
	must(e)
	if len(releases) != 2 || releases[0].Revision != 2 || releases[1].Revision != 1 {
		t.Fatal(releases)
	}
	for _, r := range releases {
		if r.SiteID != got.ID || r.Operation != "site.activate" || r.Mode != "local" || !r.CI || r.Published.IsZero() {
			t.Fatal(r)
		}
	}
	recent, e := db.RecentReleases(context.Background(), 1)
	must(e)
	if len(recent) != 1 || recent[0] != releases[0] {
		t.Fatal(recent)
	}
	php, e := db.Site("php.test")
	must(e)
	for own, want := range map[string]int{got.ID: 2, php.ID: 0, archived.ID: 0} {
		recent, e = db.RecentReleasesOf(context.Background(), []string{own}, 25)
		must(e)
		if len(recent) != want {
			t.Fatal(recent)
		}
	}
	recent, e = db.RecentReleasesOf(context.Background(), []string{got.ID}, 1)
	must(e)
	if len(recent) != 1 || recent[0] != releases[0] {
		t.Fatal(recent)
	}
	var archiveID string
	must(db.db.QueryRow("SELECT site_id FROM archived_sites WHERE domain=?", archived.Domain).Scan(&archiveID))
	if archiveID != archived.ID {
		t.Fatal("retired history lost")
	}
	stage, e := db.RegisterStaging(prod, "stage.test")
	must(e)
	if stage.Revision != 0 || stage.Repository != "" || stage.ID == prod.ID || stage.ApplicationID != prod.ID || stage.EnvironmentName != "staging" {
		t.Fatal(stage)
	}
	if _, e = db.RegisterStaging(prod, "php.test"); e == nil {
		t.Fatal("domain collision")
	}
	must(db.SetMemory(stage, 512))
	must(db.EnableUploads(stage))
	check, e := db.Site(prod.Domain)
	must(e)
	if !check.Equal(prod) || check.Uploads || check.MemoryLimit() != 256 {
		t.Fatal("policy leak")
	}
	_, e = db.ChangeSettings(stage, key, map[string]site.Setting{"APP_KEY": {Secret: true, Value: "example-two"}})
	must(e)
	for _, item := range []site.Site{stage, prod} {
		want := "example-one"
		if item.ID == stage.ID {
			want = "example-two"
		}
		got, e := db.Settings(item, 1, key)
		must(e)
		if got["APP_KEY"].Value != want {
			t.Fatal("environment leak")
		}
	}
	sc := scope(stage, "APP_KEY", 1)
	if sc.Environment != "staging" {
		t.Fatal("wrong stage scope")
	}
	_, e = db.Secret(key, sc)
	must(e)
	sc.Environment = "production"
	if _, e = db.Secret(key, sc); e == nil {
		t.Fatal("setting written under production label")
	}
	// Reproduce a pre-launch preview's encrypted setting, preserving its UUID.
	must(db.PutSecret(key, sc, []byte("legacy")))
	_, e = db.db.Exec("DELETE FROM secrets WHERE site=? AND environment='staging' AND name=?", stage.ID, sc.Name)
	must(e)
	gotStage, e := db.Settings(stage, 1, key)
	must(e)
	if gotStage["APP_KEY"].Value != "legacy" {
		t.Fatal("lost stage setting on upgrade")
	}
}
