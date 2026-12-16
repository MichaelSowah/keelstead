// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"database/sql"
	"errors"

	"github.com/keelstead/keelstead/internal/vault"
)

type rowReader interface{ QueryRow(string, ...any) *sql.Row }

func keyVersion(q rowReader) (int, error) {
	var v int
	err := q.QueryRow(`SELECT COALESCE((SELECT key_version FROM secrets WHERE site='@host' AND name='key-check' AND environment=server.id),CASE WHEN jobs.step='planned' THEN ? END) FROM server JOIN jobs ON jobs.id=server.init_job`, vault.Version).Scan(&v)
	if err != nil || v < 1 || v > vault.Version {
		return 0, errors.New("missing or unsupported host key version")
	}
	return v, nil
}
func (s *Store) KeyVersion() (int, error) { return keyVersion(s.db) }

func seal(q rowReader, key []byte, scope vault.Scope, value []byte) (vault.Record, error) {
	v, err := keyVersion(q)
	if err != nil {
		return vault.Record{}, err
	}
	return vault.SealVersion(key, scope, value, v)
}

// VerifyKey authenticates the host binding and every encrypted record,
// including superseded settings. Expose only the number of scoped records.
func (s *Store) VerifyKey(key []byte, version int) (int, error) {
	bad := errors.New("recovery key, version or encrypted inventory mismatch")
	h, err := s.Server()
	if err != nil || h.Step != "complete" || len(h.Pending) != 0 {
		return 0, bad
	}
	actual, err := s.KeyVersion()
	if err != nil || version != actual {
		return 0, bad
	}
	proof, err := s.Secret(key, Proof(h.ID))
	if err != nil || string(proof) != h.ID {
		return 0, bad
	}
	rows, err := s.db.Query("SELECT site,environment,name,key_version,nonce,ciphertext FROM secrets")
	if err != nil {
		return 0, bad
	}
	defer rows.Close()
	count := 0
	for rows.Next() {
		var sc vault.Scope
		var r vault.Record
		if rows.Scan(&sc.Site, &sc.Environment, &sc.Name, &r.Version, &r.Nonce, &r.Ciphertext) != nil || r.Version != version {
			return 0, bad
		}
		b, e := vault.Open(key, sc, r)
		if e != nil {
			return 0, bad
		}
		clear(b)
		if sc.Site != "@host" {
			count++
		}
	}
	return count, rows.Err()
}
