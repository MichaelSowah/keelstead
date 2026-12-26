// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package postgres

import (
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/database"
	"github.com/keelstead/keelstead/internal/site"
)

func TestCloseDatabase(t *testing.T) {
	l := labUsers(t)
	d := l.database(named("door"))
	l.add(d, "door_reader", site.UserRead, "reader-password")
	other := l.database(named("neighbour"))
	in := func(want bool) {
		t.Helper()
		for user, password := range map[string]string{d.Role(false): l.app, d.Role(true): l.ddl, "door_reader": "reader-password"} {
			if _, ok := l.as(d, user, password, "SELECT 1"); ok != want {
				t.Error(user, "gets in:", ok)
			}
		}
		l.allowed(other, other.Role(false), l.app, "SELECT 1", "1")
	}
	// Its owner may have set a limit.
	_, err := sql(l.ctx, d.Physical(), d.Role(true), l.ddl, "ALTER DATABASE "+quoted(d.Physical())+" CONNECTION LIMIT 7;")
	l.must(err)
	open := make(chan error, 1)
	go func() {
		_, e := sql(l.ctx, d.Physical(), d.Role(false), l.app, "SELECT pg_sleep(60);")
		open <- e
	}()
	for range 100 {
		if out, _ := sql(l.ctx, "postgres", "postgres", "", "SELECT count(*) FROM pg_stat_activity WHERE query LIKE 'SELECT pg_sleep(60)%';"); strings.TrimSpace(out) == "1" {
			break
		}
	}
	a, err := Close(l.ctx, d)
	l.must(err)
	if a != (database.Access{Exists: true, Open: true, Limit: 7}) || <-open == nil {
		t.Errorf("%+v", a)
	}
	in(false)
	if again, err := Close(l.ctx, d); err != nil || again != (database.Access{Exists: true}) {
		t.Error(again, err)
	}
	l.must(Reopen(l.ctx, d, a))
	in(true)
	if again, err := Close(l.ctx, d); err != nil || again != a {
		t.Error(again, err)
	}
	l.must(Reopen(l.ctx, d, database.Access{}))
	in(true)
	missing := other
	missing.ID, missing.Real = uuid.NewString(), "door_missing"
	if got, err := Close(l.ctx, missing); err != nil || got != (database.Access{}) {
		t.Error(got, err)
	}
}
