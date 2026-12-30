// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package site

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// protectedRouting has every setting that came with format 2.
func protectedRouting() Routing {
	return Routing{Format: 2, Compression: "gzip",
		Access:     []AccessRule{{"address", "203.0.113.7", "deny"}, {"network", "2001:db8::/32", "allow"}, {"network", "0.0.0.0/0", "deny"}, {"bot", "Uptime-Kuma/1.2", "allow"}},
		Exceptions: []string{"203.0.113.8", "198.51.100.0/24"}, CloudflareOnly: true, BotFilter: true,
		Login:  &Login{OpenPaths: []string{"/webhooks/", "/.well-known/apple-developer", "/ping"}},
		Errors: &ErrorLog{30}, Assets: &AssetCache{"week", []string{"/downloads/"}}, CachePolicy: "no-store", Clear: &ClearCommand{Command{"php artisan cache:clear", 5}, true}}
}

func TestRoutingFormats(t *testing.T) {
	want := protectedRouting()
	data, err := want.Document()
	if err != nil {
		t.Fatal(err)
	}
	const saved = `{"format":2,"compression":"gzip","access":[{"type":"address","match":"203.0.113.7","action":"deny"},{"type":"network","match":"2001:db8::/32","action":"allow"},{"type":"network","match":"0.0.0.0/0","action":"deny"},{"type":"bot","match":"Uptime-Kuma/1.2","action":"allow"}],"exceptions":["203.0.113.8","198.51.100.0/24"],"cloudflare_only":true,"bot_filter":true,"login":{"open_paths":["/webhooks/","/.well-known/apple-developer","/ping"]},"errors":{"days":30},"assets":{"lifetime":"week","except":["/downloads/"]},"cache_policy":"no-store","clear":{"text":"php artisan cache:clear","limit":5,"approved":true}}`
	if string(data) != saved {
		t.Fatal(string(data))
	}
	if got, err := ParseRouting(data); err != nil || !reflect.DeepEqual(*got, want) {
		t.Fatalf("%+v %v", got, err)
	}
	// Each new setting needs format 2, and nothing else does. So a document
	// without any of them stays readable for v0.4.6.
	kind := reflect.TypeFor[Routing]()
	old := []string{"Format", "HTTP", "Redirects", "Rewrites", "Headers", "RealIP", "ForwardedServer", "Compression", "MaxBody", "Logs"}
	for i := range kind.NumField() {
		name := kind.Field(i).Name
		if slices.Contains(old, name) {
			continue
		}
		r := Routing{Format: 1}
		reflect.ValueOf(&r).Elem().Field(i).Set(reflect.ValueOf(want).Field(i))
		if r.Validate() == nil {
			t.Error("format 1 has", name)
		}
		if got, err := r.Document(); err != nil || !strings.HasPrefix(string(got), `{"format":2,`) {
			t.Error(name, string(got), err)
		}
		if len(r.Added()) != 1 || len(r.Unconnected()) != 0 {
			t.Error("nothing puts it into use:", name)
		}
	}
	for _, r := range []Routing{fullRouting(), {Format: 1}, *NewRouting(false)} {
		before, err := r.Document()
		if err != nil || len(r.Unconnected()) != 0 {
			t.Fatal(err, r.Unconnected())
		}
		r.Format = 2
		if after, err := r.Document(); err != nil || string(after) != string(before) || !strings.HasPrefix(string(after), `{"format":1`) {
			t.Error("the same settings have two forms:", string(after), err)
		}
	}
	if got, err := ParseRouting([]byte(`{"format":2,"access":[],"exceptions":[],"login":{"open_paths":[]},"assets":{"lifetime":"day","except":[]}}`)); err != nil ||
		!reflect.DeepEqual(*got, Routing{Format: 2, Login: &Login{}, Assets: &AssetCache{Lifetime: "day"}}) {
		t.Errorf("an empty list is another setting: %+v %v", got, err)
	}
	for _, doc := range []string{`{"format":3}`, `{"format":2,"clear":{"text":"a \"b","limit":5}}`, `{"format":2,"clear":{"text":"a","limit":31}}`, `{"format":2,"visitors":["a"]}`, `{"format":2,"login":{"names":["a"]}}`, `{"format":2,"login":{"password":"a"}}`} {
		if _, err := ParseRouting([]byte(doc)); err == nil {
			t.Error("accepted", doc)
		}
	}
	if got, err := ParseRouting([]byte(`{"format":1,"http":true,"max_body":3}`)); err != nil || !reflect.DeepEqual(*got, Routing{Format: 1, HTTP: true, MaxBody: 3}) {
		t.Errorf("format 1 has something new: %+v %v", got, err)
	}
}

func TestAccessRulesRefuse(t *testing.T) {
	hostile := []string{"", " ", "{", "}", "{env.HOME}", "\"", "`", "\\", "\n", "a\nb", "*", "?", "(a|b)", "^bot", "bot$", "[ab]", "é", "\x00", "'", "$", "#", "ab", strings.Repeat("a", 65), " bot", "bot "}
	for _, bad := range hostile {
		for _, kind := range []string{"address", "network", "bot"} {
			if (Routing{Format: 2, Access: []AccessRule{{kind, bad, "deny"}}}).Validate() == nil {
				t.Errorf("%s %q", kind, bad)
			}
		}
		for name, r := range map[string]Routing{
			"exception": {Format: 2, Exceptions: []string{bad}}, "open path": {Format: 2, Login: &Login{[]string{bad}}},
			"excluded path": {Format: 2, Assets: &AssetCache{"day", []string{bad}}}, "lifetime": {Format: 2, Assets: &AssetCache{Lifetime: bad}},
		} {
			if r.Validate() == nil {
				t.Errorf("%s %q", name, bad)
			}
		}
		if bad != "" && (Routing{Format: 2, CachePolicy: bad}).Validate() == nil {
			t.Errorf("cache policy %q", bad)
		}
	}
	rule := func(kind, match, action string) Routing {
		return Routing{Format: 2, Access: []AccessRule{{kind, match, action}}}
	}
	for name, r := range map[string]Routing{
		"another type":            rule("country", "DE", "deny"),
		"another action":          rule("address", "203.0.113.7", "log"),
		"a network as address":    rule("address", "203.0.113.0/24", "deny"),
		"an address as network":   rule("network", "203.0.113.7", "deny"),
		"a network with a host":   rule("network", "203.0.113.7/24", "deny"),
		"an address with a zone":  rule("address", "fe80::1%eth0", "deny"),
		"IPv4 written as IPv6":    rule("address", "::ffff:203.0.113.7", "deny"),
		"a network of IPv4 in v6": rule("network", "::ffff:203.0.113.0/120", "deny"),
		"a long form":             rule("address", "2001:0db8::1", "deny"),
		"capital letters":         rule("address", "2001:DB8::1", "deny"),
		"a leading zero":          rule("address", "203.0.113.07", "deny"),
		"the same network twice":  {Format: 2, Access: []AccessRule{{"network", "203.0.113.7/32", "deny"}, {"address", "203.0.113.7", "allow"}}},
		"the same bot twice":      {Format: 2, Access: []AccessRule{{"bot", "GPTBot", "deny"}, {"bot", "gptbot", "allow"}}},
		"the same exception":      {Format: 2, Exceptions: []string{"203.0.113.7", "203.0.113.7/32"}},
		"too many rules":          many(MaxAccessRules + 1),
		"too many exceptions":     {Format: 2, Exceptions: addresses(MaxExceptions + 1)},
		"a password without TLS":  {Format: 2, HTTP: true, Login: &Login{}},
		"no path at all":          {Format: 2, Login: &Login{[]string{"/"}}},
		"a path out of a folder":  {Format: 2, Login: &Login{[]string{"/a/../b"}}},
		"an encoded path":         {Format: 2, Login: &Login{[]string{"/a%2fb"}}},
		"two slashes":             {Format: 2, Login: &Login{[]string{"/a//b"}}},
		"a path twice":            {Format: 2, Login: &Login{[]string{"/a/", "/A/"}}},
		"too many paths":          {Format: 2, Login: &Login{paths(MaxOpenPaths + 1)}},
		"error log without days":  {Format: 2, Errors: &ErrorLog{}},
		"error log for ever":      {Format: 2, Errors: &ErrorLog{366}},
		"cache for ever":          {Format: 2, Assets: &AssetCache{Lifetime: "forever"}},
	} {
		if r.Validate() == nil {
			t.Error("accepted: " + name)
		}
	}
	for name, r := range map[string]Routing{"rules": many(MaxAccessRules), "exceptions": {Format: 2, Exceptions: addresses(MaxExceptions)}, "paths": {Format: 2, Login: &Login{paths(MaxOpenPaths)}}} {
		if err := r.Validate(); err != nil {
			t.Error(name, err)
		}
	}
}

func many(n int) Routing {
	r := Routing{Format: 2}
	for _, a := range addresses(n) {
		r.Access = append(r.Access, AccessRule{"address", a, "deny"})
	}
	return r
}

func addresses(n int) (out []string) {
	for i := range n {
		out = append(out, fmt.Sprintf("10.0.%d.%d", i/200, i%200))
	}
	return out
}

func paths(n int) (out []string) {
	for i := range n {
		out = append(out, fmt.Sprintf("/open%d/", i))
	}
	return out
}
