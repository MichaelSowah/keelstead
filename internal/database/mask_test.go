// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package database

import "testing"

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
