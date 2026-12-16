// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package postgres

import (
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/site"
)

func TestScopedRoles(t *testing.T) {
	d := site.Database{ID: uuid.NewString(), Name: "app"}
	if d.Validate() != nil || d.Role(false) == d.Role(true) || !strings.Contains(rules(d), "local "+d.Physical()+" "+d.Role(false)+","+d.Role(true)+" scram-sha-256") {
		t.Fatal("incorrect scoped roles")
	}
	d.ID = "other"
	if d.Validate() == nil || site.DatabaseName("test db") == nil {
		t.Fatal("invalid database")
	}
	a, err := verifier("fixture")
	b, _ := verifier("fixture")
	if err != nil || a == b || strings.Contains(a, "fixture") || !strings.HasPrefix(a, "SCRAM-SHA-256$4096:") {
		t.Fatal("invalid verifier")
	}
}
