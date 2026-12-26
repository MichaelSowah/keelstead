// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package mysql

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/database"
	"github.com/keelstead/keelstead/internal/site"
)

func (l lab) export(d site.Database) (string, error) {
	l.Helper()
	f, err := os.Create(filepath.Join(l.TempDir(), "export"))
	l.must(err)
	defer f.Close()
	if err = Export(l.ctx, d, f, f); err != nil {
		return "", err
	}
	return text(l.T, f), nil
}

// An export works in a database with another name, whether the original is
// still there or not, and never reaches the original.
func TestExportUnderAnotherName(t *testing.T) {
	l := newLab(t)
	d := l.database(named("shop"))
	l.allowed(d, d.Role(true), l.ddl, "CREATE TABLE shop(id int PRIMARY KEY, n int); INSERT INTO shop VALUES (1,5); CREATE TABLE `order`(n int); CREATE TABLE log(n int);"+`
delimiter ;;
CREATE FUNCTION twice(a int) RETURNS int DETERMINISTIC RETURN a*2;;
CREATE FUNCTION `+"`count`"+`(a int) RETURNS int DETERMINISTIC RETURN a+100;;
CREATE PROCEDURE summary() SELECT n FROM shop.facts;;
CREATE PROCEDURE both_names() SELECT shop.n+(SELECT MAX(n) FROM shop.facts) FROM shop;;
CREATE PROCEDURE words() BEGIN INSERT INTO shop.order VALUES (shop.count(1)); INSERT INTO shop.log(n) SELECT n FROM shop.order; SELECT n AS log FROM shop.log; CALL shop.summary(); END;;
CREATE TRIGGER doubled BEFORE INSERT ON shop.facts FOR EACH ROW SET NEW.n=shop.twice(NEW.n);;
CREATE VIEW seen AS SELECT shop.twice(shop.n) AS n FROM shop;;
SET sql_mode='ANSI_QUOTES';;
CREATE PROCEDURE ansi() SELECT 'shop.facts', COUNT(*) FROM "shop"."facts";;
delimiter ;`, "")
	copied, err := l.export(d)
	l.must(err)
	l.allowed(d, d.Role(false), l.app, "CALL summary(); INSERT INTO facts(n) VALUES (1000)", "42")
	use := func(name string) {
		t.Helper()
		to := l.database(named(name))
		l.allowed(to, to.Role(true), l.ddl, copied, "")
		l.allowed(to, to.Role(false), l.app, "INSERT INTO facts(n) VALUES (4); SELECT SUM(n) FROM facts; CALL both_names(); SELECT n FROM seen; CALL ansi(); DELETE FROM facts WHERE n=8; CALL words()", "50\n47\n10\nshop.facts\t2\n101\n42")
	}
	use("elsewhere")
	l.allowed(d, d.Role(false), l.app, "SELECT SUM(n) FROM facts", "2042")
	l.allowed(d, d.Role(false), l.app, "SELECT COUNT(*) FROM `order`", "0")
	l.clean(d)
	use("later")
	if strings.Contains(l.admin("SHOW DATABASES"), "shop\n") {
		t.Error("the original is still there")
	}
}

// What cannot be moved safely is refused before any row is copied, and the
// answer names it.
func TestExportObstacles(t *testing.T) {
	l := newLab(t)
	d := l.database(named("shop"))
	l.allowed(d, d.Role(true), l.ddl, "CREATE FUNCTION shop.version() RETURNS int DETERMINISTIC RETURN 7;", "")
	for i, c := range []struct{ make, use, want, code, object string }{
		{"PROCEDURE it() SELECT shop.n FROM facts AS shop, shop.facts", "", "", database.OwnName, "procedure it"},
		{"PROCEDURE it() BEGIN SET @q='SELECT n FROM shop.facts'; PREPARE cmd FROM @q; EXECUTE cmd; DEALLOCATE PREPARE cmd; END", "CALL it()", "42", database.OwnName, "procedure it"},
		{"PROCEDURE it(db text) BEGIN SET @q=CONCAT('SELECT n FROM ', db, '.facts'); PREPARE cmd FROM @q; EXECUTE cmd; DEALLOCATE PREPARE cmd; END", "CALL it('shop')", "42", database.BuiltName, "procedure it"},
		// Without the name these would be MySQL's own function, and a list.
		{"PROCEDURE it() SELECT shop.version()", "CALL it()", "7", database.SameName, "procedure it"},
		{"VIEW it AS SELECT shop.version() AS n", "SELECT n FROM it", "7", database.SameName, "view it"},
		{"PROCEDURE it() WITH facts AS (SELECT 1 AS n) SELECT n FROM shop.facts", "CALL it()", "42", database.SameName, "procedure it"},
	} {
		l.allowed(d, d.Role(true), l.ddl, "delimiter ;;\nCREATE "+c.make+";;\ndelimiter ;\n"+c.use, c.want)
		path := filepath.Join(t.TempDir(), "export")
		f, err := os.Create(path)
		l.must(err)
		err = Export(l.ctx, d, f, f)
		var o *database.Obstacle
		if !errors.As(err, &o) || o.Code != c.code || o.Object != c.object {
			t.Error(i, "wrong answer:", err)
		}
		if info, _ := f.Stat(); info.Size() > 0 {
			t.Error(i, "copied something first")
		}
		f.Close()
		kind, _, _ := strings.Cut(c.make, " ")
		l.allowed(d, d.Role(true), l.ddl, "DROP "+kind+" it", "")
	}
	// Nothing uses the function, so the rest can go.
	if _, err := l.export(d); err != nil {
		t.Error(err)
	}
	if n := l.sessions("root"); n != "1" {
		t.Error("sessions left:", n)
	}
}
