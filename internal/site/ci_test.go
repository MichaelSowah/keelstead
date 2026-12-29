// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package site

import (
	"strings"
	"testing"
)

func TestCIAddress(t *testing.T) {
	for in, want := range map[string]string{"Shop.Example.com.": "shop.example.com", "203.0.113.4": "203.0.113.4", "build": "build", "xn--bcher-kva.example": "xn--bcher-kva.example"} {
		if got, err := CIAddress(in, 22); err != nil || got != want {
			t.Error(in, got, err)
		}
	}
	for _, bad := range []string{"", ".", "a b", "a;id", "$(id)", "-oProxyCommand=x", "a..b", "2001:db8::1", "[::1]", "1.2.3", "01.2.3.4", "0.0.0.0", "a_b", "root@a.example", "a\nb", "a.example:22", "ä.example", strings.Repeat("a.", 127) + "aa"} {
		if got, err := CIAddress(bad, 22); err == nil {
			t.Error("accepted", bad, got)
		}
	}
	for _, port := range []int{0, -1, 65536} {
		if _, err := CIAddress("a.example", port); err == nil {
			t.Error("accepted", port)
		}
	}
}

func TestCIKeyName(t *testing.T) {
	for _, ok := range []string{"a", "github", "shop-2", strings.Repeat("a", 32)} {
		if !CIKeyName(ok) {
			t.Error(ok)
		}
	}
	for _, bad := range []string{"", "A", "a b", "a_b", "é", "a\n", strings.Repeat("a", 33)} {
		if CIKeyName(bad) {
			t.Error("accepted", bad)
		}
	}
	if Fingerprint(strings.Repeat("a", 63)) || Fingerprint(strings.Repeat("A", 64)) || Fingerprint(strings.Repeat("a", 64)+"\n") || !Fingerprint(strings.Repeat("a", 64)) {
		t.Error("fingerprint")
	}
}
