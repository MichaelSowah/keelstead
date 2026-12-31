// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package site

import (
	"net/url"
	"strings"
	"testing"
)

func TestConnection(t *testing.T) {
	d := Database{ID: "11111111-1111-4111-8111-111111111111", Name: "app"}
	const password = `a@:/?#%&+ ="`
	for _, migration := range []bool{false, true} {
		got := map[string]string{}
		for _, v := range d.Connection(UsualClients, d.Role(migration), password) {
			name, value, _ := strings.Cut(v, "=")
			got[name] = value
		}
		if len(got) != 8 || got["DB_CONNECTION"] != "pgsql" || got["DB_HOST"] != Socket || got["DB_PORT"] != "5432" ||
			got["DB_DATABASE"] != d.Physical() || got["DB_USERNAME"] != d.Role(migration) || got["DB_PASSWORD"] != password || got["DB_URL"] != got["DATABASE_URL"] {
			t.Fatal(got)
		}
		u, err := url.Parse(got["DB_URL"])
		if err != nil {
			t.Fatal(err)
		}
		saved, _ := u.User.Password()
		if u.Scheme != "postgresql" || u.Hostname() != "localhost" || saved != password || u.User.Username() != d.Role(migration) || u.Path != "/"+d.Physical() || u.Query().Get("host") != Socket {
			t.Fatal(u)
		}
	}
	php := Spec{Type: "php"}
	if len(php.ConnectionNames(PostgreSQL, map[string]Setting{"APP_KEY": {}})) != 8 || (Spec{Type: "docker"}).ConnectionNames(PostgreSQL, nil) != nil {
		t.Fatal("wrong names")
	}
	for _, name := range connectionNames {
		if php.ConnectionNames(PostgreSQL, map[string]Setting{name: {}}) != nil {
			t.Fatal(name, "mixed with managed values")
		}
	}
}
