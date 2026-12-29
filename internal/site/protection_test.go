// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package site

import (
	"net/netip"
	"reflect"
	"slices"
	"testing"
)

func TestDeniedNetworks(t *testing.T) {
	r := Routing{Format: 2, Access: []AccessRule{
		{"network", "10.0.0.0/8", "deny"}, {"network", "10.1.0.0/16", "allow"}, {"network", "10.1.2.0/24", "deny"}, {"address", "10.1.2.3", "allow"},
		{"address", "192.0.2.7", "deny"}, {"network", "2001:db8::/32", "deny"}, {"bot", "EvilBot", "deny"},
	}}
	denied := func(address string) bool {
		a := netip.MustParseAddr(address)
		in := func(list []string) bool {
			return slices.ContainsFunc(list, func(n string) bool { p, _ := ParseNetwork(n); return p.Contains(a) })
		}
		return slices.ContainsFunc(r.DeniedNetworks(), func(d Denied) bool { return in(d.Networks) && !in(d.Except) })
	}
	for address, want := range map[string]bool{
		"10.9.9.9": true, "10.1.9.9": false, "10.1.2.9": true, "10.1.2.3": false, "192.0.2.7": true, "192.0.2.8": false, "2001:db8::1": true, "2001:db9::1": false,
	} {
		if got := denied(address); got != want {
			t.Error(address, got)
		}
		// The caller of the check and the Caddyfile must agree.
		if got := r.Refusal(netip.MustParseAddr(address), ""); (got == 403) != want {
			t.Error("refusal", address, got)
		}
	}
	if got := r.AllDenied(); len(got) != 4 {
		t.Error("reported addresses", got)
	}
}

func TestRefusal(t *testing.T) {
	here := netip.MustParseAddr("127.0.0.1")
	login := &Login{}
	for i, c := range []struct {
		rules Routing
		bot   string
		want  int
	}{
		{Routing{}, "", 0},
		{Routing{Login: login}, "", 401},
		{Routing{Login: login, CloudflareOnly: true}, "", 403},
		{Routing{Login: login, BotFilter: true}, "Mozilla gptbot/1", 403},
		{Routing{Login: login, BotFilter: true}, "Mozilla", 401},
		{Routing{Login: login, BotFilter: true, Access: []AccessRule{{"bot", "gptbot", "allow"}}}, "GPTBot", 401},
		{Routing{Login: login, CloudflareOnly: true, Exceptions: []string{"127.0.0.0/8"}}, "GPTBot", 0},
		{Routing{Exceptions: []string{"127.0.0.1"}, Access: []AccessRule{{"network", "127.0.0.0/8", "deny"}}}, "", 403},
		{Routing{Exceptions: []string{"127.0.0.1"}, Access: []AccessRule{{"bot", "Evil", "deny"}}}, "an evil one", 403},
	} {
		if got := c.rules.Refusal(here, c.bot); got != c.want {
			t.Error(i, got, c.want)
		}
	}
}

func TestStageRules(t *testing.T) {
	r := Routing{Format: 2, RealIP: true, BotFilter: true, CloudflareOnly: true, Exceptions: []string{"192.0.2.1"}, Login: &Login{OpenPaths: []string{"/ping"}},
		Access: []AccessRule{{"address", "192.0.2.7", "deny"}, {"bot", "Evil", "deny"}}}
	want := Routing{Format: 2, RealIP: true, BotFilter: true, Login: r.Login, Access: r.Access[1:]}
	if got := r.StageRules(); !reflect.DeepEqual(got, want) {
		t.Errorf("%+v", got)
	}
	if got := (Routing{Format: 2, CloudflareOnly: true}).StageRules(); !reflect.DeepEqual(got, Routing{Format: 1}) {
		t.Errorf("%+v", got)
	}
}
