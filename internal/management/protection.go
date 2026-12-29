// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/site"
)

const (
	// SaveProtection changes who may open a site, at once and without a draft.
	SaveProtection = "protection-save"
	// AcceptCloudflare puts the list that Cloudflare publishes now into use.
	AcceptCloudflare = "cloudflare-accept"
	// ProtectionRead and CloudflareRead read the two screens.
	ProtectionRead = "protection"
	CloudflareRead = "cloudflare"
)

// Traffic is what the screen Traffic restrictions saves, whole. Names has
// everybody who may enter afterwards.
type Traffic struct {
	Basic      bool     `json:"basic"`
	Names      []string `json:"names"`
	Paths      []string `json:"paths"`
	Cloudflare bool     `json:"cloudflare"`
	Filter     bool     `json:"filter"`
	Exceptions []string `json:"exceptions"`
}

// Protection is one change of the rules on visitors. State is what the page
// read, so it cannot write over a change that it never saw. The two screens each
// send their own half.
type Protection struct {
	State   string        `json:"state"`
	Traffic *Traffic      `json:"traffic,omitempty"`
	Rules   *[]AccessRule `json:"rules,omitempty"`
}

// VisitorPassword is for a name that is new, comes back or gets another
// password.
type VisitorPassword struct {
	Name     string `json:"name"`
	Password string `json:"password"`
}

// VisitorLogin is a name with the hash of its password. Only the agent makes it.
type VisitorLogin struct {
	Name string `json:"name"`
	Hash []byte `json:"hash"`
}

const (
	minVisitorPassword = 12
	// More than this bcrypt would ignore.
	maxVisitorPassword = 72
	bcryptPrefix       = "$2a$10$"
)

// ValidVisitorPassword reports whether a password can be one for a visitor.
func ValidVisitorPassword(p string) bool {
	return utf8.RuneCountInString(p) >= minVisitorPassword && len(p) <= maxVisitorPassword && utf8.ValidString(p) && !strings.ContainsFunc(p, unicode.IsControl)
}

// ValidLogins checks what the agent itself sealed for a job.
func ValidLogins(list []VisitorLogin) bool {
	for i, v := range list {
		if !site.ValidVisitor(v.Name) || len(v.Hash) != 60 || !bytes.HasPrefix(v.Hash, []byte(bcryptPrefix)) || slices.ContainsFunc(list[:i], func(o VisitorLogin) bool { return o.Name == v.Name }) {
			return false
		}
	}
	return len(list) <= site.MaxVisitors
}

// protectionAction reports a body with long lists.
func protectionAction(action string) bool {
	op := strings.TrimSuffix(action, "_preview")
	return op == SaveProtection || op == SaveCache
}

// parseProtection names the list that is wrong, if only its value is.
func parseProtection(preview bool, raw []byte) (in Confirmation, field string, ok bool) {
	f := exactFields(raw, MaxSetup, &in)
	take := func(name string) bool { found := f[name]; delete(f, name); return found }
	if f == nil || !take("protection") {
		return in, "", false
	}
	var body struct{ Protection, Passwords json.RawMessage }
	if json.Unmarshal(raw, &body) != nil {
		return in, "", false
	}
	if preview {
		if take("passwords") {
			if in.Passwords, ok = parsePasswords(body.Passwords); !ok {
				return in, "", false
			}
		}
	} else if !take("expectedRevision") || in.Expected < 0 || !take("planDigest") || !PlanHash.MatchString(in.Plan) || !take("draftId") || !backup.ValidID(in.Draft) {
		return in, "", false
	}
	if len(f) != 0 {
		return in, "", false
	}
	if in.Protection, ok = strictProtection(body.Protection); !ok {
		return in, "", false
	}
	if t := in.Protection.Traffic; t != nil && !validVisitors(t.Names) {
		return in, "names", false
	}
	for i, p := range in.Passwords {
		t := in.Protection.Traffic
		if t == nil || !slices.Contains(t.Names, p.Name) || !ValidVisitorPassword(p.Password) || slices.ContainsFunc(in.Passwords[:i], func(o VisitorPassword) bool { return o.Name == p.Name }) {
			return in, "passwords", false
		}
	}
	return in, "", true
}

func validVisitors(names []string) bool {
	for i, name := range names {
		if !site.ValidVisitor(name) || slices.Contains(names[:i], name) {
			return false
		}
	}
	return len(names) <= site.MaxVisitors
}

func hasExactly(f map[string]bool, names ...string) bool {
	return len(f) == len(names) && !slices.ContainsFunc(names, func(name string) bool { return !f[name] })
}

func parsePasswords(raw []byte) (out []VisitorPassword, ok bool) {
	var rows []json.RawMessage
	if json.Unmarshal(raw, &rows) != nil || len(rows) > site.MaxVisitors {
		return nil, false
	}
	for _, row := range rows {
		var p VisitorPassword
		if !hasExactly(exactObject(row, &p), "name", "password") {
			return nil, false
		}
		out = append(out, p)
	}
	return out, true
}

// strictProtection refuses a list that is missing. It would mean an empty one,
// and that can open a site.
func strictProtection(raw []byte) (*Protection, bool) {
	var body struct {
		State   string
		Traffic json.RawMessage
		Rules   json.RawMessage
	}
	f := exactFields(raw, MaxSetup, &body)
	if !f["state"] || !PlanHash.MatchString(body.State) || !f["traffic"] && !f["rules"] {
		return nil, false
	}
	p := &Protection{State: body.State}
	if f["traffic"] {
		p.Traffic = &Traffic{}
		if !hasExactly(exactFields(body.Traffic, MaxSetup, p.Traffic), "basic", "names", "paths", "cloudflare", "filter", "exceptions") {
			return nil, false
		}
	}
	if f["rules"] {
		var rows []json.RawMessage
		if json.Unmarshal(body.Rules, &rows) != nil || len(rows) > site.MaxAccessRules {
			return nil, false
		}
		rules := make([]AccessRule, len(rows))
		for i, row := range rows {
			if !hasExactly(exactObject(row, &rules[i]), "type", "match", "action") {
				return nil, false
			}
		}
		p.Rules = &rules
	}
	for _, name := range []string{"state", "traffic", "rules"} {
		delete(f, name)
	}
	return p, len(f) == 0
}

// Change puts the new half into a document.
func (p Protection) Change(d *RoutingDocument) {
	if t := p.Traffic; t != nil {
		d.BasicAuth, d.OpenPaths, d.CloudflareOnly, d.BotFilter, d.IPExceptions = t.Basic, slices.Clone(t.Paths), t.Cloudflare, t.Filter, slices.Clone(t.Exceptions)
	}
	if p.Rules != nil {
		d.AccessRules = slices.Clone(*p.Rules)
	}
	d.fill()
}

// ProtectionState is everything the screens Traffic restrictions and IP and bot
// rules read. It never has a password or its hash.
type ProtectionState struct {
	State string  `json:"state"`
	Saved Traffic `json:"saved"`
	// Changed has the time when each password was saved, by name.
	Changed map[string]string `json:"passwordsSavedAt"`
	Rules   []AccessRule      `json:"rules"`
	HTTPS   bool              `json:"https"`
	Private bool              `json:"private"`
	Staging bool              `json:"staging"`
	Domains []ProxiedName     `json:"domains"`
	Bots    []string          `json:"bots"`
	// Upgrade is the command to run before anything can be saved here.
	Upgrade string `json:"upgrade,omitempty"`
}

// ProxiedName says whether a name leads to Cloudflare. Unknown means that DNS
// did not answer.
type ProxiedName struct {
	Name    string `json:"name"`
	Proxied bool   `json:"proxied"`
	Unknown bool   `json:"unknown,omitempty"`
}

// CloudflareState compares the list in use with the one that Cloudflare
// published at CheckedAt.
type CloudflareState struct {
	Changed   bool     `json:"changed"`
	Added     []string `json:"added"`
	Removed   []string `json:"removed"`
	Networks  []string `json:"networks"`
	CheckedAt string   `json:"checkedAt,omitempty"`
	// Sites are those with Cloudflare only.
	Sites []string `json:"sites"`
}
