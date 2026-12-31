// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package site

import (
	"errors"
	"slices"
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

func TestMySQLConnection(t *testing.T) {
	d := Database{ID: "77777777-7777-4777-8777-777777777777", Name: "shop", Engine: MySQL, Real: "shop_db", Owner: "boss", App: "shop_app"}
	const url = "mysql://shop_app:p%40ss@localhost:3306/shop_db?unix_socket=/var/run/mysqld/mysqld.sock"
	want := []string{"DATABASE_URL=" + url, "DB_URL=" + url, "DB_CONNECTION=mysql", "DB_HOST=localhost", "DB_PORT=3306", "DB_DATABASE=shop_db", "DB_USERNAME=shop_app", "DB_PASSWORD=p@ss", "DB_SOCKET=/var/run/mysqld/mysqld.sock"}
	if got := d.Connection(UsualClients, "shop_app", "p@ss"); !slices.Equal(got, want) {
		t.Error(got)
	}
	if got := d.FurtherConnection(UsualClients, "shop_app", "p@ss"); len(got) != 9 || got[8] != "SHOP_DB_SOCKET=/var/run/mysqld/mysqld.sock" {
		t.Error(got)
	}
	// The clients of Node.js: mysql2, mariadb and Prisma 7.
	node := strings.Replace(url, "unix_socket=", "socketPath=", 1)
	got := d.Connection(NodeClients, "shop_app", "p@ss")
	if got[0] != "DATABASE_URL="+node || got[1] != "DB_URL="+node || !slices.Equal(got[2:], want[2:]) {
		t.Error(got)
	}
	if got = d.FurtherConnection(NodeClients, "shop_app", "p@ss"); got[0] != "SHOP_DATABASE_URL="+node {
		t.Error(got)
	}
	if got, err := d.Follow(NodeClients, map[string]string{"MAIN_DB": "DATABASE_URL"}, "shop_app", "p@ss"); err != nil || !slices.Equal(got, []string{"MAIN_DB=" + node}) {
		t.Error(got, err)
	}
	pg := Database{ID: d.ID, Name: "shop", Engine: PostgreSQL}
	if !slices.Equal(pg.Connection(NodeClients, "a", "b"), pg.Connection(UsualClients, "a", "b")) {
		t.Error("PostgreSQL has one address for all")
	}
	s := Site{Spec: Spec{Type: "php"}, Database: d}
	// A socket of the developer turns all of them off, but only here.
	own := map[string]Setting{"DB_SOCKET": {}}
	if len(s.DatabaseVariables(d, nil)) != 9 || s.DatabaseVariables(d, own) != nil {
		t.Error("names of a MySQL database")
	}
	s.Database.Engine = PostgreSQL
	if len(s.DatabaseVariables(s.Database, own)) != 8 {
		t.Error("names of a PostgreSQL database")
	}
}
