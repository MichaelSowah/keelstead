// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package mysql

import (
	"testing"

	"github.com/keelstead/keelstead/internal/site"
)

// A finished image makes its tables and views itself. Backups, copies and a
// change of the password work with them as with those of the owner.
func TestApplicationIsOwner(t *testing.T) {
	l := newLab(t)
	other := l.database(named("store"))
	d := named("shop")
	d.Owns = true
	l.database(d)
	l.healthy(d)
	app := d.Role(false)
	l.allowed(d, app, l.app, `CREATE TABLE posts(id int AUTO_INCREMENT PRIMARY KEY, t varchar(20)); ALTER TABLE posts ADD KEY(t); INSERT INTO posts(t) VALUES ('a');
CREATE OR REPLACE SQL SECURITY INVOKER VIEW seen AS SELECT t FROM posts; CREATE VIEW mine AS SELECT t FROM posts;
delimiter ;;
CREATE TRIGGER louder BEFORE INSERT ON posts FOR EACH ROW SET NEW.t=UPPER(NEW.t);;
CREATE PROCEDURE total() SELECT COUNT(*) FROM posts;;
delimiter ;`, "")
	l.refused(d, app, l.app, "CREATE USER other", "SELECT * FROM mysql.user", "CREATE DATABASE other", "GRANT SELECT ON *.* TO CURRENT_USER()", "SELECT * FROM store.facts",
		"CREATE DEFINER='root'@'localhost' VIEW v AS SELECT 1", "CREATE EVENT e ON SCHEDULE EVERY 1 DAY DO SELECT 1")
	l.refused(other, app, l.app, "SELECT 1")
	l.healthy(d)

	f, to := l.dump(d), named("shop_copy")
	to.Owns = true
	l.Cleanup(func() { l.clean(to) })
	l.must(CheckRestore(l.ctx, to, f.Name()))
	l.must(Restore(l.ctx, to, f.Name(), "app-password", "owner-password", false))
	l.must(InspectManaged(l.ctx, to, true))
	l.allowed(to, to.Role(false), "app-password", "INSERT INTO posts(t) VALUES ('b'); SELECT t FROM seen; SELECT t FROM mine; CALL total(); ALTER TABLE posts ADD more int", "a\nB\na\nB\n2")

	second := l.add(d, "shop_app_2", site.UserSecond, "second-password")
	l.healthy(d)
	l.allowed(d, second.Name, "second-password", "ALTER TABLE posts ADD more int; SELECT t FROM mine", "a")
	// Without the record the same rights are somebody's change.
	d.Owns = false
	if err := InspectManaged(l.ctx, d, true); err == nil {
		t.Fatal("accepted rights that Keelstead did not give")
	}
}
