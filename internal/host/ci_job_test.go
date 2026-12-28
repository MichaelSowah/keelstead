// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

// jobLab is a site from images with data, saved commands and a key for CI, which
// may run them.
type jobLab struct {
	*setupHost
	t     *testing.T
	ci    *ciTest
	first site.Site
	g     Grant
}

func newJobLab(t *testing.T) *jobLab {
	t.Helper()
	h, s := commandsLabAt(t, 34)
	c := withSSH(t, h.SiteManager, nil)
	h.SiteManager = c.SiteManager
	x := &jobLab{h, t, c, s, c.grant(t, s)}
	x.allow(true)
	return x
}

func (x *jobLab) allow(on bool) {
	x.t.Helper()
	must(x.t, x.atOnce(x.t.Context(), func(db *inventory.Store) error { return db.SetCICommands(x.first.ID, on) }))
}

func (x *jobLab) now() site.Site {
	x.t.Helper()
	return x.ci.site(x.t, x.first.Domain)
}

// pushedJob records what CI sent and makes the job as the agent does.
func pushedJob(t *testing.T, m SiteManager, g Grant, v inventory.CIFiles, files string) (agent.Job, agent.Request) {
	t.Helper()
	v.ID, v.SiteID, v.Fingerprint = uuid.NewString(), g.SiteID, g.Actor
	must(t, m.atOnce(t.Context(), func(db *inventory.Store) error { return db.BeginCIFiles(v) }))
	r, b, err := m.BindPush(t.Context(), v.ID, agent.CIDeployment{Site: g.SiteID, Key: g.Actor, Files: files, Image: v.Image})
	must(t, err)
	return agent.Job{ID: v.ID, Domain: r.Domain, Binding: b, Operation: r.Operation, ExpectedRevision: r.ExpectedRevision}, r
}

func (x *jobLab) job(digest string) (agent.Job, agent.Request) {
	x.t.Helper()
	s := x.now()
	return pushedJob(x.t, x.SiteManager, x.g, inventory.CIFiles{Expected: s.Revision, Image: s.Repository + "@" + digest}, "")
}

func sentBy(t *testing.T, m SiteManager, id string) (v inventory.CIFiles) {
	t.Helper()
	must(t, m.withInventory(false, func(db *inventory.Store, _ inventory.Server) (err error) { v, err = db.SentByCI(id); return }))
	return v
}

// ends compares what CI and the dashboard hear about a job.
func ends(t *testing.T, m SiteManager, j agent.Job, reason CIReason, code, command string) {
	t.Helper()
	v := sentBy(t, m, j.ID)
	if v.State != inventory.CIFilesFailed || v.Reason != string(reason) || v.Code != code || v.Command != command {
		t.Helper()
		t.Fatalf("%s %q %q %q, want %s %q %q", v.State, v.Reason, v.Code, v.Command, reason, code, command)
	}
	if ciSentences[reason] == "" {
		t.Fatal("no sentence for", reason)
	}
}

func (x *jobLab) execute(j agent.Job, r agent.Request) agent.Result {
	x.t.Helper()
	out := x.Execute(x.t.Context(), j, r, func() bool { return true })
	if back := x.Recover(j); out.State != "waiting" && back != out && back.Info != "refused before changes" {
		x.t.Helper()
		x.t.Fatal("another answer after a restart", out, back)
	}
	return out
}

// A push runs like Deploy update: backup, private check, migration, commands and
// then the switch.
func TestPushRunsCommands(t *testing.T) {
	x := newJobLab(t)
	j, r := x.job(secondDigest)
	x.docker.deploy.did = func(string) engine.CommandResult {
		if list := attemptsOf(t, x.SiteManager, j.ID); len(list) != 1 || list[0].State != "complete" || x.now().Candidate.Step != "ready" {
			t.Fatal("before the backup or the private check", list)
		}
		return ended(0)
	}
	if out := x.execute(j, r); out.State != agent.Success {
		t.Fatal(out)
	}
	if got := strings.Join(x.docker.deploy.started, "|"); got != migrateLine+"|"+clearLine+"|"+syncLine || x.results(t, j.ID) != "0 ok 0, 1 ok 0, 2 ok 0" {
		t.Fatal(got)
	}
	s, v := x.now(), sentBy(t, x.SiteManager, j.ID)
	if s.Revision != 2 || !strings.HasSuffix(s.Active.Image, secondDigest) || v.State != inventory.CIFilesDone || v.Job != s.Active.ID || v.Reason != "" {
		t.Fatalf("%+v %+v", s.Active, v)
	}
	if got := x.page(t, j.ID, agent.Success, ""); got != "backup done, download done, test done, migrate done, switch done > " {
		t.Fatal(got)
	}
	status, err := x.CIStatus(x.g)
	if err != nil || status.Commands != "" || status.Last == nil || status.Last.State != "done" || status.Last.Image != s.Active.Image {
		t.Fatalf("%+v %v", status, err)
	}
	// It is recorded as one of CI.
	history, err := x.CIHistory(s.Domain)
	if err != nil || len(history) != 1 || history[0].Job != s.Active.ID {
		t.Fatal(history, err)
	}
}

// The switch is read when the job starts, not when CI sends.
// Nobody would continue a version that has run no command, or whose key was
// stopped, so it must not keep the next push out.
func TestPushKilledBeforeTheSwitch(t *testing.T) {
	for _, stopped := range []bool{false, true} {
		x := newJobLab(t)
		x.allow(stopped)
		works, commands := x.connect, 0
		if stopped {
			commands = 3
		}
		x.connect = func() (candidateEngine, error) {
			if len(x.docker.deploy.started) == commands && x.now().Candidate.Step == "ready" {
				panic("killed") // The version is about to go online.
			}
			return works()
		}
		j, r := x.job(secondDigest)
		x.killed(t, j, r)
		x.connect = works
		if !x.now().Candidate.Open() {
			t.Fatal("killed too early")
		}
		if stopped {
			x.stopKey()
		}
		if out := x.Recover(j); out.State != agent.Failed || x.now().Candidate.Open() || x.now().Revision != 1 {
			t.Fatal(stopped, out, x.now().Candidate)
		}
		want := CIInterrupted
		if stopped {
			want = CINotSwitched
		}
		if v := sentBy(t, x.SiteManager, j.ID); v.Reason != string(want) {
			t.Fatalf("%+v", v)
		}
	}
}

func TestPushWithoutCommands(t *testing.T) {
	x := newJobLab(t)
	j, r := x.job(secondDigest)
	x.allow(false)
	if out := x.execute(j, r); out.State != agent.Success {
		t.Fatal(out)
	}
	if len(x.docker.deploy.started) != 0 || len(attemptsOf(t, x.SiteManager, j.ID)) != 0 {
		t.Fatal(x.docker.deploy.started)
	}
	if status, err := x.CIStatus(x.g); err != nil || status.Commands != management.CISkipped || status.Revision != 2 {
		t.Fatalf("%+v %v", status, err)
	}
	// It was switched on between the first look and the lock. The job starts
	// again, because it needs the place of a backup.
	x.allow(true)
	j, r = x.job(updateDigest)
	asked := 0
	ctx := agent.WithProgress(t.Context(), func(string) {})
	defer func(was func(context.Context)) { pushLooked = was }(pushLooked)
	x.allow(false)
	pushLooked = func(context.Context) {
		if asked++; asked == 1 {
			x.allow(true)
		}
	}
	if out := x.Execute(ctx, j, r, func() bool { t.Error("started"); return true }); out.State != "waiting" {
		t.Fatal(out)
	}
	if v := sentBy(t, x.SiteManager, j.ID); v.State != inventory.CIFilesRunning {
		t.Fatal(v)
	}
	if out := x.execute(j, r); out.State != agent.Success || len(x.docker.deploy.started) != 3 || len(attemptsOf(t, x.SiteManager, j.ID)) != 1 {
		t.Fatal(out)
	}
}

// Whatever needs a person refuses before the job begins, so nothing has changed.
func TestPushRefusedFirst(t *testing.T) {
	x := newJobLab(t)
	s := x.first
	sql := func(text string) func() { return func() { labSQL(t, x.SiteManager, text) } }
	refused := func(name string, before, after func(), reason CIReason, code, command string) {
		t.Helper()
		j, r := x.job(secondDigest)
		before()
		out := x.Execute(t.Context(), j, r, func() bool { t.Error(name, "started"); return true })
		if out != (agent.Result{State: agent.Failed, Info: code}) {
			t.Fatal(name, out)
		}
		ends(t, x.SiteManager, j, reason, code, command)
		if now := x.now(); now.Revision != s.Revision || now.Active.ID != s.Active.ID || len(x.docker.deploy.started) != 0 || len(attemptsOf(t, x.SiteManager, j.ID)) != 0 {
			t.Fatal(name, "changed something", now)
		}
		after()
	}
	refused("not approved", sql("UPDATE command_sets SET approved=0"), sql("UPDATE command_sets SET approved=1"), CINeedsOperator, "commands_unapproved", "")
	refused("stopped site", sql("UPDATE site_policies SET stopped=1"), sql("UPDATE site_policies SET stopped=0"), CINeedsOperator, "site_stopped", "")
	refused("stopped key", func() { x.stopKey() }, func() { x.allowKey() }, CIStopped, "stopped_key", "")
	refused("open version", func() {
		_, err := x.Launch(t.Context(), s.Domain, s.Repository+"@"+updateDigest, s.Revision)
		must(t, err)
	}, func() { must(t, x.Discard(s.Domain, x.now().Candidate.ID)) }, CINeedsOperator, "candidate_pending", "")
	refused("another connection", func() {
		_, err := x.ChangeSettings(s.Domain, map[string]site.Setting{"DB_HOST": {Value: "db.other.example"}})
		must(t, err)
	}, func() {
		_, err := x.ChangeSettings(s.Domain, map[string]site.Setting{"DB_HOST": {Unset: true}})
		must(t, err)
	}, CIOldRevision, "stale_plan", "")
	// Somebody gave it up meanwhile.
	refused("given up", func() {
		must(t, x.atOnce(t.Context(), func(db *inventory.Store) error {
			_, err := db.DropCIFiles(x.newest(), inventory.CIEnd{Reason: "needs_operator", Code: "not_found"})
			return err
		}))
	}, func() {}, CINeedsOperator, "not_found", "")
	// Somebody deployed meanwhile.
	j, r := x.job(secondDigest)
	c, err := x.Launch(t.Context(), s.Domain, s.Repository+"@"+updateDigest, s.Revision)
	must(t, err)
	must(t, x.Activate(t.Context(), s.Domain, c.ID, s.Mode, s.Revision))
	if out := x.Execute(t.Context(), j, r, func() bool { t.Error("started"); return true }); out != (agent.Result{State: agent.Failed, Info: "stale_plan"}) {
		t.Fatal(out)
	}
	ends(t, x.SiteManager, j, CIOldRevision, "stale_plan", "")
}

func (x *jobLab) newest() (id string) {
	x.t.Helper()
	must(x.t, x.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
		v, err := db.NewestCIFiles(x.first.ID)
		id = v.ID
		return err
	}))
	return id
}

func (x *jobLab) stopKey() {
	x.t.Helper()
	x.ci.change(x.t, x.first, management.CIStopKey, management.CIInput{ID: x.g.Actor})
}

func (x *jobLab) allowKey() {
	x.t.Helper()
	must(x.t, x.atOnce(x.t.Context(), func(db *inventory.Store) error { return db.AllowCIKey(x.first.ID, x.g.Actor) }))
}

// A command that finished with this code is never repeated without its owner:
// the switch is no second press. That comes before the backup.
func TestPushNeverRepeats(t *testing.T) {
	x := newJobLab(t)
	x.docker.deploy.did = fails(syncLine, ended(1))
	j, r := x.job(secondDigest)
	if out := x.execute(j, r); out != (agent.Result{State: agent.Failed, Info: "command_failed"}) {
		t.Fatal(out)
	}
	ends(t, x.SiteManager, j, CICommandFailed, "command_failed", syncLine)
	x.docker.deploy.did = nil
	x.docker.deploy.started = nil
	j, r = x.job(secondDigest)
	if out := x.Execute(t.Context(), j, r, func() bool { t.Error("started"); return true }); out != (agent.Result{State: agent.Failed, Info: "commands_finished"}) {
		t.Fatal(out)
	}
	ends(t, x.SiteManager, j, CINeedsOperator, "commands_finished", migrateLine)
	if x.docker.deploy.started != nil || len(attemptsOf(t, x.SiteManager, j.ID)) != 0 {
		t.Fatal("ran something")
	}
	// Other code is another version.
	j, r = x.job(updateDigest)
	if out := x.execute(j, r); out.State != agent.Failed && out.State != agent.Success {
		t.Fatal(out)
	}
}

// The reason must be true about the data: backup_failed and start_failed only
// while no command that can change data has begun.
func TestPushReasons(t *testing.T) {
	slow := ended(143)
	slow.TimedOut = true
	ends := func(line string, r engine.CommandResult) func(*jobLab) {
		return func(x *jobLab) { x.docker.deploy.did = fails(line, r) }
	}
	silent := func(x *jobLab) { x.docker.port = 1 }
	for name, tc := range map[string]struct {
		breaks        func(*jobLab)
		reason        CIReason
		code, command string
		second        string // What a second run hears.
	}{
		"migration":       {ends(migrateLine, ended(1)), CICommandFailed, "command_failed", migrateLine, "migration_doubt"},
		"limit":           {ends(clearLine, slow), CICommandFailed, "command_timeout", clearLine, "commands_finished"},
		"missing program": {func(x *jobLab) { x.docker.deploy.missing = "php" }, CIStartFailed, "program_missing", migrateLine, ""},
		"start":           {silent, CIStartFailed, "readiness_failed", "", ""},
		"health after the commands": {func(x *jobLab) {
			x.docker.deploy.did = func(string) engine.CommandResult { silent(x); return ended(0) }
		}, CINotSwitched, "readiness_failed", "", "commands_finished"},
		"the switch": {func(x *jobLab) { x.router = broken(x.router) }, CINotSwitched, inventory.UpdateReady, "", "candidate_pending"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			x := newJobLab(t)
			works, port := x.router, x.docker.port
			tc.breaks(x)
			j, r := x.job(secondDigest)
			out := x.Execute(t.Context(), j, r, func() bool { return true })
			v := sentBy(t, x.SiteManager, j.ID)
			if out.State != agent.Failed || v.Reason != string(tc.reason) || v.Code != tc.code || v.Command != tc.command {
				t.Fatalf("%v %q %q %q", out, v.Reason, v.Code, v.Command)
			}
			// Only a version whose commands all finished waits for its owner.
			if s := x.now(); s.Revision != 1 || s.Active.ID != x.first.Active.ID || s.Candidate.Open() != (tc.second == "candidate_pending") {
				t.Fatal(s.Candidate)
			}
			x.router, x.docker.port, x.docker.deploy.did, x.docker.deploy.missing = works, port, nil, ""
			j, r = x.job(secondDigest)
			out = x.Execute(t.Context(), j, r, func() bool { return true })
			if tc.second == "" && out.State != agent.Success || tc.second != "" && out.Info != tc.second {
				t.Fatal("again", out)
			}
		})
	}
}

// The record of a command can lack its end. The data may be changed then.
func TestPushEndUnknown(t *testing.T) {
	x := newJobLab(t)
	x.docker.deploy.did = fails(migrateLine, ended(1))
	j, r := x.job(secondDigest)
	x.Execute(t.Context(), j, r, func() bool { return true })
	labSQL(t, x.SiteManager, "UPDATE command_steps SET state='started',exit_code=NULL,finished_at=NULL WHERE state='failed'")
	must(t, x.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
		end, err := pushEnd(db, j.ID, agent.Result{State: agent.Failed, Info: "interrupted"}, "", true)
		if end != (inventory.CIEnd{Reason: string(CICommandFailed), Code: "command_unknown", Command: migrateLine}) {
			t.Fatalf("%+v", end)
		}
		return err
	}))
}

// The agent gets a job only for exactly what CI sent.
func TestPushOfAnother(t *testing.T) {
	x := newJobLab(t)
	j, _ := x.job(secondDigest)
	right := agent.CIDeployment{Site: x.g.SiteID, Key: x.g.Actor, Image: sentBy(t, x.SiteManager, j.ID).Image}
	for name, wrong := range map[string]func(*agent.CIDeployment){
		"":      func(*agent.CIDeployment) {},
		"key":   func(in *agent.CIDeployment) { in.Key = strings.Repeat("d", 64) },
		"site":  func(in *agent.CIDeployment) { in.Site = uuid.NewString() },
		"image": func(in *agent.CIDeployment) { in.Image = strings.Replace(in.Image, secondDigest, updateDigest, 1) },
	} {
		in := right
		wrong(&in)
		if _, _, err := x.BindPush(t.Context(), j.ID, in); (err == nil) != (name == "") || err != nil && err != agent.Refusal("not_found") {
			t.Error(name, err)
		}
	}
}

// A row that names an image of somebody else starts nothing. SSH never writes one.
func TestPushOfAnotherImage(t *testing.T) {
	x := newJobLab(t)
	j, r := pushedJob(t, x.SiteManager, x.g, inventory.CIFiles{Expected: 1, Image: "ghcr.io/another/shop@" + secondDigest}, "")
	if out := x.Execute(t.Context(), j, r, func() bool { t.Error("started"); return true }); out != (agent.Result{State: agent.Failed, Info: "invalid"}) {
		t.Fatal(out)
	}
	ends(t, x.SiteManager, j, CINeedsOperator, "invalid", "")
	if len(attemptsOf(t, x.SiteManager, j.ID)) != 0 || len(x.docker.deploy.started) != 0 || x.now().Candidate.ID != x.first.Candidate.ID {
		t.Fatal("something started")
	}
}

// The plan refuses commands that can change data without a backup itself, for
// every command and whatever the switch says. Only a copy may have them.
func TestPushPlanNeedsABackup(t *testing.T) {
	plan := func(x *jobLab, in management.Selection) error {
		in.Digest, in.Pushed = secondDigest, true
		return x.withInventory(false, func(db *inventory.Store, h inventory.Server) error {
			s, err := db.Site(x.first.Domain)
			if err == nil {
				_, err = x.deploymentPlan(t.Context(), db, s, agent.Binding{Server: h.ID, Environment: s.ID, Config: s.Config}, "update", in)
			}
			return err
		})
	}
	x := newJobLab(t)
	for _, omit := range [][]int{nil, {0}, {1}, {0, 1}, {0, 2}} {
		if err := plan(x, management.Selection{Omit: omit}); err != agent.Refusal("invalid") {
			t.Error(omit, err)
		}
		must(t, plan(x, management.Selection{Omit: omit, Backup: true}))
	}
	must(t, plan(x, management.Selection{Omit: []int{0, 1, 2}}))
	x, _ = newCopyLab(t)
	must(t, plan(x, management.Selection{}))
}

func broken(r router) router { return &brokenRoutes{testRoutes: r.(*testRoutes), broken: true} }

func TestPushBackupFails(t *testing.T) {
	x := newJobLab(t)
	x.pg.dump = func() error { return errors.New("no dump") }
	j, r := x.job(secondDigest)
	out := x.Execute(t.Context(), j, r, func() bool { return true })
	if out != (agent.Result{State: agent.Failed, Info: "backup_failed"}) {
		t.Fatal(out)
	}
	ends(t, x.SiteManager, j, CIBackupFailed, "backup_failed", "")
	if len(x.docker.deploy.started) != 0 || x.now().Revision != 1 {
		t.Fatal("went on")
	}
}

// The key is asked again right before every command that can change data, and
// before the switch. What began ends normally, and nothing else begins.
func TestPushStopsWithItsKey(t *testing.T) {
	for at, want := range map[string]struct {
		reason  CIReason
		results string
	}{
		"backup":              {CIStopped, ""},
		"look " + migrateLine: {CIStopped, "0 skipped, 1 skipped, 2 skipped"},
		"wait " + migrateLine: {CINotSwitched, "0 ok 0, 1 skipped, 2 skipped"},
		"wait " + clearLine:   {CINotSwitched, "0 ok 0, 1 ok 0, 2 skipped"},
		"wait " + syncLine:    {CINotSwitched, "0 ok 0, 1 ok 0, 2 ok 0"},
	} {
		x := newJobLab(t)
		stops := func(point string) {
			if point == at {
				x.stopKey()
			}
		}
		x.pg.dump = func() error { stops("backup"); return nil }
		x.docker.deploy.at = func(step, line string) { stops(step + " " + line) }
		j, r := x.job(secondDigest)
		if out := x.execute(j, r); out != (agent.Result{State: agent.Failed, Info: "stopped_key"}) {
			t.Fatal(at, out)
		}
		ends(t, x.SiteManager, j, want.reason, "stopped_key", "")
		if got := x.results(t, j.ID); got != want.results {
			t.Fatal(at, got)
		}
		if s := x.now(); s.Revision != 1 || s.Candidate.Open() {
			t.Fatal(at, "left a version", s.Candidate)
		}
		if _, err := x.CIStatus(x.g); !errors.Is(err, inventory.CIStoppedKey) {
			t.Fatal(err)
		}
	}
}

// Stopped between the review and the backup, or during it: what comes next never
// begins.
func TestPushStopsBeforeAStage(t *testing.T) {
	for at, want := range map[string]string{"before": "backup planned, check planned", "during": "backup done, check planned"} {
		x := newJobLab(t)
		x.pg.dump = func() error {
			if at == "during" {
				x.stopKey()
			}
			return nil
		}
		j, r := x.job(secondDigest)
		out := x.Execute(t.Context(), j, r, func() bool {
			if at == "before" {
				x.stopKey()
			}
			return true
		})
		if out != (agent.Result{State: agent.Failed, Info: "stopped_key"}) {
			t.Fatal(at, out)
		}
		ends(t, x.SiteManager, j, CIStopped, "stopped_key", "")
		if n := len(attemptsOf(t, x.SiteManager, j.ID)); n != 0 && at == "before" {
			t.Fatal("a backup began", n)
		}
		if got := x.planned(j.ID); got != want {
			t.Fatal(at, got)
		}
		if len(x.docker.deploy.started) != 0 || x.now().Candidate.ID != x.first.Candidate.ID {
			t.Fatal(at, "a version began")
		}
	}
}

// planned lists the first two stages of a job.
func (x *jobLab) planned(id string) string {
	x.t.Helper()
	var c inventory.PlannedChange
	must(x.t, x.withInventory(false, func(db *inventory.Store, _ inventory.Server) (err error) { c, err = db.RequestChange(id); return }))
	if len(c.Stages) < 2 {
		return ""
	}
	return c.Stages[0].Name + " " + c.Stages[0].State + ", " + c.Stages[1].Name + " " + c.Stages[1].State
}

// The owner turns the switch off while a push runs. No further command begins,
// and the reason says what is true about the data.
func TestPushStopsWithItsSwitch(t *testing.T) {
	for at, want := range map[string]struct {
		reason  CIReason
		code    string
		results string
	}{
		"backup":              {CIOldRevision, "commands_off", "0 skipped, 1 skipped, 2 skipped"},
		"look " + migrateLine: {CIOldRevision, "commands_off", "0 skipped, 1 skipped, 2 skipped"},
		"wait " + migrateLine: {CINotSwitched, "commands_off", "0 ok 0, 1 skipped, 2 skipped"},
		"wait " + clearLine:   {CINotSwitched, "commands_off", "0 ok 0, 1 ok 0, 2 skipped"},
		"wait " + syncLine:    {"", "", "0 ok 0, 1 ok 0, 2 ok 0"}, // Nothing is left to stop.
	} {
		for _, copied := range []bool{false, true} {
			if copied && at == "backup" {
				continue
			}
			x := newJobLab(t)
			if copied {
				x, _ = newCopyLab(t)
				x.allow(true)
			}
			stops := func(point string) {
				if point == at {
					x.ci.change(t, x.first, management.CICommandsOff, management.CIInput{})
				}
			}
			x.pg.dump = func() error { stops("backup"); return nil }
			x.docker.deploy.at = func(step, line string) { stops(step + " " + line) }
			j, r := x.job(secondDigest)
			out := x.execute(j, r)
			if got := x.results(t, j.ID); got != want.results {
				t.Fatal(at, copied, got, out)
			}
			if want.reason == "" {
				if out.State != agent.Success {
					t.Fatal(at, copied, out)
				}
				continue
			}
			if out != (agent.Result{State: agent.Failed, Info: "commands_off"}) {
				t.Fatal(at, copied, out)
			}
			ends(t, x.SiteManager, j, want.reason, want.code, "")
			// The last line of CI and what status says later. Another run would put the
			// code online without its commands.
			_, err := x.pushResult(x.g, sentBy(t, x.SiteManager, j.ID))
			status, bad := x.CIStatus(x.g)
			must(t, bad)
			if line := CILine(err); line != string(want.reason)+": "+status.Last.Message || (want.reason == CIOldRevision) != strings.Contains(line, "commands_off. ") {
				t.Fatal(at, copied, line, status.Last)
			}
			// The dashboard says the same.
			view, err := x.ManagementPush(t.Context(), j.ID)
			must(t, err)
			if view.Message != status.Last.Message {
				t.Fatal(at, copied, view.Message)
			}
			if s := x.now(); s.Revision != x.first.Revision || s.Candidate.Open() {
				t.Fatal(at, copied, "left a version", s.Candidate)
			}
		}
	}
}

// Every refusal right before a command has a code, so that the job names it.
func TestRefusalsHaveACode(t *testing.T) {
	for _, r := range []inventory.CIRefusal{inventory.CIStoppedKey, inventory.CISwitchedOff, inventory.CIBackupMissing, inventory.CICopyNotReady, inventory.CINoRecord} {
		if err := keyError(fmt.Errorf("before a command: %w", r)); !errors.Is(err, agent.Refusal(r)) || !errors.Is(err, r) {
			t.Fatal(r, err)
		}
	}
}

// The dashboard names the key that deployed. That name is only a word on a page:
// without one, or without the key, everything else stays the same.
func TestPushNamesItsKey(t *testing.T) {
	x := newJobLab(t)
	j, r := x.job(secondDigest)
	if out := x.execute(j, r); out.State != agent.Success {
		t.Fatal(out)
	}
	named := func(want string) {
		t.Helper()
		view, err := x.ManagementPush(t.Context(), j.ID)
		must(t, err)
		if last := x.ci.page(t, x.first).Last; last.KeyName != want || view.KeyName != want || view.State != "done" {
			t.Helper()
			t.Fatalf("%+v %+v", last, view)
		}
	}
	named("github")
	// A key that was removed for good stays in the list of the server.
	must(t, x.atOnce(t.Context(), func(db *inventory.Store) error { return db.RemoveCIKey(x.first.ID, x.g.Actor, false) }))
	named("github")
	sent := sentBy(t, x.SiteManager, j.ID)
	sent.Fingerprint = strings.Repeat("b", 64)
	must(t, x.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
		view, err := pushView(t.Context(), db, x.now(), sent)
		if err != nil || view.KeyName != "" || view.State != "done" {
			t.Fatalf("%+v %v", view, err)
		}
		return nil
	}))
}

// The agent is killed at every step. Nothing starts twice, and both status and
// a second run say the truth.
func TestPushKilled(t *testing.T) {
	type want struct {
		reason        CIReason
		code, command string
		second        string
	}
	points := map[string]want{
		"look " + migrateLine: {CIInterrupted, "", "", ""},
		"wait " + migrateLine: {CICommandFailed, "command_unknown", migrateLine, "migration_doubt"},
		"ended " + syncLine:   {CINotSwitched, "", "", "commands_finished"},
		"remove " + syncLine:  {CINotSwitched, "", "", "commands_finished"},
	}
	for i, line := range []string{migrateLine, clearLine} {
		next := []string{clearLine, syncLine}[i]
		points["remove "+line] = want{CINotSwitched, "", "", "commands_finished"}
		points["create "+next] = want{CICommandFailed, "command_unknown", next, "commands_finished"}
		points["start "+next] = want{CICommandFailed, "command_unknown", next, "commands_finished"}
	}
	for at, want := range points {
		t.Run(at, func(t *testing.T) {
			x := newJobLab(t)
			x.docker.deploy.at = func(step, line string) {
				if step+" "+line == at {
					panic("killed")
				}
			}
			j, r := x.job(secondDigest)
			x.killed(t, j, r)
			x.docker.deploy.at = nil
			started := len(x.docker.deploy.started)
			for _, run := range x.docker.deploy.runs {
				if run.result.State == engine.CommandRunning {
					run.result = ended(143) // The server restarted.
				}
			}
			out := x.Recover(j)
			if out.State != agent.Failed || len(x.docker.deploy.started) != started {
				t.Fatal(out)
			}
			ends(t, x.SiteManager, j, want.reason, want.code, want.command)
			status, err := x.CIStatus(x.g)
			if err != nil || status.Revision != 1 || status.Last.State != "failed" || status.Last.Reason != want.reason || status.Last.Message != ciSentences[want.reason] {
				t.Fatalf("%+v %v", status.Last, err)
			}
			j, r = x.job(secondDigest)
			out = x.Execute(t.Context(), j, r, func() bool { return true })
			if want.second == "" && out.State != agent.Success || want.second != "" && out.Info != want.second {
				t.Fatal("again", out)
			}
		})
	}
}

// An owner can put a version online that CI left behind, whatever became of the
// key.
func TestOwnerContinuesAPush(t *testing.T) {
	x := newJobLab(t)
	works := x.router
	x.router = broken(works)
	j, r := x.job(secondDigest)
	if out := x.execute(j, r); out.Info != inventory.UpdateReady {
		t.Fatal(out)
	}
	x.router = works
	x.stopKey()
	s := x.now()
	after := applyDeployment(t, x.SiteManager, s, "activate", management.Selection{Candidate: s.Candidate.ID, Visibility: s.Mode})
	if after.Revision != 2 || len(x.docker.deploy.started) != 3 {
		t.Fatal(after, x.docker.deploy.started)
	}
}

// ownImages puts the PHP images where the site may take its versions from.
func (x *pushLab) ownImages() { x.tools.images = approvedImages }

func approvedImages() (list []engine.PHPImage) {
	for _, p := range labImages() {
		_, digest, _ := strings.Cut(p.Image, "@")
		list = append(list, engine.PHPImage{PHP: p.PHP, Image: stageRepo + "@" + digest})
	}
	return list
}

// filesJob sends files that passed their check to the agent.
func (x *pushLab) filesJob(t *testing.T, g Grant, text string) (agent.Job, agent.Request) {
	t.Helper()
	data := x.zip(t, text)
	ready, err := x.PrepareFiles(t.Context(), g.Domain, FileSource{Origin: "ci", Revision: strings.Repeat("c", 40), Size: int64(len(data)), SHA256: sumOf(data)}, strings.NewReader(string(data)))
	must(t, err)
	s := x.ci.site(t, g.Domain)
	return pushedJob(t, x.SiteManager, g, inventory.CIFiles{Expected: s.Revision, Revision: strings.Repeat("c", 40), SHA256: sumOf(data)}, ready.ID)
}

// Commands that create files always run. The others wait for the switch.
func TestPushFiles(t *testing.T) {
	x := newPushLab(t)
	s := x.now()
	set := site.CommandSet{Files: []site.Command{{Text: "php cache.php", Limit: 1}}, Commands: []site.Command{{Text: clearLine, Limit: 5}}}
	x.save(t, x.domain, set)
	j, r := x.filesJob(t, x.g, "two")
	if out := x.Execute(t.Context(), j, r, func() bool { return true }); out.State != agent.Success || x.Recover(j) != out {
		t.Fatal(out, sentBy(t, x.SiteManager, j.ID))
	}
	now, v := x.now(), sentBy(t, x.SiteManager, j.ID)
	if now.Revision != s.Revision+1 || now.Active.Tree.Origin != "ci" || now.Active.Tree.Revision != v.Revision || v.Job != now.Active.ID || v.State != inventory.CIFilesDone {
		t.Fatalf("%+v %+v", now.Active, v)
	}
	if got := strings.Join(x.docker.deploy.started, "|"); got != "php cache.php" || len(attemptsOf(t, x.SiteManager, j.ID)) != 0 {
		t.Fatal(got)
	}
	status, err := x.CIStatus(x.g)
	if err != nil || status.Commands != management.CISkipped || status.SHA256 != v.SHA256 || status.Commit != v.Revision {
		t.Fatalf("%+v %v", status, err)
	}
	must(t, x.atOnce(t.Context(), func(db *inventory.Store) error { return db.SetCICommands(s.ID, true) }))
	x.docker.deploy.started = nil
	j, r = x.filesJob(t, x.g, "three")
	if out := x.Execute(t.Context(), j, r, func() bool { return true }); out.State != agent.Success {
		t.Fatal(out, sentBy(t, x.SiteManager, j.ID))
	}
	if got := strings.Join(x.docker.deploy.started, "|"); got != "php cache.php|"+clearLine || len(attemptsOf(t, x.SiteManager, j.ID)) != 1 {
		t.Fatal(got)
	}
	// A command that creates files has changed no data, also with the switch on.
	x.docker.deploy.did = fails("php cache.php", ended(3))
	j, r = x.filesJob(t, x.g, "four")
	if out := x.Execute(t.Context(), j, r, func() bool { return true }); out.State != agent.Failed {
		t.Fatal(out)
	}
	if v = sentBy(t, x.SiteManager, j.ID); v.Reason != string(CIStartFailed) || v.Command != "php cache.php" {
		t.Fatalf("%+v", v)
	}
	// Restored commands wait for the password, also those that create files.
	x.docker.deploy.did = nil
	set.Commands = nil
	x.save(t, x.domain, set)
	labSQL(t, x.SiteManager, "UPDATE command_sets SET approved=0")
	j, r = x.filesJob(t, x.g, "five")
	if out := x.Execute(t.Context(), j, r, func() bool { t.Error("started"); return true }); out.Info != "commands_unapproved" {
		t.Fatal(out)
	}
	ends(t, x.SiteManager, j, CINeedsOperator, "commands_unapproved", "")
}

// The commands and folders of the job are the saved ones, as with Deploy update.
func TestPushTakesSavedCommands(t *testing.T) {
	x := newPushLab(t)
	j, r := x.filesJob(t, x.g, "two")
	x.save(t, x.domain, site.CommandSet{Files: []site.Command{{Text: "php new.php", Limit: 1}}})
	if out := x.Execute(t.Context(), j, r, func() bool { return true }); out.State != agent.Success {
		t.Fatal(out, sentBy(t, x.SiteManager, j.ID))
	}
	if got := fmt.Sprint(x.docker.deploy.started); got != "[php new.php]" {
		t.Fatal(got)
	}
}

// The owner decided that nobody makes a backup of a copy. In the dashboard its
// commands run at Activate, for CI in TestPushToCopyRunsCommands. Both leave the
// copy's database as a failed migration left it, and production untouched.
func TestDashboardCopyHasNoBackup(t *testing.T) {
	h, prod, st := stagedLabAt(t, 34)
	st = h.stageLaunch(t, st, secondDigest)
	if len(h.docker.deploy.started) != 0 {
		t.Fatal("ran before Activate")
	}
	h.docker.deploy.did = fails(migrateLine, ended(1))
	p, _, err := h.ManagementDeployment(t.Context(), st.ID, "stage-activate", onStage(st))
	must(t, err)
	if p.BackupRequired || p.Migrate {
		t.Fatalf("%+v", p)
	}
	j, r := reviewDeployment(t, h.SiteManager, st, "stage-activate", onStage(st))
	if out := h.Execute(t.Context(), j, r, func() bool { return true }); out != (agent.Result{State: agent.Failed, Info: "command_failed"}) {
		t.Fatal(out)
	}
	now, err := h.recorded(st.Domain)
	if err != nil || now.Active.ID != st.Active.ID || now.Candidate.Open() || len(attemptsOf(t, h.SiteManager, j.ID)) != 0 {
		t.Fatal(now, err)
	}
	if after, err := h.recorded(prod.Domain); err != nil || after.Revision != prod.Revision {
		t.Fatal(after, err)
	}
	// Whoever wants one can take it by hand.
	receipt, err := h.Backup(t.Context(), st.Domain, agent.Version)
	if err != nil || receipt.Scope != st.ID {
		t.Fatal(receipt, err)
	}
}
