// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"net/http"
	"net/http/httptest"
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
			`{"account":{"name":"Ama","email":"a@example.com","timezone":"","role":"manager","allSites":false,"rights":["sites.see"]},"authenticated":true,"csrfToken":"two","expiresAt":"1970-01-01T00:00:00Z","twoFactor":false}`},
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
