// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import "testing"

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
