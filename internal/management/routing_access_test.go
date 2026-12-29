// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/site"
)

// protectedDocument has every setting of v0.4.7.
func protectedDocument() RoutingDocument {
	d := RoutingOf(fullRouting(), 302, "php")
	d.HTTPS, d.Errors, d.Cache = true, true, "Private · 5 minutes"
	d.RoutingAccess = RoutingAccess{BasicAuth: true, OpenPaths: []string{"/webhooks/", "/ping"}, CloudflareOnly: true, BotFilter: true,
		IPExceptions: []string{"203.0.113.8", "198.51.100.0/24"}, AccessRules: []AccessRule{{"IP address", "2001:db8::1", "Deny"}, {"Network", "192.0.2.0/24", "Allow"}, {"Bot", "Uptime-Kuma", "Allow"}},
		ErrorKeep: 30, AssetCache: "1 week", AssetExcept: []string{"/downloads/"}}
	return d
}

func TestAccessDocument(t *testing.T) {
	want := protectedDocument()
	r, code, err := want.Settings("php", "/up")
	if err != nil {
		t.Fatal(err)
	}
	if r.Format != 2 || r.Login == nil || !slices.Equal(r.Login.OpenPaths, want.OpenPaths) || !r.CloudflareOnly || !r.BotFilter || r.Errors.Days != 30 ||
		r.Assets.Lifetime != "week" || r.CachePolicy != "private" || !slices.Equal(r.Exceptions, want.IPExceptions) || !slices.Equal(r.Access,
		[]site.AccessRule{{Type: "address", Match: "2001:db8::1", Action: "deny"}, {Type: "network", Match: "192.0.2.0/24", Action: "allow"}, {Type: "bot", Match: "Uptime-Kuma", Action: "allow"}}) {
		t.Fatalf("%+v", r)
	}
	// Through the inventory and back to the page.
	saved, err := r.Document()
	if err != nil {
		t.Fatal(err)
	}
	if r, err = site.ParseRouting(saved); err != nil {
		t.Fatal(err)
	}
	if got := RoutingOf(r, code, "php"); !reflect.DeepEqual(got, want) {
		t.Fatalf("%+v", got)
	}
	text, err := want.Text()
	if err != nil {
		t.Fatal(err)
	}
	if got, err := ParseRoutingDocument(text, "php"); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("%+v %v", got, err)
	}
	// Every form of an address is one address, and leads to no change.
	typed := want
	typed.IPExceptions = []string{"203.0.113.8/32", "198.51.100.0/24"}
	typed.AccessRules = append([]AccessRule{{"IP address", "2001:0DB8:0::1", "Deny"}}, want.AccessRules[1:]...)
	if other, _, err := typed.Settings("php", "/up"); err != nil || !reflect.DeepEqual(other, r) || !typed.Same(want) {
		t.Errorf("%+v %v", other, err)
	}
}

// A document without the new settings has the form that v0.4.6 saved and reads,
// and leads to the same settings.
func TestAccessOff(t *testing.T) {
	d := RoutingOf(fullRouting(), 302, "php")
	text, err := d.Text()
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err = json.Unmarshal(text, &fields); err != nil {
		t.Fatal(err)
	}
	kind := reflect.TypeFor[RoutingDocument]()
	for i := range kind.NumField() - 1 {
		name := kind.Field(i).Tag.Get("json")
		if _, there := fields[name]; !there {
			t.Error("missing:", name)
		}
		delete(fields, name)
	}
	if !kind.Field(kind.NumField()-1).Anonymous || len(fields) != 0 {
		t.Error("v0.4.6 does not know:", fields)
	}
	got, err := ParseRoutingDocument(text, "php")
	if err != nil || !reflect.DeepEqual(got, d) {
		t.Errorf("%+v %v", got, err)
	}
	r, _, err := got.Settings("php", "/up")
	if err != nil || r.Format != 1 || Later(r, "upgrade") != nil {
		t.Errorf("%+v %v", r, err)
	}
	// What stays behind a switch that is off changes nothing.
	kept := d
	kept.OpenPaths, kept.AssetExcept, kept.ErrorKeep = []string{"/a"}, []string{"/b"}, 3
	if other, _, err := kept.Settings("php", "/up"); err != nil || !reflect.DeepEqual(other, r) || !kept.Same(d) {
		t.Errorf("%+v %v", other, err)
	}
}

func TestAccessRefusals(t *testing.T) {
	rows := func(n int) (out []string) {
		for i := range n {
			out = append(out, fmt.Sprintf("/a%d", i))
		}
		return out
	}
	rule := func(rows ...AccessRule) func(*RoutingDocument) {
		return func(d *RoutingDocument) { d.AccessRules = rows }
	}
	for name, test := range map[string]struct {
		change func(*RoutingDocument)
		want   string
	}{
		"nothing":           {func(d *RoutingDocument) {}, ""},
		"no HTTPS":          {func(d *RoutingDocument) { d.HTTPS = false }, "https_required  - basicAuth"},
		"open path":         {func(d *RoutingDocument) { d.OpenPaths = []string{"/a", "b"} }, "invalid openPaths 1 "},
		"path, switch off":  {func(d *RoutingDocument) { d.BasicAuth, d.OpenPaths = false, []string{"/a/../b"} }, "invalid openPaths 0 "},
		"whole site":        {func(d *RoutingDocument) { d.OpenPaths = []string{"/"} }, "invalid openPaths 0 "},
		"path twice":        {func(d *RoutingDocument) { d.OpenPaths = []string{"/a", "/b", "/A"} }, "invalid openPaths 2 "},
		"too many paths":    {func(d *RoutingDocument) { d.OpenPaths = rows(51) }, "invalid openPaths - "},
		"excluded path":     {func(d *RoutingDocument) { d.AssetExcept = []string{"*.js"} }, "invalid assetExcept 0 "},
		"exception":         {func(d *RoutingDocument) { d.IPExceptions = []string{"203.0.113.7", "203.0.113.7/24"} }, "invalid ipExceptions 1 "},
		"exception twice":   {func(d *RoutingDocument) { d.IPExceptions = []string{"2001:db8::1", "2001:DB8::1"} }, "invalid ipExceptions 1 "},
		"address":           {rule(AccessRule{"Bot", "GPTBot", "Deny"}, AccessRule{"IP address", "203.0.113", "Deny"}), "invalid accessRules 1 match"},
		"network":           {rule(AccessRule{"Network", "203.0.113.7/24", "Deny"}), "invalid accessRules 0 match"},
		"no length":         {rule(AccessRule{"Network", "203.0.113.0", "Deny"}), "invalid accessRules 0 match"},
		"network as one":    {rule(AccessRule{"IP address", "203.0.113.0/24", "Deny"}), "invalid accessRules 0 match"},
		"same address":      {rule(AccessRule{"IP address", "203.0.113.7", "Deny"}, AccessRule{"IP address", "203.0.113.7", "Allow"}), "invalid accessRules 1 match"},
		"pattern":           {rule(AccessRule{"Bot", ".*bot", "Deny"}), "invalid accessRules 0 match"},
		"rule type":         {rule(AccessRule{"address", "203.0.113.7", "Deny"}), "invalid accessRules 0 type"},
		"rule action":       {rule(AccessRule{"IP address", "203.0.113.7", "deny"}), "invalid accessRules 0 action"},
		"too many rules":    {rule(make([]AccessRule, 101)...), "invalid accessRules - "},
		"error days":        {func(d *RoutingDocument) { d.ErrorKeep = 366 }, "invalid  - errorKeep"},
		"days, switch off":  {func(d *RoutingDocument) { d.Errors, d.ErrorKeep = false, 0 }, "invalid  - errorKeep"},
		"lifetime":          {func(d *RoutingDocument) { d.AssetCache = "week" }, "invalid  - assetCache"},
		"no lifetime":       {func(d *RoutingDocument) { d.AssetCache = "" }, "invalid  - assetCache"},
		"no lifetime, fine": {func(d *RoutingDocument) { d.AssetCache = "Off" }, ""},
	} {
		d := protectedDocument()
		test.change(&d)
		_, _, err := d.Settings("php", "/up")
		got := ""
		var e *RoutingError
		if errors.As(err, &e) {
			row := "-"
			if e.Row != nil {
				row = fmt.Sprint(*e.Row)
			}
			got = e.Code + " " + e.Area + " " + row + " " + e.Field
		}
		if got != test.want {
			t.Errorf("%s: %q, want %q", name, got, test.want)
		}
	}
}

// Every new setting is seen in a review, and each one alone is refused until
// something puts it into use.
func TestAccessChanges(t *testing.T) {
	off := RoutingOf(nil, 0, "php")
	on := protectedDocument()
	want := []string{"Error logs: off → 30 days", "Cache policy: Application default → Private · 5 minutes", "Browser cache of files: Off → 1 week", "Basic authentication: off → on",
		"Cloudflare only: off → on", "Bot filtering: off → on", "Added path outside the browser cache /downloads/", "Added path without a password /webhooks/", "Added path without a password /ping",
		"Added IP exception 203.0.113.8", "Added IP exception 198.51.100.0/24", "Added rule for IP address 2001:db8::1 → Deny", "Added rule for Network 192.0.2.0/24 → Allow", "Added rule for Bot Uptime-Kuma → Allow"}
	if got := RoutingChanges(RoutingOf(fullRouting(), 302, "php"), on); !slices.Equal(got, append([]string{"Force HTTPS: off → on"}, want...)) {
		t.Error(strings.Join(got, "\n"))
	}
	if got := RoutingChanges(on, on); len(got) != 0 {
		t.Error(got)
	}
	kind := reflect.TypeFor[RoutingAccess]()
	for i := range kind.NumField() {
		d := protectedDocument()
		reflect.ValueOf(&d.RoutingAccess).Elem().Field(i).Set(reflect.ValueOf(off.RoutingAccess).Field(i))
		if d.Same(on) {
			t.Error("a changed", kind.Field(i).Name, "is not seen")
		}
	}

	for name, change := range map[string]func(*RoutingDocument){
		"accessRules":    func(d *RoutingDocument) { d.AccessRules = on.AccessRules },
		"ipExceptions":   func(d *RoutingDocument) { d.IPExceptions = on.IPExceptions },
		"cloudflareOnly": func(d *RoutingDocument) { d.CloudflareOnly = true },
		"botFilter":      func(d *RoutingDocument) { d.BotFilter = true },
		"basicAuth":      func(d *RoutingDocument) { d.BasicAuth = true },
		"errors":         func(d *RoutingDocument) { d.Errors = true },
		"assetCache":     func(d *RoutingDocument) { d.AssetCache = "1 year" },
		"cache":          func(d *RoutingDocument) { d.Cache = "Revalidate" },
	} {
		d := RoutingOf(nil, 0, "php")
		change(&d)
		r, _, err := d.Settings("php", "/up")
		if err != nil || r.Format != 2 || d.Same(off) {
			t.Fatal(name, r, err)
		}
		var e *RoutingError
		if later := slices.Contains([]string{"errors", "assetCache", "cache"}, name); later != errors.As(Later(r, ""), &e) || later && (e.Code != "not_connected" || e.Field != name || e.Command != "") {
			t.Errorf("%s: %+v", name, e)
		}
		if !errors.As(Later(r, "run this"), &e) || e.Code != "upgrade_required" || e.Field != name || e.Problem().Command != "run this" || !strings.Contains(e.Error(), "run this first") {
			t.Errorf("%s: %+v", name, e)
		}
	}
}
