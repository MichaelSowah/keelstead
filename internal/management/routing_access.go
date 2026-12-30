// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/keelstead/keelstead/internal/site"
)

// RoutingAccess is what v0.4.7 adds to the document: who may open the site, and
// how long a browser keeps its files. The names and passwords for basic
// authentication are saved on their own, and never in a document.
type RoutingAccess struct {
	BasicAuth bool `json:"basicAuth"`
	// OpenPaths need no password. One that ends in / stands for everything
	// below it, as in AssetExcept.
	OpenPaths      []string     `json:"openPaths"`
	CloudflareOnly bool         `json:"cloudflareOnly"`
	BotFilter      bool         `json:"botFilter"`
	IPExceptions   []string     `json:"ipExceptions"`
	AccessRules    []AccessRule `json:"accessRules"`
	// ErrorKeep is for the switch errors, in days.
	ErrorKeep int `json:"errorKeep"`
	// Off, 1 hour, 1 day, 1 week, 1 month or 1 year.
	AssetCache  string   `json:"assetCache"`
	AssetExcept []string `json:"assetExcept"`
}

type AccessRule struct {
	Type   string `json:"type"` // IP address, Network or Bot
	Match  string `json:"match"`
	Action string `json:"action"` // Allow or Deny
}

// choice is one value of a list, as the page and the settings write it.
type choice struct{ shown, saved string }

const (
	noAssetCache     = "Off"
	usualCachePolicy = "Application default"
)

var (
	accessTypes   = []choice{{"IP address", "address"}, {"Network", "network"}, {"Bot", "bot"}}
	accessActions = []choice{{"Allow", "allow"}, {"Deny", "deny"}}
	lifetimes     = []choice{{"1 hour", "hour"}, {"1 day", "day"}, {"1 week", "week"}, {"1 month", "month"}, {"1 year", "year"}}
	cachePolicies = []choice{{usualCachePolicy, ""}, {"No storage", "no-store"}, {"Revalidate", "revalidate"}, {"Private · 5 minutes", "private"}}
)

func shownAs(list []choice, saved string) string {
	at := slices.IndexFunc(list, func(c choice) bool { return c.saved == saved })
	return list[max(at, 0)].shown
}

func savedAs(list []choice, shown string) (string, bool) {
	at := slices.IndexFunc(list, func(c choice) bool { return c.shown == shown })
	if at < 0 {
		return "", false
	}
	return list[at].saved, true
}

func accessOf(r *site.Routing) RoutingAccess {
	a := RoutingAccess{BasicAuth: r.Login != nil, CloudflareOnly: r.CloudflareOnly, BotFilter: r.BotFilter,
		IPExceptions: slices.Clone(r.Exceptions), ErrorKeep: site.DefaultLogDays, AssetCache: noAssetCache}
	if r.Login != nil {
		a.OpenPaths = slices.Clone(r.Login.OpenPaths)
	}
	for _, x := range r.Access {
		a.AccessRules = append(a.AccessRules, AccessRule{shownAs(accessTypes, x.Type), x.Match, shownAs(accessActions, x.Action)})
	}
	if r.Errors != nil {
		a.ErrorKeep = r.Errors.Days
	}
	if r.Assets != nil {
		a.AssetCache, a.AssetExcept = shownAs(lifetimes, r.Assets.Lifetime), slices.Clone(r.Assets.Except)
	}
	a.fill()
	return a
}

// fill writes an empty list as one, never as null.
func (a *RoutingAccess) fill() {
	for _, list := range []*[]string{&a.OpenPaths, &a.IPExceptions, &a.AssetExcept} {
		if *list == nil {
			*list = []string{}
		}
	}
	if a.AccessRules == nil {
		a.AccessRules = []AccessRule{}
	}
}

// addAccess checks the settings of v0.4.7 and points at the place to correct.
// Paths and days are kept in the draft with their switch turned off, and must be
// right then too.
func (d RoutingDocument) addAccess(r *site.Routing) error {
	fits := func(r site.Routing) bool {
		r.Format = site.RoutingFormat
		return r.Validate() == nil
	}
	if err := checkRows("openPaths", d.OpenPaths, func(rows []string) bool { return fits(site.Routing{Login: &site.Login{OpenPaths: rows}}) }); err != nil {
		return err
	}
	if err := checkRows("assetExcept", d.AssetExcept, func(rows []string) bool {
		return fits(site.Routing{Assets: &site.AssetCache{Lifetime: "day", Except: rows}})
	}); err != nil {
		return err
	}
	exceptions := networks(d.IPExceptions)
	if err := checkRows("ipExceptions", exceptions, func(rows []string) bool { return fits(site.Routing{Exceptions: rows}) }); err != nil {
		return err
	}
	if err := d.addAccessRules(r, fits); err != nil {
		return err
	}
	if !fits(site.Routing{Errors: &site.ErrorLog{Days: d.ErrorKeep}}) {
		return wrongField("invalid", "errorKeep")
	}
	policy, ok := savedAs(cachePolicies, d.Cache)
	if !ok {
		return wrongField("invalid", "cache")
	}
	lifetime, ok := savedAs(lifetimes, d.AssetCache)
	if !ok && d.AssetCache != noAssetCache {
		return wrongField("invalid", "assetCache")
	}
	if d.BasicAuth && !d.HTTPS {
		return wrongField("https_required", "basicAuth")
	}
	r.CachePolicy, r.CloudflareOnly, r.BotFilter, r.Exceptions = policy, d.CloudflareOnly, d.BotFilter, some(exceptions)
	if d.BasicAuth {
		r.Login = &site.Login{OpenPaths: some(d.OpenPaths)}
	}
	if d.Errors {
		r.Errors = &site.ErrorLog{Days: d.ErrorKeep}
	}
	if lifetime != "" {
		r.Assets = &site.AssetCache{Lifetime: lifetime, Except: some(d.AssetExcept)}
	}
	return nil
}

func (d RoutingDocument) addAccessRules(r *site.Routing, fits func(site.Routing) bool) error {
	const area = "accessRules"
	if len(d.AccessRules) > site.MaxAccessRules {
		return &RoutingError{Code: "invalid", Area: area}
	}
	for i, x := range d.AccessRules {
		kind, ok := savedAs(accessTypes, x.Type)
		if !ok {
			return wrongRow("invalid", area, i, "type")
		}
		action, ok := savedAs(accessActions, x.Action)
		if !ok {
			return wrongRow("invalid", area, i, "action")
		}
		// It is wrong by itself, or it is there twice.
		r.Access = append(r.Access, site.AccessRule{Type: kind, Match: x.match(), Action: action})
		if !fits(site.Routing{Access: r.Access}) {
			return wrongRow("invalid", area, i, "match")
		}
	}
	return nil
}

// match has one form for each address. IPv6 can be typed in several.
func (x AccessRule) match() string {
	if x.Type == accessTypes[2].shown {
		return x.Match
	}
	network, ok := site.ParseNetwork(x.Match)
	switch {
	case !ok:
		return x.Match
	case x.Type == accessTypes[0].shown:
		return site.NetworkText(network)
	case !strings.Contains(x.Match, "/"):
		// Somebody forgot the length, and the rule would be for one address.
		return x.Match
	}
	return network.String()
}

// networks has one form for each address and network. What is neither stays, so
// that the check refuses it.
func networks(rows []string) []string {
	out := slices.Clone(rows)
	for i, row := range out {
		if network, ok := site.ParseNetwork(row); ok {
			out[i] = site.NetworkText(network)
		}
	}
	return out
}

// checkRows finds the first row that does not fit after the ones before it. A
// list that is too long has none.
func checkRows(area string, rows []string, fits func([]string) bool) error {
	if fits(rows) {
		return nil
	}
	if len(rows) <= max(site.MaxOpenPaths, site.MaxExceptions) {
		for i := range rows {
			if !fits(rows[:i+1]) {
				return wrongRow("invalid", area, i, "")
			}
		}
	}
	return &RoutingError{Code: "invalid", Area: area}
}

// some is none for an empty list, as in the settings.
func some(list []string) []string {
	if len(list) == 0 {
		return nil
	}
	return slices.Clone(list)
}

// Later is the refusal for settings that nothing puts into use yet, or nil. An
// inventory that cannot keep them has the command for its upgrade.
func Later(r *site.Routing, upgrade string) error {
	if added := r.Added(); upgrade != "" && len(added) > 0 {
		return &RoutingError{Code: "upgrade_required", Field: added[0], Command: upgrade}
	}
	if waiting := r.Unconnected(); len(waiting) > 0 {
		return wrongField("not_connected", waiting[0])
	}
	return nil
}

// CheckPage refuses a document from a page that is older than the server. A page
// sends every field. One that is missing would mean off, and the page of v0.4.6
// would turn the protection of a site off without a word.
func CheckPage(raw []byte) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return &RoutingError{Code: "invalid"}
	}
	for _, name := range accessFields() {
		if v, there := fields[name]; !there || string(v) == "null" {
			return &RoutingError{Code: "page_outdated"}
		}
	}
	return nil
}

func accessFields() (names []string) {
	kind := reflect.TypeFor[RoutingAccess]()
	for i := range kind.NumField() {
		names = append(names, kind.Field(i).Tag.Get("json"))
	}
	return names
}

// NeedsUpgrade refuses a document that differs from one of v0.4.6 in any new
// field, also in one whose switch is off. v0.4.6 could not read the draft.
func (d RoutingDocument) NeedsUpgrade(upgrade string) error {
	usual := reflect.ValueOf(accessOf(&site.Routing{}))
	for i, name := range accessFields() {
		if !reflect.DeepEqual(reflect.ValueOf(d.RoutingAccess).Field(i).Interface(), usual.Field(i).Interface()) {
			return &RoutingError{Code: "upgrade_required", Field: name, Command: upgrade}
		}
	}
	return nil
}

// Text is the form in which a draft is saved. Without a setting of v0.4.7 it is
// the one of v0.4.6, which refuses a field that it does not know.
func (d RoutingDocument) Text() ([]byte, error) {
	whole, err := json.Marshal(d)
	if err != nil || !reflect.DeepEqual(d.RoutingAccess, accessOf(&site.Routing{})) {
		return whole, err
	}
	added, err := json.Marshal(d.RoutingAccess)
	if err != nil {
		return nil, err
	}
	before, found := strings.CutSuffix(string(whole), ","+string(added[1:]))
	if !found {
		return whole, nil
	}
	return []byte(before + "}"), nil
}

// accessChanges lists what differs in the settings of v0.4.7.
func accessChanges(before, after RoutingDocument, field func(name, from, to string)) []string {
	errors := func(d RoutingDocument) string {
		if !d.Errors {
			return "off"
		}
		return fmt.Sprintf("%d days", d.ErrorKeep)
	}
	// A list says nothing while its switch is off.
	open := func(d RoutingDocument) []string {
		if !d.BasicAuth {
			return nil
		}
		return d.OpenPaths
	}
	except := func(d RoutingDocument) []string {
		if d.AssetCache == noAssetCache {
			return nil
		}
		return d.AssetExcept
	}
	field("Error logs", errors(before), errors(after))
	field("Cache policy", before.Cache, after.Cache)
	field("Browser cache of files", before.AssetCache, after.AssetCache)
	field("Basic authentication", onOff(before.BasicAuth), onOff(after.BasicAuth))
	field("Cloudflare only", onOff(before.CloudflareOnly), onOff(after.CloudflareOnly))
	field("Bot filtering", onOff(before.BotFilter), onOff(after.BotFilter))
	out := rowChanges("path outside the browser cache", except(before), except(after))
	out = append(out, rowChanges("path without a password", open(before), open(after))...)
	out = append(out, rowChanges("IP exception", networks(before.IPExceptions), networks(after.IPExceptions))...)
	return append(out, listChanges(before.AccessRules, after.AccessRules, func(x AccessRule) (string, string) {
		return "rule for " + x.Type + " " + x.match(), x.Action
	})...)
}

// rowChanges is for rows without a value. A path in other letters is another
// row here, because only the page writes them.
func rowChanges(name string, before, after []string) (out []string) {
	for _, row := range before {
		if !slices.Contains(after, row) {
			out = append(out, "Removed "+name+" "+row)
		}
	}
	for _, row := range after {
		if !slices.Contains(before, row) {
			out = append(out, "Added "+name+" "+row)
		}
	}
	return out
}
