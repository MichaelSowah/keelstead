// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestDashboardNeverTouchesSession(t *testing.T) {
	calls := 0
	pages := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })
	h := managementHTTP(sessionHTTP(func(r *Request) Response { calls++; return Response{Code: "inert"} }), pages)
	for _, url := range []string{"/", "/login", "/assets/test.css", "/environments", "/jobs/1"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", url, nil))
		if w.Code != 204 || calls != 0 {
			t.Fatal(url, w.Code, calls)
		}
	}
	for _, url := range []string{"/api", "/api/", "/api/v2/login", "/api/v1/no-route", "/api/v1/"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", url, nil))
		if url == "/api/v1/" {
			if w.Code != 200 || w.Body.String() != "{\"status\":\"inert\"}\n" {
				t.Fatal(w)
			}
		} else if w.Code == 204 || w.Code == 200 {
			t.Fatal(url, w.Code)
		}
		if w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal(w.Header())
		}
	}
}
