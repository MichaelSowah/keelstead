// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestParseProtection(t *testing.T) {
	const state = `"state":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"`
	const traffic = `"traffic":{"basic":true,"names":["ann","bob"],"paths":["/webhooks/"],"cloudflare":false,"filter":true,"exceptions":[]}`
	const rules = `"rules":[{"type":"Bot","match":"GPTBot","action":"Deny"}]`
	const review = `,"draftId":"17d50b48-8983-429e-baeb-7ec122d43c75","expectedRevision":0,"planDigest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"`
	full := func(parts ...string) string {
		return `"protection":{` + strings.Join(append([]string{state}, parts...), ",") + `}`
	}
	password := func(name, text string) string {
		return fmt.Sprintf(`,"passwords":[{"name":"%s","password":"%s"}]`, name, text)
	}
	many := make([]string, 11)
	for i := range many {
		many[i] = fmt.Sprintf(`"n%d"`, i)
	}
	for _, tc := range []struct {
		action, body, field string
		ok                  bool
	}{
		{"_preview", full(traffic), "", true},
		{"_preview", full(rules), "", true},
		{"_preview", full(`"rules":[]`), "", true},
		{"_preview", full(traffic, rules) + password("ann", "twelve chars"), "", true},
		{"_preview", full(traffic) + password("ann", strings.Repeat("x", 72)), "", true},
		{"_preview", full(traffic) + password("ann", strings.Repeat("x", 73)), "passwords", false},
		{"_preview", full(traffic) + password("ann", "eleven char"), "passwords", false},
		{"_preview", full(traffic) + password("ann", `twelve\u0000chars`), "passwords", false},
		{"_preview", full(traffic) + password("eve", "twelve chars"), "passwords", false},
		{"_preview", full(rules) + password("ann", "twelve chars"), "passwords", false},
		{"_preview", full(traffic) + `,"passwords":[{"name":"ann","password":"twelve chars"},{"name":"ann","password":"twelve chars"}]`, "passwords", false},
		{"_preview", full(traffic) + `,"passwords":[{"name":"ann"}]`, "", false},
		{"_preview", full(strings.Replace(traffic, `"ann","bob"`, `"ann","ann"`, 1)), "names", false},
		{"_preview", full(strings.Replace(traffic, `"ann","bob"`, `"a:b"`, 1)), "names", false},
		{"_preview", full(strings.Replace(traffic, `"ann","bob"`, strings.Join(many, ","), 1)), "names", false},
		// A list that is missing must not count as an empty one.
		{"_preview", full(strings.Replace(traffic, `,"exceptions":[]`, ``, 1)), "", false},
		{"_preview", full(strings.Replace(traffic, `"basic":true,`, ``, 1)), "", false},
		{"_preview", full(`"rules":null`), "", false},
		{"_preview", full(strings.Replace(traffic, `["/webhooks/"]`, `null`, 1)), "", false},
		{"_preview", full(`"rules":[{"type":"Bot","match":"GPTBot"}]`), "", false},
		{"_preview", full(), "", false},
		{"_preview", full(traffic, `"extra":1`), "", false},
		{"_preview", `"protection":{` + traffic + `}`, "", false},
		// Only the agent makes these.
		{"_preview", full(traffic) + `,"logins":[]`, "", false},
		{"_preview", full(traffic) + review, "", false},
		{"", full(traffic) + review, "", true},
		{"", full(traffic), "", false},
		{"", full(traffic) + password("ann", "twelve chars") + review, "", false},
	} {
		in, field, ok := parseProtection(tc.action != "", []byte("{"+tc.body+"}"))
		if _, also := ParseDeployment(SaveProtection+tc.action, []byte("{"+tc.body+"}")); ok != tc.ok || also != ok || field != tc.field {
			t.Errorf("%s %.200s: %v %q", tc.action, tc.body, ok, field)
		}
		if data, _ := json.Marshal(in); ok && strings.Contains(string(data), "twelve") {
			t.Error("the password is in", string(data))
		}
	}
	if DeploymentAction("protection") || !DeploymentAction(SaveProtection) || ServerAction(SaveProtection) || !ServerAction(AcceptCloudflare) {
		t.Error("the actions")
	}
}

func TestProtectionRequests(t *testing.T) {
	root := "environments/" + routingSite
	hash := strings.Repeat("a", 64)
	change := `{"protection":{"state":"` + hash + `","rules":[]}`
	large := `{"protection":{"state":"` + hash + `","rules":[` + strings.Repeat(`{"type":"Bot","match":"`+strings.Repeat("x", 60)+`","action":"Deny"},`, 99) + `{"type":"Bot","match":"abc","action":"Deny"}]}}`
	submit := `,"draftId":"` + routingSite + `","expectedRevision":3,"planDigest":"` + hash + `"}`
	for _, tc := range []struct{ path, key, body, action string }{
		{root + "/protection-save/preview", "", change + "}", SaveProtection + "_preview"},
		{root + "/protection-save/preview", "", large, SaveProtection + "_preview"},
		{root + "/protection-save", setupKey, change + submit, SaveProtection},
		{root + "/protection-save", "", change + submit, "invalid_post"},
		{"server/cloudflare-accept/preview", "", `{}`, AcceptCloudflare + "_preview"},
		{"server/cloudflare-accept/preview", "", `{"force":true}`, "invalid_post"},
		{"server/cloudflare-accept", setupKey, `{"expectedRevision":0,"planDigest":"` + hash + `"}`, AcceptCloudflare},
		{root + "/cloudflare-accept/preview", "", `{}`, "invalid_post"},
	} {
		setupPost(tc.path, tc.key, []byte(tc.body), func(q *Request) Response {
			if q.Action != tc.action || strings.HasPrefix(q.Action, SaveProtection) && q.Target != routingSite {
				t.Errorf("%s %.60s: %s", tc.path, tc.body, q.Action)
			}
			return Response{Code: "session"}
		})
	}
	w := setupPost(root+"/protection-save/preview", "", []byte(`{"protection":{"state":"`+hash+`","traffic":{"basic":true,"names":["ann"],"paths":[],"cloudflare":false,"filter":false,"exceptions":[]}},"passwords":[{"name":"ann","password":"short"}]}`), func(*Request) Response { return Response{Code: "invalid"} })
	if w.Code != 400 || !strings.Contains(w.Body.String(), `"field":"passwords"`) || strings.Contains(w.Body.String(), "short") {
		t.Error(w.Code, w.Body)
	}
	for path, want := range map[string]string{root + "/protection": ProtectionRead, "server/cloudflare": CloudflareRead, root + "/protection?x=1": "invalid", "server/cloudflare?x=1": "invalid"} {
		sessionHTTP(func(q *Request) Response {
			if q.Action != want {
				t.Error(path, q.Action)
			}
			return Response{Code: "session"}
		}).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "https://host/api/v1/"+path, nil))
	}
	for code, answer := range map[string]Response{ProtectionRead: {Protection: &ProtectionState{State: "x"}}, CloudflareRead: {Cloudflare: &CloudflareState{Changed: true}}} {
		answer.Code = code
		w := setupPost(root+"/routing/draft", "", []byte(`{"number":0,"document":{}}`), func(*Request) Response { return answer })
		if w.Code != 200 || !strings.Contains(w.Body.String(), `"state":"x"`) && !strings.Contains(w.Body.String(), `"changed":true`) {
			t.Error(code, w.Code, w.Body)
		}
	}
	for code, want := range map[string]int{"names_required": 409, "password_missing": 409, "cloudflare_current": 409} {
		w := setupPost(root+"/routing/draft", "", []byte(`{"number":0,"document":{}}`), func(*Request) Response { return Response{Code: code} })
		if w.Code != want || !strings.Contains(w.Body.String(), code) {
			t.Error(code, w.Code, w.Body)
		}
	}
}
