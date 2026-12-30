// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"encoding/json"
	"testing"
)

func staticForm(change map[string]any) []byte {
	form := map[string]any{"type": "static", "preparedId": filesID, "folder": "dist", "spa": true, "access": "public", "domain": "docs.example.com", "dailyBackup": ""}
	for k, v := range change {
		if form[k] = v; v == "without" {
			delete(form, k)
		}
	}
	data, _ := json.Marshal(form)
	return data
}

func TestStaticSetupForm(t *testing.T) {
	private := map[string]any{"access": "private", "domain": "without", "address": "site-3f9a1c20.localhost", "folder": ".", "spa": false, "dailyBackup": "02:00"}
	for name, change := range map[string]map[string]any{"public": nil, "private": private} {
		in, ok := ParseDeployment("setup_preview", staticForm(change))
		if !ok || in.Setup.Folder == nil || in.Setup.SPA == nil || in.Setup.Prepared != filesID {
			t.Fatal(name, in, ok)
		}
		in.Setup.Environment = filesID
		if !in.Setup.Sealed(true, in.Setup.Domain) {
			t.Error(name, "in the queue")
		}
	}
	for name, change := range map[string]map[string]any{
		"no choice":            {"spa": "without"},
		"an empty choice":      {"spa": nil},
		"no folder":            {"folder": "without"},
		"an empty folder":      {"folder": nil},
		"a folder outside":     {"folder": "../dist"},
		"no files":             {"preparedId": "without"},
		"an image":             {"image": "ghcr.io/a/b:1", "digest": setupDigest},
		"a port":               {"port": 8080},
		"a health path":        {"healthPath": "/up"},
		"memory":               {"memoryMiB": 512},
		"a database":           {"database": true},
		"variables":            {"variables": []any{}},
		"a start command":      {"startCommand": "node a.js"},
		"writable folders":     {"writableFolders": []any{}},
		"a worker":             {"workers": 1},
		"commands":             {"commandSet": map[string]any{}},
		"a preset":             {"preset": "laravel"},
		"another access":       {"access": "test"},
		"a name in private":    {"access": "private"},
		"a wrong backup time":  {"dailyBackup": "25:00"},
		"the choice for a PHP": {"type": "php"},
	} {
		if in, ok := ParseDeployment("setup_preview", staticForm(change)); ok {
			t.Errorf("%s: took %+v", name, in.Setup)
		}
	}
	if _, ok := ParseDeployment("setup_preview", setupForm(map[string]any{"spa": true})); ok {
		t.Error("a PHP site with the choice of a static one")
	}

	for body, want := range map[string]bool{
		`{"preparedId":"` + filesID + `","folder":"dist","spa":false}`: true,
		`{"preparedId":"` + filesID + `"}`:                             true,
		`{"folder":"dist"}`:                                            false,
		`{"spa":true}`:                                                 false,
		`{"preparedId":"` + filesID + `","folder":"/dist"}`:            false,
		`{"preparedId":"` + filesID + `","spa":null}`:                  false,
	} {
		in, ok := ParseDeployment("setup-continue_preview", []byte(body))
		if ok != want || ok && !in.Setup.Sealed(false, "") {
			t.Error(body, ok)
		}
	}
}
