// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestExactPublicContracts(t *testing.T) {
	const (
		id        = "11111111-1111-4111-8111-111111111111"
		job       = "22222222-2222-4222-8222-222222222222"
		requestID = "33333333-3333-4333-8333-333333333333"
		base      = "/api/v1/"
		summary   = `{"id":"` + id + `","domain":"one.test","type":"static","revision":3}`
	)
	s := Summary{ID: id, Domain: "one.test", Type: "static", Revision: 3}
	for _, tc := range []struct{ method, path, action, code, want string }{
		{"GET", "session", "session", "challenge", `{"authenticated":false,"csrfToken":"example","expiresAt":"1970-01-01T00:01:40Z"}`},
		{"GET", "session", "session", "authenticated", `{"authenticated":true,"csrfToken":"example","expiresAt":"1970-01-01T00:01:40Z"}`},
		{"POST", "login", "login", "login_ok", `{"csrfToken":"example","expiresAt":"1970-01-01T00:01:40Z"}`},
		{"POST", "logout", "logout", "logout_ok", ""},
		{"GET", "environments", "environments", "environments", `{"items":[` + summary + `],"nextCursor":""}`},
		{"GET", "environments/" + id, "environment", "environment", `{"id":"` + id + `","domain":"one.test","type":"static","revision":3,"state":"local-active","schedulerState":"disabled","lastBackupAt":null,"workers":[]}`},
		{"GET", "jobs/" + job, "job", "job", `{"id":"` + job + `","environmentId":"` + id + `","revision":3,"state":"queued","resultCode":"pending","waitCode":"paused","blocksLaterChanges":true}`},
	} {
		t.Run(tc.code, func(t *testing.T) {
			for _, test := range []struct {
				code   string
				status int
			}{{tc.code, 200}, {"invalid", 400}, {"origin", 403}, {"unavailable", 503}, {"private error", 503}, {"busy", 429}, {"login", 401}, {"csrf", 403}, {"throttled", 429}, {"session", 401}, {"not_found", 404}} {
				var data string
				if tc.action == "login" {
					data = `{"password":"fixture"}`
				}
				r := httptest.NewRequest(tc.method, base+tc.path, strings.NewReader(data))
				r.Header.Set("Content-Type", "application/json")
				w := httptest.NewRecorder()
				sessionHTTP(func(q *Request) Response {
					if q.Action != tc.action || q.Action == "job" && q.Target != job || q.Action == "environment" && q.Target != id {
						t.Fatal(q.Action)
					}
					res := Response{Code: test.code, ID: requestID, Token: "private", Proof: "example", Expiry: 100,
						Page: &Page{Items: []Summary{s}}, Environment: &Environment{Summary: s, State: "local-active", SchedulerState: "disabled", Workers: []Worker{}},
						Job: &JobStatus{ID: job, EnvironmentID: id, Revision: 3, State: "queued", ResultCode: "pending", WaitCode: "paused", BlocksLaterChanges: true}}
					if test.code == "throttled" {
						res.Retry = 2
					}
					return res
				}).ServeHTTP(w, r)
				want := tc.want
				if test.status != 200 {
					code := test.code
					if test.status == 503 {
						code = "unavailable"
					}
					want = `{"code":"` + code + `","requestId":"` + requestID + `"`
					if code == "throttled" {
						want += `,"retryAfterSeconds":2`
					}
					want += "}"
				} else if tc.action == "logout" {
					test.status = 204
				}
				if w.Code != test.status || strings.TrimSuffix(w.Body.String(), "\n") != want || w.Header().Get("Cache-Control") != "no-store" {
					t.Fatalf("%s %d %s", test.code, w.Code, w.Body)
				}
			}
		})
	}
}

func TestReadQueryAndPath(t *testing.T) {
	cursor := strings.Repeat("x", 80)
	for _, path := range []string{"environments?cursor=" + cursor + "&cursor=" + cursor, "environments?limit=1", "environments?cursor=", "environments?", "environments/one.test", "environments/" + strings.Repeat("a", 36) + "/backups", "jobs/" + strings.Repeat("b", 36) + "?debug=true", "jobs", "%65nvironments"} {
		r := httptest.NewRequest("GET", "/api/v1/"+path, nil)
		sessionHTTP(func(q *Request) Response {
			if q.Action != "invalid" {
				t.Error(path)
			}
			return Response{Code: "invalid"}
		}).ServeHTTP(httptest.NewRecorder(), r)
	}
	var q Request
	parseRead(httptest.NewRequest("GET", "/api/v1/environments?cursor="+cursor, nil), &q)
	if q.Cursor != cursor || q.Action != "environments" {
		t.Fatal("cursor")
	}
}
