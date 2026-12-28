// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/site"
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

// Another version of the files that CI sent keeps their SHA-256. Otherwise the
// next run of the workflow sends files that are online already.
func TestCIFilesOfALaterVersion(t *testing.T) {
	s, _, old := setupFixture(t, 34)
	approvedSite(t, s, old.ServerID, "shop.test")
	approvedSite(t, s, old.ServerID, "other.test")
	key := strings.Repeat("1", 64)
	r := rows{t, s}
	of := func(c site.Candidate, want string) {
		t.Helper()
		if got, err := s.CIFilesOf(c.ID); err != nil || got != want {
			t.Fatalf("%q, want %q, %v", got, want, err)
		}
	}
	// from makes a version, and record says that CI sent its files.
	from := func(origin, domain, digit, revision string) site.Site {
		t.Helper()
		v := commit(digit)
		v.Tree.Origin, v.Tree.Revision = origin, revision
		item := reload(t, s, domain)
		var err error
		item.Candidate, err = s.BeginRelease(item, v, item.Revision)
		workerCheck(t, err)
		return switchedTo(t, s, readied(t, s, item))
	}
	ci := func(domain, digit, revision string) site.Site { return from("ci", domain, digit, revision) }
	record := func(item site.Site, sum string) string {
		t.Helper()
		v := CIFiles{ID: uuid.NewString(), SiteID: item.ID, Fingerprint: key, Expected: item.Revision, Revision: item.Active.Tree.Revision, SHA256: strings.Repeat(sum, 64)}
		workerCheck(t, s.BeginCIFiles(v))
		workerCheck(t, s.EndCIFiles(v.ID, item.Active.ID, ""))
		return v.SHA256
	}
	one, two := strings.Repeat("a", 40), strings.Repeat("b", 40)
	shop := ci("shop.test", "a", one)
	r.must(addKey, shop.ID, key, "active", 1, nil)
	of(shop.Active, "")
	sent := record(shop, "5")
	of(shop.Active, sent)
	shop = restarted(t, s, "shop.test", phpText(4))
	of(shop.Active, sent)

	// A promotion brings them from the staging copy, and back.
	b, err := s.CloneBaseline(shop, "copy.test", 2, "")
	workerCheck(t, err)
	stage, err := s.AllocateStaging(shop, "copy.test", b.ID)
	workerCheck(t, err)
	workerCheck(t, s.Authorize(stage, "registry.test/shop"))
	stage = reload(t, s, "copy.test")
	stage.Candidate, err = s.BeginRelease(stage, shop.Active.Release(), 0)
	workerCheck(t, err)
	stage = switchedTo(t, s, readied(t, s, stage))
	of(stage.Active, sent)

	// The same files of another commit, or from somewhere else, or on another
	// site are not what CI sent here.
	of(ci("shop.test", "a", two).Active, "")
	of(from("github", "shop.test", "a", one).Active, "")
	of(ci("other.test", "a", one).Active, "")
	// Sent again for this commit, the newest counts.
	shop = ci("shop.test", "a", one)
	of(shop.Active, sent)
	again := record(shop, "6")
	of(shop.Active, again)
	of(restarted(t, s, "shop.test", phpText(5)).Active, again)
}
