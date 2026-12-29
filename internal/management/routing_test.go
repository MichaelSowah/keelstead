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

func fullRouting() *site.Routing {
	return &site.Routing{Format: 1, HTTP: true, Redirects: []site.Redirect{{From: "/home", To: "/", Code: 308}}, Rewrites: []site.Rewrite{{From: "/help/*", To: "/support"}},
		Headers: []site.Header{{On: "request", Name: "X-Region", Value: "eu"}, {On: "response", Name: "Referrer-Policy", Value: "origin"}},
		RealIP:  true, ForwardedServer: true, Compression: "zstd", MaxBody: 64, Logs: &site.AccessLog{Format: "console", Days: 30}}
}

// What the tab shows leads back to the same settings.
func TestRoutingDocument(t *testing.T) {
	for _, kind := range []string{"php", "proxy"} {
		for _, r := range []*site.Routing{fullRouting(), site.NewRouting(false), {Format: 1}, {Format: 1, Compression: "gzip"}} {
			raw, err := RoutingOf(r, 302, kind).Text()
			if err != nil {
				t.Fatal(err)
			}
			d, err := ParseRoutingDocument(raw, kind)
			if err != nil {
				t.Fatal(err)
			}
			got, code, err := d.Settings(kind, "/up")
			if err != nil || code != 302 || !reflect.DeepEqual(got, r) {
				t.Errorf("%s: %v %d\n%+v\n%+v", kind, err, code, got, r)
			}
		}
	}
	// What is left out has its default. HTTPS never ends by leaving it out.
	d, err := ParseRoutingDocument([]byte(`{"rules":null}`), "php")
	if err != nil || !d.HTTPS || !d.Same(RoutingOf(nil, 0, "php")) {
		t.Fatal(d, err)
	}
	raw, _ := d.Text()
	const fields = `{"https":true,"redirect":"301","index":"index.html","rules":[],"version":"Automatic","connect":3,"read":0,"write":0,"wait":0,"stream":"Automatic","buffer":"Automatic","preserve":true,"ip":false,"forward":false,"headers":[],"compression":"Off","limit":null,"cache":"Application default","access":false,"format":"JSON","keep":14,"errors":false}`
	if string(raw) != fields {
		t.Fatal("the tab compares the text, so the order must stay:", string(raw))
	}
	for _, raw := range []string{``, `null`, `[]`, `{"snippet":"x"}`, `{}{}`, `{"limit":"1"}`, `{"rules":[{"proxy":"x"}]}`, `{"index":"\ud800"}`, `{"https":true`} {
		if _, err := ParseRoutingDocument([]byte(raw), "php"); err == nil {
			t.Error("accepted", raw)
		}
	}
	if _, err := ParseRoutingDocument([]byte(`{"index":"`+strings.Repeat("a", site.MaxRouting)+`"}`), "php"); err == nil || err.(*RoutingError).Code != "routing_too_large" {
		t.Error("size", err)
	}
}

// The longest list that is allowed takes little work to check, and a list with
// a wrong row names the first one, wherever it stands and whatever follows.
func TestRoutingLongLists(t *testing.T) {
	// Capital letters, so that each comparison of two paths leaves a trace.
	long := strings.Repeat("A", 150)
	chain := RoutingOf(nil, 0, "docker")
	for i := range site.MaxRules {
		chain.Rules = append(chain.Rules, RoutingRule{Type: "Rewrite", Path: fmt.Sprintf("/%s%d", long, i), Dest: fmt.Sprintf("/%s%d", long, i+1)})
	}
	check := func() error { _, _, err := chain.Settings("docker", "/up"); return err }
	if err := check(); err != nil {
		t.Fatal(err)
	}
	if work := testing.AllocsPerRun(1, func() { _ = check() }); work > 100*site.MaxRules {
		t.Error("too much work for a list of the largest size:", work)
	}
	wrong := func(row int, change func(*RoutingRule)) { change(&chain.Rules[row]) }
	for _, c := range []struct {
		row    int
		code   string
		change func(*RoutingRule)
	}{
		{99, "rule_loop dest", func(r *RoutingRule) { r.Dest = chain.Rules[40].Path }},
		{98, "rule_overlap path", func(r *RoutingRule) { r.Path = chain.Rules[3].Path }},
		{70, "rule_loop dest", func(r *RoutingRule) { r.Dest = chain.Rules[70].Path }},
		{69, "rule_health path", func(r *RoutingRule) { r.Path = "/UP" }},
		{50, "invalid dest", func(r *RoutingRule) { r.Dest = "//x" }},
		{20, "rule_loop dest", func(r *RoutingRule) { r.Dest = chain.Rules[0].Path }},
		{0, "invalid type", func(r *RoutingRule) { r.Type = "" }},
	} {
		wrong(c.row, c.change)
		var e *RoutingError
		if err := check(); !errors.As(err, &e) || e.Row == nil || *e.Row != c.row || e.Code+" "+e.Field != c.code {
			t.Errorf("row %d: %+v, want %s", c.row, e, c.code)
		}
	}
}

// A refusal points at the row and the field, and never repeats the value.
func TestRoutingRefusals(t *testing.T) {
	rules := func(rows ...string) func(*RoutingDocument) {
		return func(d *RoutingDocument) {
			for _, row := range rows {
				from, to, _ := strings.Cut(row, " ")
				d.Rules = append(d.Rules, RoutingRule{"Redirect", from, to, "301"})
			}
		}
	}
	header := func(rows ...RoutingHeader) func(*RoutingDocument) {
		return func(d *RoutingDocument) { d.Headers = rows }
	}
	limit := func(n int) func(*RoutingDocument) { return func(d *RoutingDocument) { d.Limit = &n } }
	for name, test := range map[string]struct {
		change func(*RoutingDocument)
		want   string
	}{
		"health":           {rules("/a /b", "/up /b"), "rule_health rules 1 path"},
		"health, letters":  {rules("/UP /b"), "rule_health rules 0 path"},
		"health, below":    {rules("/up/* /b"), ""},
		"health, not mine": {rules("/up/ /b"), ""},
		"overlap":          {rules("/a /x", "/blog/* /x", "/BLOG/one /x"), "rule_overlap rules 2 path"},
		"twice":            {rules("/a /x", "/a /y"), "rule_overlap rules 1 path"},
		"loop":             {rules("/a /b", "/b /c", "/c /a"), "rule_loop rules 2 dest"},
		"own loop":         {rules("/a/* /a/b"), "rule_loop rules 0 dest"},
		"same as a probe":  {rules("/x /a", "/y /b", "/z /A"), ""},
		"whole site":       {rules("/* /x"), "invalid rules 0 path"},
		"start page":       {rules("/ /x"), "invalid rules 0 path"},
		"certificate path": {rules("/.well-known/* /x"), "invalid rules 0 path"},
		"other site":       {rules("/x https://example.com"), "invalid rules 0 dest"},
		"no slash":         {rules("/x //example.com"), "invalid rules 0 dest"},
		"traversal":        {rules("/x /a/../b"), "invalid rules 0 dest"},
		"rule type":        {func(d *RoutingDocument) { d.Rules = []RoutingRule{{"Reverse proxy", "/x", "/y", ""}} }, "invalid rules 0 type"},
		"rewrite code":     {func(d *RoutingDocument) { d.Rules = []RoutingRule{{"Rewrite", "/x", "/y", "301"}} }, "invalid rules 0 code"},
		"redirect code":    {func(d *RoutingDocument) { d.Rules = []RoutingRule{{"Redirect", "/x", "/y", "0301"}} }, "invalid rules 0 code"},
		"too many rules":   {func(d *RoutingDocument) { d.Rules = make([]RoutingRule, 101) }, "invalid rules - "},
		"too many headers": {func(d *RoutingDocument) { d.Headers = make([]RoutingHeader, 51) }, "invalid headers - "},
		"cookie":           {header(RoutingHeader{"Response", "Set-Cookie", "a=b"}), "invalid headers 0 name"},
		"managed header":   {header(RoutingHeader{"Request", "X-Forwarded-For", "a"}), "invalid headers 0 name"},
		"policy request":   {header(RoutingHeader{"Request", "Referrer-Policy", "origin"}), "invalid headers 0 name"},
		"header value":     {header(RoutingHeader{"Request", "X-A", "{env.SECRET}"}), "invalid headers 0 value"},
		"header twice":     {header(RoutingHeader{"Request", "X-A", "a"}, RoutingHeader{"Response", "X-A", "a"}, RoutingHeader{"Request", "x-a", "b"}), "invalid headers 2 name"},
		"header type":      {header(RoutingHeader{"response", "X-A", "a"}), "invalid headers 0 type"},
		"no request":       {limit(0), "invalid  - limit"},
		"large request":    {limit(4097), "invalid  - limit"},
		"alias code":       {func(d *RoutingDocument) { d.Redirect = "303" }, "invalid  - redirect"},
		"compression":      {func(d *RoutingDocument) { d.Compression = "br" }, "invalid  - compression"},
		"log format":       {func(d *RoutingDocument) { d.Format = "json" }, "invalid  - format"},
		"log days":         {func(d *RoutingDocument) { d.Keep = 366 }, "invalid  - keep"},
		"cache":            {func(d *RoutingDocument) { d.Cache = "Public" }, "invalid  - cache"},
		"later timeout":    {func(d *RoutingDocument) { d.Read = 5 }, "not_connected  - read"},
		"later host":       {func(d *RoutingDocument) { d.Preserve = false }, "not_connected  - preserve"},
	} {
		d := RoutingOf(nil, 0, "php")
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

// Every text goes into one configuration for all sites. No character that
// means something to Caddy may pass in any field.
func TestHostileRouting(t *testing.T) {
	hostile := []string{"{", "}", "{env.HOME}", "{$HOME}", "\"", "`", "\\", "\n", "\r\n}\nhttps://evil.example {", "\t", "\x00", "#", "'", "$", "<", "é", "\u2028", "%0a", "|", "*", "?a", "@live", "&", "~", "!"}
	for _, bad := range hostile {
		for field, change := range map[string]func(*RoutingDocument, string){
			"path":        func(d *RoutingDocument, v string) { d.Rules[0].Path = v },
			"dest":        func(d *RoutingDocument, v string) { d.Rules[0].Dest = v },
			"code":        func(d *RoutingDocument, v string) { d.Rules[0].Code = v },
			"rule type":   func(d *RoutingDocument, v string) { d.Rules[0].Type = v },
			"name":        func(d *RoutingDocument, v string) { d.Headers[0].Name = v },
			"value":       func(d *RoutingDocument, v string) { d.Headers[0].Value = v },
			"header type": func(d *RoutingDocument, v string) { d.Headers[0].Type = v },
			"redirect":    func(d *RoutingDocument, v string) { d.Redirect = v },
			"compression": func(d *RoutingDocument, v string) { d.Compression = v },
			"format":      func(d *RoutingDocument, v string) { d.Format = v },
			"index":       func(d *RoutingDocument, v string) { d.Index = v },
			"version":     func(d *RoutingDocument, v string) { d.Version = v },
			"stream":      func(d *RoutingDocument, v string) { d.Stream = v },
			"buffer":      func(d *RoutingDocument, v string) { d.Buffer = v },
			"cache":       func(d *RoutingDocument, v string) { d.Cache = v },
			"open path":   func(d *RoutingDocument, v string) { d.OpenPaths = []string{v} },
			"exception":   func(d *RoutingDocument, v string) { d.IPExceptions = []string{v} },
			"no cache":    func(d *RoutingDocument, v string) { d.AssetExcept = []string{v} },
			"lifetime":    func(d *RoutingDocument, v string) { d.AssetCache = v },
			"access type": func(d *RoutingDocument, v string) { d.AccessRules = []AccessRule{{v, "203.0.113.7", "Deny"}} },
			"match":       func(d *RoutingDocument, v string) { d.AccessRules = []AccessRule{{"IP address", v, "Deny"}} },
			"action":      func(d *RoutingDocument, v string) { d.AccessRules = []AccessRule{{"IP address", "203.0.113.7", v}} },
		} {
			for _, usual := range []string{"", "/a", "301", "X-A"} {
				d := RoutingOf(nil, 0, "php")
				d.Rules = []RoutingRule{{"Redirect", "/from", "/to", "301"}}
				d.Headers = []RoutingHeader{{"Request", "X-A", "b"}}
				change(&d, usual+bad)
				if _, _, err := d.Settings("php", "/up"); err == nil {
					t.Errorf("%s accepted %q", field, usual+bad)
				} else if len(bad) > 3 && strings.Contains(err.Error(), bad) {
					t.Errorf("%s: the refusal repeats the value: %v", field, err)
				}
			}
		}
	}
}

func TestRoutingChanges(t *testing.T) {
	before, after := RoutingOf(nil, 0, "php"), RoutingOf(fullRouting(), 302, "php")
	want := []string{"Force HTTPS: on → off", "Redirect code of further names: 301 → 302", "Added redirect /home → / (308)", "Added rewrite /help/* → /support",
		"Added request header X-Region → eu", "Added response header Referrer-Policy → origin", "X-Real-IP: off → on", "X-Forwarded-Server: off → on",
		"Compression: Off → Zstandard + gzip", "Largest request: no limit → 64 MB", "Access logs: off → Console, 30 days"}
	if got := RoutingChanges(before, after); !slices.Equal(got, want) {
		t.Error(strings.Join(got, "\n"))
	}
	next := RoutingOf(fullRouting(), 302, "php")
	next.Rules = []RoutingRule{{"Redirect", "/HOME", "/start", "308"}}
	if got := RoutingChanges(after, next); !slices.Equal(got, []string{"Removed rewrite /help/*", "Changed redirect /HOME: / (308) → /start (308)"}) {
		t.Error(got)
	}
	if after.Same(before) || !after.Same(RoutingOf(fullRouting(), 302, "php")) {
		t.Error("same")
	}
	// Every field that this release connects must be part of the comparison.
	kind := reflect.TypeFor[RoutingDocument]()
	later := []string{"Index", "Version", "Connect", "Read", "Write", "Wait", "Stream", "Buffer", "Preserve"}
	elsewhere := []string{"Cache", "Errors", "RoutingAccess"} // See TestAccessChanges.
	for i := range kind.NumField() {
		d := RoutingOf(fullRouting(), 302, "php")
		reflect.ValueOf(&d).Elem().Field(i).Set(reflect.ValueOf(before).Field(i))
		if name := kind.Field(i).Name; !slices.Contains(later, name) && !slices.Contains(elsewhere, name) && d.Same(after) {
			t.Error("a changed", name, "is not seen")
		}
	}
}

func TestParseRoutingSave(t *testing.T) {
	in, code := ParseRoutingSave([]byte(`{"number":7,"document":{"https":true}}`))
	if code != "" || in.Number != 7 || string(in.Document) != `{"https":true}` {
		t.Fatal(in, code)
	}
	largest, _ := json.Marshal(RoutingSave{1 << 53, []byte(`{"index":"` + strings.Repeat("a", site.MaxRouting-12) + `"}`)})
	if _, code = ParseRoutingSave(largest); code != "" {
		t.Error("largest document", code)
	}
	for raw, want := range map[string]string{
		`{"number":1}`: "invalid", `{"number":-1,"document":{}}`: "invalid", `{"number":1,"document":{},"x":1}`: "invalid", `{"number":1,"document":null}`: "invalid",
		`{"number":1,"number":2,"document":{}}`: "invalid", `{"Number":1,"document":{}}`: "invalid",
		`{"number":1,"document":{"index":"` + strings.Repeat("a", site.MaxRouting) + `"}}`: "routing_too_large", strings.Repeat(" ", maxRoutingBody+1): "routing_too_large",
	} {
		if _, code := ParseRoutingSave([]byte(raw)); code != want {
			t.Errorf("%.60s: %q", raw, code)
		}
	}
}
