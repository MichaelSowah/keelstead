// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"net/http/httptest"
	"testing"
)

func TestHealth(t *testing.T) {
	t.Setenv("FAIL_HEALTH", "")
	w := httptest.NewRecorder()
	handle(w, httptest.NewRequest("GET", "/health", nil))
	if w.Code != 200 || w.Body.String() != "Keelstead Go\n" {
		t.Fatal(w.Code, w.Body)
	}
}
