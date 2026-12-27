// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"strings"
	"testing"
)

func TestServingInput(t *testing.T) {
	digest := `"digest":"sha256:` + strings.Repeat("a", 64) + `"`
	confirm := `,"expectedRevision":1,"planDigest":"` + strings.Repeat("b", 64) + `"`
	for _, tc := range []struct {
		op, body string
		ok       bool
	}{
		{"runtime", `"port":3000,"healthPath":"/up","memoryMiB":512,"graceSeconds":60,"restart":true`, true},
		{"runtime", `"memoryMiB":512,"graceSeconds":1`, true},
		{"runtime", `"graceSeconds":30,"restart":true`, true},
		// Nothing to change, or a port that would wait unchecked.
		{"runtime", ``, false},
		{"runtime", `"restart":true`, false},
		{"runtime", `"port":3000`, false},
		{"runtime", `"healthPath":"/up","memoryMiB":512`, false},
		{"runtime", `"port":0,"restart":true`, false},
		{"runtime", `"port":65536,"restart":true`, false},
		{"runtime", `"port":"3000","restart":true`, false},
		{"runtime", `"healthPath":"","restart":true`, false},
		{"runtime", `"memoryMiB":127`, false},
		{"runtime", `"memoryMiB":65537`, false},
		{"runtime", `"graceSeconds":0`, false},
		{"runtime", `"graceSeconds":61`, false},
		{"runtime", `"graceSeconds":5,"restart":false`, false},
		{"runtime", `"graceSeconds":5,"digest":"x"`, false},
		{"update", digest, true},
		{"update", digest + `,"port":3000,"healthPath":"/up"`, true},
		{"update", digest + `,"port":70000`, false},
		{"update", digest + `,"memoryMiB":512`, false},
		{"launch", digest + `,"port":3000`, true},
		{"launch", digest + `,"graceSeconds":5`, false},
		{"launch", `"origin":"https://api.example.org","healthPath":"/up"`, true},
		{"launch", `"origin":"https://api.example.org","port":3000`, false},
		{"restart", `"port":3000`, false},
	} {
		ops := []string{tc.op}
		if tc.op == "runtime" || tc.op == "launch" {
			ops = append(ops, "stage-"+tc.op)
		}
		for _, op := range ops {
			if _, ok := ParseDeployment(op+"_preview", []byte("{"+tc.body+"}")); ok != tc.ok {
				t.Error(op, tc.body, ok)
			}
			if tc.body == "" {
				continue
			}
			if _, ok := ParseDeployment(op, []byte("{"+tc.body+confirm+"}")); ok != tc.ok {
				t.Error("confirm", op, tc.body, ok)
			}
		}
	}
}

func TestCapacityResult(t *testing.T) {
	f := ParseCapacity(CapacityResult(768, 0))
	if f == nil || f.Needed != 768 || f.Free == nil || *f.Free != 0 {
		t.Fatal(f)
	}
	for _, s := range []string{"", "capacity", "capacity: 0 MiB needed, 1 MiB free", "capacity: 5 MiB needed, -1 MiB free", CapacityResult(5, 1) + " secret"} {
		if ParseCapacity(s) != nil {
			t.Error(s)
		}
	}
}
