// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"encoding/json"
	"strings"
	"testing"
)

func proxyForm(change map[string]any) []byte {
	form := map[string]any{"type": "proxy", "upstream": "http://10.0.0.5:3000", "healthPath": "/", "follow": false, "access": "public", "domain": "docs.example.com", "dailyBackup": ""}
	for k, v := range change {
		if form[k] = v; v == "without" {
			delete(form, k)
		}
	}
	data, _ := json.Marshal(form)
	return data
}

func TestProxySetupForm(t *testing.T) {
	for name, change := range map[string]map[string]any{
		"public":     nil,
		"private":    {"access": "private", "domain": "without", "address": "site-3f9a1c20.localhost", "dailyBackup": "02:00"},
		"a choice":   {"keepHost": false, "follow": true, "upstream": "https://api.example.com"},
		"an address": {"upstream": "https://api.example.com", "upstreamAddress": "93.184.216.34:443"},
	} {
		in, ok := ParseDeployment("setup_preview", proxyForm(change))
		if !ok || in.Setup.Upstream == "" || (in.Setup.KeepHost != nil) != (name == "a choice") {
			t.Fatal(name, in, ok)
		}
		in.Setup.Environment = filesID
		if !in.Setup.Sealed(true, in.Setup.Domain) {
			t.Error(name, "in the queue")
		}
	}
	for name, change := range map[string]map[string]any{
		"no upstream":           {"upstream": "without"},
		"an empty upstream":     {"upstream": ""},
		"an empty address":      {"upstreamAddress": ""},
		"a name as address":     {"upstreamAddress": "api.example.com:443"},
		"an address, no port":   {"upstreamAddress": "93.184.216.34"},
		"a long upstream":       {"upstream": "https://" + strings.Repeat("a", 300)},
		"no health path":        {"healthPath": "without"},
		"a health path outside": {"healthPath": "up"},
		"no choice to follow":   {"follow": "without"},
		"an empty choice":       {"keepHost": nil},
		"files":                 {"preparedId": filesID},
		"an image":              {"image": "ghcr.io/a/b:1", "digest": setupDigest},
		"a port":                {"port": 8080},
		"memory":                {"memoryMiB": 512},
		"a database":            {"database": true},
		"variables":             {"variables": []any{}},
		"a start command":       {"startCommand": "node a.js"},
		"commands":              {"commandSet": map[string]any{}},
		"a worker":              {"workers": 1},
		"another access":        {"access": "test"},
		"a name in private":     {"access": "private"},
		"an approved address":   {"origin": map[string]any{"URL": "https://a.test"}},
		"a wrong backup time":   {"dailyBackup": "25:00"},
		"the choices for PHP":   {"type": "php"},
	} {
		if in, ok := ParseDeployment("setup_preview", proxyForm(change)); ok {
			t.Errorf("%s: took %+v", name, in.Setup)
		}
	}
	if e := SetupRefusal("setup_preview", proxyForm(map[string]any{"upstream": ""})); e != (SetupError{Code: "upstream_invalid", Field: "upstream"}) {
		t.Error(e)
	}
	for _, field := range []string{"upstream", "upstreamAddress", "follow", "keepHost"} {
		if _, ok := ParseDeployment("setup_preview", setupForm(map[string]any{field: map[string]any{"upstream": "https://a.test", "upstreamAddress": "93.184.216.34:443", "follow": true, "keepHost": true}[field]})); ok {
			t.Errorf("a PHP site with %s", field)
		}
	}
}

func TestProxyChangeForm(t *testing.T) {
	for body, want := range map[string]bool{
		`{"upstream":"https://api.example.com"}`:             true,
		`{"address":"93.184.216.34"}`:                        true,
		`{"healthPath":"/up","keepHost":true,"follow":true}`: true,
		`{"follow":false}`:                                   true,
		`{}`:                                                 false,
		`{"upstream":""}`:                                    false,
		`{"healthPath":""}`:                                  false,
		`{"follow":null}`:                                    false,
		`{"follow":false,"follow":true}`:                     false,
		`{"Follow":false}`:                                   false,
		`{"local":true}`:                                     false,
	} {
		in, ok := ParseDeployment("runtime_preview", []byte(`{"proxy":`+body+`}`))
		if ok != want || ok && in.Proxy == nil {
			t.Error(body, ok)
		}
	}
	if _, ok := ParseDeployment("runtime_preview", []byte(`{"proxy":{"follow":false},"healthPath":"/up"}`)); ok {
		t.Error("with another change beside it")
	}
}

func TestUpstreamCheckReply(t *testing.T) {
	found := &UpstreamCheck{ProxyTarget: ProxyTarget{Upstream: "http://10.0.0.5:3000", Address: "10.0.0.5:3000", Health: "/", Private: true}, Host: "10.0.0.5", Code: "upstream_status", Status: 404, Path: "/"}
	w := setupPost("upstream/check", "", []byte(`{"upstream":"http://10.0.0.5:3000"}`), func(*Request) Response {
		return Response{Code: UpstreamCheckAction, Upstream: found}
	})
	if want := `{"upstream":"http://10.0.0.5:3000","address":"10.0.0.5:3000","healthPath":"/","keepHost":false,"follow":false,"local":false,"private":true,"canFollow":false,"host":"10.0.0.5","code":"upstream_status","status":404,"path":"/"}` + "\n"; w.Code != 200 || w.Body.String() != want {
		t.Fatal(w.Code, w.Body)
	}
	for code, status := range map[string]int{"upstream_forbidden": 409, "upstream_mixed": 409, "dns_unavailable": 409, "proxy_upgrade": 409, "busy": 429, "throttled": 429} {
		w = setupPost("upstream/check", "", []byte(`{"upstream":"http://10.0.0.5:3000"}`), func(*Request) Response {
			return Response{Code: code, Field: "upstream"}
		})
		if w.Code != status || !strings.Contains(w.Body.String(), `"code":"`+code+`"`) || !strings.Contains(w.Body.String(), `"field":"upstream"`) {
			t.Error(code, w.Code, w.Body)
		}
	}
}
