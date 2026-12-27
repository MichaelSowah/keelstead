// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package postgres

import (
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/database"
)

func TestMaskPolicy(t *testing.T) {
	for _, v := range []string{`[]`, `{}`, `[{"table":"items","column":"private","action":"copy"}]`, `[{"table":"a.b","column":"name","action":"keep"}]`, `[{"table":"items","column":"name","action":"keep"},{"table":"items","column":"name","action":"null"}]`, `[{"table":"items","column":"name","action":"keep","sql":""}]`} {
		if _, err := database.ParseMask([]byte(v)); err == nil {
			t.Fatal("accepted invalid policy", v)
		}
	}
	r, err := database.ParseMask([]byte(`[{"table":"items","column":"id","action":"keep"},{"table":"items","column":"customer","action":"email"},{"table":"items","column":"details","action":"null"}]`))
	if err != nil {
		t.Fatal(err)
	}
	rules, err := r.For("shop", []string{"shop"})
	if err != nil {
		t.Fatal(err)
	}
	valid := `[["public","items","id","r",false],["public","items","customer","r",false],["public","items","details","r",false]]`
	for _, v := range []string{`[]`, strings.Replace(valid, "public", "private", 1), strings.Replace(valid, "false", "true", 1), strings.Replace(valid, "details", "added", 1), strings.Replace(valid, `"r"`, `"m"`, 1)} {
		if _, err := maskStatements(rules, v); err == nil {
			t.Fatal("accepted unsupported or changed schema", v)
		}
	}
	stmt, err := maskStatements(rules, valid)
	if err != nil || !strings.Contains(stmt, "statement_timeout=21600000;") || !strings.Contains(stmt, "@example.invalid") || strings.Contains(stmt, `"id"=`) || !strings.Contains(stmt, `"details"=NULL`) {
		t.Fatal(stmt, err)
	}
}
