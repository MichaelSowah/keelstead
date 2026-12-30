// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"bytes"
	"database/sql"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/certificate"
	"github.com/keelstead/keelstead/internal/certificate/certtest"
	"github.com/keelstead/keelstead/internal/site"
)

// runningShop records an online site with two further names, whose application
// knows its address.
func runningShop(t *testing.T) (*Store, site.Site, []byte) {
	t.Helper()
	s, _, old := setupFixture(t, 32)
	key := hostKey(t, s)
	r := rows{t, s}
	item := approvedSite(t, s, old.ServerID, "old.example.org")
	_, err := s.ChangeSettings(item, key, map[string]site.Setting{site.AddressVariable: {Value: "https://old.example.org"}, "MAIL_HOST": {Value: "mail"}})
	workerCheck(t, err)
	item = r.load("old.example.org")
	item.Candidate, err = s.BeginCandidate(item, "registry.test/shop@sha256:"+digestOf("a"), "", 0)
	workerCheck(t, err)
	p, err := s.BeginRoute(readied(t, s, item), "public", "site.activate")
	workerCheck(t, err)
	workerCheck(t, s.CommitRoute(p))
	workerCheck(t, s.FinishRoute(p.ID, true))
	return s, r.edit(r.load("old.example.org"), &site.Route{Code: 302, Names: []site.Name{{Name: "new.example.org", Serves: true}, {Name: "www.example.org"}}}), key
}

func TestMainNameTarget(t *testing.T) {
	_, item, _ := runningShop(t)
	next, err := MainNameTarget(item, "new.example.org")
	workerCheck(t, err)
	want := &site.Route{Code: 302, Names: []site.Name{{Name: "old.example.org"}, {Name: "www.example.org"}}}
	if next.Domain != "new.example.org" || !reflect.DeepEqual(next.Route, want) || item.Route.Names[0].Name != "new.example.org" {
		t.Fatalf("%+v", next.Route)
	}
	for name, change := range map[string]func(*site.Site){
		"stopped": func(s *site.Site) { s.Stopped = true }, "not online": func(s *site.Site) { s.Revision = 0 },
		"staging": func(s *site.Site) { s.EnvironmentName = "staging" }, "private": func(s *site.Site) { s.Private = true },
		"restored": func(s *site.Site) { s.Recovery = true }, "no names": func(s *site.Site) { s.Route = nil },
	} {
		other := item
		change(&other)
		if _, err := MainNameTarget(other, "new.example.org"); err == nil {
			t.Error("accepted:", name)
		}
	}
	for _, name := range []string{"old.example.org", "other.example.org", ""} {
		if _, err := MainNameTarget(item, name); !errors.Is(err, ErrUnfit) {
			t.Error(name, err)
		}
	}
}

func TestMainNameRecords(t *testing.T) {
	s, item, key := runningShop(t)
	r := rows{t, s}
	start := func() (Change, RouteEdit) {
		t.Helper()
		var err error
		item.Candidate, err = s.BeginMainName(item, "new.example.org")
		workerCheck(t, err)
		if single, renamed, err := s.OneSwitch(item.Candidate.ID); err != nil || !single || renamed {
			t.Fatal(single, renamed, err)
		}
		item = readied(t, s, item)
		for _, op := range []string{"site.activate", publishOp, mainNameOp} {
			if _, err := s.BeginRoute(item, "public", op); err == nil {
				t.Fatal("switched by", op)
			}
		}
		p, e, err := s.BeginMainRoute(item, "new.example.org")
		workerCheck(t, err)
		open, err := s.PendingRouteEdit()
		workerCheck(t, err)
		if !reflect.DeepEqual(open, e) || open.Committed || p.ID != e.ID || e.Before.Domain != "old.example.org" || e.After.Domain != "new.example.org" {
			t.Fatalf("%+v\n%+v", open, e)
		}
		if s.CommitRoute(p) == nil {
			t.Fatal("online without its name")
		}
		return p, e
	}
	p, _ := start()
	workerCheck(t, s.FinishRoute(p.ID, false))
	if open, err := s.PendingRouteEdit(); err != nil || open.ID != "" {
		t.Fatal("the end of the switch leaves the names open", err)
	}
	item = r.load("old.example.org")
	c := item.Candidate
	workerCheck(t, s.AdvanceCandidate(&c, "removing", "", ""))
	workerCheck(t, s.AdvanceCandidate(&c, "failed", "", ""))
	item = r.load("old.example.org")
	if own, err := s.OwnName(t.Context(), item, "new.example.org"); err != nil || own {
		t.Fatal("a failed change counts", err)
	}

	p, e := start()
	before := inventoryRows(t, s.db)
	if _, err := s.CommitMainName(p, e, item, bytes.Repeat([]byte{8}, 32)); err == nil {
		t.Fatal("changed settings it cannot read")
	}
	wrong := e
	wrong.ID = uuid.NewString()
	if _, err := s.CommitMainName(p, wrong, item, key); err == nil {
		t.Fatal("took the names of another change")
	}
	if !reflect.DeepEqual(before, inventoryRows(t, s.db)) {
		t.Fatal("a refused commit left records")
	}
	config, err := s.CommitMainName(p, e, item, key)
	workerCheck(t, err)
	now := r.load("new.example.org")
	if now.ID != item.ID || now.Revision != 2 || now.Mode != "public" || now.Config != item.Config+1 || now.Config != config || now.Active.Config != config || now.Active.ID != p.CandidateID || !reflect.DeepEqual(now.Route, e.After.Route) {
		t.Fatalf("%+v", now)
	}
	all, err := s.Settings(now, now.Config, key)
	workerCheck(t, err)
	if all[site.AddressVariable].Value != "https://new.example.org" || all["MAIL_HOST"].Value != "mail" {
		t.Fatal(all)
	}
	// Until the old release has stopped, a repair finds this change first.
	open, err := s.PendingRouteEdit()
	workerCheck(t, err)
	if !open.Committed || open.ID != p.ID || open.Before.Domain != "old.example.org" {
		t.Fatalf("%+v", open)
	}
	workerCheck(t, s.FinishRoute(p.ID, true))
	if open, err = s.PendingRouteEdit(); err != nil || open.ID != "" {
		t.Fatal(open, err)
	}
	for name, want := range map[string]bool{"new.example.org": true, "old.example.org": true, "www.example.org": false} {
		if own, err := s.OwnName(t.Context(), now, name); err != nil || own != want {
			t.Error(name, own, err)
		}
	}
	// The old name still belongs to the site, until someone removes it.
	if _, err = s.Register(item.ServerID, site.Spec{Type: "static", Domain: "old.example.org", Health: "/"}); !errors.Is(err, site.ErrConflict) {
		t.Fatal(err)
	}
	now = r.edit(now, nil)
	_, err = s.Register(item.ServerID, site.Spec{Type: "static", Domain: "old.example.org", Health: "/"})
	workerCheck(t, err)
}

func TestMovedAddress(t *testing.T) {
	for value, want := range map[string]string{
		"https://a.test": "https://b.test", "https://a.test/": "https://b.test/", "https://a.test:8443": "https://b.test:8443",
		"http://a.test": "", "https://a.test/shop": "", "https://www.a.test": "", "https://a.test.org": "", "a.test": "", "": "",
	} {
		if got, moved := movedAddress(value, "a.test", "b.test"); got != want || moved != (want != "") {
			t.Error(value, got)
		}
	}
	// Only a local name has the port of local sites.
	for _, c := range [][3]string{{"https://a.test:8443/", "b.example.org", "https://b.example.org/"}, {"https://a.example.org", "b.test", "https://b.test:8443"}, {"https://a.example.org:8443", "b.example.org", "https://b.example.org:8443"}} {
		from := strings.Split(strings.TrimPrefix(c[0], "https://"), ":")[0]
		if got, _ := movedAddress(c[0], from, c[1]); got != c[2] {
			t.Error(c, got)
		}
	}
	s, item, key := runningShop(t)
	next, err := MainNameTarget(item, "new.example.org")
	workerCheck(t, err)
	ordinary := item.Active.ID
	item.Candidate, err = s.BeginMainName(item, "new.example.org")
	workerCheck(t, err)
	if value, moved, err := s.StartingAddress(next, item.Candidate.ID, "https://old.example.org"); err != nil || !moved || value != "https://new.example.org" {
		t.Fatal(value, moved, err)
	}
	for id, saved := range map[string]string{item.Candidate.ID: "https://own.example.org", ordinary: "https://old.example.org"} {
		if _, moved, err := s.StartingAddress(next, id, saved); err != nil || moved {
			t.Fatal(saved, err)
		}
	}
	if moves, err := s.MovesAddress(item, "new.example.org", key); err != nil || !moves {
		t.Fatal(moves, err)
	}
}

func pair(t *testing.T, names ...string) (*certificate.Pair, []byte) {
	t.Helper()
	c := certtest.Leaf(t, nil, names...)
	p, err := certificate.Read(certificate.Input{Key: c.Key(t), Certificate: c.PEM()}, time.Now(), nil)
	workerCheck(t, err)
	return p, c.Key(t)
}

func used(p *certificate.Pair, id string, names ...string) []site.Certificate {
	return []site.Certificate{{ID: id, Fingerprint: p.Fingerprint, Names: names, Covers: p.Covers}}
}

func (r rows) certified(item site.Site, key []byte, p *certificate.Pair, names ...string) (string, RouteEdit) {
	r.t.Helper()
	id := uuid.NewString()
	route := site.Route{}
	if item.Route != nil {
		route = *item.Route
	}
	route.Certificates = used(p, id, names...)
	e, err := r.s.BeginRouteEdit(item, "site.certificate", &route, func(tx *sql.Tx, job string) error { return AddCertificate(tx, job, item, id, key, p) })
	workerCheck(r.t, err)
	return id, e
}

func (r rows) count(query string, args ...any) (n int) {
	r.t.Helper()
	workerCheck(r.t, r.s.db.QueryRow("SELECT count(*) FROM "+query, args...).Scan(&n))
	return n
}

func TestCertificateRecords(t *testing.T) {
	s, item, key := runningShop(t)
	r := rows{t, s}
	first, private := pair(t, "old.example.org", "*.example.org")
	id, e := r.certified(item, key, first, "old.example.org", "new.example.org")
	if loaded, err := s.LoadedCertificates(); err != nil || len(loaded) != 1 || !loaded[id] {
		t.Fatal("the files of an open change can be swept", loaded, err)
	}
	// A change that is undone takes its key with it.
	workerCheck(t, s.AbortRouteEdit(e.ID))
	if r.count("certificates")+r.count("secrets WHERE name LIKE 'certificate/%'") != 0 {
		t.Fatal("the key of an undone import stays")
	}
	id, e = r.certified(item, key, first, "old.example.org", "new.example.org")
	workerCheck(t, s.CommitRouteEdit(e, func(tx *sql.Tx) error { return DropRetired(tx, item.ID) }))
	item = r.load(item.Domain)
	if !reflect.DeepEqual(item.Route.Certificates, used(first, id, "new.example.org", "old.example.org")) {
		t.Fatalf("%+v", item.Route)
	}
	saved, err := s.Certificates(item.ID)
	workerCheck(t, err)
	if len(saved) != 1 || saved[0].Issuer != "Example Authority" || !saved[0].NotAfter.Equal(first.NotAfter) || saved[0].ID != id {
		t.Fatalf("%+v", saved)
	}
	again, err := s.OpenCertificate(item, saved[0].Certificate, key)
	workerCheck(t, err)
	if _, k := again.Files(); !bytes.Equal(k, private) {
		t.Fatal("another key")
	}
	if _, err = s.OpenCertificate(item, saved[0].Certificate, bytes.Repeat([]byte{1}, 32)); err == nil {
		t.Fatal("opened with a wrong key")
	}
	other := saved[0].Certificate
	other.Fingerprint = strings.Repeat("0", 64)
	if _, err = s.OpenCertificate(item, other, key); err == nil {
		t.Fatal("another certificate")
	}
	// It is not a variable of the application.
	settings, err := s.Settings(item, item.Config, key)
	workerCheck(t, err)
	if len(settings) != 2 {
		t.Fatal(settings)
	}
	// Nothing in the inventory shows the key.
	secret := strings.Split(string(private), "\n")[1]
	for table, list := range inventoryRows(t, s.db).tables {
		for _, row := range list {
			if strings.Contains(fmt.Sprintf("%s", row), secret) {
				t.Fatal("the key is readable in", table)
			}
		}
	}
	// A new one replaces it, and the old key goes in the same write.
	second, _ := pair(t, "old.example.org")
	next, e := r.certified(item, key, second, "old.example.org")
	if r.count("secrets WHERE name LIKE 'certificate/%'") != 2 {
		t.Fatal("the old key must stay until the new certificate answers")
	}
	if loaded, err := s.LoadedCertificates(); err != nil || len(loaded) != 2 {
		t.Fatal(loaded, err)
	}
	workerCheck(t, s.CommitRouteEdit(e, func(tx *sql.Tx) error { return DropRetired(tx, item.ID) }))
	if loaded, err := s.LoadedCertificates(); err != nil || len(loaded) != 1 || !loaded[next] || r.count("secrets WHERE name LIKE 'certificate/%'") != 1 || r.count("certificates") != 1 {
		t.Fatal(loaded, err)
	}
}

// Two sites want one name at the same moment. One of them gets it.
func TestSameNameAtTheSameMoment(t *testing.T) {
	s, path, old := setupFixture(t, 32)
	r := rows{t, s}
	first := approvedSite(t, s, old.ServerID, "first.example.org")
	second := approvedSite(t, s, old.ServerID, "second.example.org")
	other, err := Open(path, false)
	workerCheck(t, err)
	defer other.Close()
	route := &site.Route{Names: []site.Name{{Name: "shop.example.org"}}, Code: 301}
	var wait sync.WaitGroup
	results := make([]error, 2)
	for i, c := range []struct {
		s    *Store
		item site.Site
	}{{s, first}, {other, second}} {
		wait.Add(1)
		go func() {
			defer wait.Done()
			e, err := c.s.BeginRouteEdit(c.item, "site.names", route, nil)
			if err == nil {
				err = c.s.CommitRouteEdit(e, nil)
			}
			results[i] = err
		}()
	}
	wait.Wait()
	if (results[0] == nil) == (results[1] == nil) {
		t.Fatal(results)
	}
	if n := r.count("site_names WHERE name='shop.example.org' AND enabled=1"); n != 1 {
		t.Fatal(n)
	}
	// Also without the checks in front of it, the database has the last word.
	loser := first
	if results[0] == nil {
		loser = second
	}
	for _, query := range []string{
		"INSERT INTO site_names VALUES(?1,'SHOP.example.org',0,1)",
		"UPDATE sites SET domain='shop.example.org' WHERE id=?1",
		"INSERT INTO site_names VALUES(?1,'first.example.org',0,1)",
	} {
		if _, err := s.db.Exec(query, loser.ID); err == nil {
			t.Error("two owners:", query)
		}
	}
}

func TestWaitingNames(t *testing.T) {
	s, item, key := runningShop(t)
	r := rows{t, s}
	p, _ := pair(t, "old.example.org")
	id, e := r.certified(item, key, p, "old.example.org")
	workerCheck(t, s.CommitRouteEdit(e, nil))
	item = r.load(item.Domain)
	r.must("UPDATE site_names SET enabled=0; UPDATE certificates SET state='new'")
	w, err := s.WaitingNames(item)
	workerCheck(t, err)
	if !reflect.DeepEqual(w, WaitingNames{Names: item.Route.Names, Code: 302, Certificates: used(p, id, "old.example.org")}) {
		t.Fatalf("%+v", w)
	}
	workerCheck(t, s.DropWaiting(item))
	if w, err = s.WaitingNames(item); err != nil || len(w.Names)+len(w.Certificates) != 0 || r.count("secrets WHERE name LIKE 'certificate/%'") != 0 {
		t.Fatal(w, err)
	}
}

func TestNamesOutcome(t *testing.T) {
	s, item, _ := runningShop(t)
	for name, c := range map[string]struct {
		do            func(*Store)
		state, result string
	}{
		"nothing": {func(*Store) {}, "failed", "refused before changes"},
		"open": {func(s *Store) {
			_, err := s.BeginRouteEdit(item, "site.names", nil, nil)
			workerCheck(t, err)
		}, "review", "interrupted request: inspect journal and site state"},
	} {
		id := uuid.NewString()
		_, err := s.db.Exec("INSERT INTO request_journal(id,operation,target,state) VALUES(?,'domain-add',?,'started')", id, item.ID)
		if err != nil {
			t.Fatal(err)
		}
		old := s.request
		s.request = id
		c.do(s)
		s.request = old
		if state, result, err := s.NamesOutcome(id); err != nil || state != c.state || result != c.result {
			t.Error(name, state, result, err)
		}
	}
	open, err := s.PendingRouteEdit()
	workerCheck(t, err)
	var id string
	workerCheck(t, s.db.QueryRow("SELECT request_id FROM jobs WHERE id=?", open.ID).Scan(&id))
	workerCheck(t, s.AbortRouteEdit(open.ID))
	if state, result, err := s.NamesOutcome(id); err != nil || state != "failed" || result != NamesFailed {
		t.Fatal(state, result, err)
	}
}

// Caddy offers a loaded certificate to every site. So nobody else can take a
// name that stands in one, and no certificate may hold the name of another.
func TestNamesInCertificates(t *testing.T) {
	s, item, key := runningShop(t)
	r := rows{t, s}
	near := approvedSite(t, s, item.ServerID, "near.example.org")
	p, _ := pair(t, "old.example.org", "later.example.org", "*.example.org")
	if other, err := s.CoversOther(item, p.Covers); err != nil || other {
		t.Fatal("a wildcard and own names are no conflict", err)
	}
	_, e := r.certified(item, key, p, "old.example.org")
	workerCheck(t, s.CommitRouteEdit(e, nil))
	item = r.load(item.Domain)
	for name, want := range map[string]bool{"later.example.org": true, "LATER.example.org": true, "free.example.org": false} {
		if taken, err := s.DomainTaken(t.Context(), name); err != nil || taken != want {
			t.Error(name, taken, err)
		}
	}
	route := &site.Route{Names: []site.Name{{Name: "later.example.org"}}, Code: 301}
	if _, err := s.BeginRouteEdit(near, "site.names", route, nil); !errors.Is(err, site.ErrConflict) {
		t.Fatal("another site took it", err)
	}
	if _, err := s.Register(item.ServerID, site.Spec{Type: "static", Domain: "later.example.org", Health: "/"}); !errors.Is(err, site.ErrConflict) {
		t.Fatal("a new site took it", err)
	}
	// The site itself may use it.
	more := *item.Route
	more.Names = append(more.Names, route.Names...)
	item = r.edit(item, &more)

	for _, name := range []string{"near.example.org", "NEAR.example.org"} {
		wrong, _ := pair(t, "old.example.org", name)
		if other, err := s.CoversOther(item, wrong.Covers); err != nil || !other {
			t.Fatal(name, err)
		}
		_, err := s.BeginRouteEdit(item, "site.certificate", item.Route, func(tx *sql.Tx, job string) error {
			return AddCertificate(tx, job, item, uuid.NewString(), key, wrong)
		})
		if !errors.Is(err, site.ErrConflict) {
			t.Fatal("saved a certificate for the name of another site", err)
		}
	}
}
