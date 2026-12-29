// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package site

import (
	"net/netip"
	"slices"
	"strings"
)

// Loosens says how other settings let in visitors who are kept out now, or
// nothing. Whoever applies them needs the password then, also when they are an
// earlier version. In doubt a change counts: a new exception does even while
// nothing is switched on that it could skip.
func Loosens(before, after Routing) (out []string) {
	for _, s := range []struct {
		name     string
		was, now bool
	}{
		{"Basic authentication", before.Login != nil, after.Login != nil},
		{"Cloudflare only", before.CloudflareOnly, after.CloudflareOnly},
		{"Bot filtering", before.BotFilter, after.BotFilter},
	} {
		if s.was && !s.now {
			out = append(out, s.name+" off")
		}
	}
	for _, text := range after.Exceptions {
		if !slices.ContainsFunc(before.Exceptions, func(old string) bool { return coversNetwork(old, text) }) {
			out = append(out, "IP exception added: "+text)
		}
	}
	for _, path := range after.openPaths() {
		if !before.open(path) {
			out = append(out, "Path without a password added: "+path)
		}
	}
	for _, x := range after.Rewrites {
		known := slices.Contains(before.Rewrites, x) && before.startsOpen(x)
		if !known && after.startsOpen(x) && !after.open(x.To) {
			out = append(out, "Path without a password now leads to "+x.To)
		}
	}
	for _, x := range before.Access {
		if x.Action == "deny" && !after.denies(x) {
			out = append(out, "Deny removed or narrowed: "+x.Match)
		}
	}
	for _, x := range after.Access {
		if x.Action == "allow" && !before.allows(x) {
			out = append(out, "Allow added: "+x.Match)
		}
	}
	return out
}

func (r Routing) openPaths() []string {
	if r.Login == nil {
		return nil
	}
	return r.Login.OpenPaths
}

func (r Routing) open(path string) bool {
	return slices.ContainsFunc(r.openPaths(), func(o string) bool { return coversPath(o, path) })
}

// startsOpen reports whether anybody without a password reaches a rewrite. The
// rules look at the path that a visitor asks for, not at where it leads.
func (r Routing) startsOpen(x Rewrite) bool {
	from, below := strings.CutSuffix(x.From, "*")
	return r.open(from) || below && slices.ContainsFunc(r.openPaths(), func(o string) bool { return coversPath(from, o) })
}

// denies reports whether everybody whom x refuses is still refused.
func (r Routing) denies(x AccessRule) bool {
	if x.Type == "bot" {
		return slices.ContainsFunc(r.Access, func(y AccessRule) bool { return y.Type == "bot" && y.Action == "deny" && coversBot(y.Match, x.Match) })
	}
	return r.nearest(x.Match) == "deny"
}

// allows reports whether everybody whom x lets in was let in before. A wider
// Allow is not enough where a Deny stood between the two.
func (r Routing) allows(x AccessRule) bool {
	if x.Type == "bot" {
		return slices.ContainsFunc(r.Access, func(y AccessRule) bool { return y.Type == "bot" && y.Action == "allow" && coversBot(y.Match, x.Match) })
	}
	return r.nearest(x.Match) == "allow"
}

// nearest is the action of the smallest network in the rules that holds this
// one. It wins over every wider one.
func (r Routing) nearest(match string) (action string) {
	bits := -1
	for _, y := range r.Access {
		if y.Type == "bot" || !coversNetwork(y.Match, match) {
			continue
		}
		if network, _ := ParseNetwork(y.Match); network.Bits() > bits {
			bits, action = network.Bits(), y.Action
		}
	}
	return action
}

func coversNetwork(wide, narrow string) bool {
	a, okA := ParseNetwork(wide)
	b, okB := ParseNetwork(narrow)
	return okA && okB && holds(a, b)
}

func holds(a, b netip.Prefix) bool { return a.Bits() <= b.Bits() && a.Contains(b.Addr()) }

// coversPath compares in any letters, as Caddy does.
func coversPath(wide, narrow string) bool {
	wide, narrow = strings.ToLower(wide), strings.ToLower(narrow)
	return wide == narrow || strings.HasSuffix(wide, "/") && strings.HasPrefix(narrow, wide)
}

// coversBot: a shorter part of a name fits more bots.
func coversBot(wide, narrow string) bool {
	return strings.Contains(strings.ToLower(narrow), strings.ToLower(wide))
}
