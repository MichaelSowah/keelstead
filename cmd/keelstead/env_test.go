// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"strings"
	"testing"
)

func TestLiteralImport(t *testing.T) {
	b, e := importEnv(strings.NewReader("# ignored\nA=$(command)=value\nB=\n"))
	if e != nil || !b["A"].Secret || b["A"].Value != "$(command)=value" {
		t.Fatal("literal import")
	}
	for _, raw := range []string{"", "BAD", "A=1\nA=2", "K=1\nBAD KEY=x", "K=1\x00"} {
		if _, err := importEnv(strings.NewReader(raw)); err == nil {
			t.Fatal("accepted malformed input")
		}
	}
}
