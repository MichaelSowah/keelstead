// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"errors"
	"fmt"
	"reflect"
	"testing"

	"github.com/keelstead/keelstead/internal/site"
)

func choice(name string) site.DatabaseChoice { return site.DatabaseChoice{Name: name} }

func reload(t *testing.T, s *Store, domain string) site.Site {
	t.Helper()
	item, err := s.Site(domain)
	workerCheck(t, err)
	return item
}

func TestCreateDatabases(t *testing.T) {
	s, _, old := setupFixture(t, 30)
	key := hostKey(t, s)
	shop := approvedSite(t, s, old.ServerID, "shop.test")
	first, err := s.CreateDatabase(shop, choice("shop"), key)
	workerCheck(t, err)
	if first.State != "provisioning" || first.Physical() != "shop" || first.Role(true) != "shop_owner" || first.Role(false) != "shop_app" || first.Config != 1 {
		t.Fatal(first)
	}
	shop = reload(t, s, "shop.test")
	if shop.Database != first || len(shop.Further) != 0 || shop.Config != 0 {
		t.Fatal(shop.Database, shop.Further, shop.Config)
	}
	// An interrupted creation continues. Nothing else starts before it ends.
	before := inventoryRows(t, s.db)
	if again, e := s.CreateDatabase(shop, choice("shop"), key); e != nil || again != first {
		t.Fatal(again, e)
	}
	if _, e := s.CreateDatabase(shop, choice("analytics"), key); e == nil || !reflect.DeepEqual(before, inventoryRows(t, s.db)) {
		t.Fatal("started a second one", e)
	}
	if _, e := s.CreateDatabase(shop, site.DatabaseChoice{Name: "shop", Owner: "someone"}, key); e == nil {
		t.Fatal("continued with another owner")
	}
	workerCheck(t, s.FinishDatabase(shop))
	shop = reload(t, s, "shop.test")

	second, err := s.CreateDatabase(shop, site.DatabaseChoice{Name: "analytics", Owner: "boss", App: "web"}, key)
	workerCheck(t, err)
	shop = reload(t, s, "shop.test")
	if !reflect.DeepEqual(shop.Further, []site.Database{second}) || second.Physical() != "analytics" || second.Role(true) != "boss" || second.Role(false) != "web" || second.Config != 2 {
		t.Fatal(shop.Further, second)
	}
	workerCheck(t, s.FinishReserved(shop, second))
	shop = reload(t, s, "shop.test")
	if shop.Further[0].State != "complete" || shop.Config != 2 || shop.Database.State != "complete" {
		t.Fatal(shop.Further, shop.Config)
	}
	seen := map[string]bool{}
	for _, d := range []site.Database{shop.Database, shop.Further[0]} {
		for _, migration := range []bool{false, true} {
			pw, e := s.DatabasePassword(key, shop, d, migration)
			workerCheck(t, e)
			if len(pw) != 64 || seen[pw] {
				t.Fatal("password is short or used twice")
			}
			seen[pw] = true
		}
	}

	other := approvedSite(t, s, old.ServerID, "other.test")
	before = inventoryRows(t, s.db)
	for what, c := range map[string]struct {
		site.DatabaseChoice
		field string
	}{
		"a database's name":    {choice("analytics"), "name"},
		"an owner's name":      {site.DatabaseChoice{Name: "fine", Owner: "boss"}, "owner"},
		"an application's":     {site.DatabaseChoice{Name: "fine", App: "boss"}, "application"},
		"an owner's as an app": {site.DatabaseChoice{Name: "fine", App: "shop_owner"}, "application"},
	} {
		if _, e := s.CreateDatabase(other, c.DatabaseChoice, key); !errors.Is(e, site.ErrNameTaken) || site.RefusedField(e) != c.field || !reflect.DeepEqual(before, inventoryRows(t, s.db)) {
			t.Error(what, e)
		}
	}
	if _, e := s.CreateDatabase(other, choice("postgres"), key); !errors.Is(e, site.ErrNameReserved) {
		t.Error(e)
	}
	// A login may have the name of a database. They are different things.
	if _, e := s.CreateDatabase(other, site.DatabaseChoice{Name: "fine", App: "analytics"}, key); e != nil {
		t.Error(e)
	}
}

func TestDatabaseLimit(t *testing.T) {
	s, _, old := setupFixture(t, 30)
	key := hostKey(t, s)
	approvedSite(t, s, old.ServerID, "shop.test")
	for i := range 10 {
		item := reload(t, s, "shop.test")
		d, err := s.CreateDatabase(item, choice(fmt.Sprintf("db%d", i)), key)
		workerCheck(t, err)
		if item = reload(t, s, "shop.test"); i == 0 {
			workerCheck(t, s.FinishDatabase(item))
		} else {
			workerCheck(t, s.FinishReserved(item, d))
		}
	}
	item := reload(t, s, "shop.test")
	if len(item.Further) != 9 || item.Further[0].Name != "db1" || item.Further[8].Name != "db9" {
		t.Fatal("wrong order or number", item.Further)
	}
	if _, err := s.CreateDatabase(item, choice("db10"), key); !errors.Is(err, site.ErrDatabaseLimit) {
		t.Fatal(err)
	}
}

// Copies get names of their own, so a typed name never exists twice. Before
// schema 30 a site has one database with generated names, as it always had.
func TestGeneratedDatabaseNames(t *testing.T) {
	for _, version := range []int{29, 30} {
		s, _, old := setupFixture(t, version)
		key := hostKey(t, s)
		item := approvedSite(t, s, old.ServerID, "copy.test")
		d, err := s.PlanDatabase(item, "shop", key)
		workerCheck(t, err)
		item = reload(t, s, "copy.test")
		if item.Database != d || d.Real != "" || d.Physical()[:3] != "ks_" {
			t.Fatal(version, d)
		}
		workerCheck(t, s.FinishDatabase(item))
		item = reload(t, s, "copy.test")
		if _, err = s.CreateDatabase(item, choice("more"), key); (version == 30) != (err == nil) || version == 29 && !errors.Is(err, site.DatabasesUpgrade) {
			t.Fatal(version, err)
		}
	}
	s, _, old := setupFixture(t, 29)
	key := hostKey(t, s)
	item := approvedSite(t, s, old.ServerID, "old.test")
	if _, err := s.CreateDatabase(item, site.DatabaseChoice{Name: "shop", Owner: "boss"}, key); !errors.Is(err, site.DatabasesUpgrade) {
		t.Fatal(err)
	}
	if d, err := s.CreateDatabase(item, choice("shop"), key); err != nil || d.Real != "" {
		t.Fatal(d, err)
	}
}
