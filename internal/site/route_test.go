// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package site

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func fullRouting() Routing {
	return Routing{Format: 1, HTTP: true, Redirects: []Redirect{{"/home", "/start", 308}, {"/Blog/*", "/articles", 301}},
		Rewrites: []Rewrite{{"/help", "/support"}}, Headers: []Header{{"response", "X-Frame-Options", "DENY"}, {"request", "X-Region", "eu-central"}, {"response", "Referrer-Policy", "no-referrer"}},
		RealIP: true, ForwardedServer: true, Compression: "zstd", MaxBody: 4096, Logs: &AccessLog{"json", 14}}
}

func TestRoutingDocument(t *testing.T) {
	for _, want := range []Routing{{Format: 1}, fullRouting()} {
		data, err := want.Document()
		if err != nil {
			t.Fatal(err)
		}
		got, err := ParseRouting(data)
		if err != nil || !reflect.DeepEqual(*got, want) {
			t.Fatal(string(data), err)
		}
	}
	if data, _ := (Routing{Format: 1}).Document(); string(data) != `{"format":1}` {
		t.Fatal("settings that are off are written down:", string(data))
	}
	if got, err := ParseRouting([]byte(`{"format":1,"redirects":[],"rewrites":[],"headers":[]}`)); err != nil || !reflect.DeepEqual(*got, Routing{Format: 1}) {
		t.Fatal("an empty list is another setting", err)
	}
	for name, doc := range map[string]string{
		"later format": `{"format":3}`, "no format": `{}`, "unknown setting": `{"format":1,"basic_auth":true}`,
		"two documents": `{"format":1}{"format":1}`, "cut off": `{"format":1`, "large": `{"format":1` + strings.Repeat(" ", MaxRouting) + `}`,
	} {
		if _, err := ParseRouting([]byte(doc)); err == nil {
			t.Error("accepted: " + name)
		}
	}
}

// None of these may reach the Caddyfile.
func TestRoutingRefuses(t *testing.T) {
	hostile := []string{"", " ", "x", "/", "/*", "/a*", "/a/*/b", "/a b", "/a\n", "/a\"", "/a`", "/{path}", "/{$HOME}", "/a\\b", "/../a", "/a/./b", "/a/.", "//a", "/a?b=c", "/a#b",
		"/é", "/%2e%2e", "/.well-known/acme-challenge/x", "/.WELL-known/*", "https://other.example.com", "/" + strings.Repeat("a", 1024)}
	for _, from := range hostile {
		for kind, r := range map[string]Routing{"redirect": {Format: 1, Redirects: []Redirect{{from, "/new", 301}}}, "rewrite": {Format: 1, Rewrites: []Rewrite{{from, "/new"}}}} {
			if r.Validate() == nil {
				t.Errorf("%s from %q", kind, from)
			}
		}
		if from == "/" {
			continue // The start page is a good destination.
		}
		if (Routing{Format: 1, Rewrites: []Rewrite{{"/old", from}}}).Validate() == nil {
			t.Errorf("rewrite to %q", from)
		}
	}
	for name, rules := range map[string][]Rewrite{
		"same path": {{"/a", "/b"}, {"/a", "/c"}}, "same path in capitals": {{"/a", "/b"}, {"/A", "/c"}},
		"overlap": {{"/a/*", "/b"}, {"/a/x", "/c"}}, "overlap, other order": {{"/a/x", "/c"}, {"/a/*", "/b"}},
		"to itself": {{"/a", "/a"}}, "to itself in capitals": {{"/a", "/A"}}, "into itself": {{"/a/*", "/a/b"}},
		"circle": {{"/a", "/b"}, {"/b", "/c"}, {"/c", "/a"}}, "into a circle": {{"/x", "/a"}, {"/a", "/b"}, {"/b", "/a"}},
	} {
		if (Routing{Format: 1, Rewrites: rules}).Validate() == nil {
			t.Error("accepted: " + name)
		}
	}
	if err := (Routing{Format: 1, Rewrites: []Rewrite{{"/a", "/b"}, {"/b", "/c"}, {"/a/*", "/"}}}).Validate(); err != nil {
		t.Error("refused a chain that ends", err)
	}
	for _, h := range []Header{{"request", "Cookie", "a"}, {"request", "Referrer-Policy", "a"}, {"both", "X-A", "a"}, {"response", "Content-Length", "1"}, {"response", "Set-Cookie", "a"},
		{"request", "X-Forwarded-For", "a"}, {"request", "x-real-ip", "a"}, {"response", "X-Keelstead-Revision", "1"}, {"request", "X-Accel-Redirect", "a"}, {"request", "X-Sendfile-Type", "a"},
		{"request", "X-HTTP-Method-Override", "a"}, {"response", "X-A\n", "a"}, {"response", "X-A", ""}, {"response", "X-A", "  "}, {"response", "X-A", `a"`}, {"response", "X-A", "a\nb"},
		{"response", "X-A", "{env.HOME}"}, {"response", "X-A", "a\\"}, {"response", "X-A", "`"}, {"response", "X-A", strings.Repeat("a", MaxHeaderValue+1)}, {"response", "-X-A", "a"}} {
		if (Routing{Format: 1, Headers: []Header{h}}).Validate() == nil {
			t.Errorf("header %q", h)
		}
	}
	change := func(fn func(*Routing)) Routing { r := fullRouting(); fn(&r); return r }
	for name, r := range map[string]Routing{
		"code":         change(func(r *Routing) { r.Redirects[0].Code = 303 }),
		"header twice": change(func(r *Routing) { r.Headers = append(r.Headers, Header{"request", "x-region", "a"}) }),
		"many headers": change(func(r *Routing) {
			r.Headers = nil
			for i := range 51 {
				r.Headers = append(r.Headers, Header{"request", fmt.Sprint("X-A", i), "a"})
			}
		}),
		"many rules": change(func(r *Routing) {
			r.Rewrites = nil
			for i := range 99 {
				r.Rewrites = append(r.Rewrites, Rewrite{fmt.Sprint("/a", i), "/b"})
			}
		}),
		"compression":    change(func(r *Routing) { r.Compression = "br" }),
		"negative limit": change(func(r *Routing) { r.MaxBody = -1 }),
		"large limit":    change(func(r *Routing) { r.MaxBody = 4097 }),
		"log format":     change(func(r *Routing) { r.Logs.Format = "logfmt" }),
		"log days":       change(func(r *Routing) { r.Logs.Days = 366 }),
	} {
		if r.Validate() == nil {
			t.Error("accepted: " + name)
		}
	}
}

func TestRoutingCovers(t *testing.T) {
	r := fullRouting()
	for path, want := range map[string]bool{"/home": true, "/HOME?full=1": true, "/blog/up": true, "/blog": false, "/help": true, "/up": false, "/": false, "/homes": false,
		"//home": true, "/x/../home": true, "/./home": true, "/%68ome": true, "/%68OME?a": true, "/blog//up": true, "/x/..//blog/": true, "/home/": false, "/home%2F": false, "/blog/..": false, "/%zz": false} {
		if r.Covers(path) != want {
			t.Error(path)
		}
	}
	if (*Routing)(nil).Covers("/") {
		t.Error("no settings cover a path")
	}
}

func TestRouteNames(t *testing.T) {
	id := "00000000-0000-4000-8000-000000000001"
	route := func(fn func(*Route)) *Route {
		r := &Route{Names: []Name{{"old.example.com", false}, {"www.example.com", true}}, Code: 301,
			Certificates: []Certificate{{id, strings.Repeat("a", 64), []string{"example.com", "www.example.com"}, []string{"example.com", "*.example.com"}}}}
		fn(r)
		return r
	}
	good := route(func(*Route) {})
	if err := good.Validate("example.com"); err != nil {
		t.Fatal(err)
	}
	if err := (*Route)(nil).Validate("example.com"); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(good.Serving("example.com"), []string{"example.com", "www.example.com"}) || !reflect.DeepEqual(good.Redirecting(), []string{"old.example.com"}) {
		t.Fatal(good.Serving("example.com"), good.Redirecting())
	}
	if c, ok := good.Certificate("old.example.com"); ok || c.ID != "" {
		t.Fatal("a certificate for a name that does not use it")
	}
	c := good.Certificates[0]
	for name, want := range map[string]bool{"example.com": true, "WWW.example.com": true, "a.b.example.com": false, "example.org": false, "com": false} {
		if c.Fits(name) != want {
			t.Error(name)
		}
	}
	for name, r := range map[string]*Route{
		"main name":          route(func(r *Route) { r.Names[0].Name = "example.com" }),
		"twice":              route(func(r *Route) { r.Names[0].Name = "www.example.com" }),
		"capitals":           route(func(r *Route) { r.Names[0].Name = "Old.example.com" }),
		"wildcard":           route(func(r *Route) { r.Names[0].Name = "*.example.com" }),
		"private address":    route(func(r *Route) { r.Names[0].Name = "site-3f9a1c20.localhost" }),
		"code":               route(func(r *Route) { r.Code = 200 }),
		"unused certificate": route(func(r *Route) { r.Certificates[0].Names = nil }),
		"fingerprint":        route(func(r *Route) { r.Certificates[0].Fingerprint = "" }),
		"foreign name":       route(func(r *Route) { r.Certificates[0].Names = []string{"shop.example.com"} }),
		"name not covered":   route(func(r *Route) { r.Certificates[0].Covers = []string{"example.com"} }),
		"two for one name":   route(func(r *Route) { r.Certificates = append(r.Certificates, r.Certificates[0]) }),
		"settings":           route(func(r *Route) { r.Rules = &Routing{} }),
		"many names": route(func(r *Route) {
			r.Certificates, r.Names = nil, nil
			for i := range MaxNames + 1 {
				r.Names = append(r.Names, Name{fmt.Sprintf("a%d.example.com", i), true})
			}
		}),
	} {
		if r.Validate("example.com") == nil {
			t.Error("accepted: " + name)
		}
	}
}

// Reviews and backups carry a site as JSON. Without new settings that must
// stay what it was.
func TestRouteLeavesOtherSitesAlone(t *testing.T) {
	data, err := json.Marshal(Site{})
	if err != nil || strings.Contains(string(data), "Route") {
		t.Fatal(string(data), err)
	}
	rules := fullRouting()
	want := Site{Route: &Route{Names: []Name{{"a.test", true}}, Code: 301, Rules: &rules}}
	var got Site
	if data, err = json.Marshal(want); err == nil {
		err = json.Unmarshal(data, &got)
	}
	if err != nil || !got.Equal(want) {
		t.Fatal(string(data), err)
	}
}

func TestRouteClean(t *testing.T) {
	for _, empty := range []*Route{nil, {}, {Code: 301}, {Names: []Name{}, Certificates: []Certificate{}}} {
		if got := empty.Clean(); got != nil {
			t.Errorf("%+v", got)
		}
	}
	names := []Name{{Name: "b.test"}, {Name: "a.test", Serves: true}}
	r := &Route{Names: names, Code: 302, Certificates: []Certificate{{ID: "2", Names: []string{"b.test", "a.test"}}, {ID: "1"}}}
	got := r.Clean()
	if got.Names[0].Name != "a.test" || got.Certificates[0].ID != "1" || got.Certificates[1].Names[0] != "a.test" || got.Code != 302 {
		t.Errorf("%+v", got)
	}
	if names[0].Name != "b.test" || r.Certificates[0].Names[0] != "b.test" {
		t.Error("changed the original")
	}
	if got = (&Route{Code: 301, Rules: &Routing{Format: 1}}).Clean(); got == nil || got.Code != 0 {
		t.Errorf("%+v", got)
	}
}
