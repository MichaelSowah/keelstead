// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestTypedHTTP(t *testing.T) {
	root := "/api/v1/environments"
	id := uuid.NewString()
	digest := strings.Repeat("a", 64)
	proxy := `{"type":"proxy","domain":"ONE.TEST."}`
	roll := `{"expectedRevision":2,"typedDomain":"one.test","planDigest":"` + digest + `"}`
	for _, tc := range []struct{ path, body, key, op string }{
		{root + "/preview", proxy, "", "register_preview"},
		{root + "/preview", proxy, id, "invalid_post"},
		{root, proxy, id, "invalid_post"},
		{root, `{"type":"static","domain":"one.test","spa":false,"planDigest":"` + digest + `"}`, id, "register"},
		{root + "/" + id + "/rollback", roll, id, "rollback"},
		{root + "/" + id + "/rollback", strings.Replace(roll, "{", `{"emptyFolders":true,`, 1), id, "rollback"},
		{root + "/" + id + "/rollback", strings.Replace(roll, "{", `{"emptyFolders":false,`, 1), id, "invalid_post"},
		{root + "/" + id + "/rollback", roll, "", "invalid_post"},
		{root + "/" + id + "/rollback", strings.Replace(roll, "2,", `2,"expectedRevision":2,`, 1), id, "invalid_post"},
		{root + "/" + id + "/publish/preview", `{"domain":"shop.example.org"}`, "", "publish_preview"},
		{root + "/" + id + "/publish", `{"domain":"shop.example.org","expectedRevision":1,"planDigest":"` + digest + `"}`, id, "publish"},
		{root + "/" + id + "/publish", `{"domain":"shop.example.org"}`, id, "invalid_post"},
		{root + "/preview", `{"type":"proxy","domain":"one.test","port":0}`, "", "invalid_post"},
		{root + "/preview", `{"type":"go","domain":"one.test","port":65536,"healthPath":"/"}`, "", "invalid_post"},
		{root + "/preview", `{"type":"php","domain":"one.test","port":80,"healthPath":null}`, "", "invalid_post"},
		{root + "/preview", `{"type":"docker","domain":"one.test","port":80,"healthPath":"/","database":true}`, "", "invalid_post"},
	} {
		r := httptest.NewRequest("POST", tc.path, strings.NewReader(tc.body))
		r.Header.Set("Content-Type", "application/json")
		if tc.key != "" {
			r.Header.Set("Idempotency-Key", tc.key)
		}
		w := httptest.NewRecorder()
		sessionHTTP(func(q *Request) Response {
			if q.Action != tc.op {
				t.Errorf("%v: %s", tc, q.Action)
			}
			return Response{Code: "action_limit", Retry: 5}
		}).ServeHTTP(w, r)
		if w.Code != 429 || w.Header().Get("Retry-After") != "5" {
			t.Fatal(w.Code)
		}
	}
}
