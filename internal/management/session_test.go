// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSessionContract(t *testing.T) {
	var received Request
	h := sessionHTTP(func(r *Request) Response {
		received = *r
		switch r.Action {
		case "session":
			return Response{Code: "challenge", Challenge: "temporary", Proof: "one"}
		case "login":
			return Response{Code: "login_ok", Token: "private", Proof: "two"}
		case "logout":
			return Response{Code: "logout_ok"}
		default:
			return Response{Code: "invalid", ID: "fixed"}
		}
	})
	for _, tc := range []struct {
		method, path, body string
		status, keys       int
	}{
		{"GET", "session", "", 200, 4}, {"POST", "login", `{"password":"example"}`, 200, 2}, {"POST", "logout", "", 204, 0},
		{"POST", "login", `{"password":"a","password":"b"}`, 400, 2},
		{"POST", "login", `{"username":"x","password":"a"}`, 400, 2},
		{"POST", "login", `{"password":"a"}{}`, 400, 2},
		{"POST", "login", strings.Repeat("x", 8193), 400, 2},
		{"POST", "logout", `{}`, 400, 2}, {"GET", "session?x=1", "", 400, 2},
	} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(tc.method, "https://host:9443/api/v1/"+tc.path, strings.NewReader(tc.body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", "https://host:9443")
		r.Header.Set("X-CSRF-Token", "bound")
		h.ServeHTTP(w, r)
		if w.Code != tc.status || w.Header().Get("Cache-Control") != "no-store" || received.Host != "host:9443" || received.Proof != "bound" {
			t.Fatal(tc.path, w.Code)
		}
		var v map[string]any
		if tc.keys > 0 && json.Unmarshal(w.Body.Bytes(), &v) != nil || len(v) != tc.keys || strings.Contains(w.Body.String(), "private") {
			t.Fatal(tc.path, v)
		}
		for _, c := range w.Result().Cookies() {
			if !c.Secure || !c.HttpOnly || c.Path != "/" || c.Domain != "" || c.SameSite != http.SameSiteStrictMode || !strings.HasPrefix(c.Name, "__Host-") {
				t.Fatal(c.Name)
			}
			if tc.status == 204 && c.MaxAge != -1 {
				t.Fatal("cookie retained")
			}
		}
	}
}

func TestSessionHTTPReauth(t *testing.T) {
	const key = "ac676ae9-313d-4ee6-be44-277d3cc23054"
	const body = `{"environmentId":"17d50b48-8983-429e-baeb-7ec122d43c75","operation":"rollback","planDigest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","password":"example"}`
	h := sessionHTTP(func(r *Request) Response {
		if r.Action != "reauth" {
			return Response{Code: "invalid"}
		}
		if r.Key != key || r.Session != "session" || r.Proof != "proof" || r.Verification.Operation != "rollback" || string(r.Password) != "example" {
			t.Fatal("reauth fields")
		}
		if len(r.Code) != 0 && string(r.Code) != "012345" {
			t.Fatal("reauth code")
		}
		return Response{Code: "verified"}
	})
	for _, tc := range []struct {
		body         string
		keys, status int
	}{{body, 1, 204}, {body, 0, 400}, {body, 2, 400}, {body + "{}", 1, 400}, {strings.Replace(body, "password", "other", 1), 1, 400},
		{strings.Replace(body, "}", `,"code":"012345"}`, 1), 1, 204}, {strings.Replace(body, "}", `,"code":"12345"}`, 1), 1, 400},
		{strings.Replace(body, "}", `,"code":null}`, 1), 1, 400}, {strings.Replace(body, "}", `,"code":""}`, 1), 1, 400}, {strings.Replace(body, "}", `,"other":"012345"}`, 1), 1, 400}} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("POST", "https://host:9443/api/v1/reauth", strings.NewReader(tc.body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", "https://host:9443")
		r.Header.Set("X-CSRF-Token", "proof")
		r.AddCookie(&http.Cookie{Name: sessionCookie, Value: "session"})
		for range tc.keys {
			r.Header.Add("Idempotency-Key", key)
		}
		h.ServeHTTP(w, r)
		if w.Code != tc.status || strings.Contains(w.Body.String(), "example") {
			t.Fatal(w.Code, w.Body.String())
		}
	}
}
