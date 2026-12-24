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
	if _, ok := ParseDeployment("stage-root", []byte(`{"folder":"web","expectedRevision":2,"planDigest":"`+strings.Repeat("a", 64)+`"}`)); ok {
		t.Error("accepted an unconfirmed folder")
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
}

func TestSettingEscapes(t *testing.T) {
	for value, want := range map[string]bool{`\ud800`: false, `\udfff`: false, `\ud800\ud800`: false, `\ud800x\udfff`: false, `\ud83d\ude00`: true, `\\ud800`: true, `\ufffd`: true} {
		if _, ok := ParseDeployment("env-set_preview", []byte(`{"name":"VALUE","mode":"add","kind":"secret","value":"`+value+`"}`)); ok != want {
			t.Errorf("%s: %t", value, ok)
		}
	}
}
