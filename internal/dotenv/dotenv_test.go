// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package dotenv

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

func TestCases(t *testing.T) {
	raw, err := os.ReadFile("../../web/test/fixtures/dotenv.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases struct {
		Files []struct {
			Name, Text string
			Entries    []Entry
			Notes      []Note
		}
		Local []struct {
			Value string
			Own   bool
		}
	}
	if err := json.Unmarshal(raw, &cases); err != nil || len(cases.Files) < 25 || len(cases.Local) < 30 {
		t.Fatal(err, len(cases.Files), len(cases.Local))
	}
	for _, c := range cases.Files {
		entries, notes := Parse(c.Text)
		if !reflect.DeepEqual(entries, c.Entries) || !reflect.DeepEqual(notes, c.Notes) {
			t.Errorf("%s:\n got %+v %+v\nwant %+v %+v", c.Name, entries, notes, c.Entries, c.Notes)
		}
	}
	for _, c := range cases.Local {
		if Own(c.Value) != c.Own {
			t.Errorf("Own(%q) = %t", c.Value, !c.Own)
		}
	}
}
