// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"database/sql"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/site"
)

// earlierSite was made before v0.4.4, so it has no settings to begin with.
func earlierSite(t *testing.T, s *Store, server, domain string) site.Site {
	t.Helper()
	item := approvedSite(t, s, server, domain)
	if ready, err := s.RoutingReady(); err != nil || !ready {
		return item
	}
	r := rows{t, s}
	r.must("DELETE FROM site_routing WHERE site_id=?", item.ID)
	r.must("DELETE FROM routing_versions WHERE site_id=?", item.ID)
	r.must("DELETE FROM jobs WHERE target=? AND operation='site.routing'", item.ID)
	return r.load(domain)
}

// Every way to make a site gives it the same first settings, and a request
// still has exactly one job.
func TestNewSiteRouting(t *testing.T) {
	s, _, old := setupFixture(t, 32)
	r := rows{t, s}
	want := &site.Route{Rules: site.NewRouting(false)}
	shop := approvedSite(t, s, old.ServerID, "shop.test")
	private, err := s.RegisterPrivate(old.ServerID, site.Spec{Domain: site.NewPreviewHost(), Type: "php", Port: 80, Health: "/"})
	workerCheck(t, err)
	for _, name := range []string{shop.Domain, private.Domain} {
		if got := r.load(name); !reflect.DeepEqual(got.Route, want) {
			t.Errorf("%s: %+v", name, got.Route)
		}
	}
	if again, err := s.Register(old.ServerID, shop.Spec); err != nil || again.ID != shop.ID || countRouting(t, s.db, "routing_versions", shop.ID) != 1 {
		t.Fatal("a repeated registration", err)
	}
	if countRouting(t, s.db, "site_routing", old.ID) != 0 {
		t.Fatal("the upgrade changed a site")
	}
}

func TestRoutingVersions(t *testing.T) {
	s, _, old := setupFixture(t, 32)
	r := rows{t, s}
	shop := earlierSite(t, s, old.ServerID, "shop.test")
	if list, err := s.RoutingVersions(shop.ID); err != nil || len(list) != 0 {
		t.Fatal(list, err)
	}
	for n := range 3 {
		shop = r.edit(shop, &site.Route{Rules: routing(n + 1)})
	}
	list, err := s.RoutingVersions(shop.ID)
	workerCheck(t, err)
	if len(list) != 3 || list[0].Number != 3 || !list[0].Active || list[1].Active || list[2].Rules.MaxBody != 1 || list[0].Applied == "" {
		t.Fatalf("%+v", list)
	}

	// The code of further names is saved while there are none, and a later
	// change of something else keeps it.
	e, err := s.BeginRouteEdit(shop, "site.routing", shop.Route, nil)
	workerCheck(t, err)
	workerCheck(t, s.CommitRouteEdit(e, func(tx *sql.Tx) error { return SetRedirectCode(tx, shop.ID, 307) }))
	shop = r.edit(shop, &site.Route{Rules: routing(9)})
	if code, err := s.RedirectCode(shop.ID); err != nil || code != 307 {
		t.Fatal(code, err)
	}
	shop = r.edit(shop, &site.Route{Names: []site.Name{{Name: "www.shop.test"}}, Code: 302, Rules: routing(9)})
	if code, err := s.RedirectCode(shop.ID); err != nil || code != 302 || shop.Route.Code != 302 {
		t.Fatal(code, err)
	}
	if code, err := s.RedirectCode(uuid.NewString()); err != nil || code != 301 {
		t.Fatal(code, err)
	}
	older, _, oldest := setupFixture(t, 30)
	if list, err := older.RoutingVersions(oldest.ID); err != nil || list != nil {
		t.Fatal(list, err)
	}
	if code, err := older.RedirectCode(oldest.ID); err != nil || code != 301 {
		t.Fatal(code, err)
	}
}

// A staging copy starts with production's settings, without its names.
func TestStagingRouting(t *testing.T) {
	s, _, old := setupFixture(t, 32)
	r := rows{t, s}
	for _, rules := range []*site.Routing{routing(7), nil} {
		shop := earlierSite(t, s, old.ServerID, map[bool]string{true: "none.test", false: "shop.test"}[rules == nil])
		shop = r.edit(shop, &site.Route{Names: []site.Name{{Name: "www." + shop.Domain}}, Code: 308, Rules: rules})
		stage := earlierSite(t, s, old.ServerID, "stage."+shop.Domain)
		tx, err := s.db.Begin()
		workerCheck(t, err)
		workerCheck(t, copyRouting(tx, 32, shop.ID, stage.ID))
		workerCheck(t, tx.Commit())
		stage = r.load(stage.Domain)
		if rules == nil && stage.Route != nil || rules != nil && !reflect.DeepEqual(stage.Route, &site.Route{Rules: rules}) {
			t.Fatalf("%+v", stage.Route)
		}
		if code, err := s.RedirectCode(stage.ID); err != nil || code != 308 {
			t.Fatal(code, err)
		}
	}
}

// A single restored site answers as its source did.
func TestImportedRouting(t *testing.T) {
	s, _, old := setupFixture(t, 32)
	r := rows{t, s}
	key := hostKey(t, s)
	shop := r.edit(earlierSite(t, s, old.ServerID, "shop.test"), &site.Route{Names: []site.Name{{Name: "www.shop.test"}}, Code: 308, Rules: routing(1)})
	shop = r.edit(shop, &site.Route{Names: shop.Route.Names, Code: 308, Rules: routing(2)})
	plain := earlierSite(t, s, old.ServerID, "plain.test")
	for i, source := range []site.Site{shop, plain} {
		records, err := s.BackupRecords(t.Context(), source)
		workerCheck(t, err)
		raw, err := json.Marshal(records)
		workerCheck(t, err)
		copied := approvedSite(t, s, old.ServerID, []string{"one.test", "two.test"}[i])
		workerCheck(t, s.ImportRecords(copied, source, raw, key, key))
		copied = r.load(copied.Domain)
		code, err := s.RedirectCode(copied.ID)
		workerCheck(t, err)
		if source.ID == shop.ID && (!reflect.DeepEqual(copied.Route, &site.Route{Rules: routing(2)}) || code != 308) || source.ID == plain.ID && copied.Route != nil {
			t.Errorf("%s: %+v %d", source.Domain, copied.Route, code)
		}
		if err = s.ImportRecords(copied, plain, raw, key, key); source.ID == shop.ID && err == nil {
			t.Error("took the settings of another site")
		}
		older, _, target := setupFixture(t, 30)
		if err = older.ImportRecords(target, source, raw, hostKey(t, older), hostKey(t, older)); errors.Is(err, ErrRoutingSchema) != (source.ID == shop.ID) {
			t.Error("an older inventory", err)
		}
	}
}

func TestErrorLogs(t *testing.T) {
	s, _, old := setupFixture(t, 35)
	r := rows{t, s}
	both := r.edit(approvedSite(t, s, old.ServerID, "both.test"), &site.Route{Rules: &site.Routing{Format: 2, Logs: &site.AccessLog{Format: "json", Days: 7}, Errors: &site.ErrorLog{Days: 3}}})
	only := r.edit(approvedSite(t, s, old.ServerID, "only.test"), &site.Route{Rules: &site.Routing{Format: 2, Errors: &site.ErrorLog{Days: 5}}})
	r.edit(only, &site.Route{Rules: routing(1)})
	list, err := s.SiteLogs()
	workerCheck(t, err)
	for _, l := range []SiteLogs{{both.ID, false, 7, true}, {both.ID, true, 3, true}, {only.ID, true, 5, false}} {
		if !slices.Contains(list, l) {
			t.Errorf("no %+v in %+v", l, list)
		}
	}
}

func TestAccessLogs(t *testing.T) {
	s, _, old := setupFixture(t, 32)
	r := rows{t, s}
	logs := func(days int) *site.Route {
		return &site.Route{Rules: &site.Routing{Format: 1, Logs: &site.AccessLog{Format: "json", Days: days}}}
	}
	on, off, none, gone := earlierSite(t, s, old.ServerID, "on.test"), earlierSite(t, s, old.ServerID, "off.test"), earlierSite(t, s, old.ServerID, "none.test"), earlierSite(t, s, old.ServerID, "gone.test")
	for _, days := range []int{30, 7} {
		on, off, gone = r.edit(on, logs(days)), r.edit(off, logs(days)), r.edit(gone, logs(days+1))
	}
	r.edit(off, &site.Route{Rules: routing(1)})
	r.edit(none, &site.Route{Rules: routing(1)})
	r.must("UPDATE sites SET domain='@'||id WHERE id=?", gone.ID)
	list, err := s.SiteLogs()
	workerCheck(t, err)
	want := []SiteLogs{{on.ID, false, 7, true}, {off.ID, false, 7, false}, {gone.ID, false, 8, false}}
	for _, l := range want {
		if !slices.Contains(list, l) {
			t.Errorf("no %+v in %+v", l, list)
		}
	}
	if len(list) != len(want) {
		t.Errorf("%+v", list)
	}
}
