// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/keelstead/keelstead/internal/vault"
)

func TestTransitionsAndIsolation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "db ?#1")
	if _, err := Open(path, true); err == nil {
		t.Fatal("opened missing inventory")
	}
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	s, err := Open(path, false)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err = createFirst(s, "test", "recipient", "dir"); err != nil {
		t.Fatal(err)
	}
	h, err := s.Server()
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Complete(h); err == nil {
		t.Fatal("skipped recovery export")
	}
	key := vault.Generate()
	if err = s.PutSecret(key, Proof(h.ID), []byte("invalid")); err == nil {
		t.Fatal("overwrote reserved scope")
	}
	a := vault.Scope{Site: "one", Environment: "live", Name: "dsn"}
	b := a
	b.Environment = "staging"
	for _, scope := range []vault.Scope{a, b} {
		if err = s.PutSecret(key, scope, []byte(scope.Environment)); err != nil {
			t.Fatal(err)
		}
	}
	if err = s.PutSecret(key, a, []byte("updated")); err != nil {
		t.Fatal(err)
	}
	if value, err := s.Secret(key, b); err != nil || string(value) != "staging" {
		t.Fatal("staging changed")
	}
	if _, err = s.db.Exec("PRAGMA user_version=999"); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Server(); err == nil {
		t.Fatal("ignored incompatible schema")
	}
}

func TestRefuseNewerInventoryOnOpen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "future.db")
	workerCheck(t, os.WriteFile(path, nil, 0600))
	s, err := Open(path, false)
	workerCheck(t, err)
	workerCheck(t, createFirst(s, "ubuntu", "recipient", ""))
	_, err = s.db.Exec(fmt.Sprintf("PRAGMA user_version=%d", NewestVersion+1))
	workerCheck(t, err)
	workerCheck(t, s.Close())
	for _, readOnly := range []bool{true, false} {
		db, err := Open(path, readOnly)
		if db != nil || err == nil || err.Error() != fmt.Sprintf("unsupported inventory schema %d (this build supports up to %d)", NewestVersion+1, NewestVersion) {
			t.Fatal(readOnly, db, err)
		}
	}
}
