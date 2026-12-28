// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/site"
)

const shopImage = "registry.test/shop@sha256:"

func testSet(commands ...string) site.CommandSet {
	set := site.CommandSet{Migration: &site.Command{Text: "php glueful migrate:run", Limit: 15}}
	for _, c := range commands {
		set.Commands = append(set.Commands, site.Command{Text: c, Limit: 5})
	}
	return set
}

// deployed records a release that is ready, with every command planned.
func deployed(t *testing.T, s *Store, domain, digit string, omit ...int) (site.Site, string) {
	t.Helper()
	item := reload(t, s, domain)
	set, err := s.Commands(item.ID)
	workerCheck(t, err)
	item.Candidate, err = s.BeginCandidate(item, item.Repository+"@sha256:"+digestOf(digit), "", item.Revision)
	workerCheck(t, err)
	item = readied(t, s, item)
	version, err := s.NewVersion(item, item.Candidate.ID, set, omit)
	workerCheck(t, err)
	return item, version
}

func switchedTo(t *testing.T, s *Store, item site.Site) site.Site {
	t.Helper()
	p, err := s.BeginRoute(item, "local", "site.activate")
	workerCheck(t, err)
	workerCheck(t, s.CommitRoute(p))
	workerCheck(t, s.FinishRoute(p.ID, true))
	return reload(t, s, item.Domain)
}

func runStep(t *testing.T, s *Store, version string, number int, state string, exit int) string {
	t.Helper()
	job, err := s.BeginStep(version, number)
	workerCheck(t, err)
	workerCheck(t, s.FinishStep(job, state, exit))
	return job
}

func states(t *testing.T, s *Store, version string) string {
	t.Helper()
	v, err := s.version(version)
	workerCheck(t, err)
	var out []string
	for _, c := range v.Steps {
		text := c.State
		if c.Exit != nil {
			text += fmt.Sprint(":", *c.Exit)
		}
		out = append(out, text)
	}
	return strings.Join(out, " ")
}

func TestSaveCommands(t *testing.T) {
	s, _, old := setupFixture(t, 30)
	item := approvedSite(t, s, old.ServerID, "shop.test")
	if c, err := s.Commands(item.ID); err != nil || c.Number != 0 || !c.Empty() {
		t.Fatal(c, err)
	}
	if _, err := s.SaveCommands(item, testSet(), 0); !errors.Is(err, site.CommandsUpgrade) {
		t.Fatal(err)
	}
	s, _, old = setupFixture(t, 32)
	item = approvedSite(t, s, old.ServerID, "shop.test")
	set := testSet("php glueful cache:clear", `sh -c 'a | b'`)
	n, err := s.SaveCommands(item, set, 0)
	workerCheck(t, err)
	c, err := s.Commands(item.ID)
	if err != nil || n != 1 || c.Number != 1 || !c.Approved || c.Saved == "" || !reflect.DeepEqual(c.CommandSet, set) {
		t.Fatal(c, err)
	}
	// Two people save at the same moment: the second one reviews again.
	if _, err = s.SaveCommands(item, testSet(), 0); !errors.Is(err, ErrCommandsChanged) {
		t.Fatal(err)
	}
	if _, err = s.SaveCommands(item, site.CommandSet{Commands: []site.Command{{Text: "'", Limit: 5}}}, 1); err == nil {
		t.Fatal("saved a wrong line")
	}
	if n, err = s.SaveCommands(item, site.CommandSet{}, 1); err != nil || n != 2 {
		t.Fatal(n, err)
	}
	if c, err = s.CommandSet(item.ID, 1); err != nil || !reflect.DeepEqual(c.CommandSet, set) {
		t.Fatal(c, err)
	}
	if _, err = s.CommandSet(item.ID, 3); err == nil {
		t.Fatal("found a set that nobody saved")
	}
	static, err := s.Register(old.ServerID, site.Spec{Type: "static", Domain: "files.test", Health: "/"})
	workerCheck(t, err)
	if _, err = s.SaveCommands(static, set, 0); err == nil {
		t.Fatal("a static site runs commands")
	}
	// Saving leaves nothing open.
	if p, err := s.PendingCommand(); err != nil || p.ID != "" {
		t.Fatal(p, err)
	}
}

func TestStepsRunOnceInOrder(t *testing.T) {
	s, _, old := setupFixture(t, 32)
	shop := approvedSite(t, s, old.ServerID, "shop.test")
	_, err := s.SaveCommands(shop, testSet("one", "two", "three"), 0)
	workerCheck(t, err)
	item, version := deployed(t, s, "shop.test", "a", 2)
	if got := states(t, s, version); got != "planned planned skipped planned" {
		t.Fatal(got)
	}
	begin := func(n int) error { _, e := s.BeginStep(version, n); return e }
	if begin(1) == nil || begin(3) == nil || begin(2) == nil || begin(9) == nil {
		t.Fatal("a command started before its turn")
	}
	if _, err = s.BeginRoute(item, "local", "site.activate"); !errors.Is(err, ErrCommandsOpen) {
		t.Fatal("online before its commands", err)
	}
	job, err := s.BeginStep(version, 0)
	workerCheck(t, err)
	if p, e := s.PendingCommand(); e != nil || p.ID != job || p.Step != "running" {
		t.Fatal(p, e)
	}
	if open, e := s.OpenCommands(); e != nil || !open[job] {
		t.Fatal(open, e)
	}
	if begin(0) == nil || begin(1) == nil {
		t.Fatal("started twice or beside another one")
	}
	workerCheck(t, s.FinishStep(job, StepOK, 0))
	if s.FinishStep(job, StepFailed, 1) == nil || begin(0) == nil {
		t.Fatal("a finished command changed")
	}
	runStep(t, s, version, 1, StepOK, 0)
	runStep(t, s, version, 3, StepOK, 0)
	if done, known, e := s.VersionDone(item.Candidate.ID); e != nil || !done || !known {
		t.Fatal(done, known, e)
	}
	item = switchedTo(t, s, item)
	if n, e := s.VersionSet(item.Active.ID); e != nil || n != 1 {
		t.Fatal(n, e)
	}
	// The next version starts from the first command, and a failure ends it.
	item, version = deployed(t, s, "shop.test", "b")
	runStep(t, s, version, 0, StepOK, 0)
	runStep(t, s, version, 1, StepFailed, 3)
	if begin(2) == nil {
		t.Fatal("ran after a failure")
	}
	workerCheck(t, s.SkipRest(version))
	if got := states(t, s, version); got != "ok:0 failed:3 skipped skipped" {
		t.Fatal(got)
	}
	if done, known, e := s.VersionDone(item.Candidate.ID); e != nil || done || !known {
		t.Fatal(done, known, e)
	}
	if _, err = s.BeginRoute(item, "local", "site.activate"); !errors.Is(err, ErrCommandsOpen) {
		t.Fatal("online after a failure", err)
	}
}

// A plan can be taken back until its first command has a record.
func TestForgetVersion(t *testing.T) {
	s, _, old := setupFixture(t, 32)
	shop := approvedSite(t, s, old.ServerID, "shop.test")
	_, err := s.SaveCommands(shop, testSet("one"), 0)
	workerCheck(t, err)
	item, version := deployed(t, s, "shop.test", "a")
	workerCheck(t, s.SkipRest(version))
	for range 2 { // The second time there is no plan.
		if kept, e := s.ForgetVersion(item.Candidate.ID); e != nil || !kept {
			t.Fatal(kept, e)
		}
		if _, known, e := s.VersionDone(item.Candidate.ID); e != nil || known {
			t.Fatal(known, e)
		}
	}
	set, err := s.Commands(item.ID)
	workerCheck(t, err)
	version, err = s.NewVersion(item, item.Candidate.ID, set, nil)
	workerCheck(t, err)
	runStep(t, s, version, 0, StepFailed, 1)
	if kept, e := s.ForgetVersion(item.Candidate.ID); e != nil || kept || states(t, s, version) != "failed:1 planned" {
		t.Fatal(kept, e, states(t, s, version))
	}
}

func TestOnlyTheApprovedSetRuns(t *testing.T) {
	s, _, old := setupFixture(t, 32)
	item := approvedSite(t, s, old.ServerID, "shop.test")
	_, err := s.SaveCommands(item, testSet("one"), 0)
	workerCheck(t, err)
	first, err := s.Commands(item.ID)
	workerCheck(t, err)
	for name, call := range map[string]func() error{
		"an unknown command": func() error { _, e := s.NewVersion(item, "", first, []int{4}); return e },
		"an empty set":       func() error { _, e := s.NewVersion(item, "", SavedCommands{Number: 1, Approved: true}, nil); return e },
		"another site": func() error {
			other := item
			other.ID = old.ID
			_, e := s.NewVersion(other, "", first, nil)
			return e
		},
		"no longer the newest": func() error {
			if _, e := s.SaveCommands(item, testSet("two"), 1); e != nil {
				t.Fatal(e)
			}
			_, e := s.NewVersion(item, "", first, nil)
			return e
		},
		"not approved": func() error {
			_, e := s.db.Exec("UPDATE command_sets SET approved=0")
			workerCheck(t, e)
			c, e := s.Commands(item.ID)
			workerCheck(t, e)
			_, e = s.NewVersion(item, "", c, nil)
			c.Approved = true
			if _, again := s.NewVersion(item, "", c, nil); again == nil {
				t.Error("the inventory believed the caller")
			}
			return e
		},
	} {
		if call() == nil {
			t.Error("planned", name)
		}
	}
	var n int
	workerCheck(t, s.db.QueryRow("SELECT count(*) FROM command_steps").Scan(&n))
	if n != 0 {
		t.Fatal("left", n)
	}
}

// Going online repeats a version. Its commands stay done, whatever is saved
// meanwhile, and there is no step left that could start.
func TestPublishKeepsVersion(t *testing.T) {
	s, item, key := runningPrivate(t)
	workerCheck(t, s.UpgradeDatabasesSchema(t.Context(), uuid.NewString()))
	workerCheck(t, s.UpgradeServingSchema(t.Context(), uuid.NewString()))
	workerCheck(t, s.UpgradeRoutingSchema(t.Context(), uuid.NewString()))
	_, err := s.SaveCommands(item, testSet("one"), 0)
	workerCheck(t, err)
	item, version := deployed(t, s, hidden, "b")
	runStep(t, s, version, 0, StepOK, 0)
	runStep(t, s, version, 1, StepOK, 0)
	item = switchedTo(t, s, item)
	_, err = s.SaveCommands(item, testSet("two"), 1)
	workerCheck(t, err)
	private := item.Active.ID
	item.Candidate, err = s.BeginPublish(item, public)
	workerCheck(t, err)
	if done, known, e := s.VersionDone(item.Candidate.ID); e != nil || !done || !known {
		t.Fatal(done, known, e)
	}
	if n, _ := s.VersionSet(item.Candidate.ID); n != 1 {
		t.Fatal("set", n)
	}
	item = readied(t, s, item)
	p, err := s.BeginPublishRoute(item, public, "public")
	workerCheck(t, err)
	_, err = s.CommitPublish(p, item, key)
	workerCheck(t, err)
	workerCheck(t, s.FinishRoute(p.ID, true))
	var versions, steps int
	workerCheck(t, s.db.QueryRow("SELECT count(DISTINCT version),(SELECT count(*) FROM command_steps) FROM release_commands WHERE job_id IN (?,?)", private, item.Candidate.ID).Scan(&versions, &steps))
	if versions != 1 || steps != 2 {
		t.Fatal(versions, steps)
	}
}

func TestSetupKeepsFinishedVersion(t *testing.T) {
	s, _, old := setupFixture(t, 32)
	shop := approvedSite(t, s, old.ServerID, "shop.test")
	_, err := s.SaveCommands(shop, testSet(), 0)
	workerCheck(t, err)
	again := func(digit string) (site.Site, bool) {
		t.Helper()
		item := reload(t, s, "shop.test")
		if item.Candidate.Open() {
			workerCheck(t, s.AdvanceCandidate(&item.Candidate, "removing", "", ""))
			workerCheck(t, s.AdvanceCandidate(&item.Candidate, "discarded", "", ""))
			item = reload(t, s, "shop.test")
		}
		item.Candidate, err = s.BeginCandidate(item, shopImage+digestOf(digit), "", 0)
		workerCheck(t, err)
		item = readied(t, s, item)
		kept, err := s.KeepVersion(item, item.Candidate)
		workerCheck(t, err)
		return item, kept
	}
	_, version := deployed(t, s, "shop.test", "a")
	if _, kept := again("a"); kept {
		t.Fatal("kept a version that never ran")
	}
	item, _ := again("a")
	set, err := s.Commands(shop.ID)
	workerCheck(t, err)
	version, err = s.NewVersion(item, item.Candidate.ID, set, nil)
	workerCheck(t, err)
	runStep(t, s, version, 0, StepOK, 0)
	if _, kept := again("b"); kept {
		t.Fatal("another image has not migrated")
	}
	item, kept := again("a")
	if !kept {
		t.Fatal("the migration would run twice")
	}
	if kept, err = s.KeepVersion(item, item.Candidate); err != nil || !kept {
		t.Fatal(kept, err)
	}
	switchedTo(t, s, item)
}

func TestStagingCopiesCommandsOnce(t *testing.T) {
	s, _, old := setupFixture(t, 32)
	shop := approvedSite(t, s, old.ServerID, "shop.test")
	set := testSet("one")
	_, err := s.SaveCommands(shop, set, 0)
	workerCheck(t, err)
	item, version := deployed(t, s, "shop.test", "a")
	runStep(t, s, version, 0, StepOK, 0)
	runStep(t, s, version, 1, StepOK, 0)
	shop = switchedTo(t, s, item)
	b, err := s.CloneBaseline(shop, "copy.test", shop.Revision, "")
	workerCheck(t, err)
	stage, err := s.AllocateStaging(shop, "copy.test", b.ID)
	workerCheck(t, err)
	c, err := s.Commands(stage.ID)
	if err != nil || c.Number != 1 || !c.Approved || !reflect.DeepEqual(c.CommandSet, set) {
		t.Fatal(c, err)
	}
	// Its own list is changed and the copy is allocated again.
	_, err = s.SaveCommands(stage, testSet(), 1)
	workerCheck(t, err)
	_, err = s.SaveCommands(shop, testSet("one", "two"), 1)
	workerCheck(t, err)
	_, err = s.AllocateStaging(shop, "copy.test", b.ID)
	workerCheck(t, err)
	if c, err = s.Commands(stage.ID); err != nil || c.Number != 2 || len(c.Commands) != 0 {
		t.Fatal(c, err)
	}
}

func TestTestedInStaging(t *testing.T) {
	s, _, old := setupFixture(t, 32)
	stage := approvedSite(t, s, old.ServerID, "copy.test")
	_, err := s.SaveCommands(stage, testSet(), 0)
	workerCheck(t, err)
	tested := func(digit, text string) bool {
		t.Helper()
		ok, err := s.Tested(stage.ID, site.Candidate{Image: shopImage + digestOf(digit)}, site.Command{Text: text, Limit: 60})
		workerCheck(t, err)
		return ok
	}
	try := func(digit, state string, exit int) {
		t.Helper()
		item, version := deployed(t, s, "copy.test", digit)
		runStep(t, s, version, 0, state, exit)
		if state == StepOK {
			switchedTo(t, s, item)
			return
		}
		workerCheck(t, s.AdvanceCandidate(&item.Candidate, "removing", "", ""))
		workerCheck(t, s.AdvanceCandidate(&item.Candidate, "discarded", "", ""))
	}
	const command = "php glueful migrate:run"
	if tested("a", command) {
		t.Fatal("never deployed")
	}
	// Several deployments in staging, then one promotion of the last.
	for _, digit := range []string{"a", "b", "c"} {
		try(digit, StepOK, 0)
	}
	if !tested("c", command) || !tested("c", "php  'glueful' migrate:run") || tested("c", command+" --force") || tested("d", command) {
		t.Fatal("wrong answer")
	}
	try("c", StepFailed, 1)
	if tested("c", command) {
		t.Fatal("the last attempt failed")
	}
}

func TestMigrationDoubt(t *testing.T) {
	s, _, old := setupFixture(t, 32)
	shop := approvedSite(t, s, old.ServerID, "shop.test")
	_, err := s.SaveCommands(shop, testSet("one"), 0)
	workerCheck(t, err)
	doubt := func(want bool, when string) {
		t.Helper()
		if got, err := s.MigrationDoubt(shop.ID); err != nil || got != want {
			t.Fatal(when, got, err)
		}
	}
	set, err := s.Commands(shop.ID)
	workerCheck(t, err)
	attempt := func(state string, exit int) string {
		t.Helper()
		v, err := s.NewVersion(shop, "", set, nil)
		workerCheck(t, err)
		runStep(t, s, v, 0, state, exit)
		return v
	}
	doubt(false, "never migrated")
	v := attempt(StepOK, 0)
	doubt(false, "ok")
	runStep(t, s, v, 1, StepFailed, 1)
	doubt(false, "a deploy command is no migration")
	for _, state := range []string{StepFailed, StepTimedOut, StepInterrupted, StepUnknown} {
		attempt(state, -1)
		doubt(true, state)
		attempt(StepMissing, -1)
		doubt(true, "missing after "+state)
		attempt(StepOK, 0)
		doubt(false, "ok after "+state)
	}
	r := rows{t, s}
	job := uuid.NewString()
	r.must("INSERT INTO jobs(id,operation,target,step,finished_at) VALUES(?,'site.migrate',?,'exit-1','t')", job, shop.ID)
	doubt(true, "an older migration")
	r.must("INSERT INTO jobs(id,operation,target,step,finished_at) VALUES(?,'site.migration.review',?,'applied','t')", uuid.NewString(), job)
	doubt(false, "reviewed")
}

func TestRequestVersion(t *testing.T) {
	s, _, old := setupFixture(t, 32)
	shop := approvedSite(t, s, old.ServerID, "shop.test")
	_, err := s.SaveCommands(shop, testSet("one"), 0)
	workerCheck(t, err)
	for state, want := range map[string]string{StepOK: "", StepFailed: "command_failed", StepTimedOut: "command_timeout", StepUnknown: "command_unknown", StepInterrupted: "command_unknown", StepMissing: "program_missing"} {
		request := setupRequest(t, s, "update", shop.ID)
		item, version := deployed(t, s, "shop.test", "a")
		exit := -1
		if state == StepOK {
			exit = 0
		}
		runStep(t, s, version, 0, state, exit)
		// What still belongs to a request that works is left alone.
		workerCheck(t, s.SkipLeft("", request))
		if v, err := s.RequestVersion(request); err != nil || v.Steps[1].State != "planned" {
			t.Fatal(state, v, err)
		}
		if state == StepOK {
			workerCheck(t, s.SkipLeft("", uuid.NewString()))
		} else {
			workerCheck(t, s.SkipRequest(request))
		}
		if code, err := s.CommandOutcome(request); err != nil || code != want {
			t.Error(state, code, err)
		}
		stopped := cmp.Or(want, UpdateNotSwitched)
		if code, err := s.CommandsStopped(request); err != nil || code != stopped {
			t.Error(state, code, err)
		}
		v, err := s.RequestVersion(request)
		if err != nil || v.ID != version || v.Set != 1 || len(v.Steps) != 2 || v.Steps[0].State != state || v.Steps[1].State != StepSkipped {
			t.Error(state, v, err)
		}
		workerCheck(t, s.AdvanceCandidate(&item.Candidate, "removing", "", ""))
		workerCheck(t, s.AdvanceCandidate(&item.Candidate, "discarded", "", ""))
		workerCheck(t, s.FinishRequest("failed", "x"))
	}
	other := setupRequest(t, s, "restart", shop.ID)
	if v, err := s.RequestVersion(other); err != nil || v.ID != "" {
		t.Fatal(v, err)
	}
}

// A program that is not there is found before the first command runs.
func TestMissingStep(t *testing.T) {
	s, _, old := setupFixture(t, 32)
	shop := approvedSite(t, s, old.ServerID, "shop.test")
	_, err := s.SaveCommands(shop, testSet("one", "two", "three"), 0)
	workerCheck(t, err)
	request := setupRequest(t, s, "activate", shop.ID)
	_, version := deployed(t, s, "shop.test", "a", 1)
	if s.MissingStep(version, 1) == nil || s.MissingStep(version, 9) == nil {
		t.Fatal("recorded a command that would not run")
	}
	workerCheck(t, s.MissingStep(version, 2))
	if got := states(t, s, version); got != "skipped skipped program_missing skipped" {
		t.Fatal(got)
	}
	if s.MissingStep(version, 2) == nil {
		t.Fatal("recorded twice")
	}
	if code, err := s.CommandsStopped(request); err != nil || code != StepMissing {
		t.Fatal(code, err)
	}
	if doubt, err := s.MigrationDoubt(shop.ID); err != nil || doubt {
		t.Fatal("nothing ran", doubt, err)
	}
	s.request = ""
	if s.FinishInterrupted(request, "failed", "command_failed") == nil {
		t.Fatal("accepted another result")
	}
	workerCheck(t, s.FinishInterrupted(request, "failed", StepMissing))
}

func TestCISkipsCommands(t *testing.T) {
	s, _, old := setupFixture(t, 32)
	shop := approvedSite(t, s, old.ServerID, "shop.test")
	ci := func(digit string) string {
		t.Helper()
		item := reload(t, s, "shop.test")
		var err error
		item.Candidate, err = s.BeginCI(item, shopImage+digestOf(digit), "robot", "local")
		workerCheck(t, err)
		return switchedTo(t, s, readied(t, s, item)).Active.ID
	}
	skipped := func(id string) bool {
		t.Helper()
		v, err := s.CISkipped(id)
		workerCheck(t, err)
		return v
	}
	before := ci("a")
	_, err := s.SaveCommands(shop, testSet("one"), 0)
	workerCheck(t, err)
	after := ci("b")
	if skipped(before) || !skipped(after) || skipped("") {
		t.Fatal(skipped(before), skipped(after))
	}
	// The same image deployed by hand ran them.
	item, version := deployed(t, s, "shop.test", "b")
	runStep(t, s, version, 0, StepOK, 0)
	runStep(t, s, version, 1, StepOK, 0)
	own := switchedTo(t, s, item).Active.ID
	if skipped(after) || skipped(own) {
		t.Fatal("they ran later")
	}
	// CI brings that image once more. Only the version that ran them did.
	if again := ci("b"); !skipped(again) || skipped(own) {
		t.Fatal("CI deployed an earlier image", skipped(again), skipped(own))
	}
	_, err = s.SaveCommands(shop, site.CommandSet{}, 1)
	workerCheck(t, err)
	if skipped(ci("c")) {
		t.Fatal("nothing to skip")
	}
}

func TestImportCommands(t *testing.T) {
	s, _, old := setupFixture(t, 32)
	key := hostKey(t, s)
	shop, target := approvedSite(t, s, old.ServerID, "shop.test"), approvedSite(t, s, old.ServerID, "new.test")
	set := testSet("one", "two")
	_, err := s.SaveCommands(shop, testSet(), 0)
	workerCheck(t, err)
	_, err = s.SaveCommands(shop, set, 1)
	workerCheck(t, err)
	records, err := s.BackupRecords(t.Context(), shop)
	workerCheck(t, err)
	raw, err := json.Marshal(records)
	workerCheck(t, err)
	workerCheck(t, s.ImportRecords(target, shop, raw, key, key))
	c, err := s.Commands(target.ID)
	if err != nil || c.Number != 1 || c.Approved || !reflect.DeepEqual(c.CommandSet, set) {
		t.Fatal(c, err)
	}
	if _, err = s.NewVersion(target, "", c, nil); err == nil {
		t.Fatal("a restored command ran without the password")
	}
	for name, change := range map[string]func(map[string]any){
		"another site": func(r map[string]any) { r["site_id"] = target.ID },
		"wrong line":   func(r map[string]any) { r["commands"] = `{"commands":[{"text":"'","limit":5}]}` },
		"no JSON":      func(r map[string]any) { r["commands"] = "x" },
	} {
		records, err := s.BackupRecords(t.Context(), shop)
		workerCheck(t, err)
		change(records["command_sets"][1])
		raw, err := json.Marshal(records)
		workerCheck(t, err)
		if s.ImportRecords(target, shop, raw, key, key) == nil {
			t.Error("imported", name)
		}
	}
}
