// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"reflect"
	"testing"
)

func deploymentSamples(t *testing.T) map[string]json.RawMessage {
	t.Helper()
	raw, err := os.ReadFile("../../web/test/fixtures/deployment-reads.json")
	if err != nil {
		t.Fatal(err)
	}
	var samples map[string]json.RawMessage
	if err := json.Unmarshal(raw, &samples); err != nil {
		t.Fatal(err)
	}
	return samples
}

func TestDeploymentReadFixtures(t *testing.T) {
	samples := deploymentSamples(t)
	for name, wire := range map[string]any{
		"release": &ReleaseDetail{}, "candidate": &CandidateStatus{}, "empty": &CandidateStatus{},
		"ci": &CIHistory{}, "settings": &SiteSettings{}, "sources": &ApprovedSources{}, "proxy": &ApprovedSources{},
	} {
		t.Run(name, func(t *testing.T) {
			if err := json.Unmarshal(samples[name], wire); err != nil {
				t.Fatal(err)
			}
			data, err := json.Marshal(wire)
			if err != nil {
				t.Fatal(err)
			}
			var want, got any
			if json.Unmarshal(samples[name], &want) != nil || json.Unmarshal(data, &got) != nil {
				t.Fatal("unreadable sample")
			}
			if name == "settings" {
				// The dashboard's sample does not have these yet.
				for _, v := range want.(map[string]any)["variables"].([]any) {
					for k, empty := range map[string]any{"value": nil, "hidden": false, "pending": false} {
						if _, ok := v.(map[string]any)[k]; !ok {
							v.(map[string]any)[k] = empty
						}
					}
				}
			}
			if !reflect.DeepEqual(want, got) {
				t.Fatalf("response fields changed: %s", data)
			}
		})
	}
}

func TestDeploymentHTTPReads(t *testing.T) {
	fixtures := deploymentSamples(t)
	for _, tc := range []struct{ path, action string }{
		{"releases/3", "release"}, {"candidate", "candidate"}, {"ci", "ci"},
		{"releases/0", "invalid"}, {"releases/03", "invalid"}, {"releases/9007199254740992", "invalid"}, {"releases/1/2", "invalid"},
		{"releases/+1", "invalid"}, {"releases/1?x=1", "invalid"}, {"candidate/", "invalid"}, {"ci?limit=100", "invalid"}, {"sources", "sources"}, {"sources?all=true", "invalid"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			id := "11111111-1111-4111-8111-111111111111"
			if tc.action == "ci" {
				id = "55555555-5555-4555-8555-555555555555"
			}
			w := httptest.NewRecorder()
			r := httptest.NewRequest("GET", "/api/v1/environments/"+id+"/"+tc.path, nil)
			sessionHTTP(func(q *Request) Response {
				if q.Action != tc.action {
					t.Fatalf("parsed %q", q.Action)
				}
				res := Response{Code: q.Action}
				if tc.action == "invalid" {
					return res
				}
				var dst any
				switch q.Action {
				case "release":
					if q.Revision == nil || *q.Revision != 3 {
						t.Fatal(q.Revision)
					}
					dst = &res.Release
				case "sources":
					dst = &res.Sources
				case "ci":
					dst = &res.CI
				case "candidate":
					dst = &res.Candidate
				}
				if q.Target != id || json.Unmarshal(fixtures[q.Action], dst) != nil {
					t.Fatal(q)
				}
				return res
			}).ServeHTTP(w, r)
			if tc.action == "invalid" {
				if w.Code != 400 {
					t.Fatal(w.Code)
				}
				return
			}
			var got, want any
			if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil || json.Unmarshal(fixtures[tc.action], &want) != nil || !reflect.DeepEqual(got, want) {
				t.Fatal(w.Code, w.Body.String())
			}
		})
	}
}
