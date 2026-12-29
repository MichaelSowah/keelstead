// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package site

import (
	"net/netip"
	"slices"
	"strings"
)

// filteredBots are the crawlers that bot filtering keeps out: those that
// collect text for AI, and known scrapers. The page shows this list in full. A
// bot can lie about its name, so it keeps out the honest ones. No search engine
// is on it.
var filteredBots = []string{"GPTBot", "ClaudeBot", "CCBot", "Bytespider", "Scrapy"}

// FilteredBots returns the names that bot filtering refuses.
func FilteredBots() []string { return slices.Clone(filteredBots) }

// Guarded reports whether a rule can refuse a visitor of a public site.
// Exceptions refuse nobody.
func (r *Routing) Guarded() bool {
	return r != nil && (len(r.Access) > 0 || r.CloudflareOnly || r.BotFilter || r.Login != nil)
}

// Guarded reports whether a rule can refuse a visitor of this route.
func (r *Route) Guarded() bool { return r != nil && r.Rules.Guarded() }

// Asks reports whether visitors need a name and a password.
func (r *Route) Asks() bool { return r != nil && r.Rules != nil && r.Rules.Login != nil }

// Denied is a group of networks whose visitors are refused, apart from those in
// Except.
type Denied struct{ Networks, Except []string }

// DeniedNetworks says whom the rules for addresses refuse. A visitor is refused
// if the smallest network with a rule that holds the address says Deny. That is
// the same as: some denied network holds it, and no allowed network inside of
// that one does.
func (r Routing) DeniedNetworks() (out []Denied) {
	var whole Denied
	for _, x := range r.Access {
		if x.Type == "bot" || x.Action != "deny" {
			continue
		}
		var except []string
		for _, y := range r.Access {
			if y.Type != "bot" && y.Action == "allow" && coversNetwork(x.Match, y.Match) {
				except = append(except, y.Match)
			}
		}
		if len(except) > 0 {
			out = append(out, Denied{[]string{x.Match}, except})
			continue
		}
		whole.Networks = append(whole.Networks, x.Match)
	}
	if len(whole.Networks) > 0 {
		out = append([]Denied{whole}, out...)
	}
	return out
}

// AllDenied are the denied networks without any exception. An address that only
// Cloudflare reports may refuse someone and never lets anyone in.
func (r Routing) AllDenied() (out []string) {
	for _, x := range r.Access {
		if x.Type != "bot" && x.Action == "deny" {
			out = append(out, x.Match)
		}
	}
	return out
}

// Bots are the parts of names with a rule of this action.
func (r Routing) Bots(action string) (out []string) {
	for _, x := range r.Access {
		if x.Type == "bot" && x.Action == action {
			out = append(out, x.Match)
		}
	}
	return out
}

// Refusal is what a visitor with this address and program gets on a path that
// is not open: 403, 401 or 0 for the site itself. It is how Keelstead checks its
// own rules after each change. The address is the one that connects.
func (r Routing) Refusal(from netip.Addr, bot string) int {
	text := NetworkText(netip.PrefixFrom(from, from.BitLen()))
	has := func(list []string) bool {
		return slices.ContainsFunc(list, func(part string) bool { return coversBot(part, bot) })
	}
	switch {
	case r.nearest(text) == "deny", has(r.Bots("deny")):
		return 403
	case slices.ContainsFunc(r.Exceptions, func(e string) bool { return coversNetwork(e, text) }):
		return 0
	case r.CloudflareOnly: // This server is not in the networks of Cloudflare.
		return 403
	case r.BotFilter && has(filteredBots) && !has(r.Bots("allow")):
		return 403
	case r.Login != nil:
		return 401
	}
	return 0
}

// StageRules are the settings that a new staging copy takes from production. Its
// visitors come through a tunnel from the server itself, so rules on addresses
// and Cloudflare would refuse everybody or nobody.
func (r Routing) StageRules() Routing {
	r.Access = slices.DeleteFunc(slices.Clone(r.Access), func(x AccessRule) bool { return x.Type != "bot" })
	if len(r.Access) == 0 {
		r.Access = nil
	}
	r.Exceptions, r.CloudflareOnly = nil, false
	return r.Current()
}

// OpenPattern is a path without a password as Caddy matches it.
func OpenPattern(path string) string {
	if strings.HasSuffix(path, "/") {
		return path + "*"
	}
	return path
}
