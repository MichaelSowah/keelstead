// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package site

import (
	"fmt"
	"math/rand/v2"
	"net/netip"
	"slices"
	"testing"
)

func TestLoosens(t *testing.T) {
	rules := func(rows ...AccessRule) Routing { return Routing{Format: 2, Access: rows} }
	deny := func(match string) AccessRule { return AccessRule{"network", match, "deny"} }
	allow := func(match string) AccessRule { return AccessRule{"network", match, "allow"} }
	bot := func(match, action string) AccessRule { return AccessRule{"bot", match, action} }
	except := func(rows ...string) Routing { return Routing{Format: 2, Exceptions: rows} }
	open := func(paths ...string) Routing { return Routing{Format: 2, Login: &Login{paths}} }
	rewriting := func(path string, rows ...Rewrite) Routing {
		return Routing{Format: 2, Login: &Login{[]string{path}}, Rewrites: rows}
	}
	full := protectedRouting()
	for name, c := range map[string]struct {
		before, after Routing
		want          []string
	}{
		"nothing":                 {full, full, nil},
		"first protection":        {Routing{Format: 1}, Routing{Format: 2, CloudflareOnly: true, BotFilter: true, Login: &Login{}, Access: []AccessRule{deny("0.0.0.0/0"), bot("GPTBot", "deny")}}, nil},
		"nothing about visitors":  {Routing{Format: 1}, Routing{Format: 2, HTTP: true, Compression: "gzip", Errors: &ErrorLog{7}, Assets: &AssetCache{Lifetime: "day"}, CachePolicy: "no-store"}, nil},
		"a version of v0.4.6":     {Routing{Format: 2, CloudflareOnly: true, BotFilter: true, Login: &Login{}}, Routing{Format: 1}, []string{"Basic authentication off", "Cloudflare only off", "Bot filtering off"}},
		"an exception":            {except("203.0.113.7"), except("203.0.113.7", "203.0.113.8"), []string{"IP exception added: 203.0.113.8"}},
		"a wider exception":       {except("203.0.113.0/25"), except("203.0.113.0/24"), []string{"IP exception added: 203.0.113.0/24"}},
		"a narrower exception":    {except("203.0.113.0/24"), except("203.0.113.0/25", "203.0.113.200"), nil},
		"an exception for all":    {full, func() Routing { r := full; r.Exceptions = append(slices.Clone(r.Exceptions), "0.0.0.0/0"); return r }(), []string{"IP exception added: 0.0.0.0/0"}},
		"another kind of address": {except("0.0.0.0/0"), except("::/0"), []string{"IP exception added: ::/0"}},
		"an open path":            {open("/ping"), open("/ping", "/hooks/"), []string{"Path without a password added: /hooks/"}},
		"a wider path":            {open("/hooks/shop/"), open("/hooks/"), []string{"Path without a password added: /hooks/"}},
		"a page and all below it": {open("/hooks"), open("/hooks/"), []string{"Path without a password added: /hooks/"}},
		"a narrower path":         {open("/hooks/"), open("/hooks/shop/", "/HOOKS/a"), nil},
		"a similar path":          {open("/hooks/"), open("/hooks2"), []string{"Path without a password added: /hooks2"}},
		"no open path":            {open("/hooks/"), open(), nil},

		"a rewrite out of an open path": {open("/hooks/"), rewriting("/hooks/", Rewrite{"/HOOKS/x", "/admin"}), []string{"Path without a password now leads to /admin"}},
		"a rewrite of all below it":     {open("/hooks/"), rewriting("/hooks/", Rewrite{"/hooks/shop/*", "/admin"}), []string{"Path without a password now leads to /admin"}},
		"a rewrite around it":           {open("/hooks/shop"), rewriting("/hooks/shop", Rewrite{"/hooks/*", "/admin"}), []string{"Path without a password now leads to /admin"}},
		"another destination":           {rewriting("/hooks/", Rewrite{"/hooks/x", "/admin"}), rewriting("/hooks/", Rewrite{"/hooks/x", "/admin/secret"}), []string{"Path without a password now leads to /admin/secret"}},
		"the same rewrite":              {rewriting("/hooks/", Rewrite{"/hooks/x", "/admin"}), rewriting("/hooks/", Rewrite{"/hooks/x", "/admin"}, Rewrite{"/old", "/new"}), nil},
		"a rewrite inside":              {open("/hooks/"), rewriting("/hooks/", Rewrite{"/hooks/x", "/hooks/y"}), nil},
		"a rewrite beside it":           {open("/hooks/"), rewriting("/hooks/", Rewrite{"/hooks", "/admin"}, Rewrite{"/hooks2/*", "/admin"}), nil},

		"a removed deny":             {rules(deny("192.0.2.0/24")), rules(), []string{"Deny removed or narrowed: 192.0.2.0/24"}},
		"a narrower deny":            {rules(deny("192.0.2.0/24")), rules(deny("192.0.2.0/25")), []string{"Deny removed or narrowed: 192.0.2.0/24"}},
		"a wider deny":               {rules(deny("192.0.2.0/24")), rules(deny("192.0.0.0/16")), nil},
		"deny becomes allow":         {rules(deny("192.0.2.0/24")), rules(allow("192.0.2.0/24")), []string{"Deny removed or narrowed: 192.0.2.0/24", "Allow added: 192.0.2.0/24"}},
		"a new allow":                {rules(deny("192.0.0.0/16")), rules(deny("192.0.0.0/16"), allow("192.0.2.0/24")), []string{"Allow added: 192.0.2.0/24"}},
		"an allow for all":           {rules(), rules(allow("::/0")), []string{"Allow added: ::/0"}},
		"a removed allow":            {rules(deny("192.0.0.0/16"), allow("192.0.2.0/24")), rules(deny("192.0.0.0/16")), nil},
		"a narrower allow":           {rules(deny("192.0.0.0/16"), allow("192.0.2.0/24")), rules(deny("192.0.0.0/16"), allow("192.0.2.0/25")), nil},
		"an allow below a deny":      {rules(allow("10.0.0.0/8"), deny("10.1.0.0/16")), rules(deny("10.1.0.0/16"), allow("10.1.2.0/24")), []string{"Allow added: 10.1.2.0/24"}},
		"a wide deny above an allow": {rules(allow("10.1.0.0/16"), deny("10.1.2.0/24")), rules(allow("10.1.0.0/16"), deny("10.0.0.0/8")), []string{"Deny removed or narrowed: 10.1.2.0/24"}},
		"the same as an address":     {rules(deny("192.0.2.7/32")), rules(AccessRule{"address", "192.0.2.7", "deny"}), nil},

		"a removed bot":     {rules(bot("GPTBot", "deny")), rules(), []string{"Deny removed or narrowed: GPTBot"}},
		"a shorter bot":     {rules(bot("GPTBot", "deny")), rules(bot("gpt", "deny")), nil},
		"a longer bot":      {rules(bot("gpt", "deny")), rules(bot("GPTBot", "deny")), []string{"Deny removed or narrowed: gpt"}},
		"an allowed bot":    {rules(), rules(bot("Uptime", "allow")), []string{"Allow added: Uptime"}},
		"less allowed bots": {rules(bot("Uptime", "allow")), rules(bot("uptime-kuma", "allow")), nil},
		"more allowed bots": {rules(bot("Uptime-Kuma", "allow")), rules(bot("uptime", "allow")), []string{"Allow added: uptime"}},
	} {
		if got := Loosens(c.before, c.after); !slices.Equal(got, c.want) {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

// Whatever the rules are: when one address is refused before and not after, the
// change counts.
func TestLoosensMissesNoAddress(t *testing.T) {
	random := rand.New(rand.NewPCG(1, 2))
	some := func() (r Routing) {
		seen := map[string]bool{}
		for range random.IntN(5) {
			bits := 28 + random.IntN(5)
			network := netip.PrefixFrom(netip.AddrFrom4([4]byte{10, 0, 0, byte(random.IntN(16))}), bits).Masked().String()
			if !seen[network] {
				seen[network] = true
				r.Access = append(r.Access, AccessRule{"network", network, []string{"allow", "deny"}[random.IntN(2)]})
			}
		}
		return r
	}
	found := 0
	for range 20000 {
		before, after := some(), some()
		opened := false
		for i := range 16 {
			address := fmt.Sprintf("10.0.0.%d", i)
			opened = opened || before.nearest(address) == "deny" && after.nearest(address) != "deny"
		}
		if opened {
			found++
			if len(Loosens(before, after)) == 0 {
				t.Fatalf("missed: %v, then %v", before.Access, after.Access)
			}
		}
	}
	if found < 1000 {
		t.Fatal("too few changes that let somebody in", found)
	}
}
