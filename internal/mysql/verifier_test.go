// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package mysql

import (
	"encoding/hex"
	"strings"
	"testing"
)

// The wanted values come from PHP, which has its own implementation.
func TestCrypt(t *testing.T) {
	for _, c := range []struct {
		password, salt string
		rounds         int
		want           string
	}{
		{"Hello world!", "saltstring", 5000, "5B8vYYiY.CVt1RlTTf8KbXBH3hsxY/GNooZaBBGWEc5"},
		{"Hello world!", "saltstringsaltst", 10000, "3xv.VbSHBb41AL9AvLeujZkZRBAwqFMz2.opqey6IcA"},
		{strings.Repeat("long password ", 9), "saltstring", 5000, "BFeXuM99ecYbNbrfgcLcRyEjG7HSI/AxolMP3cW32P7"},
	} {
		if got := crypt(c.password, c.salt, c.rounds); got != c.want {
			t.Error(c.password, got)
		}
	}
}

func TestVerifier(t *testing.T) {
	for _, password := range []string{"x", strings.Repeat("a", 64), "with ' quotes \" and $ signs"} {
		v, err := Verifier(password)
		if err != nil || !IsVerifier(v) || !Matches(v, password) || Matches(v, password+"x") {
			t.Error(password, v, err)
		}
		again, _ := Verifier(password)
		if again == v {
			t.Error("the salt repeats")
		}
		if strings.Contains(v, password) && len(password) > 8 {
			t.Error("contains the password")
		}
	}
	if _, err := Verifier(""); err == nil {
		t.Error("an empty password lets everybody in")
	}
	// The server accepts more characters in a salt than Keelstead makes up.
	odd := "\x01\x7fab'\"\\cdefghijklmno"[:20]
	if v := "0x" + strings.ToUpper(hex.EncodeToString([]byte("$A$005$"+odd+crypt("pw", odd, 5000)))); !IsVerifier(v) || !Matches(v, "pw") {
		t.Error(v)
	}
	for _, v := range []string{"", "0x", "pw", "SCRAM-SHA-256$4096:x$y:z", "0x24412430303524", "0x'; DROP USER x; --"} {
		if IsVerifier(v) || Matches(v, "pw") {
			t.Error("accepted", v)
		}
	}
}
