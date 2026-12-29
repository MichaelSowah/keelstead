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
		got, err := s.LastCIFiles(shop.ID, key)
		if (got.Created == "") != (want.ID == "") {
			t.Fatal("no time", got)
		}
		if got.Created = ""; err != nil || got != want {
			t.Fatalf("%+v, want %+v, %v", got, want, err)
		}
	}
	last(one, CIFiles{})
	first, other := begin(one, "a"), begin(two, "b")
	last(one, first)
	last(two, other)
	workerCheck(t, s.EndCIFiles(first.ID, CIEnd{Reason: "command_failed", Code: "command_timeout", Command: "php artisan seed"}))
	first.State, first.Reason, first.Code, first.Command = CIFilesFailed, "command_failed", "command_timeout", "php artisan seed"
	last(one, first)
	// The first end counts, whoever comes later.
	workerCheck(t, s.EndCIFiles(first.ID, CIEnd{Reason: "interrupted"}))
	last(one, first)
	next := begin(one, "c")
	last(one, next)
	if got, err := s.SentByCI(first.ID); err != nil || got.Command != first.Command {
		t.Fatal(got, err)
	}
	if got, err := s.SentByCI(uuid.NewString()); err != nil || got.ID != "" {
		t.Fatal(got, err)
	}
	if list, err := s.RunningCIFiles(shop.ID); err != nil || len(list) != 2 || list[0].ID != other.ID || list[1].ID != next.ID {
		t.Fatal(list, err)
	}
	if got, err := s.NewestCIFiles(shop.ID); err != nil || got.ID != next.ID {
		t.Fatal(got, err)
	}
	job := ciRequest(t, s, shop.ID, one, "public", "2026-01-01 00:00:00")
	workerCheck(t, s.EndCIFiles(next.ID, CIEnd{Job: job}))
	next.State, next.Job = CIFilesDone, job
	last(one, next)
	if sum, err := s.CIFilesOf(job); err != nil || sum != next.SHA256 {
		t.Fatal(sum, err)
	}
	if sum, err := s.CIFilesOf(uuid.NewString()); err != nil || sum != "" {
		t.Fatal(sum, err)
	}
	begin(one, "d")
	// An image needs no commit and no SHA-256 of its own.
	image := CIFiles{ID: uuid.NewString(), SiteID: shop.ID, Fingerprint: one, Expected: 4, Image: "registry.test/shop@sha256:" + strings.Repeat("e", 64)}
	workerCheck(t, s.BeginCIFiles(image))
	image.State = CIFilesRunning
	last(one, image)
	// Those without a version do not pile up.
	for range keptCIFiles + 5 {
		begin(one, "d")
	}
	if n := countCI(t, s.db, "ci_files", shop.ID); n != keptCIFiles+3 {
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
		workerCheck(t, s.EndCIFiles(v.ID, CIEnd{Job: item.Active.ID}))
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

// A version of CI is recorded together with the files or the image that it was
// made from, and with the key.
func TestBeginCIRelease(t *testing.T) {
	s, _, old := setupFixture(t, 34)
	approvedSite(t, s, old.ServerID, "shop.test")
	key := strings.Repeat("1", 64)
	item := reload(t, s, "shop.test")
	rows{t, s}.must(addKey, item.ID, key, "active", 1, nil)
	v := CIFiles{ID: uuid.NewString(), SiteID: item.ID, Fingerprint: key, Revision: strings.Repeat("c", 40), SHA256: strings.Repeat("5", 64)}
	workerCheck(t, s.BeginCIFiles(v))
	begin := func(domain string) (site.Candidate, error) {
		r := commit("a")
		r.Tree.Origin, r.Tree.Revision = "ci", v.Revision
		now := reload(t, s, domain)
		return s.BeginCIRelease(now, r, now.Revision, key, "public")
	}
	workerCheck(t, s.BeginRequest(v.ID, "update", item.ID, [32]byte{1}))
	c, err := begin("shop.test")
	workerCheck(t, err)
	got, err := s.SentByCI(v.ID)
	if err != nil || got.Job != c.ID || got.State != CIFilesRunning {
		t.Fatal(got, err)
	}
	history, err := s.CIHistory(item.ID)
	if err != nil || len(history) != 1 || history[0].Job != c.ID || history[0].Actor != key {
		t.Fatal(history, err)
	}
	workerCheck(t, s.StopCIKey(item.ID, key, false))
	approvedSite(t, s, old.ServerID, "other.test")
	other := reload(t, s, "other.test")
	rows{t, s}.must(addKey, other.ID, strings.Repeat("2", 64), "active", 1, nil)
	if _, err = begin("other.test"); err == nil {
		t.Fatal("a version for a key of another site")
	}
	if countCI(t, s.db, "candidates", other.ID) != 0 {
		t.Fatal("left a version")
	}
}

// pushed is a job of CI whose version is ready and has its commands planned.
func pushed(t *testing.T, s *Store, domain, key, digit string) (site.Site, string, CIFiles) {
	t.Helper()
	item := reload(t, s, domain)
	v := CIFiles{ID: uuid.NewString(), SiteID: item.ID, Fingerprint: key, Expected: item.Revision, Revision: strings.Repeat("c", 40), SHA256: strings.Repeat(digit, 64)}
	workerCheck(t, s.BeginCIFiles(v))
	workerCheck(t, s.BeginRequest(v.ID, "update", item.ID, [32]byte{1}))
	set, err := s.Commands(item.ID)
	workerCheck(t, err)
	item.Candidate, err = s.BeginCIRelease(item, commit(digit), item.Revision, key, "local")
	workerCheck(t, err)
	item = readied(t, s, item)
	version, err := s.NewVersion(item, item.Candidate.ID, set, nil)
	workerCheck(t, err)
	return item, version, v
}

// The record that a command starts and the question for the key are one write,
// so nothing starts after a stop.
func TestCIStepNeedsItsKey(t *testing.T) {
	s, _, old := setupFixture(t, 34)
	shop := approvedSite(t, s, old.ServerID, "shop.test")
	_, err := s.SaveCommands(shop, testSet("php one"), 0)
	workerCheck(t, err)
	key := addActive(t, s, shop, 1)
	other := approvedSite(t, s, old.ServerID, "other.test")
	_, err = s.SaveCommands(other, testSet("php one"), 0)
	workerCheck(t, err)
	_, foreign, _ := pushed(t, s, "other.test", addActive(t, s, other, 2), "b")
	workerCheck(t, s.FinishRequest("failed", "interrupted"))
	s.request = ""
	item, version, v := pushed(t, s, "shop.test", key, "a")
	workerCheck(t, s.SetCICommands(shop.ID, true))
	// Production needs the finished backup of this very job.
	begins := func() error { _, err := s.BeginStep(version, 0); return err }
	refuses(t, CIBackupMissing, begins())
	workerCheck(t, s.PlanChange(PlannedChange{SiteID: shop.ID, Kind: "update", Image: item.Candidate.Image, Options: CommandOptions, Digest: strings.Repeat("a", 64),
		Stages: []PlannedStage{{Name: "backup"}, {Name: "migrate"}, {Name: "online"}}}))
	refuses(t, CIBackupMissing, begins())
	workerCheck(t, s.AdvanceStage(v.ID, "backup", "started"))
	refuses(t, CIBackupMissing, begins())
	refuses(t, CICopyNotReady, s.CopyReady(shop.ID)) // It is no copy either.
	workerCheck(t, s.AdvanceStage(v.ID, "backup", "done"))
	// And the switch of its owner, which can go off at any time.
	workerCheck(t, s.SetCICommands(shop.ID, false))
	refuses(t, CISwitchedOff, begins())
	workerCheck(t, s.SetCICommands(shop.ID, true))
	// The record must be of this very site.
	raw := rows{t, s}
	raw.must("UPDATE planned_changes SET site_id=? WHERE id=?", other.ID, v.ID)
	refuses(t, CIBackupMissing, begins())
	raw.must("UPDATE planned_changes SET site_id=? WHERE id=?", shop.ID, v.ID)
	_, err = s.BeginStep(foreign, 0)
	refuses(t, CINoRecord, err)
	// A site without its record is neither a copy nor production.
	raw.must("PRAGMA foreign_keys=OFF")
	raw.must("UPDATE environments SET id='gone',application_id='gone' WHERE id=?", shop.ID)
	refuses(t, CINoRecord, begins())
	raw.must("UPDATE environments SET id=?1,application_id=?1 WHERE id='gone'", shop.ID)
	raw.must("PRAGMA foreign_keys=ON")
	runStep(t, s, version, 0, StepOK, 0)
	workerCheck(t, s.StopCIKey(shop.ID, key, false))
	_, err = s.BeginStep(version, 1)
	refuses(t, CIStoppedKey, err)
	if got := states(t, s, version); got != "ok:0 planned" {
		t.Fatal(got)
	}
	workerCheck(t, s.AllowCIKey(shop.ID, key))
	runStep(t, s, version, 1, StepOK, 0)
	workerCheck(t, s.AdvanceStage(v.ID, "migrate", "started"))
	workerCheck(t, s.AdvanceStage(v.ID, "migrate", "done"))
	workerCheck(t, s.AdvanceStage(v.ID, "online", "started"))
	// Nor does it go online.
	workerCheck(t, s.StopCIKey(shop.ID, key, false))
	_, err = s.BeginRoute(item, "local", "site.activate")
	refuses(t, CIStoppedKey, err)
	workerCheck(t, s.FinishRequest("failed", UpdateReady))
	workerCheck(t, s.EndCIFiles(v.ID, CIEnd{Reason: "not_switched"}))
	// What waits then is the decision of the owner, not of the key.
	s.request = ""
	workerCheck(t, s.BeginRequest(uuid.NewString(), "activate", shop.ID, [32]byte{2}))
	if now := switchedTo(t, s, item); now.Active.ID != item.Candidate.ID {
		t.Fatal(now)
	}
}

// Whoever waits for a job that never came can give it up, but not one that began.
func TestDropCIFiles(t *testing.T) {
	s, _, old := setupFixture(t, 34)
	shop := approvedSite(t, s, old.ServerID, "shop.test")
	key := addActive(t, s, shop, 1)
	send := func() CIFiles {
		v := CIFiles{ID: uuid.NewString(), SiteID: shop.ID, Fingerprint: key, Image: "registry.test/shop@sha256:" + digestOf("a")}
		workerCheck(t, s.BeginCIFiles(v))
		return v
	}
	v := send()
	workerCheck(t, s.HandCIFiles(v.ID))
	if got, err := s.SentByCI(v.ID); err != nil || !got.Handed {
		t.Fatal(got, err)
	}
	if done, err := s.DropCIFiles(v.ID, CIEnd{Reason: "busy", Code: "change_pending"}); err != nil || !done {
		t.Fatal(done, err)
	}
	if got, err := s.SentByCI(v.ID); err != nil || got.Reason != "busy" || got.Code != "change_pending" {
		t.Fatal(got, err)
	}
	if s.HandCIFiles(v.ID) == nil {
		t.Fatal("asked for a job that is over")
	}
	v = send()
	workerCheck(t, s.BeginRequest(v.ID, "update", shop.ID, [32]byte{1}))
	if done, err := s.DropCIFiles(v.ID, CIEnd{Reason: "busy"}); err != nil || done {
		t.Fatal(done, err)
	}
	if got, err := s.SentByCI(v.ID); err != nil || got.State != CIFilesRunning {
		t.Fatal(got, err)
	}
}
