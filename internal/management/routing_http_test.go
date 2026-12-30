// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"encoding/base64"
	"encoding/json"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/site"
)

const routingSite = "17d50b48-8983-429e-baeb-7ec122d43c75"

func TestRoutingRequests(t *testing.T) {
	root := "environments/" + routingSite
	save := `{"number":0,"document":{}}`
	large := `{"number":1,"document":{"index":"` + strings.Repeat("x", site.MaxRouting-12) + `"}}`
	for _, tc := range []struct{ path, key, body, action string }{
		{root + "/routing/draft", "", save, RoutingSaveAction},
		{root + "/routing/draft", "", large, RoutingSaveAction},
		{root + "/routing/draft", setupKey, save, "invalid_post"},
		{root + "/routing/draft", "", `{"document":{}}`, "invalid_post"},
		{root + "/routing/draft", "", `{"number":-1,"document":{}}`, "invalid_post"},
		{root + "/routing/draft", "", `{"number":0,"document":null}`, "invalid_post"},
		{root + "/routing/draft/preview", "", save, "invalid_post"},
		{"environments/routing/draft", "", save, "invalid_post"},
		{root + "/routing-apply/preview", "", `{"draft":7}`, "routing-apply_preview"},
		{root + "/routing-apply/preview", "", `{"draft":0}`, "invalid_post"},
		{root + "/routing-apply/preview", "", `{}`, "invalid_post"},
		{root + "/routing-apply", setupKey, `{"draft":7,"expectedRevision":3,"planDigest":"` + strings.Repeat("a", 64) + `"}`, "routing-apply"},
		{root + "/routing-apply", "", `{"draft":7,"expectedRevision":3,"planDigest":"` + strings.Repeat("a", 64) + `"}`, "invalid_post"},
	} {
		setupPost(tc.path, tc.key, []byte(tc.body), func(q *Request) Response {
			if q.Action != tc.action || tc.action != "invalid_post" && q.Target != routingSite {
				t.Errorf("%s %.40s: %s", tc.path, tc.body, q.Action)
			}
			return Response{Code: "session"}
		})
	}
	// The largest draft fits the message to the agent.
	if n := base64.StdEncoding.EncodedLen(maxRoutingBody) + 4096; n > MaxSetupFrame {
		t.Fatal("a draft needs", n)
	}
	w := setupPost(root+"/routing/draft", "", []byte(strings.Repeat(" ", maxRoutingBody+1)), func(*Request) Response { return Response{Code: "invalid"} })
	if w.Code != 413 || !strings.Contains(w.Body.String(), `"routing_too_large"`) {
		t.Error(w.Code, w.Body)
	}

	for path, want := range map[string]string{
		"/routing": "routing", "/routing/versions/12": "routing_version", "/routing/versions/0": "invalid", "/routing/versions/01": "invalid",
		"/routing/versions/": "invalid", "/routing/versions": "invalid", "/routing?x=1": "invalid",
	} {
		r := httptest.NewRequest("GET", "https://host/api/v1/"+root+path, nil)
		sessionHTTP(func(q *Request) Response {
			if q.Action != want || want == "routing_version" && *q.Revision != 12 {
				t.Error(path, q.Action)
			}
			return Response{Code: "session"}
		}).ServeHTTP(httptest.NewRecorder(), r)
	}
}

// Every refusal names the place to correct, also the first row, and never
// repeats what was typed.
func TestRoutingReplies(t *testing.T) {
	row := 0
	for code, want := range map[string]int{"rule_health": 400, "rule_overlap": 400, "rule_loop": 400, "not_connected": 400, "https_required": 400, "upgrade_required": 409, "page_outdated": 409, "invalid": 400,
		"routing_too_large": 413, "draft_changed": 409, "needs_32": 409, "route_failed": 409} {
		answer := Response{Code: code, ID: "one", Problem: &RoutingProblem{Code: code, Area: "rules", Row: &row, Field: "path", Command: "keelstead"}}
		// As it comes over the socket.
		raw, _ := json.Marshal(answer)
		answer = Response{}
		_ = json.Unmarshal(raw, &answer)
		w := setupPost("environments/"+routingSite+"/routing/draft", "", []byte(`{"number":0,"document":{}}`), func(*Request) Response { return answer })
		var got map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &got)
		if w.Code != want || !reflect.DeepEqual(got, map[string]any{"code": code, "requestId": "one", "area": "rules", "row": 0.0, "field": "path", "command": "keelstead"}) {
			t.Error(code, w.Code, got)
		}
	}
	d := RoutingOf(nil, 0, "php")
	for code, answer := range map[string]Response{
		"routing":         {Routing: &RoutingState{Document: d, Lines: []string{}, Names: []RoutingName{}, History: []RoutingVersion{}}},
		"routing_draft":   {RoutingDraft: &RoutingDraft{Number: 7, Changes: []string{}}},
		"routing_version": {RoutingVersion: &RoutingVersionDetail{RoutingVersion: RoutingVersion{Number: 2}, Document: d}},
	} {
		answer.Code = code
		w := setupPost("environments/"+routingSite+"/routing/draft", "", []byte(`{"number":0,"document":{}}`), func(*Request) Response { return answer })
		var got map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || w.Code != 200 || len(got) < 2 {
			t.Error(code, w.Code, w.Body)
		}
	}
}
