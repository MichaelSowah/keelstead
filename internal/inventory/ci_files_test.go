// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestCIFiles(t *testing.T) {
	s, _, old := setupFixture(t, 34)
	shop := earlierSite(t, s, old.ServerID, "shop.test")
	r := rows{t, s}
	one, two := strings.Repeat("1", 64), strings.Repeat("2", 64)
	r.must(addKey, shop.ID, one, "active", 1, nil)
	r.must(addKey, shop.ID, two, "active", 1, nil)
	begin := func(key, sum string) CIFiles {
		t.Helper()
		v := CIFiles{ID: uuid.NewString(), SiteID: shop.ID, Fingerprint: key, Expected: 3, Revision: strings.Repeat("c", 40), SHA256: strings.Repeat(sum, 64)}
		workerCheck(t, s.BeginCIFiles(v))
		v.State = CIFilesRunning
		return v
	}
	last := func(key string, want CIFiles) {
		t.Helper()
		if got, err := s.LastCIFiles(shop.ID, key); err != nil || got != want {
			t.Fatalf("%+v, want %+v, %v", got, want, err)
		}
	}
	last(one, CIFiles{})
	first, other := begin(one, "a"), begin(two, "b")
	last(one, first)
	last(two, other)
	workerCheck(t, s.EndCIFiles(first.ID, "", "busy"))
	first.State, first.Reason = CIFilesFailed, "busy"
	last(one, first)
	// Only the newest without a version stays, and what ends later is gone.
	next := begin(one, "c")
	workerCheck(t, s.EndCIFiles(first.ID, "", "busy"))
	last(one, next)
	if n := countCI(t, s.db, "ci_files", shop.ID); n != 2 {
		t.Fatal(n)
	}
	job := ciRequest(t, s, shop.ID, one, "public", "2026-01-01 00:00:00")
	workerCheck(t, s.EndCIFiles(next.ID, job, ""))
	next.State, next.Job = CIFilesDone, job
	last(one, next)
	if sum, err := s.CIFilesOf(job); err != nil || sum != next.SHA256 {
		t.Fatal(sum, err)
	}
	if sum, err := s.CIFilesOf(uuid.NewString()); err != nil || sum != "" {
		t.Fatal(sum, err)
	}
	begin(one, "d")
	if n := countCI(t, s.db, "ci_files", shop.ID); n != 3 {
		t.Fatal(n)
	}
	k, err := s.CIKey(shop.ID, one)
	if err != nil || k.LastUse == "" {
		t.Fatal(k, err)
	}
	// A stopped key records nothing any more.
	workerCheck(t, s.StopCIKey(shop.ID, two, false))
	if err := s.BeginCIFiles(CIFiles{ID: uuid.NewString(), SiteID: shop.ID, Fingerprint: two, Revision: first.Revision, SHA256: first.SHA256}); !errors.Is(err, CIStoppedKey) {
		t.Fatal(err)
	}
	last(two, other)
}
