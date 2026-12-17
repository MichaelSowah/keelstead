// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"os"
	"testing"
)

func TestOperatorTerminalOnly(t *testing.T) {
	f, e := os.Open(os.DevNull)
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	var out bytes.Buffer
	for _, args := range [][]string{{"operator", "create"}, {"operator", "reset"}, {"operator", "create", "extra"}, {"operator", "setup"}, {"audit", "export", "extra"}} {
		if operatorCommand(args, f, &out, &out) != 2 {
			t.Fatal(args)
		}
	}
}
