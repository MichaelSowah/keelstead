// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inspect

import "testing"

func TestFewValues(t *testing.T) {
	for text, n := range map[string]int{
		``: 0, `{}`: 0, `{"a":1,"b":2}`: 0, `[]`: 1, `[1]`: 1, `[1,2,3]`: 3, `[{},{}]`: 2, `[null,null]`: 2,
		`{"a":["x,y","[,\"],"],"b":{"c":1,"d":[1,{"e":1,"f":2},3]}}`: 5,
		`["\\",1]`: 2, `["\\\",[",1]`: 2, `[[],[]]`: 4, `]}`: 0,
	} {
		if err := FewValues([]byte(text), n); err != nil {
			t.Error(text, err)
		}
		if n > 0 && FewValues([]byte(text), n-1) == nil {
			t.Error("missed one in", text)
		}
	}
}
