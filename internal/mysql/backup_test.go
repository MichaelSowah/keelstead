// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package mysql

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/database"
)

func TestRewrite(t *testing.T) {
	mark := func(s string) string { return strings.ReplaceAll(s, "~", "`") }
	// Longer than any buffer, with the words of a statement where one ends.
	long := "INSERT INTO ~t~ VALUES ('" + strings.Repeat("x", 64<<10-25) + "CREATE DEFINER=~a~@~b~ PROCEDURE " + strings.Repeat("y", 200<<10) + "');\n"
	for in, want := range map[string]string{
		"DELIMITER ;;\nCREATE DEFINER=~a_b~@~localhost~ PROCEDURE ~p~()\nBEGIN\nCREATE DEFINER=~a~@~b~ PROCEDURE \nEND ;;\nDELIMITER ;\n": "DELIMITER ;;\nCREATE PROCEDURE ~p~()\nBEGIN\nCREATE DEFINER=~a~@~b~ PROCEDURE \nEND ;;\nDELIMITER ;\n",
		"DELIMITER ;;\n/*!50003 CREATE*/ /*!50017 DEFINER=~a~@~localhost~*/ /*!50003 TRIGGER ~t1~ BEFORE":                                 "DELIMITER ;;\n/*!50003 CREATE*/ /*!50003 TRIGGER ~t1~ BEFORE",
		"/*!50001 CREATE ALGORITHM=UNDEFINED */\n/*!50013 DEFINER=~a~@~localhost~ SQL SECURITY INVOKER */\n":                              "/*!50001 CREATE ALGORITHM=UNDEFINED */\n/*!50013 SQL SECURITY INVOKER */\n",
		"/*!50003 SET sql_mode = '' */ ;\nALTER DATABASE ~shop~ CHARACTER SET latin1 COLLATE latin1_bin ;\n":                              "/*!50003 SET sql_mode = '' */ ;\nALTER DATABASE CHARACTER SET latin1 COLLATE latin1_bin ;\n",
		"DELIMITER ;;\nCREATE DEFINER=\"a\"@\"localhost\" PROCEDURE \"p\"()\n":                                                            "DELIMITER ;;\nCREATE PROCEDURE \"p\"()\n",
		"INSERT INTO ~t~ VALUES ('x');\nCREATE DEFINER=~a~@~b~ PROCEDURE \n":                                                              "INSERT INTO ~t~ VALUES ('x');\nCREATE DEFINER=~a~@~b~ PROCEDURE \n",
		long: long,
	} {
		var out bytes.Buffer
		if err := rewrite(&out, strings.NewReader(mark(in)), ""); err != nil || out.String() != mark(want) {
			t.Errorf("%.200s\n%.200s\n%v", in, out.String(), err)
		}
	}
}

func TestRename(t *testing.T) {
	const head = "-- MySQL dump 10.13  Distrib 8.0.46\n--\n-- Host: localhost    Database: shop\n-- ---\n"
	table := func(name string) string { return "CREATE TABLE `" + name + "` (\n  `id` int\n);\n" }
	body := func(mode, text string) string {
		return "/*!50003 SET sql_mode              = '" + mode + "' */ ;\nDELIMITER ;;\n" + text + " ;;\nDELIMITER ;\n"
	}
	procedure := func(text string) string { return body("", "CREATE PROCEDURE `p`()\n"+text) }
	run := func(text string) string {
		return procedure("BEGIN SET @q=" + text + "; PREPARE s FROM @q; EXECUTE s; END")
	}
	// One procedure runs the text that another one gives it, or counts tables.
	runs := body("", "CREATE PROCEDURE `run`(q text)\nBEGIN SET @q=q; PREPARE s FROM @q; EXECUTE s; END")
	counts := body("", "CREATE PROCEDURE `counts`(db text)\nSELECT COUNT(*) FROM information_schema.tables WHERE table_schema=db")
	for name, c := range map[string][2]string{
		"table":            {procedure("SELECT * FROM shop.items"), procedure("SELECT * FROM copy.items")},
		"quoted":           {procedure("SELECT `shop`.`items`.id FROM `shop` . `items`"), procedure("SELECT `copy`.`items`.id FROM `copy` . `items`")},
		"list":             {procedure("SELECT 1 FROM a, shop.items, shop.more"), procedure("SELECT 1 FROM a, copy.items, copy.more")},
		"text and comment": {procedure("-- shop.items\nSELECT 'shop.items', \"it's shop.items\", 'a\\' shop.items' /* shop.items */ # shop.items\nFROM shop.items"), procedure("-- shop.items\nSELECT 'shop.items', \"it's shop.items\", 'a\\' shop.items' /* shop.items */ # shop.items\nFROM copy.items")},
		"variable":         {procedure("SET @shop.items=1, @`shop`.x=2"), procedure("SET @shop.items=1, @`shop`.x=2")},
		"similar names":    {procedure("SELECT * FROM myshop.items, shop2.items, a.shop.items, Shop.items"), procedure("SELECT * FROM myshop.items, shop2.items, a.shop.items, Shop.items")},
		"another table":    {procedure("SELECT shop.id, shop.name FROM shop ORDER BY shop.id"), procedure("SELECT shop.id, shop.name FROM shop ORDER BY shop.id")},
		"alias":            {procedure("SELECT shop.id FROM shop.items AS shop"), procedure("SELECT shop.id FROM copy.items AS shop")},
		"same table":       {procedure("INSERT INTO shop.shop(id) VALUES (1) ON DUPLICATE KEY UPDATE shop.id=2"), procedure("INSERT INTO copy.shop(id) VALUES (1) ON DUPLICATE KEY UPDATE shop.id=2")},
		"part of a time":   {procedure("SELECT EXTRACT(YEAR FROM shop.made) FROM shop"), procedure("SELECT EXTRACT(YEAR FROM shop.made) FROM shop")},
		"function":         {procedure("SELECT shop.twice(shop.id) FROM shop"), procedure("SELECT copy.twice(shop.id) FROM shop")},
		"ANSI":             {body("ANSI_QUOTES", `CREATE PROCEDURE "p"() SELECT 'a' FROM "shop"."items"`), body("ANSI_QUOTES", `CREATE PROCEDURE "p"() SELECT 'a' FROM "copy"."items"`)},
		"no backslash":     {body("NO_BACKSLASH_ESCAPES", `CREATE PROCEDURE p() SELECT '\' FROM shop.items`), body("NO_BACKSLASH_ESCAPES", `CREATE PROCEDURE p() SELECT '\' FROM copy.items`)},
		"trigger":          {body("", "/*!50003 CREATE*/ /*!50003 TRIGGER `t` BEFORE INSERT ON `items` FOR EACH ROW SET NEW.n=shop.twice(1) */"), body("", "/*!50003 CREATE*/ /*!50003 TRIGGER `t` BEFORE INSERT ON `items` FOR EACH ROW SET NEW.n=copy.twice(1) */")},
		"view":             {"/*!50001 VIEW `v` AS select `shop`.`twice`(`shop`.`items`) AS `n`,'a\nshop.x' AS `x` from `shop` */;\n", "/*!50001 VIEW `v` AS select `copy`.`twice`(`shop`.`items`) AS `n`,'a\nshop.x' AS `x` from `shop` */;\n"},
		"rows":             {"INSERT INTO `t` VALUES ('shop.items');\n-- shop.items\n", "INSERT INTO `t` VALUES ('shop.items');\n-- shop.items\n"},
		"not run":          {procedure("SELECT 'shop.items is a name', CONCAT(a,'.',b)"), procedure("SELECT 'shop.items is a name', CONCAT(a,'.',b)")},
		"own name asked":   {run("CONCAT('SELECT 1 FROM ', DATABASE(), '.items, `', SCHEMA( ), '`.`items`')"), run("CONCAT('SELECT 1 FROM ', DATABASE(), '.items, `', SCHEMA( ), '`.`items`')")},
		"table as text":    {run("CONCAT('SELECT id FROM shop WHERE id=', a, ' AND b=', c, '.50')"), run("CONCAT('SELECT id FROM shop WHERE id=', a, ' AND b=', c, '.50')")},
		"another name":     {run("CONCAT('SELECT 1 FROM myshop', '.items')"), run("CONCAT('SELECT 1 FROM myshop', '.items')")},
		"gives own name":   {runs + procedure("CALL run(CONCAT('SELECT 1 FROM ', DATABASE(), '.items'))") + counts + procedure("CALL counts(DATABASE())"), runs + procedure("CALL run(CONCAT('SELECT 1 FROM ', DATABASE(), '.items'))") + counts + procedure("CALL counts(DATABASE())")},
		"gives a table":    {runs + procedure("CALL run(CONCAT('DELETE FROM ', a, ' WHERE id=1'))"), runs + procedure("CALL run(CONCAT('DELETE FROM ', a, ' WHERE id=1'))")},
		"only a value":     {runs + counts + procedure("SELECT id, CONCAT(first,'.',last) FROM items WHERE source='shop'"), runs + counts + procedure("SELECT id, CONCAT(first,'.',last) FROM items WHERE source='shop'")},
		"names a schema":   {procedure("SELECT 1 FROM information_schema.tables WHERE table_schema=DATABASE() AND table_name='shops'"), procedure("SELECT 1 FROM information_schema.tables WHERE table_schema=DATABASE() AND table_name='shops'")},
	} {
		var out bytes.Buffer
		if err := rename(&out, strings.NewReader(head+table("items")+c[0]), "copy"); err != nil || out.String() != head+table("items")+c[1] {
			t.Errorf("%s: %v\n%s", name, err, out.String())
		}
		out.Reset()
		if err := rename(&out, strings.NewReader(head+c[0]), "shop"); err != nil || out.String() != head+c[0] {
			t.Errorf("%s: changed under its own name: %v", name, err)
		}
	}
	for name, text := range map[string]string{
		"table or alias":     procedure("SELECT shop.id FROM shop, shop.items"),
		"run as text":        procedure("SET @q='SELECT * FROM shop.items'; PREPARE s FROM @q"),
		"in parts":           run("CONCAT('SELECT 1 FROM ', 'shop', '.items')"),
		"split":              run("CONCAT('SELECT 1 FROM sh', 'op.items')"),
		"split by bars":      run("'SELECT 1 FROM sh' || 'op' || '.items'"),
		"end of a part":      run("CONCAT('SELECT 1 FROM `shop', a)"),
		"escaped":            run(`'SELECT 1 FROM\nshop.items'`),
		"text in text":       run("'SELECT 1 FROM t WHERE table_schema=''shop'' AND 1'"),
		"variable":           run("CONCAT('SELECT 1 FROM ', a, '.items')"),
		"quoted":             run("CONCAT('SELECT 1 FROM `', a, '`.`items`')"),
		"only the sign":      run("CONCAT('SELECT 1 FROM ', a, '.', b)"),
		"spaces":             run("CONCAT('SELECT 1 FROM ', a, ' . items')"),
		"empty part":         run("CONCAT(a, '', '.items')"),
		"handed over":        run("a") + body("", "CREATE PROCEDURE `p`() CALL run('shop.items')"),
		"in advance":         body("", "CREATE PROCEDURE `p`() CALL run(CONCAT('shop', '.items'))") + run("a"),
		"asks by name":       procedure("SELECT 1 FROM information_schema.tables WHERE table_schema='shop'"),
		"view by name":       "/*!50001 VIEW `p` AS select 1 from `information_schema`.`TABLES` where (`TABLE_SCHEMA` = 'shop') */;\n",
		"asks in parts":      procedure("SELECT 1 FROM information_schema.tables WHERE table_schema=CONCAT('sh','op')"),
		"asks side by side":  procedure("SELECT 1 FROM information_schema.tables WHERE table_schema IN ('a','sh' 'op')"),
		"asks by variable":   procedure("BEGIN DECLARE a text DEFAULT 'shop'; SELECT 1 FROM information_schema.tables WHERE table_schema=a; END"),
		"asks by two":        procedure("BEGIN DECLARE a text DEFAULT 'op'; DECLARE b text DEFAULT 'sh'; SELECT 1 FROM information_schema.tables WHERE table_schema=CONCAT(b,a); END"),
		"view in parts":      "/*!50001 VIEW `p` AS select 1 from `information_schema`.`TABLES` where (`TABLE_SCHEMA` = concat('sh','op')) */;\n",
		"asks another":       counts + procedure("CALL counts('shop')"),
		"asks another later": procedure("CALL counts(CONCAT('sh','op'))") + counts,
		"gives a variable":   runs + procedure("BEGIN DECLARE a text DEFAULT 'shop'; CALL run(CONCAT('SELECT 1 FROM ', a, '.items')); END"),
		"gives two":          procedure("BEGIN DECLARE a text DEFAULT 'sh'; DECLARE b text DEFAULT 'op'; CALL run(CONCAT('SELECT 1 FROM ', a, b, '.items')); END") + runs,
		"gives an argument":  runs + procedure("CALL run(CONCAT('SELECT 1 FROM ', a, '.items'))"),
		"keeps the name":     procedure("SET @db='shop'") + runs,
		"returns the name":   body("", "CREATE FUNCTION `p`() RETURNS text RETURN 'shop'") + runs,
		"gives it back":      body("", "CREATE PROCEDURE `p`(OUT a text) SET a='shop'") + runs,
		"list as text":       run("'SHOW TABLES FROM shop LIKE ''i%'''"),
		"list of tables":     procedure("SHOW TABLES FROM shop"),
		"whole database":     procedure("ALTER DATABASE shop COLLATE utf8mb4_bin"),
		"never ends":         "DELIMITER ;;\nCREATE PROCEDURE `p`() SELECT 1 FROM shop.items",
	} {
		// The table comes later than a trigger on another one.
		if err := rename(io.Discard, strings.NewReader(head+text+table("items")), "copy"); err == nil || name != "never ends" && !strings.Contains(err.Error(), "p ") {
			t.Error("accepted", name, err)
		}
	}
}

func TestUnname(t *testing.T) {
	const head = "-- MySQL dump 10.13  Distrib 8.0.46\n--\n-- Host: localhost    Database: shop\n-- ---\nCREATE TABLE `items` (\n"
	body := func(text string) string {
		return head + "DELIMITER ;;\n" + strings.ReplaceAll(text, "~", "`") + " ;;\nDELIMITER ;\n"
	}
	builtIn := func(name string) (bool, error) { return name == "version" || name == "log", nil }
	const p, trigger = "CREATE PROCEDURE ~p~() ", "/*!50003 CREATE*/ /*!50003 TRIGGER ~p~ BEFORE UPDATE ON ~items~ FOR EACH ROW "
	for in, want := range map[string]string{
		p + "SELECT shop.items.id FROM ~shop~ . ~items~":                                         p + "SELECT ~items~.id FROM   ~items~",
		p + "SELECT * FROM shop.order, shop/* a */./* b */more":                                  p + "SELECT * FROM ~order~, /* a *//* b */~more~",
		p + "INSERT INTO shop.log(id) SELECT n FROM shop.log":                                    p + "INSERT INTO ~log~(id) SELECT n FROM ~log~",
		p + "BEGIN CALL shop.version(); SELECT shop.left(a,1), EXTRACT(DAY FROM shop.d(a)); END": p + "BEGIN CALL ~version~(); SELECT ~left~(a,1), EXTRACT(DAY FROM ~d~(a)); END",
		p + "SELECT 'shop.items', shop.n FROM shop":                                              p + "SELECT 'shop.items', shop.n FROM shop",
		p + "SELECT COUNT(*) AS items FROM shop.items":                                           p + "SELECT COUNT(*) AS items FROM ~items~",
		p + "SELECT n items, m FROM shop.items AS items JOIN shop.more":                          p + "SELECT n items, m FROM ~items~ AS items JOIN ~more~",
		p + "SELECT o.items FROM a, items, shop.items, items.b":                                  p + "SELECT o.items FROM a, items, ~items~, items.b",
		p + "BEGIN SELECT 1 FROM (SELECT 1) items; SELECT 1 FROM shop.items; END":                p + "BEGIN SELECT 1 FROM (SELECT 1) items; SELECT 1 FROM ~items~; END",
		p + "SELECT 1 FROM shop.tables, information_schema.tables":                               p + "SELECT 1 FROM ~tables~, information_schema.tables",
		trigger + "INSERT INTO shop.new VALUES (NEW.id)":                                         trigger + "INSERT INTO ~new~ VALUES (NEW.id)",
	} {
		var out bytes.Buffer
		if err := unname(&out, strings.NewReader(body(in)), builtIn); err != nil || out.String() != body(want) {
			t.Errorf("%s: %v\n%s", in, err, out.String())
		}
	}
	for in, code := range map[string]string{
		p + "SELECT shop.version()":                                                         database.SameName,
		p + "SELECT ~shop~.~LOG~(1), 'a'":                                                   database.SameName,
		p + "SELECT TRIM(1 FROM shop.version())":                                            database.SameName,
		p + "WITH items AS (SELECT 1) SELECT 1 FROM shop.items":                             database.SameName,
		p + "WITH a AS (SELECT 1), items(n, m) AS (SELECT 1, (2)) SELECT 1 FROM shop.items": database.SameName,
		p + "SELECT 1 FROM shop.items WHERE 1 IN (SELECT 1 FROM (SELECT 1) AS items)":       database.SameName,
		p + "SELECT 1 FROM shop.items, (SELECT 1) items":                                    database.SameName,
		p + "SELECT 1 FROM shop.items JOIN more items ON 1":                                 database.SameName,
		p + "SELECT 1 FROM shop.items JOIN shop.more AS Items ON 1":                         database.SameName,
		p + "SELECT shop.tables.n FROM shop.tables, information_schema.tables":              database.SameName,
		trigger + "SET @a=(SELECT shop.new.id FROM shop.new)":                               database.SameName,
		p + "SELECT shop.id FROM shop, shop.items":                                          database.OwnName,
		p + "SHOW TABLES FROM shop":                                                         database.OwnName,
		p + "BEGIN SET @q='SELECT 1 FROM shop.items'; PREPARE s FROM @q; END":               database.OwnName,
		p + "BEGIN SET @q=CONCAT('SELECT 1 FROM ', a, '.items'); PREPARE s FROM @q; END":    database.BuiltName,
	} {
		var o *database.Obstacle
		if err := unname(io.Discard, strings.NewReader(body(in)), builtIn); !errors.As(err, &o) || o.Code != code || !strings.HasSuffix(o.Object, " p") {
			t.Errorf("%s: %v", in, err)
		}
	}
	// Nobody may get a file with the name because it was not recognized.
	if err := unname(io.Discard, strings.NewReader("-- MySQL dump 10.13\n"), builtIn); err == nil {
		t.Error("accepted a dump of an unknown database")
	}
}

// Many parts that almost make a long name take no longer than any others.
func TestRenameParts(t *testing.T) {
	name := strings.Repeat("a", 60) + "b"
	text := "-- MySQL dump 10.13\n-- Host: localhost    Database: " + name + "\nDELIMITER ;;\nCREATE PROCEDURE `p`() SELECT 'a', x, 'aa', x, 'aaa' FROM information_schema.tables ;;\nDELIMITER ;\n"
	if err := rename(io.Discard, strings.NewReader(text), "copy"); err != nil {
		t.Error(err)
	}
	if err := rename(io.Discard, strings.NewReader(strings.Replace(text, "'aa'", "'aab'", 1)), "copy"); err == nil {
		t.Error("accepted all parts of the name")
	}
}

// In a trigger, NEW and OLD are rows, also when the database has that name.
func TestRenameRows(t *testing.T) {
	for _, from := range []string{"new", "old"} {
		head := "-- MySQL dump 10.13\n-- Host: localhost    Database: " + from + "\nCREATE TABLE `items` (\n"
		text := func(name, more string) string {
			return "DELIMITER ;;\n/*!50003 CREATE*/ /*!50003 TRIGGER `t` BEFORE UPDATE ON `items` FOR EACH ROW BEGIN SET NEW.n=ROW.n+`ROW`.n; INSERT INTO DB.items(n) VALUES (ROW.n); SET @a=DB.twice(ROW.n), @b=EXTRACT(DAY FROM ROW.at); " + more + "END */;;\nDELIMITER ;\n"
		}
		named := func(name, more string) string {
			return head + strings.NewReplacer("ROW.", from+".", "`ROW`.", "`"+from+"`.", "DB.", name+".").Replace(text(name, more))
		}
		var out bytes.Buffer
		if err := rename(&out, strings.NewReader(named(from, "")), "copy"); err != nil || out.String() != named("copy", "") {
			t.Errorf("%s: %v\n%s", from, err, out.String())
		}
		if err := rename(io.Discard, strings.NewReader(named(from, "SELECT 1 INTO @c FROM a, DB.items; ")), "copy"); err == nil || !strings.Contains(err.Error(), "trigger t ") {
			t.Error("accepted a table that looks like a row:", err)
		}
	}
}

func TestReadBack(t *testing.T) {
	pack := func(s string) []byte {
		var b bytes.Buffer
		z := gzip.NewWriter(&b)
		z.Write([]byte(s))
		z.Close()
		return b.Bytes()
	}
	whole := pack("-- MySQL dump 10.13\n" + strings.Repeat("INSERT;\n", 9000) + "-- Dump completed\n")
	if err := readBack(t.Context(), bytes.NewReader(whole)); err != nil {
		t.Fatal(err)
	}
	for name, b := range map[string][]byte{"cut": whole[:len(whole)-1], "stopped": pack("-- MySQL dump 10.13\nINSERT;\n"), "other": pack("PGDMP\n-- Dump completed\n"), "in a row": pack("-- MySQL dump 10.13\nx -- Dump completed\n"), "none": nil} {
		if readBack(t.Context(), bytes.NewReader(b)) == nil {
			t.Error("accepted", name)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := readBack(ctx, bytes.NewReader(whole)); err != context.Canceled {
		t.Error(err)
	}
}

func TestMaskStatements(t *testing.T) {
	rules := database.MaskRules{{Table: "people", Column: "id", Action: "keep"}, {Table: "people", Column: "Mail", Action: "email"}, {Table: "people", Column: "at", Action: "keep"}, {Table: "kept", Column: "at", Action: "keep"}}
	valid := `[["people","id",1,0],["people","Mail",1,0],["people","at",1,1],["kept","at",1,1]]`
	got, err := maskStatements(rules, valid)
	if err != nil || !strings.Contains(got, "UPDATE `people` SET `Mail`=CONCAT(LOWER(HEX(RANDOM_BYTES(16))),'@example.invalid'),`at`=`at`;") || strings.Contains(got, "`id`") || strings.Contains(got, "`kept`") || !strings.HasPrefix(got, "SET SESSION sql_mode='STRICT_ALL_TABLES'; START TRANSACTION; ") {
		t.Fatal(got, err)
	}
	for _, v := range []string{`[]`, strings.Replace(valid, `"Mail",1`, `"Mail",0`, 1), strings.Replace(valid, "Mail", "mail", 1), strings.Replace(valid, `"at",1,1],["kept"`, `"at",null,1],["kept"`, 1)} {
		if _, err := maskStatements(rules, v); err == nil {
			t.Error("accepted", v)
		}
	}
}
