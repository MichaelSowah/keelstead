// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package mysql

import (
	"bytes"
	"compress/gzip"
	"context"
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
		"INSERT INTO ~t~ VALUES ('x');\nCREATE DEFINER=~a~@~b~ PROCEDURE \n":                                                              "INSERT INTO ~t~ VALUES ('x');\nCREATE DEFINER=~a~@~b~ PROCEDURE \n",
		long: long,
	} {
		var out bytes.Buffer
		if err := rewrite(&out, strings.NewReader(mark(in))); err != nil || out.String() != mark(want) {
			t.Errorf("%.200s\n%.200s\n%v", in, out.String(), err)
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
