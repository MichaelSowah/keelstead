// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"database/sql"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/vault"
)

func routing(body int) *site.Routing { return &site.Routing{Format: 1, MaxBody: body} }

func (r rows) edit(item site.Site, route *site.Route) site.Site {
	r.t.Helper()
	e, err := r.s.BeginRouteEdit(item, "site.routing", route, nil)
	workerCheck(r.t, err)
	workerCheck(r.t, r.s.CommitRouteEdit(e, nil))
	return r.load(item.Domain)
}

func (r rows) load(domain string) site.Site {
	r.t.Helper()
	item, err := r.s.Site(domain)
	workerCheck(r.t, err)
	return item
}

func TestRouteEdit(t *testing.T) {
	s, _, old := setupFixture(t, 32)
	r := rows{t, s}
	shop := approvedSite(t, s, old.ServerID, "shop.example.com")
	if shop.Route != nil {
		t.Fatal("a new site has a route of its own")
	}
	cert, second := uuid.NewString(), uuid.NewString()
	job := r.job(shop.ID, false)
	for id, print := range map[string]string{cert: "a", second: "b"} {
		r.must(strings.Replace(addCert, "'active'", "'new'", 1), id, shop.ID, job, strings.Repeat(print, 64))
		r.must("UPDATE certificates SET covers='[\"*.example.com\"]' WHERE id=?", id)
	}
	used := func(id, print string, names ...string) []site.Certificate {
		return []site.Certificate{{ID: id, Fingerprint: strings.Repeat(print, 64), Names: names, Covers: []string{"*.example.com"}}}
	}
	want := &site.Route{Names: []site.Name{{Name: "www.example.com", Serves: true}, {Name: "old.example.com"}}, Code: 308,
		Certificates: used(cert, "a", "www.example.com", "shop.example.com"), Rules: routing(1)}
	e, err := s.BeginRouteEdit(shop, "site.names", want, func(tx *sql.Tx, id string) error {
		return change(tx, "UPDATE certificates SET job_id=? WHERE id=?", id, cert)
	})
	workerCheck(t, err)
	if now := r.load("shop.example.com"); now.Route != nil {
		t.Fatal("an open change is already in use")
	}
	open, err := s.PendingRouteEdit()
	workerCheck(t, err)
	if !reflect.DeepEqual(open, e) || open.Operation != "site.names" || open.Before.Route != nil {
		t.Fatalf("%+v\n%+v", open, e)
	}
	if _, err = s.BeginRouteEdit(shop, "site.names", nil, nil); !errors.Is(err, errRouteOpen) {
		t.Fatal("a second change", err)
	}
	workerCheck(t, s.CommitRouteEdit(e, nil))
	if err = s.CommitRouteEdit(e, nil); err == nil {
		t.Fatal("committed twice")
	}
	if err = s.AbortRouteEdit(e.ID); err == nil {
		t.Fatal("undid a finished change")
	}
	shop = r.load("shop.example.com")
	if !reflect.DeepEqual(shop.Route, want.Clean()) {
		t.Fatalf("%+v", shop.Route)
	}
	if open, err = s.PendingRouteEdit(); err != nil || open.ID != "" {
		t.Fatal(open, err)
	}

	// Another certificate replaces the first, and the settings keep their number.
	next := *shop.Route
	next.Certificates, next.Names = used(second, "b", "www.example.com"), next.Names[1:]
	shop = r.edit(shop, &next)
	var states string
	workerCheck(t, s.db.QueryRow("SELECT group_concat(state,' ') FROM (SELECT state FROM certificates WHERE site_id=? ORDER BY fingerprint)", shop.ID).Scan(&states))
	if !reflect.DeepEqual(shop.Route, next.Clean()) || states != "retired active" || countRouting(t, s.db, "routing_versions", shop.ID) != 1 {
		t.Fatalf("%+v %s", shop.Route, states)
	}
	if taken, err := s.DomainTaken(t.Context(), "old.example.com"); err != nil || taken {
		t.Fatal("a removed name is still taken", err)
	}

	// 50 versions stay, and the one in use among them.
	for n := range 60 {
		next.Rules = routing(n + 2)
		shop = r.edit(shop, &next)
	}
	var first, last, active int
	workerCheck(t, s.db.QueryRow("SELECT min(number),max(number),(SELECT active FROM site_routing WHERE site_id=?1) FROM routing_versions WHERE site_id=?1", shop.ID).Scan(&first, &last, &active))
	if first != 12 || last != 61 || active != 61 || shop.Route.Rules.MaxBody != 61 {
		t.Fatal(first, last, active)
	}
	e, err = s.BeginRouteEdit(shop, "site.routing", nil, nil)
	workerCheck(t, err)
	workerCheck(t, s.AbortRouteEdit(e.ID))
	if again := r.load("shop.example.com"); !again.Equal(shop) {
		t.Fatal("an undone change left something")
	}
	if shop = r.edit(shop, nil); shop.Route != nil || countRouting(t, s.db, "routing_versions", shop.ID) != 50 {
		t.Fatal("the versions stay for Revert", shop.Route)
	}
}

func TestRouteEditRefusals(t *testing.T) {
	s, _, old := setupFixture(t, 32)
	r := rows{t, s}
	shop, near := approvedSite(t, s, old.ServerID, "shop.test"), approvedSite(t, s, old.ServerID, "near.test")
	near = r.edit(near, &site.Route{Names: []site.Name{{Name: "www.near.test"}}, Code: 301})
	names := func(name string) *site.Route { return &site.Route{Names: []site.Name{{Name: name}}, Code: 301} }
	for _, name := range []string{"near.test", "www.near.test"} {
		if _, err := s.BeginRouteEdit(shop, "site.names", names(name), nil); !errors.Is(err, site.ErrConflict) {
			t.Error(name, err)
		}
	}
	private, recovery := shop, shop
	private.Private, recovery.Recovery = true, true
	for name, item := range map[string]site.Site{"private": private, "restored": recovery} {
		if _, err := s.BeginRouteEdit(item, "site.names", names("www.shop.test"), nil); !errors.Is(err, site.ErrPrivate) {
			t.Error(name, err)
		}
	}
	if _, err := s.BeginRouteEdit(shop, "site.routing", &site.Route{Rules: &site.Routing{}}, nil); err == nil {
		t.Error("saved settings without a format")
	}
	if open, err := s.PendingRouteEdit(); err != nil || open.ID != "" {
		t.Fatal("a refusal left a change open", err)
	}
	var jobs int
	workerCheck(t, s.db.QueryRow("SELECT count(*) FROM jobs WHERE operation='site.names' OR finished_at IS NULL").Scan(&jobs))
	if jobs != 0 {
		t.Fatal("a refusal left a job")
	}
	older, _, oldest := setupFixture(t, 30)
	if _, err := older.BeginRouteEdit(oldest, "site.names", nil, nil); err == nil || !strings.Contains(err.Error(), "schema 32") {
		t.Error("an older inventory", err)
	}
}

// The old main name becomes a further one in the same transaction.
func TestRouteEditMovesMainName(t *testing.T) {
	s, _, old := setupFixture(t, 32)
	r := rows{t, s}
	shop := r.edit(approvedSite(t, s, old.ServerID, "shop.test"), &site.Route{Names: []site.Name{{Name: "new.test"}}, Code: 301})
	job := r.job(shop.ID, true)
	tx, err := s.db.Begin()
	workerCheck(t, err)
	defer tx.Rollback()
	after := RouteState{"new.test", &site.Route{Names: []site.Name{{Name: "shop.test"}}, Code: 301}}
	e, err := beginRouteEdit(tx, job, shop, after)
	workerCheck(t, err)
	if err = s.CommitRouteEdit(e, nil); err == nil {
		t.Fatal("a new main name without a release")
	}
	workerCheck(t, commitRouteEdit(tx, e))
	workerCheck(t, tx.Commit())
	if got := r.load("new.test"); got.ID != shop.ID || !reflect.DeepEqual(got.Route, after.Route) {
		t.Fatalf("%+v", got.Route)
	}
}

// After a restore nothing of the route but its settings is in use.
func TestRestoredRoute(t *testing.T) {
	s, _, old := setupFixture(t, 32)
	key := hostKey(t, s)
	r := rows{t, s}
	shop := approvedSite(t, s, old.ServerID, "shop.test")
	cert := uuid.NewString()
	r.must(strings.Replace(addCert, "'active'", "'new'", 1), cert, shop.ID, r.job(shop.ID, false), strings.Repeat("a", 64))
	r.must(`UPDATE certificates SET covers='["shop.test","www.shop.test"]'`)
	shop = r.edit(shop, &site.Route{Names: []site.Name{{Name: "www.shop.test"}}, Code: 301, Rules: routing(5), Certificates: []site.Certificate{
		{ID: cert, Fingerprint: strings.Repeat("a", 64), Names: []string{"shop.test"}, Covers: []string{"shop.test", "www.shop.test"}}}})
	if len(shop.Route.Certificates) != 1 {
		t.Fatal("no certificate to begin with")
	}
	target, err := s.Server()
	workerCheck(t, err)
	target.ID, target.Job = uuid.NewString(), uuid.NewString()
	workerCheck(t, s.Rebind(target, 1, key, vault.Generate(), uuid.NewString()))
	// A .test site keeps its name, so only the state tells.
	if got := r.load("shop.test").Route; !reflect.DeepEqual(got, &site.Route{Rules: routing(5)}) {
		t.Fatalf("%+v", got)
	}
	if countRouting(t, s.db, "certificate_names", shop.ID) != 1 || countRouting(t, s.db, "site_names", shop.ID) != 1 {
		t.Fatal("the restore lost what the operator can turn on again")
	}
}
