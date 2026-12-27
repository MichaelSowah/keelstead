// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package site

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestDatabaseChoice(t *testing.T) {
	long := strings.Repeat("a", 31)
	for _, c := range []struct {
		in   DatabaseChoice
		want DatabaseChoice
		err  error
	}{
		{in: DatabaseChoice{Name: "analytics"}, want: DatabaseChoice{Name: "analytics", Owner: "analytics_owner", App: "analytics_app", Engine: "postgresql"}},
		{in: DatabaseChoice{Name: "shop", Owner: "boss", App: "web"}, want: DatabaseChoice{Name: "shop", Owner: "boss", App: "web", Engine: "postgresql"}},
		// Words of SQL are ordinary names. They are quoted wherever they are used.
		{in: DatabaseChoice{Name: "order"}, want: DatabaseChoice{Name: "order", Owner: "order_owner", App: "order_app", Engine: "postgresql"}},
		{in: DatabaseChoice{Name: long}, want: DatabaseChoice{Name: long, Owner: strings.Repeat("a", 26) + "_owner", App: strings.Repeat("a", 28) + "_app", Engine: "postgresql"}},
		{in: DatabaseChoice{Name: "shop", Owner: strings.Repeat("b", 32)}, want: DatabaseChoice{Name: "shop", Owner: strings.Repeat("b", 32), App: "shop_app", Engine: "postgresql"}},
		{in: DatabaseChoice{Name: long + "a"}, err: ErrName},
		{in: DatabaseChoice{Name: ""}, err: ErrName},
		{in: DatabaseChoice{Name: "Shop"}, err: ErrName},
		{in: DatabaseChoice{Name: "1shop"}, err: ErrName},
		{in: DatabaseChoice{Name: "shop-a"}, err: ErrName},
		{in: DatabaseChoice{Name: `shop"a`}, err: ErrName},
		{in: DatabaseChoice{Name: "shop\n"}, err: ErrName},
		{in: DatabaseChoice{Name: "shop", Owner: strings.Repeat("b", 33)}, err: ErrName},
		{in: DatabaseChoice{Name: "shop", Owner: "web", App: "web"}, err: ErrName},
		{in: DatabaseChoice{Name: "shop", Engine: "sqlite"}, err: ErrName},
		{in: DatabaseChoice{Name: "ks_shop"}, err: ErrNameReserved},
		{in: DatabaseChoice{Name: "pg_shop"}, err: ErrNameReserved},
		{in: DatabaseChoice{Name: "postgres"}, err: ErrNameReserved},
		{in: DatabaseChoice{Name: "template1"}, err: ErrNameReserved},
		{in: DatabaseChoice{Name: "mysql"}, err: ErrNameReserved},
		{in: DatabaseChoice{Name: "all"}, err: ErrNameReserved},
		{in: DatabaseChoice{Name: "shop", Owner: "root"}, err: ErrNameReserved},
		{in: DatabaseChoice{Name: "shop", App: "public"}, err: ErrNameReserved},
		{in: DatabaseChoice{Name: "shop", App: "ks_app"}, err: ErrNameReserved},
	} {
		got, err := c.in.Complete()
		if !errors.Is(err, c.err) || err == nil && got != c.want {
			t.Errorf("%+v: %+v, %v", c.in, got, err)
		}
	}
}

func TestDatabaseNames(t *testing.T) {
	old := Database{ID: uuid.NewString(), Name: "shop", State: "complete", Config: 1}
	hex := "ks_" + strings.ReplaceAll(old.ID, "-", "")
	if old.Validate() != nil || old.Physical() != hex || old.Role(true) != hex+"_ddl" || old.Role(false) != hex+"_app" {
		t.Fatal(old.Physical(), old.Role(true), old.Role(false))
	}
	// Saved reviews and backups of earlier releases must keep their bytes.
	raw, err := json.Marshal(old)
	if err != nil || string(raw) != `{"ID":"`+old.ID+`","Name":"shop","State":"complete","Config":1}` {
		t.Fatal(string(raw), err)
	}
	typed := old
	typed.Engine, typed.Real, typed.Owner, typed.App = "postgresql", "shop", "shop_owner", "shop_app"
	if typed.Validate() != nil || typed.Physical() != "shop" || typed.Role(true) != "shop_owner" || typed.Role(false) != "shop_app" {
		t.Fatal(typed)
	}
	for name, change := range map[string]func(*Database){
		"half":     func(d *Database) { d.Owner = "" },
		"quote":    func(d *Database) { d.Real = `a"b` },
		"space":    func(d *Database) { d.App = "a b" },
		"engine":   func(d *Database) { d.Engine = "sqlite" },
		"one user": func(d *Database) { d.App = d.Owner },
		"system":   func(d *Database) { d.Owner = "postgres" },
	} {
		d := typed
		change(&d)
		if d.Validate() == nil {
			t.Error("accepted: " + name)
		}
	}
}

// The form shows a refused name beside the field that has to change. Nobody
// typed the application's name if it was made from the database's.
func TestRefusedNameField(t *testing.T) {
	for in, want := range map[DatabaseChoice]string{
		{Name: "Shop"}:                             "name",
		{Name: "mysql"}:                            "name",
		{Name: "shop", Owner: "bad owner"}:         "owner",
		{Name: "shop", Owner: "root"}:              "owner",
		{Name: "shop", Owner: "shop_app"}:          "owner",
		{Name: "shop", App: "root"}:                "application",
		{Name: "mysql", Owner: "root"}:             "name",
		{Name: "shop", Engine: "sqlite"}:           "engine",
		{Name: "shop", Owner: "root", App: "root"}: "owner",
	} {
		_, err := in.Complete()
		if got := RefusedField(err); got != want {
			t.Errorf("%+v: %q, %v", in, got, err)
		}
	}
	if RefusedField(nil) != "" || RefusedField(ErrName) != "" {
		t.Error("a field without a reason")
	}
}
