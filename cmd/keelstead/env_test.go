// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"errors"
	"io"
	"strings"
	"testing"
)

func TestLiteralImport(t *testing.T) {
	b, e := importLiteral(strings.NewReader("# ignored\nA=$(command)=value\nB=\n"))
	if e != nil || !b["A"].Secret || b["A"].Value != "$(command)=value" {
		t.Fatal("literal import")
	}
	for _, raw := range []string{"", "BAD", "A=1\nA=2", "K=1\nBAD KEY=x", "K=1\x00"} {
		if _, err := importLiteral(strings.NewReader(raw)); err == nil {
			t.Fatal("accepted malformed input")
		}
	}
}

func TestImport(t *testing.T) {
	var errs strings.Builder
	b, e := importEnv(strings.NewReader("# note\nAPP_NAME=\"My shop\" # shown\nMAIL_FROM_NAME=\"${APP_NAME}\"\nexport EMPTY=\nDB_HOST=127.0.0.1\nPASS=ab#hidden\nEMPTY=x\n"), &errs)
	if e != nil || len(b) != 5 || b["APP_NAME"].Value != "My shop" || b["MAIL_FROM_NAME"].Value != "My shop" || b["EMPTY"].Value != "x" || !b["DB_HOST"].Secret {
		t.Fatal(e, b)
	}
	got := errs.String()
	for _, want := range []string{"Line 7: EMPTY was set before.", "Line 5: DB_HOST names the computer itself.", "Line 6: the value of PASS ends at the #."} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %s", want, got)
		}
	}
	if strings.Contains(got, "hidden") || strings.Contains(got, "127.0.0.1") || strings.Contains(got, "My shop") {
		t.Fatal("printed a value", got)
	}
	// One line that cannot be saved stops all of them, and says where it is.
	for raw, want := range map[string]string{
		"A=1\nprivate words here\n":      "Line 2: this is not",
		"A=1\nBAD.NAME=private\n":        "Line 2: a name needs",
		"A=1\nKEY=\"private\nsecond\"\n": "Line 2: KEY has more than one line",
	} {
		errs.Reset()
		if _, e := importEnv(strings.NewReader(raw), &errs); !errors.Is(e, errIncomplete) || !strings.Contains(errs.String(), want) || !strings.Contains(errs.String(), "Nothing was saved.") || strings.Contains(errs.String(), "private") {
			t.Errorf("%q: %v %s", raw, e, errs.String())
		}
	}
	for _, raw := range []string{"", "# only a note\n", "A=x\x00y", "A=\xff", "A=" + strings.Repeat("x", maxImport)} {
		if _, e := importEnv(strings.NewReader(raw), io.Discard); e == nil {
			t.Errorf("accepted %.20q", raw)
		}
	}
}
