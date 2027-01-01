// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"encoding/base64"
	"encoding/json"
	"maps"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/site"
)

var setupDigest = "sha256:" + strings.Repeat("a", 64)

// setupForm is what the Add site screen sends for a Laravel site. A nil
// change removes the field.
func setupForm(change map[string]any) []byte {
	form := map[string]any{
		"type": "php", "preset": "laravel", "access": "public", "domain": "shop.example.com",
		"image": "ghcr.io/team/shop:1.0", "digest": setupDigest,
		"port": 8080, "healthPath": "/up", "folder": "public", "memoryMiB": 512,
		"database": true, "migrate": true, "encryptionKey": map[string]any{"mode": "generate"},
		"variables": []map[string]any{{"name": "MAIL_PASSWORD", "value": "not-a-real-one", "secret": true}},
		"workers":   1, "scheduler": true, "dailyBackup": "02:00",
	}
	for k, v := range change {
		if v == nil {
			delete(form, k)
		} else {
			form[k] = v
		}
	}
	data, _ := json.Marshal(form)
	return data
}

// Migrations and an own connection contradict each other.
func TestSetupMigrationTarget(t *testing.T) {
	own := map[string]any{"variables": []map[string]any{{"name": "DB_CONNECTION", "value": "sqlite", "secret": false}}}
	if e := SetupRefusal("setup_preview", setupForm(own)); e != (SetupError{Code: "migration_target", Variable: "DB_CONNECTION"}) {
		t.Fatal(e)
	}
	own["migrate"] = false
	if e := SetupRefusal("setup_preview", setupForm(own)); e.Code != "" {
		t.Fatal(e)
	}
}

func setupVariables(n int, value string) []map[string]any {
	var out []map[string]any
	for i := range n {
		out = append(out, map[string]any{"name": "V" + strconv.Itoa(i), "value": value, "secret": true})
	}
	return out
}

// TestSetupProgramForm has the forms of the other types with a start command.
func TestSetupProgramForm(t *testing.T) {
	id := "11111111-1111-4111-8111-111111111111"
	gone := map[string]any{"preset": nil, "encryptionKey": nil, "migrate": false, "workers": 0, "scheduler": false, "dailyBackup": ""}
	files := map[string]any{"image": nil, "digest": nil, "preparedId": id, "writableFolders": []any{}, "folder": "."}
	python := map[string]any{"type": "python", "startCommand": "gunicorn app:app", "pythonVersion": "3.14", "packageGroups": []string{"web"}}
	golang := map[string]any{"type": "go", "startCommand": "./api -v"}
	variable := func(name string) map[string]any {
		return map[string]any{"variables": []map[string]any{{"name": name, "value": "b", "secret": true}}}
	}
	for name, c := range map[string]struct {
		ok   bool
		with []map[string]any
	}{
		"Python":                    {true, []map[string]any{files, python}},
		"Python without groups":     {true, []map[string]any{files, python, {"packageGroups": []string{}}}},
		"Go":                        {true, []map[string]any{files, golang}},
		"a Python image":            {true, []map[string]any{{"type": "python"}}},
		"a Go image":                {true, []map[string]any{{"type": "go"}}},
		"an image sets its port":    {true, []map[string]any{{"type": "go"}, variable("PORT")}},
		"Python without a version":  {false, []map[string]any{files, python, {"pythonVersion": nil}}},
		"another version":           {false, []map[string]any{files, python, {"pythonVersion": "2.7"}}},
		"no list of groups":         {false, []map[string]any{files, python, {"packageGroups": nil}}},
		"a group that is an option": {false, []map[string]any{files, python, {"packageGroups": []string{"--index"}}}},
		"a version for Go":          {false, []map[string]any{files, golang, {"pythonVersion": "3.14", "packageGroups": []string{}}}},
		"a version for an image":    {false, []map[string]any{{"type": "python", "pythonVersion": "3.14", "packageGroups": []string{}}}},
		"no command":                {false, []map[string]any{files, golang, {"startCommand": nil}}},
		"a shell":                   {false, []map[string]any{files, golang, {"startCommand": "sh run.sh"}}},
		"a preset":                  {false, []map[string]any{files, golang, {"preset": "generic php"}}},
		"the port of Go":            {false, []map[string]any{files, golang, variable("PORT")}},
		"the address of uvicorn":    {false, []map[string]any{files, python, variable("UVICORN_HOST")}},
		"a name that Go may have":   {true, []map[string]any{files, golang, variable("UVICORN_HOST")}},
	} {
		change := maps.Clone(gone)
		for _, m := range c.with {
			maps.Copy(change, m)
		}
		if _, ok := ParseDeployment("setup_preview", setupForm(change)); ok != c.ok {
			t.Error(name, ok)
		}
	}
}

func TestSetupForm(t *testing.T) {
	in, ok := ParseDeployment("setup_preview", setupForm(nil))
	if !ok || in.Setup == nil || in.Setup.Domain != "shop.example.com" || *in.Setup.Folder != "public" || in.Setup.Key.Mode != "generate" || len(in.Setup.Variables) != 1 {
		t.Fatal(in, ok)
	}
	plain := map[string]any{"preset": "generic php", "encryptionKey": nil, "migrate": false, "workers": 0, "scheduler": false, "dailyBackup": ""}
	if in, ok = ParseDeployment("setup_preview", setupForm(plain)); !ok || in.Setup.Key != nil {
		t.Fatal("plain PHP", ok)
	}
	hidden := map[string]any{"access": "private", "domain": nil, "address": "site-3f9a1c20.localhost"}
	if in, ok = ParseDeployment("setup_preview", setupForm(hidden)); !ok || in.Setup.Domain != "site-3f9a1c20.localhost" || in.Setup.Access != "private" {
		t.Fatal("private site", ok)
	}
	in.Setup.Environment = "11111111-1111-4111-8111-111111111111"
	if !in.Setup.Sealed(true, "site-3f9a1c20.localhost") {
		t.Fatal("private site in the queue")
	}
	raw := []byte(strings.Replace(string(setupForm(nil)), `"folder":"public"`, `"folder":null`, 1))
	if in, ok = ParseDeployment("setup_preview", raw); !ok || in.Setup.Folder == nil || *in.Setup.Folder != "" {
		t.Fatal("the image's own folder", ok)
	}
	for name, change := range map[string]map[string]any{
		"another type":              {"type": "node"},
		"unknown preset":            {"preset": "Laravel"},
		"private with a domain":     {"access": "private"},
		"private with both":         {"access": "private", "address": "site-3f9a1c20.localhost"},
		"private with a public one": {"access": "private", "domain": nil, "address": "shop.example.com"},
		"private with a port":       {"access": "private", "domain": nil, "address": "site-3f9a1c20.localhost:9443"},
		"private without address":   {"access": "private", "domain": nil},
		"public at a private one":   {"domain": "site-3f9a1c20.localhost"},
		"another access":            {"access": "Private", "domain": nil, "address": "site-3f9a1c20.localhost"},
		"public with an address":    {"address": "site-3f9a1c20.localhost"},
		"temporary address":         {"domain": "shop.localhost"},
		"domain is not normal":      {"domain": "Shop.example.com"},
		"no digest":                 {"digest": nil},
		"another digest":            {"image": "ghcr.io/team/shop@sha256:" + strings.Repeat("b", 64)},
		"image without a tag":       {"image": "ghcr.io/team/shop"},
		"port":                      {"port": 0},
		"port as text":              {"port": "8080"},
		"health path":               {"healthPath": "up"},
		"folder outside":            {"folder": "../public"},
		"empty folder":              {"folder": ""},
		"memory":                    {"memoryMiB": 64},
		"migrate without database":  {"database": false},
		"plain PHP migrations":      {"preset": "generic php", "encryptionKey": nil, "workers": 0, "scheduler": false},
		"plain PHP workers":         {"preset": "generic php", "encryptionKey": nil, "migrate": false, "scheduler": false},
		"plain PHP scheduler":       {"preset": "generic php", "encryptionKey": nil, "migrate": false, "workers": 0},
		"plain PHP key":             {"preset": "generic php", "migrate": false, "workers": 0, "scheduler": false},
		"no key choice":             {"encryptionKey": nil},
		"too many workers":          {"workers": 1000},
		"backup time":               {"dailyBackup": "24:00"},
		"reserved by the server":    {"environmentId": "11111111-1111-4111-8111-111111111111"},
		"unknown field":             {"extra": true},
		"variable field":            {"variables": []map[string]any{{"name": "A", "value": "b", "secret": true, "x": 1}}},
		"variable without a secret": {"variables": []map[string]any{{"name": "A", "value": "b"}}},
		"variable name":             {"variables": []map[string]any{{"name": "A-B", "value": "b", "secret": true}}},
		"value with a line break":   {"variables": []map[string]any{{"name": "A", "value": "b\nc", "secret": true}}},
	} {
		if _, ok := ParseDeployment("setup_preview", setupForm(change)); ok {
			t.Error("accepted:", name)
		}
	}
	text := string(setupForm(nil))
	for name, raw := range map[string]string{
		"twice":        strings.Replace(text, `"port":8080`, `"port":8080,"port":8080`, 1),
		"other case":   strings.Replace(text, `"port"`, `"Port"`, 1),
		"null":         strings.Replace(text, `"port":8080`, `"port":null`, 1),
		"second value": text + "{}",
		"bad escape":   strings.Replace(text, "not-a-real-one", `\ud800`, 1),
	} {
		if _, ok := ParseDeployment("setup_preview", []byte(raw)); ok {
			t.Error("accepted:", name)
		}
	}
}

// The browser names the limit, and the variable when there is one.
func TestSetupRefusals(t *testing.T) {
	big := strings.Repeat("x", 16384)
	key := func(n int) string { return "base64:" + base64.StdEncoding.EncodeToString(make([]byte, n)) }
	existing := func(v string) map[string]any {
		return map[string]any{"encryptionKey": map[string]any{"mode": "existing", "value": v}}
	}
	one := func(name, value string) map[string]any {
		return map[string]any{"variables": []map[string]any{{"name": name, "value": value, "secret": true}}}
	}
	for name, tc := range map[string]struct {
		change         map[string]any
		code, variable string
	}{
		"100 variables":           {map[string]any{"variables": setupVariables(100, "x")}, "", ""},
		"501 variables":           {map[string]any{"variables": setupVariables(501, "x")}, "too_many_variables", ""},
		"16,384 bytes":            {one("CERT", big), "", ""},
		"16,385 bytes":            {one("CERT", big+"x"), "value_too_large", "CERT"},
		"bytes, not characters":   {one("CERT", strings.Repeat("é", 8193)), "value_too_large", "CERT"},
		"escaped value fits":      {one("CERT", strings.Repeat("<", 2048)), "", ""},
		"key for AES-256":         {existing(key(32)), "", ""},
		"key for AES-128":         {existing(key(16)), "", ""},
		"key of another size":     {existing(key(24)), "encryption_key_invalid", ""},
		"key without its prefix":  {existing(key(32)[7:]), "encryption_key_invalid", ""},
		"key with a line break":   {existing(key(32) + "\n"), "encryption_key_invalid", ""},
		"value for a new key":     {map[string]any{"encryptionKey": map[string]any{"mode": "generate", "value": key(32)}}, "invalid", ""},
		"key in two places":       {one("APP_KEY", key(32)), "setting_conflict", "APP_KEY"},
		"name twice":              {map[string]any{"variables": append(setupVariables(1, "a"), setupVariables(1, "b")...)}, "setting_conflict", "V0"},
		"database login":          {one("PGPASSWORD", "x"), "managed_setting", "PGPASSWORD"},
		"server setting":          {one("SERVER_NAME", ":80"), "folder_setting", "SERVER_NAME"},
		"line break names itself": {one("CERT", "a\nb"), "invalid", "CERT"},
	} {
		raw := setupForm(tc.change)
		if got := SetupRefusal("setup_preview", raw); got.Code != tc.code || got.Variable != tc.variable {
			t.Errorf("%s: %+v", name, got)
		}
		if _, ok := ParseDeployment("setup_preview", raw); ok != (tc.code == "") {
			t.Errorf("%s: parsed %v", name, ok)
		}
	}
	// The whole body counts exactly as it was sent.
	fill := func(size int) []byte {
		vars := setupVariables(31, big[:2048])
		vars = append(vars, map[string]any{"name": "LAST", "value": "", "secret": true})
		base := len(setupForm(map[string]any{"variables": vars}))
		vars[31]["value"] = strings.Repeat("y", size-base)
		return setupForm(map[string]any{"variables": vars})
	}
	raw := fill(MaxSetup)
	if len(raw) != 64<<10 || SetupRefusal("setup_preview", raw).Code != "" {
		t.Fatal(len(raw), SetupRefusal("setup_preview", raw))
	}
	raw = fill(MaxSetup + 1)
	if len(raw) != 64<<10+1 || SetupRefusal("setup_preview", raw).Code != "setup_too_large" {
		t.Fatal(len(raw), SetupRefusal("setup_preview", raw))
	}
}

// A submission carries no value, only which reviewed form it means.
func TestSetupSubmission(t *testing.T) {
	id, plan := "11111111-1111-4111-8111-111111111111", strings.Repeat("d", 64)
	for _, op := range []string{"setup", "setup-continue"} {
		in, ok := ParseDeployment(op, []byte(`{"draftId":"`+id+`","planDigest":"`+plan+`"}`))
		if !ok || in.Draft != id || in.Plan != plan || in.Setup != nil {
			t.Fatal(op, in, ok)
		}
		for _, raw := range []string{`{}`, `{"draftId":"` + id + `"}`, `{"planDigest":"` + plan + `"}`,
			`{"draftId":"` + id + `","planDigest":"` + plan + `","domain":"a.test"}`, string(setupForm(nil))} {
			if _, ok := ParseDeployment(op, []byte(raw)); ok {
				t.Error(op, raw)
			}
		}
	}
}

// Continue asks only for values that were never saved.
func TestSetupContinueValues(t *testing.T) {
	in, ok := ParseDeployment("setup-continue_preview", []byte(`{}`))
	if !ok || in.Setup != nil {
		t.Fatal(in, ok)
	}
	in, ok = ParseDeployment("setup-continue_preview", []byte(`{"variables":[{"name":"A","value":"b","secret":true}],"encryptionKey":{"mode":"generate"}}`))
	if !ok || len(in.Setup.Variables) != 1 || in.Setup.Key.Mode != "generate" {
		t.Fatal(in, ok)
	}
	// Where the application answers can be corrected too.
	in, ok = ParseDeployment("setup-continue_preview", []byte(`{"healthPath":"/up","port":3000}`))
	if !ok || in.Setup.Health != "/up" || in.Setup.Port != 3000 {
		t.Fatal(in, ok)
	}
	for raw, want := range map[string]string{
		`{"image":"a"}`:      "invalid",
		`{"healthPath":""}`:  "invalid",
		`{"port":0}`:         "invalid",
		`{"port":70000}`:     "invalid",
		`{"memoryMiB":512}`:  "invalid",
		`{"variables":null}`: "invalid",
		`{"variables":[{"name":"A","value":"` + strings.Repeat("x", 16385) + `","secret":true}]}`: "value_too_large",
	} {
		if got := SetupRefusal("setup-continue_preview", []byte(raw)); got.Code != want {
			t.Error(raw[:20], got)
		}
	}
}

// The queue checks the form again when it takes it back.
func TestSealedSetup(t *testing.T) {
	in, _ := ParseDeployment("setup_preview", setupForm(nil))
	s := *in.Setup
	if s.Sealed(true, s.Domain) {
		t.Fatal("no reserved ID")
	}
	s.Environment = "11111111-1111-4111-8111-111111111111"
	if !s.Sealed(true, s.Domain) || s.Sealed(true, "other.example.com") || s.Sealed(false, s.Domain) {
		t.Fatal("whole form")
	}
	values := Setup{Key: s.Key, Variables: s.Variables}
	if !values.Sealed(false, s.Domain) || values.Sealed(true, s.Domain) {
		t.Fatal("values")
	}
	files := Setup{Prepared: s.Environment, Start: "node dist/main.js"}
	if !files.Sealed(false, "") || files.Sealed(true, "") {
		t.Fatal("other files with their command")
	}
	var none *Setup
	if !none.Sealed(false, "") || none.Sealed(true, "") {
		t.Fatal("no form")
	}
	raw, _ := json.Marshal(s.WithoutValues())
	if strings.Contains(string(raw), "not-a-real-one") || !strings.Contains(string(raw), "MAIL_PASSWORD") || s.Variables[0].Value == "" {
		t.Fatal(string(raw))
	}
}

func TestImageLookupBody(t *testing.T) {
	for raw, want := range map[string]bool{
		`{"image":"ghcr.io/team/shop:1.0"}`: true, `{"image":"nginx:alpine"}`: true,
		`{"image":"ghcr.io/team/shop"}`: false, `{"image":"-"}`: false, `{"image":""}`: false, `{}`: false,
		`{"image":"https://ghcr.io/team/shop:1.0"}`: false, `{"image":"a:b","x":1}`: false,
	} {
		if _, ok := LookupBody([]byte(raw)); ok != want {
			t.Error(raw, ok)
		}
	}
}

func TestSetupDatabaseFields(t *testing.T) {
	bad, name := SetupError{Code: "invalid"}, SetupError{Code: "invalid", Field: "databaseName"}
	target := SetupError{Code: "migration_target", Variable: "DB_SOCKET"}
	socket := []map[string]any{{"name": "DB_SOCKET", "value": "/tmp/own.sock", "secret": false}}
	for what, c := range map[string]struct {
		change map[string]any
		want   SetupError
	}{
		"PostgreSQL by name":       {map[string]any{"databaseEngine": "postgresql", "databaseName": "shop"}, SetupError{}},
		"MySQL":                    {map[string]any{"databaseEngine": "mysql"}, SetupError{}},
		"MySQL, chosen name":       {map[string]any{"databaseEngine": "mysql", "databaseName": "shop"}, SetupError{}},
		"another server":           {map[string]any{"databaseEngine": "mariadb"}, bad},
		"a bad name":               {map[string]any{"databaseName": "Shop-1"}, name},
		"an engine, no database":   {map[string]any{"database": false, "migrate": false, "databaseEngine": "mysql"}, bad},
		"a name, no database":      {map[string]any{"database": false, "migrate": false, "databaseName": "shop"}, bad},
		"an own socket, MySQL":     {map[string]any{"databaseEngine": "mysql", "variables": socket}, target},
		"the same with PostgreSQL": {map[string]any{"variables": socket}, SetupError{}},
	} {
		if got := SetupRefusal("setup_preview", setupForm(c.change)); got != c.want {
			t.Errorf("%s: %+v", what, got)
		}
		in, ok := ParseDeployment("setup_preview", setupForm(c.change))
		if ok != (c.want == SetupError{}) || ok && c.change["databaseEngine"] == "mysql" && in.Setup.NewDatabase().Engine != "mysql" {
			t.Errorf("%s: %v %+v", what, ok, in.Setup)
		}
	}
}

// A form for files names their check. That says which image and which commit.
func TestSetupFromFiles(t *testing.T) {
	const check = "11111111-1111-4111-8111-111111111111"
	folders := []map[string]any{{"path": "storage", "kind": "kept"}, {"path": "bootstrap/cache", "kind": "version"}}
	files := func(change map[string]any) []byte {
		all := map[string]any{"image": nil, "digest": nil, "preparedId": check, "writableFolders": folders}
		for k, v := range change {
			all[k] = v
		}
		return setupForm(all)
	}
	in, ok := ParseDeployment("setup_preview", files(nil))
	if !ok || in.Setup.Prepared != check || len(in.Setup.Writable) != 2 || !reflect.DeepEqual(in.Setup.Writable[0], NewFolder(site.Folder{Path: "storage", Kept: true}, nil)) {
		t.Fatal(in.Setup, ok)
	}
	in.Setup.Environment = check
	if !in.Setup.Sealed(true, "shop.example.com") {
		t.Fatal("not accepted from the queue")
	}
	// The queue checks the same again.
	empty := ""
	for name, change := range map[string]func(*Setup){
		"an image too":  func(s *Setup) { s.Image, s.Digest = "ghcr.io/team/shop:1.0", setupDigest },
		"only a digest": func(s *Setup) { s.Digest = setupDigest }, "no root folder": func(s *Setup) { s.Folder = &empty },
	} {
		s := *in.Setup
		if change(&s); s.Sealed(true, "shop.example.com") {
			t.Error("accepted from the queue", name)
		}
	}
	if _, ok = ParseDeployment("setup_preview", files(map[string]any{"writableFolders": nil, "folder": "."})); !ok {
		t.Fatal("a project without writable folders")
	}
	for name, change := range map[string]map[string]any{
		"an image too": {"image": "ghcr.io/team/shop:1.0", "digest": setupDigest}, "only a digest": {"digest": setupDigest},
		"no ID": {"preparedId": "newest"}, "no check": {"preparedId": nil}, "no root folder": {"folder": nil},
		"folder kind":       {"writableFolders": []map[string]any{{"path": "storage", "kind": "x"}}},
		"folder and more":   {"writableFolders": []map[string]any{{"path": "storage", "kind": "kept", "bytes": 1}}},
		"folder left out":   {"writableFolders": []map[string]any{{"path": "storage", "kind": "version", "leaveOut": []string{"cache"}}}},
		"folder outside":    {"writableFolders": []map[string]any{{"path": "../x", "kind": "kept"}}},
		"folder in another": {"writableFolders": []map[string]any{{"path": "a", "kind": "kept"}, {"path": "a/b", "kind": "kept"}}},
		"the root folder":   {"writableFolders": []map[string]any{{"path": "public", "kind": "kept"}}},
	} {
		if _, ok = ParseDeployment("setup_preview", files(change)); ok {
			t.Error("accepted", name)
		}
	}
	if e := SetupRefusal("setup_preview", files(map[string]any{"writableFolders": []map[string]any{{"path": "public", "kind": "kept"}}})); e.Field != FieldWritable {
		t.Error(e)
	}
	if _, ok = ParseDeployment("setup_preview", setupForm(map[string]any{"writableFolders": folders})); ok {
		t.Error("accepted folders of an image")
	}
	leave := []map[string]any{{"path": "storage", "kind": "kept", "leaveOut": []string{"framework/cache"}}}
	if in, ok = ParseDeployment("setup_preview", files(map[string]any{"writableFolders": leave})); !ok || !reflect.DeepEqual(in.Setup.Writable[0].LeaveOut, []string{"framework/cache"}) {
		t.Fatal(in.Setup, ok)
	}
	// The commands that create files come with the others, or alone. No command at
	// all is no set. A finished image has none.
	set := func(files ...string) map[string]any {
		list := []map[string]any{}
		for _, text := range files {
			list = append(list, map[string]any{"text": text, "limit": 1})
		}
		return map[string]any{"migrate": false, "commandSet": map[string]any{"migration": nil, "commands": []any{}, "fileCommands": list}}
	}
	if in, ok = ParseDeployment("setup_preview", files(set("php cache.php"))); !ok || in.Setup.Commands == nil || len(in.Setup.Commands.Files) != 1 {
		t.Fatal(in.Setup, ok)
	}
	if in, ok = ParseDeployment("setup_preview", files(set())); !ok || in.Setup.Commands != nil {
		t.Fatal(in.Setup, ok)
	}
	if e := SetupRefusal("setup_preview", files(set("php \"cache.php"))); e.Field != FieldCommands {
		t.Error(e)
	}
	for _, change := range []map[string]any{set("php cache.php"), set()} {
		if e := SetupRefusal("setup_preview", setupForm(change)); e.Field != FieldCommands {
			t.Error("an image took file commands", e)
		}
	}
	// Continue takes another check, alone or with what it asks for again.
	in, ok = ParseDeployment("setup-continue_preview", []byte(`{"preparedId":"`+check+`","writableFolders":[{"path":"storage","kind":"kept"}]}`))
	if !ok || in.Setup == nil || in.Setup.Prepared != check || !in.Setup.Sealed(false, "") {
		t.Fatal(in.Setup, ok)
	}
	for _, raw := range []string{`{"writableFolders":[{"path":"storage","kind":"kept"}]}`, `{"preparedId":""}`, `{"preparedId":"x"}`, `{"preparedId":"` + check + `","folder":"public"}`} {
		if _, ok = ParseDeployment("setup-continue_preview", []byte(raw)); ok {
			t.Error("accepted", raw)
		}
	}
}
