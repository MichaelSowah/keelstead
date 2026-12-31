// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestDeploymentRequestShapes(t *testing.T) {
	for _, tc := range []struct{ op, body string }{
		{"start", "null"}, {"restart", "{} {}"}, {"stop", `{"typedDomain":"site.test"}`},
		{"memory", `{"memoryMiB":128,"memoryMiB":256}`}, {"memory", `{"memoryMiB":null}`},
		{"memory", `{"memoryMib":512}`}, {"memory", `{"memoryMiB":127}`}, {"memory", `{"memoryMiB":65537}`},
		{"approve-repository", `{"repository":"ghcr.io/example/app:latest"}`},
		{"launch", `{"origin":"http://127.0.0.1:15000","digest":""}`},
		{"approve-origin", `{"origin":"http://127.0.0.1:9443"}`},
		{"publish", `{}`}, {"publish", `{"domain":""}`}, {"publish", `{"domain":"Shop.example.org"}`}, {"publish", `{"domain":"site-3f9a1c20.localhost"}`},
		{"publish", `{"domain":"shop.example.org","visibility":"public"}`}, {"publish", `{"domain":"shop.example.org","publish":true}`},
		{"discard", `{"candidateId":"short"}`}, {"activate", `{"visibility":"public"}`},
	} {
		if _, ok := ParseDeployment(tc.op+"_preview", []byte(tc.body)); ok {
			t.Errorf("accepted %s %s", tc.op, tc.body)
		}
		if _, ok := ParseDeployment(tc.op, []byte(tc.body)); ok {
			t.Errorf("accepted unconfirmed %s", tc.op)
		}
	}
}

func TestFolderRequestShapes(t *testing.T) {
	const digest = `"digest":"sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"`
	text := func(v *string) string {
		if v == nil {
			return "absent"
		}
		return "=" + *v
	}
	for body, want := range map[string]string{
		"{" + digest + "}": "absent", "{" + digest + `,"folder":null}`: "=", "{" + digest + `,"folder":"dist/en"}`: "=dist/en", "{" + digest + `,"folder":"."}`: "=.",
	} {
		for _, op := range []string{"launch", "stage-launch"} {
			if in, ok := ParseDeployment(op+"_preview", []byte(body)); !ok || text(in.Folder) != want {
				t.Error(op, body, ok, text(in.Folder))
			}
		}
	}
	confirm := `,"expectedRevision":2,"planDigest":"` + strings.Repeat("a", 64) + `","typedDomain":"demo.test"}`
	for folder, want := range map[string]string{"null": "=", `"web"`: "=web"} {
		if in, ok := ParseDeployment("stage-root_preview", []byte(`{"folder":`+folder+`}`)); !ok || text(in.Folder) != want {
			t.Error(folder, ok)
		}
		in, ok := ParseDeployment("stage-root", []byte(`{"folder":`+folder+confirm))
		if !ok || text(in.Folder) != want {
			t.Error(folder, ok)
		}
		// The default must survive the sealed job. Absent would keep the folder.
		data, _ := json.Marshal(in.Selection)
		var saved Selection
		if json.Unmarshal(data, &saved) != nil || text(saved.Folder) != want {
			t.Error("lost folder", string(data))
		}
	}
	for op, bodies := range map[string][]string{
		"stage-root": {`{}`, `{"folder":""}`, `{"folder":"/public"}`, `{"folder":"public/"}`, `{"folder":" web"}`, `{"folder":7}`, `{"folder":["web"]}`, `{"folder":"a","folder":"a"}`,
			`{"folder":null,"folder":null}`, `{"Folder":"web"}`, `{"folder":"..`, `{"folder":"web","digest":"x"}`, `{"folder":"web","candidateId":null}`},
		"launch":   {`{"origin":"http://127.0.0.1:15000","folder":"web"}`, `{"origin":"http://127.0.0.1:15000","folder":null}`, `{"folder":"web"}`, "{" + digest + `,"folder":""}`, `{"digest":null}`},
		"activate": {`{"candidateId":"11111111-2222-4333-8444-555555555555","visibility":"local","folder":"web"}`},
		"root":     {`{"folder":"web"}`}, "stage-promote": {`{"folder":null}`},
	} {
		for _, body := range bodies {
			if _, ok := ParseDeployment(op+"_preview", []byte(body)); ok {
				t.Error("accepted", op, body)
			}
		}
	}
	for body, want := range map[string]bool{`{"folder":"web","expectedRevision":2,"planDigest":"` + strings.Repeat("a", 64) + `"}`: true, `{"folder":"web","expectedRevision":2}`: false,
		`{"folder":"web","typedDomain":"","expectedRevision":2,"planDigest":"` + strings.Repeat("a", 64) + `"}`: false} {
		if _, ok := ParseDeployment("stage-root", []byte(body)); ok != want {
			t.Error("reviewed folder", ok, body)
		}
	}
}

func TestCloneContract(t *testing.T) {
	const stage = `"stageDomain":"demo.test"`
	const baseline = `"baselineId":"11111111-2222-4333-8444-555555555555"`
	for op, body := range map[string]string{"stage-prepare": stage, "stage-create": stage + "," + baseline, "stage-seed": stage + "," + baseline + `,"policyId":"33333333-2222-4333-8444-555555555555"`} {
		if _, ok := ParseDeployment(op+"_preview", []byte("{"+body+"}")); !ok {
			t.Fatal(op)
		}
		for _, extra := range []string{`"uploads":true`, `"expiry":7`, `"path":"/tmp"`, stage} {
			if _, ok := ParseDeployment(op+"_preview", []byte("{"+body+","+extra+"}")); ok {
				t.Fatal(op, extra)
			}
		}
	}
	// A copy of the data is complete or follows rules, never both.
	for extra, want := range map[string]bool{`,"full":true`: true, `,"full":false`: false, `,"full":null`: false, `,"full":"yes"`: false, ``: false, `,"full":true,"policyId":"33333333-2222-4333-8444-555555555555"`: false} {
		in, ok := ParseDeployment("stage-seed_preview", []byte("{"+stage+","+baseline+extra+"}"))
		if ok != want || ok && !in.Full {
			t.Error(extra, ok)
		}
	}
	for _, op := range []string{"stage-prepare", "stage-create"} {
		body := stage
		if op == "stage-create" {
			body += "," + baseline
		}
		if _, ok := ParseDeployment(op+"_preview", []byte("{"+body+`,"full":true}`)); ok {
			t.Error(op, "takes data")
		}
	}
}

func TestSettingEscapes(t *testing.T) {
	for value, want := range map[string]bool{`\ud800`: false, `\udfff`: false, `\ud800\ud800`: false, `\ud800x\udfff`: false, `\ud83d\ude00`: true, `\\ud800`: true, `\ufffd`: true} {
		if _, ok := ParseDeployment("env-set_preview", []byte(`{"name":"VALUE","mode":"add","kind":"secret","value":"`+value+`"}`)); ok != want {
			t.Errorf("%s: %t", value, ok)
		}
	}
}

// An update names the exact image. Changing tables always comes with a new
// backup and the password.
func TestUpdateRequestShapes(t *testing.T) {
	digest := `"digest":"sha256:` + strings.Repeat("a", 64) + `"`
	plan := `,"expectedRevision":3,"planDigest":"` + strings.Repeat("b", 64) + `"`
	for body, want := range map[string]bool{
		digest: true, digest + `,"backup":true`: true, digest + `,"backup":false`: true,
		``: false, `"backup":true`: false, `"digest":"latest"`: false,
		digest + `,"backup":null`: false, digest + `,"backup":"yes"`: false,
		digest + `,"names":true`: false, digest + `,"label":"Spring"`: true, digest + `,"label":"Release r8 · été"`: true, digest + `,"label":" Spring"`: false, digest + `,"label":"` + strings.Repeat("é", 128) + `"`: true, digest + `,"label":"` + strings.Repeat("é", 129) + `"`: false, digest + `,"label":"a\u202eb"`: false, digest + `,"label":""`: false, digest + `,"label":"a\nb"`: false,
		digest + `,"migrate":true`: false, digest + `,"migrate":false`: true, digest + `,"backup":true,"migrate":true`: true,
		digest + `,"folder":"web"`: false, digest + `,"origin":"http://127.0.0.1:1"`: false,
	} {
		if _, ok := ParseDeployment("update_preview", []byte("{"+body+"}")); ok != want {
			t.Errorf("preview %s: %t", body, ok)
		}
		if body == `` {
			continue
		}
		if in, ok := ParseDeployment("update", []byte("{"+body+plan+"}")); ok != want || ok && in.Backup != strings.Contains(body, `"backup":true`) {
			t.Errorf("submit %s: %t", body, ok)
		}
	}
	files := `"preparedId":"11111111-1111-4111-8111-111111111111"`
	for body, want := range map[string]bool{
		files: true, files + `,"backup":true,"migrate":true`: true, files + `,"port":9000`: true, files + `,"label":"x"`: true,
		files + `,"` + digest[1:]: false, `"preparedId":"x"`: false, `"preparedId":""`: false, files + `,"migrate":true`: false,
	} {
		if in, ok := ParseDeployment("update_preview", []byte("{"+body+"}")); ok != want || ok && in.Prepared == "" {
			t.Errorf("%s: %t", body, ok)
		}
	}
	if ServerAction("update") {
		t.Error("server action")
	}
}

func TestParseApplicationPassword(t *testing.T) {
	for body, want := range map[string]bool{
		`{"database":"shop"}`: true, `{}`: false, `{"database":"Shop"}`: false,
		`{"database":"shop","name":"shop_app"}`: false, `{"database":"shop","password":"mine"}`: false,
	} {
		if _, ok := ParseDeployment("database-app-password_preview", []byte(body)); ok != want {
			t.Error(body, ok)
		}
	}
}

func TestParseDatabaseUser(t *testing.T) {
	for body, want := range map[string]map[string]bool{
		`{"database":"shop","name":"anna","permission":"read"}`:                 {"database-user-add": true},
		`{"database":"shop","name":"anna","permission":"migration"}`:            {"database-user-add": true},
		`{"database":"shop","name":"postgres","permission":"read"}`:             {"database-user-add": true}, // The review says why not.
		`{"database":"shop","name":"anna","permission":"second"}`:               {},
		`{"database":"shop","name":"anna","permission":"owner"}`:                {},
		`{"database":"shop","name":"Anna","permission":"read"}`:                 {},
		`{"database":"shop","name":"a b","permission":"read"}`:                  {},
		`{"database":"Shop","name":"anna","permission":"read"}`:                 {},
		`{"name":"anna","permission":"read"}`:                                   {},
		`{"database":"shop","permission":"read"}`:                               {},
		`{"database":"shop","name":"anna"}`:                                     {"database-user-password": true, "database-user-remove": true},
		`{"database":"shop","name":"anna'; DROP ROLE x"}`:                       {},
		`{"database":"shop","name":""}`:                                         {},
		`{"database":"shop","name":"anna","password":"mine"}`:                   {},
		`{"database":"app","name":"ks_0123456789abcdef0123456789abcdef_owner"}`: {"database-user-password": true, "database-user-remove": true},
	} {
		for _, op := range []string{"database-user-add", "database-user-password", "database-user-remove"} {
			if _, ok := ParseDeployment(op+"_preview", []byte(body)); ok != want[op] {
				t.Errorf("%s %s: %t", op, body, ok)
			}
		}
	}
}

// What a site from an image is reviewed by has the same text as before v0.4.5.
// The text goes into the digest that the operator approves.
func TestImagePlansStayTheSame(t *testing.T) {
	folder := "public"
	for _, c := range []struct {
		plan any
		want string
	}{
		{Selection{Digest: "sha256:1", Backup: true, Migrate: true, Label: "1.2"}, `{"digest":"sha256:1","backup":true,"label":"1.2","migrate":true}`},
		{DeploymentPlan{Action: "update", Domain: "shop.test", Release: "sha256:1"}, `{"action":"update","domain":"shop.test","type":"","revision":0,"config":0,"healthPath":"","visibility":"","candidateId":"","release":"sha256:1","repository":"","origin":"","address":"","memoryMiB":0,"workers":0,"scheduler":false,"requires":null,"publish":false,"planDigest":""}`},
		{Setup{Type: "php", Access: "local", Domain: "shop.test", Image: "ghcr.io/acme/shop:1", Digest: "sha256:1", Port: 8080, Health: "/", Folder: &folder, Memory: 512}, `{"type":"php","access":"local","domain":"shop.test","image":"ghcr.io/acme/shop:1","digest":"sha256:1","port":8080,"healthPath":"/","folder":"public","memoryMiB":512}`},
	} {
		if got, err := json.Marshal(c.plan); err != nil || string(got) != c.want {
			t.Errorf("%s %v", got, err)
		}
	}
}
