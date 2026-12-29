// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestParseAccess(t *testing.T) {
	const id, hash = "17d50b48-8983-429e-baeb-7ec122d43c75", `,"expectedRevision":0,"planDigest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}`
	draft := `,"draftId":"` + id + `"`
	for _, tc := range []struct {
		action, body, field string
		ok                  bool
	}{
		{"access-add_preview", `{"kind":"github","name":"Example-Org","token":"xxxxxxxx"}`, "", true},
		{"access-add_preview", `{"kind":"composer","name":"Repo.Example.com","username":"robot","token":"xxxxxxxx"}`, "", true},
		{"access-add_preview", `{"kind":"composer","name":"cdn.example.com"}`, "", true},
		{"access-add_preview", `{"kind":"github","name":"Example-Org"}`, "token", false},
		{"access-add_preview", `{"kind":"github","name":"Example-Org","username":"a","token":"xxxxxxxx"}`, "username", false},
		{"access-add_preview", `{"kind":"composer","name":"a.example","username":"a:b","token":"xxxxxxxx"}`, "username", false},
		{"access-add_preview", `{"kind":"composer","name":"a.example","token":""}`, "token", false},
		{"access-add_preview", `{"kind":"composer","name":"a.example","token":"a\nb"}`, "token", false},
		{"access-add_preview", `{"kind":"composer","name":"a.example","token":"` + strings.Repeat("x", MaxToken+1) + `"}`, "token", false},
		{"access-add_preview", `{"kind":"composer","name":"a.example","token":"1234567"}`, "token", false},
		{"access-add_preview", `{"kind":"github","name":"a/b","token":"xxxxxxxx"}`, "name", false},
		{"access-add_preview", `{"kind":"composer","name":"https://a.example","token":"xxxxxxxx"}`, "name", false},
		{"access-add_preview", `{"kind":"composer","name":"10.0.0.1","token":"xxxxxxxx"}`, "name", false},
		{"access-add_preview", `{"kind":"composer","name":"a.example:8443","token":"xxxxxxxx"}`, "name", false},
		{"access-add_preview", `{"kind":"composer","name":"localhost","token":"xxxxxxxx"}`, "name", false},
		{"access-add_preview", `{"kind":"gitlab","name":"a","token":"xxxxxxxx"}`, "kind", false},
		{"access-add_preview", `{"kind":"github","name":"a","token":"xxxxxxxx","withToken":true}`, "", false},
		{"access-add", `{"kind":"github","name":"a"` + draft + hash, "", true},
		{"access-add", `{"kind":"github","name":"a"` + hash, "", false},
		{"access-add", `{"kind":"github","name":"a","token":"xxxxxxxx"` + draft + hash, "", false},
		{"access-add", `{"kind":"github","name":"a","withToken":true` + draft + hash, "", false},
		{"access-replace_preview", `{"credentialId":"` + id + `","username":"robot","token":"xxxxxxxx"}`, "", true},
		{"access-replace_preview", `{"credentialId":"` + id + `","token":"1234567"}`, "token", false},
		{"access-replace_preview", `{"credentialId":"` + id + `","name":"other","token":"xxxxxxxx"}`, "", false},
		{"access-replace", `{"credentialId":"` + id + `"` + draft + hash, "", true},
		{"access-remove_preview", `{"credentialId":"` + id + `"}`, "", true},
		{"access-remove_preview", `{"credentialId":"x"}`, "", false},
		{"access-remove", `{"credentialId":"` + id + `"` + hash, "", true},
	} {
		in, field, ok := parseAccess(tc.action, []byte(tc.body))
		if _, also := ParseDeployment(tc.action, []byte(tc.body)); ok != tc.ok || also != ok || field != tc.field {
			t.Errorf("%s %.90s: %v %q", tc.action, tc.body, ok, field)
		}
		if ok && (in.Token != nil || strings.Contains(tc.body, `"token"`) != (len(in.Secret) > 0)) {
			t.Errorf("%s %.90s: the token is where a text can get it", tc.action, tc.body)
		}
		if data, _ := json.Marshal(in); ok && strings.Contains(string(data), `xxxxxxxx`) {
			t.Error("the token is in", string(data))
		}
	}
	for op, want := range map[string]string{AddAccess: "password code", ReplaceAccess: "password code", RemoveAccess: "password"} {
		if got := strings.Join(Requires(DeploymentPlan{Action: op}), " "); got != want || NeedsCode(op) != (op != RemoveAccess) || CodeWhileOn(op) != (op == RemoveAccess) || !ServerAction(op) || !DeploymentAction(op) {
			t.Error(op, got)
		}
	}
	for op := range approvedRequirements {
		if CodeWhileOn(op) != (op == RemoveAccess) {
			t.Error(op)
		}
	}
}

func TestAccessPaths(t *testing.T) {
	const id = "17d50b48-8983-429e-baeb-7ec122d43c75"
	long := `{"kind":"composer","name":"a.example","token":"` + strings.Repeat(`\\`, MaxToken) + `"}`
	for _, tc := range []struct{ path, body, action string }{
		{"server/access-add/preview", long, "access-add_preview"},
		{"server/access-remove/preview", `{"credentialId":"` + id + `"}`, "access-remove_preview"},
		{"environments/" + id + "/access-remove/preview", `{"credentialId":"` + id + `"}`, "invalid_post"},
	} {
		setupPost(tc.path, "", []byte(tc.body), func(q *Request) Response {
			if q.Action != tc.action || q.Target != "" {
				t.Errorf("%s: %s %s", tc.path, q.Action, q.Target)
			}
			return Response{Code: "stale_plan"}
		})
	}
	w := setupPost("server/access-add/preview", "", []byte(`{"kind":"github","name":"-a","token":"`+registryToken+`"}`), func(q *Request) Response { return Response{Code: "invalid", ID: "one"} })
	if w.Code != 400 || !strings.Contains(w.Body.String(), `"field":"name"`) || strings.Contains(w.Body.String(), registryToken) {
		t.Fatal(w.Code, w.Body)
	}
}
