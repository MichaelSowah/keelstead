// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package postgres

import (
	"testing"

	"github.com/keelstead/keelstead/internal/site"
)

// A finished image makes its tables itself. They belong to the owner, so that
// backups, copies, added users and removal work as for every other database.
func TestApplicationIsOwner(t *testing.T) {
	l := labUsers(t)
	other := l.database(named("store"))
	d := named("shop")
	d.Owns = true
	l.database(d)
	l.healthy(d)
	app := d.Role(false)
	l.allowed(d, app, l.app, `CREATE TABLE posts(id serial, t text); ALTER TABLE posts ADD n int; CREATE INDEX ON posts(t); INSERT INTO posts(t) VALUES ('a'); CREATE SCHEMA own; CREATE EXTENSION IF NOT EXISTS pgcrypto; CREATE TABLE gone(); DROP TABLE gone; SELECT tableowner FROM pg_tables WHERE tablename='posts'`, "shop_owner")
	l.refused(d, app, l.app, "CREATE ROLE other", "CREATE DATABASE other", "SELECT * FROM pg_authid", `SET ROLE "store_owner"`, `GRANT "shop_owner" TO "store_app"`, "COPY facts TO PROGRAM 'true'", "ALTER SYSTEM SET work_mem='1MB'")
	l.refused(other, app, l.app, "SELECT 1")
	l.healthy(d)

	// The owner reads them, and so does a backup and an added user.
	reader := l.add(d, "reader", site.UserRead, "read-password")
	l.allowed(d, app, l.app, "CREATE TABLE later(n int); INSERT INTO later VALUES (5)", "")
	l.allowed(d, reader.Name, "read-password", "SELECT n FROM later", "5")
	l.must(RemoveUser(l.ctx, d, reader, l.ddl))
	to, c := l.to("copy")
	to.Owns = true
	dump := l.dump(d)
	l.must(CheckRestore(l.ctx, to, dump, c))
	l.must(Restore(l.ctx, to, dump, l.app, l.ddl, c))
	l.healthy(to)
	l.allowed(to, to.Role(false), l.app, "ALTER TABLE posts ADD more int; SELECT t FROM posts", "a")

	// The password changes while a second login serves the site.
	second := l.add(d, "shop_app_2", site.UserSecond, "second-password")
	l.healthy(d)
	l.allowed(d, second.Name, "second-password", "ALTER TABLE posts ADD more int; SELECT current_user", "shop_owner")
	l.allowed(d, app, l.app, "ALTER ROLE shop_owner PASSWORD 'of-the-application'; ALTER ROLE shop_owner SET default_transaction_read_only=on; SELECT 1", "1")
	l.allowed(d, "shop_owner", "of-the-application", "SHOW default_transaction_read_only", "on")
	l.must(SetApplicationPassword(l.ctx, d, "new-application-password"))
	l.must(SetOwnerPassword(l.ctx, d, l.ddl))
	l.refused(d, "shop_owner", "of-the-application", "SELECT 1")
	l.allowed(d, "shop_owner", l.ddl, "SHOW default_transaction_read_only", "off")
	l.must(RemoveUser(l.ctx, d, second, l.ddl))
	l.must(Check(l.ctx, d, "new-application-password", l.ddl))
	l.must(InspectManaged(l.ctx, d, true))
	// Without the record the same rights are somebody's change.
	plain := d
	plain.Owns = false
	if err := InspectManaged(l.ctx, plain, true); err == nil {
		t.Fatal("accepted rights that Keelstead did not give")
	}

	l.must(Disable(l.ctx, d))
	l.must(Disable(l.ctx, d))
	if _, err := InspectRetired(l.ctx, d); err != nil {
		t.Fatal(err)
	}
	l.must(Remove(l.ctx, d))
	gone, c := l.to("retired")
	gone.Owns, c.Retired = true, true
	l.must(Restore(l.ctx, gone, dump, l.app, l.ddl, c))
	if _, err := InspectRetired(l.ctx, gone); err != nil {
		t.Fatal(err)
	}
	l.healthy(other)
}
