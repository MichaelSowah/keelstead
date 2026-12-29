// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func postForm(h http.Handler, path, body string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	r := httptest.NewRequest("POST", "https://host:9443/api/v1/"+path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Origin", "https://host:9443")
	r.Header.Set("X-CSRF-Token", "proof")
	r.AddCookie(&http.Cookie{Name: sessionCookie, Value: "session"})
	h.ServeHTTP(w, r)
	return w
}

// Each form takes exactly its fields. Everything else is refused before the
// agent hears of it, and never repeated in the answer.
func TestTwoFactorForms(t *testing.T) {
	var got string
	h := sessionHTTP(func(r *Request) Response {
		got = r.Action + "/" + string(r.Password) + "/" + string(r.Code)
		return Response{Code: "invalid"}
	})
	for _, tc := range []struct{ path, body, want string }{
		{"login", `{"password":"example"}`, "login/example/"},
		{"login", `{"password":"example","code":"012345"}`, "login/example/012345"},
		{"login", `{"code":"012345","password":"example"}`, "login/example/012345"},
		{"login", `{"code":"012345"}`, "invalid//"},
		{"login", `{"password":"example","code":""}`, "invalid//"},
		{"login", `{"password":"example","code":"01234"}`, "invalid//"},
		{"login", `{"password":"example","code":12345}`, "invalid//"},
		{"login", `{"password":"example","code":"012345","code":"543210"}`, "invalid//"},
		{"login", `{"password":"example","password":"example"}`, "invalid//"},
		{"two-factor/enroll", `{"password":"example"}`, "two_factor_enroll/example/"},
		{"two-factor/enroll", `{"password":"example","code":"012345"}`, "invalid_post//"},
		{"two-factor/enroll", ``, "invalid_post//"},
		{"two-factor/confirm", `{"code":"012345"}`, "two_factor_confirm//012345"},
		{"two-factor/confirm", `{"password":"example","code":"012345"}`, "invalid_post//"},
		{"two-factor/off", `{"password":"example","code":"012345"}`, "two_factor_off/example/012345"},
		{"two-factor/off", `{"password":"example"}`, "invalid_post//"},
		{"two-factor/off", `{"code":"012345"}`, "invalid_post//"},
		{"two-factor/off?x=1", `{"password":"example","code":"012345"}`, "invalid_post//"},
		{"two-factor/remove", `{"password":"example"}`, "invalid_post//"},
	} {
		w := postForm(h, tc.path, tc.body)
		if got != tc.want || w.Code != 400 || strings.Contains(w.Body.String(), "example") || strings.Contains(w.Body.String(), "012345") {
			t.Errorf("%s %s: %s %d %s", tc.path, tc.body, got, w.Code, w.Body)
		}
	}
}

// Neither secret stays in memory after the answer.
func TestTwoFactorFormsCleared(t *testing.T) {
	for _, tc := range []struct{ path, body string }{
		{"login", `{"password":"example","code":"012345"}`},
		{"two-factor/confirm", `{"code":"012345"}`},
		{"two-factor/off", `{"password":"example","code":"012345"}`},
		{"reauth", `{"environmentId":"17d50b48-8983-429e-baeb-7ec122d43c75","operation":"rollback","planDigest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","password":"example","code":"012345"}`},
	} {
		var password, code []byte
		h := sessionHTTP(func(r *Request) Response {
			password, code = r.Password, r.Code
			return Response{Code: "invalid"}
		})
		w := httptest.NewRecorder()
		r := httptest.NewRequest("POST", "https://host:9443/api/v1/"+tc.path, strings.NewReader(tc.body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", "https://host:9443")
		r.Header.Set("Idempotency-Key", "ac676ae9-313d-4ee6-be44-277d3cc23054")
		h.ServeHTTP(w, r)
		if len(code) != 6 || !bytes.Equal(code, make([]byte, 6)) || !bytes.Equal(password, make([]byte, len(password))) {
			t.Errorf("%s kept %q %q", tc.path, password, code)
		}
	}
}

func TestTwoFactorAnswers(t *testing.T) {
	warning := &CodeWarning{Code: "wrong_codes", Count: 3, Last: "2027-01-02T03:04:05Z"}
	for _, tc := range []struct {
		path   string
		res    Response
		status int
		want   string
	}{
		{"login", Response{Code: "login_ok", Token: "private", Proof: "two", Warning: warning}, 200, `{"csrfToken":"two","expiresAt":"1970-01-01T00:00:00Z","warning":{"code":"wrong_codes","count":3,"lastAt":"2027-01-02T03:04:05Z"}}`},
		{"login", Response{Code: "code_required"}, 409, `{"code":"code_required","requestId":"id"}`},
		{"login", Response{Code: "code_used", Retry: 12}, 409, `{"code":"code_used","requestId":"id","retryAfterSeconds":12}`},
		{"login", Response{Code: "clock_wrong", ServerTime: 60}, 409, `{"code":"clock_wrong","requestId":"id","serverTime":"1970-01-01T00:01:00Z"}`},
		{"login", Response{Code: "code_throttled", Retry: 900}, 429, `{"code":"code_throttled","requestId":"id","retryAfterSeconds":900}`},
		{"two-factor/enroll", Response{Code: "two_factor_key", ServerTime: 60, Expiry: 660, Factor: &FactorKey{Key: "KEY", Address: "otpauth://totp/a"}}, 200, `{"address":"otpauth://totp/a","expiresAt":"1970-01-01T00:11:00Z","key":"KEY","serverTime":"1970-01-01T00:01:00Z"}`},
		{"two-factor/enroll", Response{Code: "upgrade_required", Command: "keelstead inventory upgrade --to=31"}, 409, `{"code":"upgrade_required","command":"keelstead inventory upgrade --to=31","requestId":"id"}`},
		{"two-factor/enroll", Response{Code: "two_factor_on"}, 409, `{"code":"two_factor_on","requestId":"id"}`},
		{"two-factor/confirm", Response{Code: "two_factor_saved"}, 204, ``},
		{"two-factor/confirm", Response{Code: "code_wrong", ServerTime: 60}, 409, `{"code":"code_wrong","requestId":"id","serverTime":"1970-01-01T00:01:00Z"}`},
		{"two-factor/confirm", Response{Code: "enrollment_expired"}, 409, `{"code":"enrollment_expired","requestId":"id"}`},
		{"two-factor/off", Response{Code: "credentials_stored", Credentials: []string{"ghcr.io/team"}}, 409, `{"code":"credentials_stored","credentials":["ghcr.io/team"],"requestId":"id"}`},
		{"two-factor/off", Response{Code: "two_factor_off"}, 409, `{"code":"two_factor_off","requestId":"id"}`},
		{"two-factor/off", Response{Code: "reauth_denied", Retry: 1}, 403, `{"code":"reauth_denied","requestId":"id","retryAfterSeconds":1}`},
		{"two-factor/off", Response{Code: "two_factor_required"}, 409, `{"code":"two_factor_required","requestId":"id"}`},
	} {
		tc.res.ID = "id"
		body := `{"password":"example"}`
		switch tc.path {
		case "two-factor/confirm":
			body = `{"code":"012345"}`
		case "two-factor/off":
			body = `{"password":"example","code":"012345"}`
		}
		w := postForm(sessionHTTP(func(*Request) Response { return tc.res }), tc.path, body)
		if w.Code != tc.status || strings.TrimSpace(w.Body.String()) != tc.want {
			t.Errorf("%s: %d %s", tc.res.Code, w.Code, w.Body)
		}
	}
	w := httptest.NewRecorder()
	sessionHTTP(func(*Request) Response {
		return Response{Code: "authenticated", Proof: "one", TwoFactor: true, Warning: warning}
	}).ServeHTTP(w, httptest.NewRequest("GET", "https://host:9443/api/v1/session", nil))
	if want := `{"authenticated":true,"csrfToken":"one","expiresAt":"1970-01-01T00:00:00Z","twoFactor":true,"warning":{"code":"wrong_codes","count":3,"lastAt":"2027-01-02T03:04:05Z"}}`; strings.TrimSpace(w.Body.String()) != want {
		t.Fatal(w.Body)
	}
}

// Rows 39, 40 and 43 of the approved table are no actions on a site. They
// have forms of their own, and no review can stand in for one.
func TestTwoFactorIsNoSiteAction(t *testing.T) {
	for _, op := range []string{"two-factor-on", "two-factor-off", "two-factor-remove", "two_factor_off"} {
		if DeploymentAction(op) || CodeWhileOn(op) {
			t.Error(op)
		}
	}
	for op := range approvedRequirements {
		if CodeWhileOn(op) != (op == "credential-add" || op == "credential-replace" || AccessAction(op)) {
			t.Error(op, "asks for a code:", CodeWhileOn(op))
		}
	}
	for _, event := range []string{"two_factor.on", "two_factor.off", "two_factor.remove"} {
		if !AuditEvents[event] {
			t.Error(event, "vanishes from the audit page")
		}
	}
}
