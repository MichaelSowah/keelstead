// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package postgres

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/keelstead/keelstead/internal/site"
)

// Access is who a database let in before it was closed.
type Access struct {
	Exists, Open bool
	// Limit is its own limit of connections. Without one it is -1.
	Limit int
}

// connections to the database, except those of an administrator.
const strangers = "FROM pg_stat_activity a JOIN pg_roles r ON r.oid=a.usesysid WHERE a.datname='%s' AND NOT r.rolsuper"

// Close keeps everybody but an administrator out of a database and ends the
// connections there are. Logins, passwords and data stay as they are, so
// Reopen undoes it. A database that no longer exists needs none of this.
func Close(ctx context.Context, d site.Database) (a Access, err error) {
	if err = d.Validate(); err != nil {
		return a, err
	}
	out, err := sql(ctx, "postgres", "postgres", "", "SELECT datconnlimit FROM pg_database WHERE datname='"+d.Physical()+"';")
	if err != nil || out == "" {
		return a, err
	}
	if a.Limit, err = strconv.Atoi(out); err != nil {
		return a, err
	}
	a.Exists, a.Open = true, a.Limit != 0
	if a.Open {
		// The limit does not count for an administrator.
		if _, err = sql(ctx, "postgres", "postgres", "", "ALTER DATABASE "+quoted(d.Physical())+" CONNECTION LIMIT 0;"); err != nil {
			return a, errors.Join(errors.New("cannot close the database"), err)
		}
	}
	// A login that was let in just before can show up a moment later.
	for quiet := 0; quiet < 3; quiet++ {
		out, err = sql(ctx, "postgres", "postgres", "", "SELECT count(*) FILTER (WHERE NOT pg_terminate_backend(a.pid,5000)), count(*) "+fmt.Sprintf(strangers, d.Physical())+";")
		if err != nil || !strings.HasPrefix(out, "0|") {
			return a, errors.Join(errors.New("database connections are still open"), err)
		}
		if out != "0|0" {
			quiet = -1
		}
		select {
		case <-ctx.Done():
			return a, ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
	return a, nil
}

// Reopen lets the logins of a database in again.
func Reopen(ctx context.Context, d site.Database, a Access) error {
	if err := d.Validate(); err != nil {
		return err
	}
	if a.Limit == 0 {
		a.Limit = -1
	}
	_, err := sql(ctx, "postgres", "postgres", "", fmt.Sprintf("ALTER DATABASE %s CONNECTION LIMIT %d;", quoted(d.Physical()), a.Limit))
	return err
}
