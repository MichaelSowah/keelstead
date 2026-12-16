// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/vault"
)

func TestSiteMigrationAndRegistration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.db")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	s, err := Open(path, false)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err = s.Create("ubuntu-24.04", "recipient", ""); err != nil {
		t.Fatal(err)
	}
	h, err := s.Server()
	if err != nil {
		t.Fatal(err)
	}
	key := vault.Generate()
	scope := vault.Scope{Site: "fixture", Environment: "test", Name: "sample"}
	if err = s.PutSecret(key, scope, []byte("survives migration")); err != nil {
		t.Fatal(err)
	}
	spec := site.Spec{Domain: "demo.example", Type: "docker", Port: 8080, Health: "/ready"}
	check := func(version, count int) {
		t.Helper()
		v, err := s.schemaVersion()
		if err != nil || v != version {
			t.Fatalf("schema %d: %v", v, err)
		}
		sites, err := s.Sites()
		if err != nil || len(sites) != count {
			t.Fatalf("sites: %v %v", sites, err)
		}
		var jobs int
		err = s.db.QueryRow("SELECT count(*) FROM jobs WHERE operation='site.create' AND step='complete' AND finished_at IS NOT NULL").Scan(&jobs)
		if err != nil || jobs != count {
			t.Fatalf("jobs: %d %v", jobs, err)
		}
	}
	check(1, 0)
	if _, err = s.Site(spec.Domain); !errors.Is(err, site.ErrMissing) {
		t.Fatal(err)
	}
	// Abort after the site insert to prove the DDL and version roll back too.
	if _, err = s.db.Exec(`CREATE TRIGGER fail_job BEFORE INSERT ON jobs BEGIN SELECT RAISE(ABORT,'fail'); END;`); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Register(h.ID, spec); err == nil {
		t.Fatal("missing job tolerated")
	}
	check(1, 0)
	if _, err = s.db.Exec("DROP TRIGGER fail_job"); err != nil {
		t.Fatal(err)
	}
	first, err := s.Register(h.ID, spec)
	if err != nil || first.ServerID != h.ID || first.Spec != spec {
		t.Fatal(first, err)
	}
	again, err := s.Register(h.ID, spec)
	if err != nil || again != first {
		t.Fatal("registration changed on repeat", err)
	}
	spec.Port++
	if _, err = s.Register(h.ID, spec); !errors.Is(err, site.ErrConflict) {
		t.Fatal("changed existing site", err)
	}
	check(2, 1)
	spec.Domain = "a.example"
	if _, err = s.Register(h.ID, spec); err != nil {
		t.Fatal(err)
	}
	check(2, 2)
	view, err := Open(path, true)
	if err != nil {
		t.Fatal(err)
	}
	defer view.Close()
	sites, err := view.Sites()
	if err != nil || len(sites) != 2 || sites[1] != first {
		t.Fatal("unexpected ordering or modified site", err)
	}
	if server, err := view.Server(); err != nil || server.ID != h.ID || server.Job != h.Job {
		t.Fatal("host identity or initialization job changed", err)
	}
	if value, err := view.Secret(key, scope); err != nil || string(value) != "survives migration" {
		t.Fatal("existing encrypted record lost", err)
	}
	if _, err = s.db.Exec("PRAGMA user_version=999"); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Register(h.ID, spec); err == nil {
		t.Fatal("wrote future inventory")
	}
}
