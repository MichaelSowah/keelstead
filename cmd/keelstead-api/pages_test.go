// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPublicShell(t *testing.T) {
	d, err := loadDashboard()
	if err != nil {
		t.Fatal(err)
	}
	const id = "388c207f-cc9b-4f8b-8ed4-b724185e6612"
	for _, url := range []string{"/", "/login", "/environments", "/server", "/server/activity", "/environments/" + id, "/jobs/" + id} {
		for _, method := range []string{"GET", "HEAD"} {
			w := httptest.NewRecorder()
			d.ServeHTTP(w, httptest.NewRequest(method, url, nil))
			if w.Header().Get("Cache-Control") != "no-store" {
				t.Fatal(url, w.Header())
			}
			if d.files == nil {
				if w.Code != 503 || !strings.Contains(w.Body.String(), "Dashboard not built") || d.version != "dashboard=unbuilt" {
					t.Fatal(w)
				}
			} else if w.Code != 200 || (w.Body.Len() == 0) != (method == "HEAD") || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/html") {
				t.Fatal(url, w.Code, w.Header())
			}
		}
	}
	for _, path := range []string{"/login/", "/jobs", "/jobs/", "/server/", "/server/activity/", "/server/jobs", "/index.html", "/manifest.json", "/jobs/0", "/jobs/" + id + "/", "/jobs/00000000-0000-0000-0000-000000000000", "/environments/" + strings.ToUpper(id), "/%6cogin", "/assets/", "/assets/../index.html", "/assets/x.js", "/api", "/api/v1/login", "/unknown", "//"} {
		w := httptest.NewRecorder()
		d.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != 404 || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal(path, w.Code)
		}
	}
	for path, f := range d.files {
		if path == "/index.html" {
			continue
		}
		w := httptest.NewRecorder()
		d.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != 200 || !strings.Contains(w.Header().Get("Cache-Control"), "immutable") || w.Body.String() != string(f.data) {
			t.Fatal(path, w.Code)
		}
	}
	w := httptest.NewRecorder()
	d.ServeHTTP(w, httptest.NewRequest("POST", "/login", nil))
	if w.Code != 404 {
		t.Fatal(w)
	}
}
