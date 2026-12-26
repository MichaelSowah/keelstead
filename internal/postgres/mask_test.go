// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package postgres

import (
	"strings"
	"testing"
)

func TestMaskPolicy(t *testing.T) {
	for _, v := range []string{`[]`, `{}`, `[{"table":"items","column":"private","action":"copy"}]`, `[{"table":"a.b","column":"name","action":"keep"}]`, `[{"table":"items","column":"name","action":"keep"},{"table":"items","column":"name","action":"null"}]`, `[{"table":"items","column":"name","action":"keep","sql":""}]`} {
		if _, err := ParseMask([]byte(v)); err == nil {
			t.Fatal("accepted invalid policy", v)
		}
	}
	r, err := ParseMask([]byte(`[{"table":"items","column":"id","action":"keep"},{"table":"items","column":"customer","action":"email"},{"table":"items","column":"details","action":"null"}]`))
	if err != nil {
		t.Fatal(err)
	}
	rules, err := r.For("shop", []string{"shop"})
	if err != nil {
		t.Fatal(err)
	}
	valid := `[["public","items","id","r",false],["public","items","customer","r",false],["public","items","details","r",false]]`
	for _, v := range []string{`[]`, strings.Replace(valid, "public", "private", 1), strings.Replace(valid, "false", "true", 1), strings.Replace(valid, "details", "added", 1), strings.Replace(valid, `"r"`, `"m"`, 1)} {
		if _, err := rules.statements(v); err == nil {
			t.Fatal("accepted unsupported or changed schema", v)
		}
	}
	stmt, err := rules.statements(valid)
	if err != nil || !strings.Contains(stmt, "statement_timeout=21600000;") || !strings.Contains(stmt, "@example.invalid") || strings.Contains(stmt, `"id"=`) || !strings.Contains(stmt, `"details"=NULL`) {
		t.Fatal(stmt, err)
	}
}

// A site with several databases names each one. A file from before still
// works for a site with one.
func TestMaskNamesTheDatabase(t *testing.T) {
	const rules = `[{"table":"items","column":"id","action":"keep"}]`
	for raw, want := range map[string]map[string]int{
		rules:                                   {"shop": 1},
		`{"shop":` + rules + `}`:                {"shop": 1},
		`{"shop":` + rules + `,"analytics":[]}`: {"shop": 1, "analytics": 0},
	} {
		m, err := ParseMask([]byte(raw))
		if err != nil {
			t.Fatal(raw, err)
		}
		var names []string
		for name := range want {
			names = append(names, name)
		}
		for name, n := range want {
			if got, err := m.For(name, names); err != nil || len(got) != n {
				t.Error(raw, name, got, err)
			}
		}
	}
	for raw, names := range map[string][]string{
		rules:                                   {"shop", "analytics"},
		`{"shop":` + rules + `}`:                {"shop", "analytics"},
		`{"shop":` + rules + `,"analytics":[]}`: {"shop"},
	} {
		m, err := ParseMask([]byte(raw))
		if err != nil {
			t.Fatal(raw, err)
		}
		if _, err = m.For("shop", names); err == nil {
			t.Error("accepted", raw, names)
		}
	}
	for _, raw := range []string{`{}`, `{"Shop":` + rules + `}`, `{"shop":` + rules + `,"shop":` + rules + `}`, `{"shop":null}`, `{"shop":[{"table":"items","column":"id","action":"copy"}]}`, `null`, `[]`, rules + rules} {
		if _, err := ParseMask([]byte(raw)); err == nil {
			t.Error("accepted", raw)
		}
	}
}
