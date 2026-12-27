// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package engine

import (
	"errors"
	"testing"

	"github.com/keelstead/keelstead/internal/site"
)

func TestPHPRuntime(t *testing.T) {
	info := []byte("FrankenPHP v1.14.1 PHP 8.4.28 Caddy v2.11")
	plain := []byte(`["8.4.28",["Core","json"]]`)
	postgres := []byte(`["8.4.28",["Core","json","pdo_pgsql"]]`)
	mysql := []byte(`["8.4.28",["Core","json","pdo_mysql"]]`)
	both := []byte(`["8.4.28",["Core","json","pdo_mysql","pdo_pgsql"]]`)
	with := func(engines ...string) (s site.Site) {
		s.Candidate.Config = 5
		for i, e := range engines {
			d := site.Database{ID: string(rune('a' + i)), Engine: e, Config: 2}
			if i == 0 {
				s.Database = d
			} else {
				s.Further = append(s.Further, d)
			}
		}
		return
	}
	later, removing := with(site.MySQL), with(site.PostgreSQL, site.MySQL)
	later.Database.Config = 6
	removing.Further[0].State = site.DatabaseRemoving
	for name, c := range map[string]struct {
		cli, web []byte
		site     site.Site
		want     error
	}{
		"no database":              {plain, plain, with(), nil},
		"older PostgreSQL":         {postgres, postgres, with(""), nil},
		"PostgreSQL":               {postgres, postgres, with(site.PostgreSQL), nil},
		"PostgreSQL, only MySQL":   {mysql, mysql, with(site.PostgreSQL), ErrNoPostgres},
		"MySQL":                    {mysql, mysql, with(site.MySQL), nil},
		"MySQL, only PostgreSQL":   {postgres, postgres, with(site.MySQL), ErrNoMySQL},
		"MySQL, not in web":        {both, postgres, with(site.MySQL), ErrNoMySQL},
		"both":                     {both, both, with(site.PostgreSQL, site.MySQL), nil},
		"both, only PostgreSQL":    {postgres, postgres, with(site.PostgreSQL, site.MySQL), ErrNoMySQL},
		"MySQL made later":         {plain, plain, later, nil},
		"MySQL that is going away": {postgres, postgres, removing, nil},
	} {
		if _, err := phpRuntime(info, c.cli, c.web, c.site); !errors.Is(err, c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	for _, web := range [][]byte{[]byte(`["8.5.1",["Core","json","pdo_pgsql"]]`), nil} {
		if _, err := phpRuntime(info, postgres, web, with("")); err == nil {
			t.Error("invalid PHP runtime accepted")
		}
	}
	if _, err := phpRuntime([]byte("FrankenPHP v1.1.0 PHP 8.3.0"), plain, plain, with()); err == nil {
		t.Error("unsupported PHP version")
	}
	// What was recorded for a release answers for it later.
	text, err := phpRuntime(info, both, both, with())
	if err != nil {
		t.Fatal(err)
	}
	if e := RecordedExtensions(text); HasDriver(e, site.MySQL) != nil || HasDriver(e, site.PostgreSQL) != nil {
		t.Error(text, e)
	}
	if RecordedExtensions("Node.js v24") != nil || RecordedExtensions("") != nil {
		t.Error("extensions of another runtime")
	}
}
