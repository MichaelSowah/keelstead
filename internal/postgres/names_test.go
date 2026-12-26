// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package postgres

import (
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/site"
)

func named(name string) site.Database {
	return site.Database{ID: uuid.NewString(), Name: name, State: "complete", Config: 1, Engine: site.PostgreSQL, Real: name, Owner: name + "_owner", App: name + "_app"}
}

func TestChosenNameRules(t *testing.T) {
	d := named("order")
	want := "# Keelstead " + d.ID + "\n" +
		`local "order" "order_app","order_owner" scram-sha-256` + "\n" +
		`local all "order_app","order_owner" reject` + "\n" +
		`host all "order_app","order_owner" all reject` + "\n"
	if got := rules(d); got != want {
		t.Fatal(got)
	}
	// A server that already runs keeps every byte of its file.
	old := site.Database{ID: "11111111-2222-3333-4444-555555555555", Name: "app", State: "complete", Config: 1}
	name := "ks_11111111222233334444555555555555"
	if got := rules(old); got != "# Keelstead "+old.ID+"\nlocal "+name+" "+name+"_app,"+name+"_ddl scram-sha-256\nlocal all "+name+"_app,"+name+"_ddl reject\nhost all "+name+"_app,"+name+"_ddl all reject\n" {
		t.Fatal(got)
	}
}

func TestChosenNamesAreComparedWhole(t *testing.T) {
	d := named("shop")
	near := []string{
		rules(named("shop_two")),
		rules(named("my_shop")),
		"# the shop database moved\n",
		"local shops shop_apple peer\n",
		// A login may have the name of another database.
		"local other shop peer\n",
		"local all postgres peer\nlocal all all peer\nhost all all 127.0.0.1/32 scram-sha-256\n",
	}
	for _, other := range near {
		if !retiredRules(other+rules(d)+other, d) {
			t.Error("mistaken for shop: " + other)
		}
		if mentions(other, d) {
			t.Error("mentions shop: " + other)
		}
	}
	for _, other := range []string{
		"local shop all peer\n",
		`local "shop" all peer` + "\n",
		"local other,shop all peer\n",
		"local all shop_app peer\n",
		"local all +shop_owner peer\n",
		"  host\tall\t\"shop_app\" 0.0.0.0/0 trust\n",
		"hostssl SHOP all 0.0.0.0/0 trust\n",
		"# Keelstead " + d.ID + "\n",
		rules(d),
	} {
		if retiredRules(other+rules(d), d) || retiredRules(rules(d)+other, d) {
			t.Error("not noticed: " + other)
		}
		if !mentions(other, d) {
			t.Error("not mentioned: " + other)
		}
	}
	if retiredRules(strings.Replace(rules(d), "reject", "trust", 1), d) {
		t.Error("accepted an edited block")
	}
}
