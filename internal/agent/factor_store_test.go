// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/keelstead/keelstead/internal/inspect"
	"github.com/keelstead/keelstead/internal/testutil"
	"github.com/keelstead/keelstead/internal/vault"
)

// everything is a person whose lists leave nothing out.
var everything = visitor{role: RoleAdministrator}

// schemaHost is the real host as far as the lists and the sign-in need it.
type schemaHost struct{ *fake }

func queueVersion(t *testing.T, s *store) int {
	t.Helper()
	var v int
	must(t, s.db.QueryRow("PRAGMA user_version").Scan(&v))
	return v
}

// oldQueue makes an empty queue as an earlier release left it, at version 6 or 7.
func oldQueue(t *testing.T, path string, version int) *sql.DB {
	t.Helper()
	db, err := queueDB(path, true)
	must(t, err)
	tx, err := db.Begin()
	must(t, err)
	must(t, upgradeQueue(tx, 0))
	if version == factorSchemaVersion {
		_, err = tx.Exec(factorSchema)
		must(t, err)
	}
	must(t, tx.Commit())
	return db
}

// oldStore is a queue of version 6, for the commands that only such a queue knows.
func oldStore(t *testing.T, path string, key []byte) *store {
	s := &store{db: oldQueue(t, path, queueSchemaVersion), key: key}
	t.Cleanup(func() { s.db.Close() })
	return s
}

// oldAgent is the queue as an earlier release had it open.
func oldAgent(t *testing.T, path string, key []byte, host Backend) *Queue {
	return &Queue{store: oldStore(t, path, key), host: host, wake: make(chan struct{}, 1)}
}

// person is the only account of a queue, as the one who reads.
func person(t *testing.T, s *store) visitor {
	t.Helper()
	v := everything
	must(t, s.db.QueryRow("SELECT id,generation FROM accounts").Scan(&v.id, &v.generation))
	return v
}

// The layouts that earlier releases left are pinned, and so is the new one.
func TestQueueLayouts(t *testing.T) {
	testutil.RequireInspector(t)
	for _, version := range []int{queueSchemaVersion, factorSchemaVersion} {
		db := oldQueue(t, filepath.Join(t.TempDir(), "queue.db"), version)
		must(t, checkedLayout(t.Context(), inspect.Queries(db), queueLayout(version)))
		must(t, db.Close())
	}
	// Any way to version 8 ends in the same layout.
	for _, version := range []int{0, queueSchemaVersion, factorSchemaVersion} {
		path := filepath.Join(t.TempDir(), "queue.db")
		if version != 0 {
			must(t, oldQueue(t, path, version).Close())
		}
		s, err := open(path, vault.Generate())
		must(t, err)
		defer s.db.Close()
		hash, err := inspect.LayoutHash(t.Context(), inspect.Queries(s.db))
		must(t, err)
		if hash != teamHash || queueVersion(t, s) != teamSchemaVersion {
			t.Fatalf("from %d: version %d, layout %s", version, queueVersion(t, s), hash)
		}
	}
}
