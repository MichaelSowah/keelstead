// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package postgres

import (
	"strings"
	"testing"
)

func TestMatches(t *testing.T) {
	own, err := Verifier("secret")
	if err != nil {
		t.Fatal(err)
	}
	more, err := verifierOf("secret", []byte("0123456789abcdef"), 5000)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{own, more} {
		if !IsVerifier(v) || !Matches(v, "secret") || Matches(v, "Secret") || Matches(v, "") {
			t.Error(v)
		}
	}
	if Matches(strings.Replace(more, "5000", "5001", 1), "secret") {
		t.Error("ignores the iterations")
	}
	for _, v := range []string{"", "md5d41d8cd98f00b204e9800998ecf8427e", strings.Replace(own, "4096", "0", 1), own + "'", own + "\n"} {
		if IsVerifier(v) || Matches(v, "secret") {
			t.Errorf("%q", v)
		}
	}
	// One that would keep the computer busy for minutes never matches.
	if v := strings.Replace(own, "4096", "2147483647", 1); !IsVerifier(v) || Matches(v, "secret") {
		t.Error(v)
	}
}
