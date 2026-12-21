// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package site

import (
	"net/netip"
	"testing"
)

func TestOrigins(t *testing.T) {
	for _, raw := range []string{"http://example.org", "https://me@example.com", "http://127.0.0.1:2019", "https://127.0.0.1", "https://app.example/path", "https://app.example?query", "http://localhost:15000", "https://app.example:443", "http://127.0.0.1:10000/", "https://a.example\n"} {
		if _, e := OriginURL(raw); e == nil {
			t.Errorf("accepted %q", raw)
		}
	}
	for _, ip := range []string{"127.0.0.1", "10.0.0.1", "192.168.1.1", "169.254.169.254", "100.64.0.1", "0.0.0.0", "198.18.0.1", "[::1]", "[::ffff:127.0.0.1]"} {
		if (Origin{"https://app.example", ip + ":443"}).Validate("proxy.test") == nil {
			t.Error(ip)
		}
	}
	o := Origin{"https://app.example", "93.184.216.34:443"}
	if o.Validate("proxy.test") != nil || o.Validate("app.example") == nil {
		t.Fatal("invalid origin validation")
	}
	local, err := ResolveOrigin(t.Context(), "proxy.test", "http://127.0.0.1:15000")
	if err != nil || local.Address != "127.0.0.1:15000" {
		t.Fatal(local, err)
	}
	local.Address = "127.0.0.1:15001"
	if local.Validate("proxy.test") == nil {
		t.Fatal("changed target")
	}
}

func TestValidateEveryDNSAnswer(t *testing.T) {
	for _, ips := range [][]netip.Addr{{netip.MustParseAddr("8.8.8.8"), netip.MustParseAddr("10.0.0.1")}, {netip.MustParseAddr("127.0.0.1"), netip.MustParseAddr("8.8.8.8")}} {
		if pins, e := validatedOrigins("proxy.test", "https://example.org", ips); e == nil || len(pins) > 0 {
			t.Fatal(pins, e)
		}
	}
}
