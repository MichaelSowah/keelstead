// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package site

import (
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestMySQLChoice(t *testing.T) {
	c, err := DatabaseChoice{Name: "shop", Engine: MySQL}.Complete()
	if err != nil || c != (DatabaseChoice{Name: "shop", Owner: "shop_owner", App: "shop_app", Engine: MySQL}) {
		t.Fatal(c, err)
	}
	if _, err = (DatabaseChoice{Name: "shop", Engine: "sqlite"}).Complete(); !errors.Is(err, ErrName) || RefusedField(err) != FieldEngine {
		t.Fatal(err)
	}
	d := Database{ID: uuid.NewString(), Name: "shop", Engine: MySQL, Real: "shop", Owner: "shop_owner", App: "shop_app"}
	if err = d.Validate(); err != nil || !d.MySQL() {
		t.Fatal(err)
	}
	// MySQL has no login longer than 32 characters. PostgreSQL has.
	d.Owner = strings.Repeat("a", 33)
	if d.Validate() == nil {
		t.Error("accepted a login that MySQL refuses")
	}
	d.Engine = PostgreSQL
	if err = d.Validate(); err != nil || d.MySQL() {
		t.Error(err)
	}
	if (Database{ID: uuid.NewString(), Name: "shop"}).MySQL() {
		t.Error("a database from before is PostgreSQL")
	}
}

func TestMySQLCopyNames(t *testing.T) {
	id := uuid.NewString()
	d := Database{ID: id, Name: "shop", Config: 1, State: "provisioning"}.OnMySQL()
	if err := d.Validate(); err != nil {
		t.Fatal(err, d)
	}
	plain := strings.ReplaceAll(id, "-", "")
	if d.Engine != MySQL || d.Physical() != "ks_"+plain || d.Role(true) != "ks_"+plain[:25]+"_ddl" || d.Role(false) != "ks_"+plain[:25]+"_app" {
		t.Error(d)
	}
}
