// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"fmt"
	"strings"
	"testing"
)

func TestWordPressChangeRequest(t *testing.T) {
	const upload = "0b0e8a52-7c0c-4a53-9d5c-0c5c5f1f5a11"
	in, _, ok := ParseCheck([]byte(`{"source":"wordpress","changes":[{"kind":"core","action":"update"},{"kind":"plugin","id":"shop","action":"add","activate":true},{"kind":"theme","uploadId":"`+upload+`","action":"add"},{"kind":"plugin","id":"hello.php","action":"remove"}]}`), true)
	if !ok || len(in.Changes) != 4 || in.Changes[2].Upload != upload || !in.Changes[1].Activate {
		t.Fatalf("%v %+v", ok, in)
	}
	if in, _, ok = ParseCheck([]byte(`{"source":"wordpress","mode":"managed"}`), true); !ok || in.Mode != "managed" {
		t.Fatalf("%v %+v", ok, in)
	}
	one := func(rows ...string) string {
		return `{"source":"wordpress","changes":[` + strings.Join(rows, ",") + `]}`
	}
	update, activate := `{"kind":"plugin","id":"shop","action":"update"}`, `{"kind":"plugin","id":"shop","action":"activate"}`
	if _, _, ok = ParseCheck([]byte(one(update, activate)), true); !ok {
		t.Error("an update and its activation do not fit together")
	}
	many := []string{}
	for i := range maxPartChanges + 1 {
		many = append(many, fmt.Sprintf(`{"kind":"plugin","id":"p%d","action":"update"}`, i))
	}
	for name, body := range map[string]string{
		"nothing":         `{"source":"wordpress"}`,
		"both":            `{"source":"wordpress","mode":"managed","changes":[` + update + `]}`,
		"no change":       one(),
		"too many":        one(many...),
		"another mode":    `{"source":"wordpress","mode":"project"}`,
		"a preset":        `{"source":"wordpress","preset":"wordpress"}`,
		"own title":       one(`{"kind":"plugin","id":"shop","action":"add","title":"x"}`),
		"own version":     one(`{"kind":"plugin","id":"shop","action":"add","version":"1"}`),
		"a path":          one(`{"kind":"plugin","id":"../x","action":"remove"}`),
		"hidden":          one(`{"kind":"plugin","id":".x","action":"remove"}`),
		"no slug":         one(`{"kind":"plugin","id":"Hello World","action":"add"}`),
		"core removed":    one(`{"kind":"core","action":"remove"}`),
		"core with name":  one(`{"kind":"core","id":"x","action":"update"}`),
		"theme off":       one(`{"kind":"theme","id":"dawn","action":"deactivate"}`),
		"two themes":      one(`{"kind":"theme","id":"dawn","action":"activate"}`, `{"kind":"theme","id":"dusk","action":"add","activate":true}`),
		"twice":           one(update, update),
		"on and off":      one(activate, `{"kind":"plugin","id":"shop","action":"deactivate"}`),
		"update and gone": one(update, `{"kind":"plugin","id":"shop","action":"remove"}`),
		"update by ZIP":   one(`{"kind":"plugin","uploadId":"` + upload + `","action":"update"}`),
		"ZIP with name":   one(`{"kind":"plugin","id":"shop","uploadId":"` + upload + `","action":"add"}`),
		"update and on":   one(`{"kind":"plugin","id":"shop","action":"update","activate":true}`),
		"unknown":         one(`{"kind":"plugin","id":"shop","action":"add","more":1}`),
		"twice a field":   one(`{"kind":"plugin","id":"shop","id":"other","action":"add"}`),
	} {
		if _, _, ok := ParseCheck([]byte(body), true); ok {
			t.Error("accepted", name)
		}
	}
	if _, _, ok := ParseCheck([]byte(one(update)), false); ok {
		t.Error("a new site has no changes")
	}
}
