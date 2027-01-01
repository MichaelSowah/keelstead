// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

// Only the sign-in takes an email, and it comes once and with a password.
func TestLoginEmail(t *testing.T) {
	var got string
	h := sessionHTTP(func(r *Request) Response {
		got = r.Action + "/" + r.Email + "/" + string(r.Password) + "/" + string(r.Code)
		return Response{Code: "invalid"}
	})
	for _, tc := range []struct{ path, body, want string }{
		{"login", `{"email":"a@example.com","password":"example"}`, "login/a@example.com/example/"},
		{"login", `{"password":"example","code":"012345","email":"a@example.com"}`, "login/a@example.com/example/012345"},
		{"login", `{"email":"a@example.com"}`, "invalid///"},
		{"login", `{"email":"","password":"example"}`, "invalid///"},
		{"login", `{"email":null,"password":"example"}`, "invalid///"},
		{"login", `{"email":["a@example.com"],"password":"example"}`, "invalid///"},
		{"login", `{"email":"a@example.com","email":"b@example.com","password":"example"}`, "invalid///"},
		{"login", `{"email":"` + strings.Repeat("a", 255) + `","password":"example"}`, "invalid///"},
		{"login", `{"Email":"a@example.com","password":"example"}`, "invalid///"},
		{"two-factor/enroll", `{"email":"a@example.com","password":"example"}`, "invalid_post///"},
		{"two-factor/confirm", `{"email":"a@example.com","code":"012345"}`, "invalid_post///"},
		{"two-factor/off", `{"email":"a@example.com","password":"example","code":"012345"}`, "invalid_post///"},
	} {
		if w := postForm(h, tc.path, tc.body); got != tc.want || w.Code != 400 || strings.Contains(w.Body.String(), "example") {
			t.Errorf("%s %s: %s %d %s", tc.path, tc.body, got, w.Code, w.Body)
		}
	}
}

func TestSessionNamesPerson(t *testing.T) {
	for _, tc := range []struct {
		res    Response
		status int
		want   string
	}{
		{Response{Code: "challenge", Proof: "two"}, 200, `{"authenticated":false,"csrfToken":"two","expiresAt":"1970-01-01T00:00:00Z","twoFactor":false}`},
		{Response{Code: "challenge", Proof: "two", EmailLogin: true}, 200, `{"authenticated":false,"csrfToken":"two","emailLogin":true,"expiresAt":"1970-01-01T00:00:00Z","twoFactor":false}`},
		{Response{Code: "authenticated", Proof: "two", Person: &Person{Name: "Ama", Email: "a@example.com", Role: "manager", Rights: []string{"sites.see"}}}, 200,
			`{"account":{"id":"","access":0,"name":"Ama","email":"a@example.com","timezone":"","role":"manager","allSites":false,"rights":["sites.see"]},"authenticated":true,"csrfToken":"two","expiresAt":"1970-01-01T00:00:00Z","twoFactor":false}`},
		{Response{Code: "forbidden", ID: "id"}, 403, `{"code":"forbidden","requestId":"id"}`},
	} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", "https://host:9443/api/v1/session", http.NoBody)
		sessionHTTP(func(*Request) Response { return tc.res }).ServeHTTP(w, r)
		if got := strings.TrimSpace(w.Body.String()); w.Code != tc.status || got != tc.want {
			t.Errorf("%s: %d %s", tc.res.Code, w.Code, got)
		}
	}
}

// Each form has exactly its own fields. What is missing, unknown or too long never
// reaches the agent.
func TestAccountForms(t *testing.T) {
	var got Request
	var body AccountInput
	h := sessionHTTP(func(r *Request) Response {
		got, body = *r, AccountInput{}
		_ = json.Unmarshal(r.Body, &body)
		got.Body, got.Password, got.Code = nil, bytes.Clone(r.Password), bytes.Clone(r.Code)
		return Response{Code: "account_saved"}
	})
	member := `"name":"Ama","email":"a@example.com","role":"user","allSites":false,"sites":["one"]`
	for _, tc := range []struct{ path, body, action string }{
		{"setup", `{"setupCode":"abcd-efgh-jklm","name":"Ama","email":"a@example.com","password":"example"}`, FirstAccount},
		{"account/complete", `{"name":"Ama","email":"a@example.com"}`, AccountComplete},
		{"account/profile", `{"name":"Ama","email":"a@example.com","timezone":""}`, AccountProfile},
		{"account/profile", `{"name":"Ama","email":"a@example.com","timezone":"","password":"example"}`, AccountProfile},
		{"account/password", `{"password":"example","newPassword":"example2"}`, AccountPassword},
		{"account/notifications", `{"notify":false}`, AccountNotify},
		{"account/sessions/end", `{"id":"abc"}`, SessionEnd},
		{"account/sessions/end-others", `{}`, SessionsEnd},
		{"team/add", `{` + member + `,"newPassword":"example2","password":"example"}`, TeamAdd},
		{"team/change", `{"id":"abc",` + member + `,"password":"example","code":"012345","timezone":"UTC"}`, TeamChange},
		{"team/password", `{"id":"abc","newPassword":"example2","password":"example"}`, TeamPassword},
		{"team/disable", `{"id":"abc","password":"example"}`, TeamDisable},
		{"team/enable", `{"id":"abc","password":"example"}`, TeamEnable},
		{"team/two-factor-off", `{"id":"abc","password":"example"}`, TeamFactorOff},
		{"team/remove", `{"id":"abc","password":"example"}`, TeamRemove},
	} {
		if w := postForm(h, tc.path, tc.body); w.Code != 204 || got.Action != tc.action || got.View != "" || got.Target != "" {
			t.Errorf("%s: %d %s %s", tc.path, w.Code, got.Action, w.Body)
		}
		if strings.Contains(tc.body, `"password":"example"`) != (string(got.Password) == "example") || strings.Contains(tc.body, `"code"`) != (string(got.Code) == "012345") || strings.Contains(tc.body, "newPassword") != (string(body.NewPassword) == "example2") {
			t.Errorf("%s: lost a password", tc.path)
		}
		if tc.action == FirstAccount && (body.SetupCode != "ABCDEFGHJKLM" || got.Browser != "Another browser") {
			t.Errorf("%q %q", body.SetupCode, got.Browser)
		}
		for _, bad := range []string{strings.TrimSuffix(tc.body, "}") + `,"rights":["server.manage"]}`, strings.Replace(tc.body, `"`, `"x`, 1), tc.body + "{}", "[]", "",
			strings.Replace(tc.body, `{`, `{"code":"1",`, 1), strings.Replace(tc.body, `"a@example.com"`, `"`+strings.Repeat("a", maxAccountBody)+`"`, 1) + "x"} {
			if bad == tc.body {
				continue
			}
			if postForm(h, tc.path, bad); got.Action == tc.action {
				t.Errorf("%s took %.80s", tc.path, bad)
			}
		}
	}
	// Your own email and password take no code, so one that comes along is a mistake.
	for path, body := range map[string]string{"account/profile": `{"name":"Ama","email":"a@example.com","timezone":"","password":"example","code":"012345"}`,
		"account/password": `{"password":"example","newPassword":"example2","code":"012345"}`} {
		if postForm(h, path, body); got.Action == AccountProfile || got.Action == AccountPassword {
			t.Errorf("%s took a code", path)
		}
	}
	// The sites of somebody with very many still fit into one message.
	sites, _ := json.Marshal(slices.Repeat([]string{strings.Repeat("a", 36)}, 250))
	if postForm(h, "team/add", `{"name":"Ama","email":"a@example.com","role":"user","allSites":false,"sites":`+string(sites)+`,"newPassword":"example2","password":"example"}`); got.Action != TeamAdd || len(body.Sites) != 250 {
		t.Error(got.Action, len(body.Sites))
	}
}

func TestBrowserName(t *testing.T) {
	for agent, want := range map[string]string{
		"Mozilla/5.0 (Macintosh; Intel Mac OS X 10.15; rv:140.0) Gecko/20100101 Firefox/140.0":                                                    "Firefox on macOS",
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Safari/537.36 Edg/140.0.0.0":           "Edge on Windows",
		"Mozilla/5.0 (Linux; Android 10; K) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Mobile Safari/537.36":                         "Chrome on Android",
		"Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Mobile/15E148 Safari/604.1": "Safari on iPhone",
		"<script>alert(1)</script>": "Another browser", "": "Another browser",
	} {
		if got := browserName(agent); got != want {
			t.Errorf("%s: %s", agent, got)
		}
	}
}

func TestAuditFilterAddress(t *testing.T) {
	for raw, want := range map[string]string{
		"": "audit", "person=ci": "audit ci/", "site=one": "audit /one", "person=ci&site=one": "audit ci/one",
		"person=ci&": "", "site=one&person=ci": "", "x=1": "", "person=a/b": "", "person=a%20b": "", "site=one&site=two": "",
	} {
		var q Request
		parseAudit(raw, &q)
		if got := strings.TrimSpace(q.Action + " " + q.View); got != want {
			t.Errorf("%q: %q, want %q", raw, got, want)
		}
	}
}
