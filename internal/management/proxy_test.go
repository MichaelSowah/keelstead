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
		"public":   nil,
		"private":  {"access": "private", "domain": "without", "address": "site-3f9a1c20.localhost", "dailyBackup": "02:00"},
		"a choice": {"keepHost": false, "follow": true, "upstream": "https://api.example.com"},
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
	for _, field := range []string{"upstream", "follow", "keepHost"} {
		if _, ok := ParseDeployment("setup_preview", setupForm(map[string]any{field: map[string]any{"upstream": "https://a.test", "follow": true, "keepHost": true}[field]})); ok {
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
