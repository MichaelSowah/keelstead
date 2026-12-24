// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestBackupHTTP(t *testing.T) {
	const id = "11111111-1111-4111-8111-111111111111"
	const path = "/api/v1/environments/" + id + "/backups"
	const body = `{"revision":0}`
	key := uuid.NewString()
	for _, tc := range []struct{ path, body, key string }{
		{path, body, ""}, {path, "{}", key}, {path, `{"revision":null}`, key}, {path, `{"revision":1.0}`, key},
		{path, `{"revision":-1}`, key}, {path, `{"revision":0,"revision":0}`, key}, {path, body + "{}", key},
		{path, `{"revision":0,"destination":"elsewhere"}`, key}, {path, `{"revision":0,"actor":"local-root"}`, key},
		{path + "?all=true", body, key}, {"/api/v1/environments//backups", body, key}, {"/api/v1/backups", body, key},
	} {
		r := httptest.NewRequest("POST", tc.path, strings.NewReader(tc.body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Idempotency-Key", tc.key)
		sessionHTTP(func(q *Request) Response {
			if q.Action != "invalid_post" {
				t.Error(tc)
			}
			return Response{Code: "invalid"}
		}).ServeHTTP(httptest.NewRecorder(), r)
	}
	for code, status := range map[string]int{"accepted": 202, "replayed": 200, "conflict": 409, "stale_revision": 409, "folder_missing": 409, "folder_staging": 409, "backup_limit": 429, "insufficient_storage": 507, "invalid": 400, "origin": 403, "csrf": 403, "session": 401, "not_found": 404, "unavailable": 503} {
		r := httptest.NewRequest("POST", path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Idempotency-Key", key)
		w := httptest.NewRecorder()
		sessionHTTP(func(q *Request) Response {
			if q.Action != "backup" || q.Revision == nil || *q.Revision != 0 || q.Target != id || q.Key != key {
				t.Fatal("bad request projection")
			}
			return Response{Code: code, ID: id, Submission: &Submission{JobID: id, State: "queued"}}
		}).ServeHTTP(w, r)
		expected := `{"code":"` + code + `","requestId":"` + id + `"}`
		if status < 300 {
			expected = `{"jobId":"` + id + `","state":"queued"}`
		}
		if w.Code != status || w.Body.String() != expected+"\n" || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal(w.Code, w.Body.String())
		}
	}
}
