// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"context"
	"github.com/google/uuid"
	"testing"
)

func TestMigrationEvidencePages(t *testing.T) {
	s, _ := nodeFixture(t, 25)
	site := uuid.NewString()
	var ids []string
	for i := 0; i < 101; i++ {
		id := uuid.NewString()
		ids = append(ids, id)
		_, e := s.db.Exec("INSERT INTO jobs(id,operation,target,step) VALUES(?,'site.migrate',?,'exit-0'),(?,'site.migrate',?,'running')", id, site, uuid.NewString(), uuid.NewString())
		workerCheck(t, e)
	}
	for _, size := range []int{25, 50, 100} {
		n := 0
		for page := 1; n < len(ids); page++ {
			start := n
			total, e := s.MigrationFacts(t.Context(), site, page, size, func(id string, ok bool) {
				if !ok || n >= len(ids) || ids[len(ids)-1-n] != id {
					t.Fatal(page, n, id)
				}
				n++
			})
			workerCheck(t, e)
			if total != len(ids) || n-start != min(size, total-start) {
				t.Fatal(size, page, total, n)
			}
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, e := s.MigrationFacts(ctx, site, 1, 25, func(string, bool) { t.Fatal("partial page") }); e == nil {
		t.Fatal("deadline ignored")
	}
}
