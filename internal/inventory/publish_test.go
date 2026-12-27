// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"bytes"
	"errors"
	"reflect"
	"testing"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/site"
)

const (
	hidden = "site-3f9a1c20.localhost"
	public = "shop.example.org"
)

// runningPrivate records a private site with one release online.
func runningPrivate(t *testing.T) (*Store, site.Site, []byte) {
	t.Helper()
	s, _, old := setupFixture(t, 29)
	key := hostKey(t, s)
	item, err := s.RegisterPrivate(old.ServerID, site.Spec{Type: "php", Domain: hidden, Health: "/up", Port: 8080})
	workerCheck(t, err)
	workerCheck(t, s.Authorize(item, "ghcr.io/team/shop"))
	item, err = s.Site(hidden)
	workerCheck(t, err)
	_, err = s.ChangeSettings(item, key, map[string]site.Setting{site.AddressVariable: {Value: site.PreviewURL(hidden)}, "MAIL_HOST": {Value: "mail"}})
	workerCheck(t, err)
	item, err = s.Site(hidden)
	workerCheck(t, err)
	item.Candidate, err = s.BeginCandidate(item, "ghcr.io/team/shop@sha256:"+digestOf("a"), "", 0)
	workerCheck(t, err)
	p, err := s.BeginRoute(readied(t, s, item), "local", "site.activate")
	workerCheck(t, err)
	workerCheck(t, s.CommitRoute(p))
	workerCheck(t, s.FinishRoute(p.ID, true))
	item, err = s.Site(hidden)
	workerCheck(t, err)
	return s, item, key
}

func digestOf(c string) string { return string(bytes.Repeat([]byte(c), 64)) }

func readied(t *testing.T, s *Store, item site.Site) site.Site {
	t.Helper()
	c := &item.Candidate
	for _, step := range []string{"creating", "starting", "probing", "ready"} {
		c.ContainerID, c.Port = "container-"+c.ID, 40000
		workerCheck(t, s.AdvanceCandidate(c, step, "linux/arm64", "image"))
	}
	return item
}

func TestPublishTarget(t *testing.T) {
	s, item, _ := runningPrivate(t)
	next, err := s.PublishTarget(item, public)
	workerCheck(t, err)
	if next.Private || next.Recovery || next.Domain != public || next.ID != item.ID {
		t.Fatal(next)
	}
	for name, edit := range map[string]func(*site.Site){
		"public": func(v *site.Site) { v.Private = false }, "staging": func(v *site.Site) { v.EnvironmentName = "staging" },
		"stopped": func(v *site.Site) { v.Stopped = true }, "new": func(v *site.Site) { v.Revision = 0 }, "mode": func(v *site.Site) { v.Mode = "public" },
	} {
		v := item
		edit(&v)
		if _, err = s.PublishTarget(v, public); err == nil {
			t.Error("allowed", name)
		}
	}
	for _, name := range []string{"", "Shop.example.org", hidden, "site-00000000.localhost", "keelstead"} {
		if _, err = s.PublishTarget(item, name); err == nil {
			t.Error("allowed", name)
		}
	}
	_, err = s.Register(item.ServerID, site.Spec{Type: "static", Domain: public, Health: "/"})
	workerCheck(t, err)
	if _, err = s.PublishTarget(item, public); !errors.Is(err, site.ErrConflict) {
		t.Fatal(err)
	}
}

func TestPublishRecords(t *testing.T) {
	s, item, key := runningPrivate(t)
	count := func(table string) (n int) {
		t.Helper()
		workerCheck(t, s.db.QueryRow("SELECT count(*) FROM "+table).Scan(&n))
		return
	}
	start := func() Change {
		t.Helper()
		var err error
		item.Candidate, err = s.BeginPublish(item, public)
		workerCheck(t, err)
		if single, renamed, err := s.OneSwitch(item.Candidate.ID); err != nil || !single || !renamed {
			t.Fatal(single, err)
		}
		item = readied(t, s, item)
		// Its release has one purpose, and no other change has this one.
		for _, op := range []string{"site.activate", "site.cutover", publishOp} {
			if _, err := s.BeginRoute(item, "local", op); err == nil {
				t.Fatal("switched by", op)
			}
		}
		p, err := s.BeginPublishRoute(item, public, "public")
		workerCheck(t, err)
		read, err := s.PendingRoute()
		workerCheck(t, err)
		if read != p || p.Address != public || p.Domain != hidden || count("address_changes") != 1 {
			t.Fatal(p, read)
		}
		// Nothing else may take the name before a repair settles this.
		for _, name := range []string{"static", "docker"} {
			if _, err := s.Register(item.ServerID, site.Spec{Type: name, Domain: public, Health: "/", Port: map[string]int{"docker": 80}[name]}); !errors.Is(err, site.ErrConflict) {
				t.Fatal("name taken", err)
			}
		}
		if s.CommitRoute(p) == nil {
			t.Fatal("online without its name")
		}
		return p
	}
	p := start()
	workerCheck(t, s.FinishRoute(p.ID, false))
	item, err := s.Site(hidden)
	workerCheck(t, err)
	if !item.Private || item.Revision != 1 || count("address_changes") != 0 {
		t.Fatal("no longer private", item)
	}
	c := item.Candidate
	workerCheck(t, s.AdvanceCandidate(&c, "removing", "", ""))
	workerCheck(t, s.AdvanceCandidate(&c, "failed", "", ""))
	item, err = s.Site(hidden)
	workerCheck(t, err)

	p = start()
	wrong := p
	wrong.Address = "other.example.org"
	before := inventoryRows(t, s.db)
	if _, err = s.CommitPublish(wrong, item, key); err == nil {
		t.Fatal("took another name")
	}
	if _, err = s.CommitPublish(p, item, bytes.Repeat([]byte{8}, 32)); err == nil {
		t.Fatal("changed settings it cannot read")
	}
	if !reflect.DeepEqual(before, inventoryRows(t, s.db)) {
		t.Fatal("a refused commit left records")
	}
	config, err := s.CommitPublish(p, item, key)
	workerCheck(t, err)
	now, err := s.Site(public)
	workerCheck(t, err)
	if now.ID != item.ID || now.Private || now.Revision != 2 || now.Mode != "public" || now.Config != item.Config+1 || now.Config != config || now.Active.Config != config || now.Active.ID != p.CandidateID {
		t.Fatal(now)
	}
	if _, err = s.Site(hidden); !errors.Is(err, site.ErrMissing) {
		t.Fatal(err)
	}
	all, err := s.Settings(now, now.Config, key)
	workerCheck(t, err)
	old, err := s.Settings(now, item.Config, key)
	workerCheck(t, err)
	if all[site.AddressVariable].Value != "https://"+public || all["MAIL_HOST"].Value != "mail" || len(all) != 2 || old[site.AddressVariable].Value != site.PreviewURL(hidden) {
		t.Fatal(all, old)
	}
	// A repair after the commit finds the site by its new name, and the
	// address that may still have to be closed.
	read, err := s.PendingRoute()
	workerCheck(t, err)
	if read.Domain != public || read.Previous != hidden || read.Step != "draining" {
		t.Fatal(read)
	}
	workerCheck(t, s.FinishRoute(p.ID, true))
	for name, want := range map[string]bool{public: true, hidden: true, "site-00000000.localhost": false, "": false} {
		if own, err := s.OwnName(t.Context(), now, name); err != nil || own != want {
			t.Error(name, own, err)
		}
	}
	if own, err := s.OwnName(t.Context(), site.Site{ID: uuid.NewString(), Spec: site.Spec{Domain: "other.test"}}, hidden); err != nil || own {
		t.Fatal("another site owns it", err)
	}
	if _, err = s.PublishTarget(now, "again.example.org"); err == nil {
		t.Fatal("moved twice")
	}
}

// Only the site's own temporary address moves with it, and only in a release
// made for that.
func TestStartsMoved(t *testing.T) {
	s, item, _ := runningPrivate(t)
	ordinary := item.Active.ID
	var err error
	item.Candidate, err = s.BeginPublish(item, public)
	workerCheck(t, err)
	check := func(candidate, value string, want bool) {
		t.Helper()
		if moved, err := s.StartsMoved(item.ID, candidate, value); err != nil || moved != want {
			t.Error(candidate, value, moved, err)
		}
	}
	own, first, other := site.PreviewURL(hidden), site.PreviewURL("site-00c0ffee.localhost"), site.PreviewURL("site-aaaaaaaa.localhost")
	check(item.Candidate.ID, own, true)
	check(ordinary, own, false)
	check("", own, false)
	for _, value := range []string{first, other, "", "https://" + hidden, own + "/", "https://shop.example.org"} {
		check(item.Candidate.ID, value, false)
	}
	_, err = s.db.Exec("INSERT INTO restored_sites(site_id,original_domain,source_server,backup_id) VALUES(?,?,?,?)", item.ID, "site-00c0ffee.localhost", uuid.NewString(), uuid.NewString())
	workerCheck(t, err)
	check(item.Candidate.ID, own, true)
	check(item.Candidate.ID, first, true)
	check(item.Candidate.ID, other, false)
	_, err = s.db.Exec("DELETE FROM private_sites")
	workerCheck(t, err)
	check(item.Candidate.ID, own, false)
}
