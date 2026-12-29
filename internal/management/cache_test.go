// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestCacheRequests(t *testing.T) {
	root := "environments/" + routingSite
	hash := strings.Repeat("a", 64)
	body := func(rest string) string { return `{"cache":{"state":"` + hash + `",` + rest + `}` }
	const plain = `"engine":"Disabled","lifetime":"1 week","excluded":["/downloads/"]`
	const command = `"engine":"Application","lifetime":"Off","excluded":[],"command":{"text":"php artisan cache:clear","limit":5}`
	submit := `,"expectedRevision":3,"planDigest":"` + hash + `"}`
	for _, tc := range []struct{ path, key, body, action, field string }{
		{"/cache-save/preview", "", body(plain) + "}", SaveCache + "_preview", ""},
		{"/cache-save/preview", "", body(command) + "}", SaveCache + "_preview", ""},
		{"/cache-save", setupKey, body(command) + submit, SaveCache, ""},
		{"/cache-save", setupKey, body(command) + "}", "invalid_post", ""},
		{"/cache-save/preview", "", body(command) + submit, "invalid_post", ""},
		{"/cache-save/preview", "", body(strings.Replace(plain, "1 week", "2 weeks", 1)) + "}", "invalid_post", "lifetime"},
		{"/cache-save/preview", "", body(strings.Replace(plain, "Disabled", "Varnish", 1)) + "}", "invalid_post", "engine"},
		{"/cache-save/preview", "", body(strings.Replace(command, "Application", "Disabled", 1)) + "}", "invalid_post", "command"},
		{"/cache-save/preview", "", body(strings.Replace(plain, "Disabled", "Application", 1)) + "}", "invalid_post", "command"},
		// A list that is missing must not count as an empty one.
		{"/cache-save/preview", "", body(`"engine":"Disabled","lifetime":"Off"`) + "}", "invalid_post", ""},
		{"/cache-save/preview", "", body(strings.Replace(command, `,"limit":5`, "", 1)) + "}", "invalid_post", ""},
		{"/cache-save/preview", "", body(strings.Replace(command, `"limit":5`, `"limit":5,"approved":true`, 1)) + "}", "invalid_post", ""},
		{"/cache/purge", setupKey, `{}`, CachePurge, ""},
		{"/cache/purge", "", `{}`, "invalid_post", ""},
		{"/cache/purge", setupKey, `{"command":"x"}`, "invalid_post", ""},
		{"/cache/purge", setupKey, `[]`, "invalid_post", ""},
	} {
		w := setupPost(root+tc.path, tc.key, []byte(tc.body), func(q *Request) Response {
			if q.Action != tc.action || q.Action != "invalid_post" && q.Target != routingSite {
				t.Errorf("%s %.200s: %s", tc.path, tc.body, q.Action)
			}
			return Response{Code: "invalid"}
		})
		if strings.Contains(w.Body.String(), `"field"`) != (tc.field != "") || !strings.Contains(w.Body.String(), tc.field) {
			t.Errorf("%.200s: %s", tc.body, w.Body)
		}
	}
	sessionHTTP(func(q *Request) Response {
		if q.Action != CacheRead || q.Target != routingSite {
			t.Error(q.Action)
		}
		return Response{Code: "session"}
	}).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "https://host/api/v1/"+root+"/cache", nil))
	if id := uuid.NewString(); PurgeJob(id) == id || PurgeJob(id) != PurgeJob(id) || PurgeJob("x") != "" {
		t.Error("the job of a purge")
	}
}
