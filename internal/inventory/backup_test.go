// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"bytes"
	"testing"
)

func TestInventoryDigest(t *testing.T) {
	for _, mode := range []string{"DELETE", "WAL"} {
		t.Run(mode, func(t *testing.T) {
			s, _ := nodeFixture(t, 25)
			exec := func(q string, args ...any) { t.Helper(); _, err := s.db.Exec(q, args...); workerCheck(t, err) }
			exec("PRAGMA journal_mode=" + mode)
			digest := func() string {
				t.Helper()
				sum, err := s.InventoryDigest(t.Context())
				workerCheck(t, err)
				if len(sum) != 64 {
					t.Fatal("invalid digest")
				}
				return sum
			}
			body := bytes.Repeat([]byte("a"), 128<<10)
			exec("INSERT INTO secrets VALUES('s','e','n',1,X'01',?)", body)
			first := digest()
			exec("BEGIN; UPDATE secrets SET ciphertext=X'00'; ROLLBACK")
			if digest() != first {
				t.Fatal("rollback invalidated digest")
			}
			// Change an overflow page without a Keelstead job, row count change
			// or migration. A WAL write may still be outside the main file.
			body[len(body)-1] = 'b'
			exec("UPDATE secrets SET ciphertext=?", body)
			if digest() == first {
				t.Fatal("missed committed data change")
			}
			if mode == "DELETE" {
				body[len(body)-1] = 'a'
				exec("UPDATE secrets SET ciphertext=?", body)
				if digest() == first {
					t.Fatal("missed committed changes followed by restoration")
				}
			}
		})
	}
}
