// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

// CI may run the commands of a staging copy without a backup. That is a decision
// of the owner for copies only.

// newCopyLab is a job lab whose site is a copy. Production has its switch on.
func newCopyLab(t *testing.T) (*jobLab, site.Site) {
	t.Helper()
	h, prod := commandsLabAt(t, 34)
	c := withSSH(t, h.SiteManager, nil)
	h.SiteManager = c.SiteManager
	must(t, h.atOnce(t.Context(), func(db *inventory.Store) error { return db.SetCICommands(prod.ID, true) }))
	prod, st := h.stage(t, prod)
	return &jobLab{h, t, c, st, c.grant(t, st)}, prod
}

func (x *jobLab) sameProduction(prod site.Site) {
	x.t.Helper()
	if now := x.ci.site(x.t, prod.Domain); now.Revision != prod.Revision || now.Active.ID != prod.Active.ID || now.Candidate.ID != prod.Candidate.ID {
		x.t.Helper()
		x.t.Fatal("production changed", now)
	}
}

// noBackupSaid looks for a line about a backup that was not made.
func noBackupSaid(t *testing.T, lines []string) {
	t.Helper()
	for _, l := range lines {
		if l != management.CINoBackup && strings.Contains(l, "ackup") {
			t.Helper()
			t.Fatal(l)
		}
	}
}

// A new copy has its own switch, which is off.
func TestPushToCopySwitchedOff(t *testing.T) {
	x, prod := newCopyLab(t)
	if p := x.ci.page(t, prod); !p.RunCommands || p.NoBackup != "" {
		t.Fatalf("%+v", p)
	}
	if p := x.ci.page(t, x.first); p.RunCommands || p.NoBackup != management.CINoBackup {
		t.Fatalf("%+v", p)
	}
	j, r := x.job(secondDigest)
	if out := x.execute(j, r); out.State != agent.Success {
		t.Fatal(out, sentBy(t, x.SiteManager, j.ID))
	}
	now := x.now()
	if now.Revision != x.first.Revision+1 || now.Mode != x.first.Mode || len(x.docker.deploy.started) != 0 || len(attemptsOf(t, x.SiteManager, j.ID)) != 0 {
		t.Fatal(now, x.docker.deploy.started)
	}
	status, err := x.CIStatus(x.g)
	if err != nil || status.Commands != management.CISkipped {
		t.Fatalf("%+v %v", status, err)
	}
	if p := x.ci.page(t, x.first); p.Last == nil || p.Last.NoBackup != "" {
		t.Fatalf("no command ran: %+v", p.Last)
	}
	x.sameProduction(prod)
}

// The owner turns it on with the password. The commands then run like those of
// production, but nobody makes or claims a backup.
func TestPushToCopyRunsCommands(t *testing.T) {
	x, prod := newCopyLab(t)
	p, _, err := x.ManagementDeployment(t.Context(), x.first.ID, management.CICommandsOn, management.Selection{})
	must(t, err)
	if p.NoBackup != management.CINoBackup || p.Scope != "staging" || !slices.Contains(management.Requires(p), "password") {
		t.Fatalf("%+v", p)
	}
	if p, _, err = x.ManagementDeployment(t.Context(), prod.ID, management.CICommandsOn, management.Selection{}); err != nil || p.NoBackup != "" {
		t.Fatal(p.NoBackup, err)
	}
	applyDeployment(t, x.SiteManager, x.first, management.CICommandsOn, management.Selection{})
	if !x.ci.page(t, x.first).RunCommands {
		t.Fatal("still off")
	}
	j, r := x.job(secondDigest)
	stages := func(state string) string {
		list, _, _, err := x.ManagementUpdate(t.Context(), j.ID, management.Selection{}, state, "")
		must(t, err)
		var out []string
		for _, v := range list {
			out = append(out, v.ID+" "+v.State)
		}
		return strings.Join(out, ", ")
	}
	if got := stages("queued"); got != "download pending, test pending, migrate pending, switch pending" {
		t.Fatal(got)
	}
	if last := x.ci.page(t, x.first).Last; last == nil || last.NoBackup != management.CINoBackup {
		t.Fatalf("%+v", last)
	}
	if out := x.execute(j, r); out.State != agent.Success {
		t.Fatal(out, sentBy(t, x.SiteManager, j.ID))
	}
	if got := strings.Join(x.docker.deploy.started, "|"); got != migrateLine+"|"+clearLine+"|"+syncLine {
		t.Fatal(got)
	}
	if len(attemptsOf(t, x.SiteManager, j.ID)) != 0 {
		t.Fatal("a backup")
	}
	if got := stages(agent.Success); got != "download done, test done, migrate done, switch done" {
		t.Fatal(got)
	}
	view, err := x.ManagementPush(t.Context(), j.ID)
	if err != nil || view.State != "done" || view.NoBackup != management.CINoBackup {
		t.Fatalf("%+v %v", view, err)
	}
	lines := x.pushSteps(t.Context(), j.ID)
	if lines[0] != management.CINoBackup || lines[len(lines)-1] != "The new version is online." || !slices.Contains(lines, "Command 1 of 3 finished.") {
		t.Fatal(lines)
	}
	noBackupSaid(t, lines)
	// The same version again needs a person here too.
	j, r = x.job(secondDigest)
	if out := x.execute(j, r); out.Info != "commands_finished" || len(x.docker.deploy.started) != 3 {
		t.Fatal(out)
	}
	ends(t, x.SiteManager, j, CINeedsOperator, "commands_finished", migrateLine)
	x.sameProduction(prod)
}

// CI hears it before the version starts.
func TestPushToCopySaysNoBackup(t *testing.T) {
	x, _ := newCopyLab(t)
	x.allow(true)
	withAgent(t, &x.SiteManager)
	ctx, lines := heard(t.Context())
	if _, err := x.DeployCI(ctx, x.g, x.first.Repository+"@"+secondDigest, x.first.Revision); err != nil {
		t.Fatal(err)
	}
	if len(*lines) < 3 || (*lines)[0] != management.CINoBackup {
		t.Fatal(*lines)
	}
	noBackupSaid(t, *lines)
}

func TestPushToCopyFails(t *testing.T) {
	x, prod := newCopyLab(t)
	x.allow(true)
	x.docker.deploy.did = fails(migrateLine, ended(1))
	j, r := x.job(secondDigest)
	if out := x.execute(j, r); out.State != agent.Failed || len(x.docker.deploy.started) != 1 {
		t.Fatal(out, x.docker.deploy.started)
	}
	ends(t, x.SiteManager, j, CICommandFailed, "command_failed", migrateLine)
	if now := x.now(); now.Active.ID != x.first.Active.ID || now.Candidate.Open() {
		t.Fatal(now)
	}
	noBackupSaid(t, x.pushSteps(t.Context(), j.ID))
	x.docker.deploy.did = nil
	j, r = x.job(secondDigest)
	if out := x.execute(j, r); out.Info != "migration_doubt" || len(x.docker.deploy.started) != 1 {
		t.Fatal(out)
	}
	x.sameProduction(prod)
}

// The key is asked before each command and before the switch.
func TestPushToCopyStopsWithItsKey(t *testing.T) {
	x, _ := newCopyLab(t)
	x.allow(true)
	x.docker.deploy.did = func(line string) engine.CommandResult {
		if line == migrateLine {
			x.stopKey()
		}
		return ended(0)
	}
	j, r := x.job(secondDigest)
	if out := x.execute(j, r); out.State != agent.Failed || len(x.docker.deploy.started) != 1 {
		t.Fatal(out, x.docker.deploy.started)
	}
	ends(t, x.SiteManager, j, CINotSwitched, "stopped_key", "")
	if now := x.now(); now.Candidate.Open() || now.Revision != x.first.Revision {
		t.Fatal(now)
	}
}

// The server asks what the site is in the write that starts a command. Whatever
// the review saw, a copy that is something else by then runs nothing.
func TestCopyIsAskedAtTheStart(t *testing.T) {
	// Each is what another change leaves in the records while it works.
	states := map[string]string{
		"deleted":              "UPDATE environments SET retired=1 WHERE id='COPY'",
		"being deleted":        "INSERT INTO jobs(id,operation,target,step) VALUES('gone','site.delete','COPY','retiring')",
		"deletion began":       "INSERT INTO request_journal(id,operation,target) VALUES('gone','stage-retire','COPY')",
		"restored":             "INSERT INTO restored_sites VALUES('COPY','a.test','server','backup')",
		"of a restored site":   "INSERT INTO restored_sites VALUES('PROD','a.test','server','backup')",
		"without its baseline": "UPDATE environments SET baseline_id=NULL WHERE id='COPY'",
		"baseline is over":     "UPDATE clone_baselines SET retired=1",
		"promotion began":      "INSERT INTO request_journal(id,operation,target) VALUES('gone','stage-promote','PROD')",
		"promoted by hand":     "INSERT INTO request_journal(id,operation,target) VALUES('gone','promote','PROD')",
		"promotion is open": `INSERT INTO jobs(id,operation,target,step,finished_at) VALUES('gone','site.private','PROD','ready',CURRENT_TIMESTAMP);
 INSERT INTO candidates(job_id,site_id,expected_revision,image,config) SELECT 'gone','PROD',expected_revision,image,config FROM candidates WHERE site_id='PROD' LIMIT 1;
 INSERT INTO promotions SELECT 'gone',baseline_id,id,1,(SELECT job_id FROM candidates WHERE site_id='COPY' LIMIT 1),'backup','confirmation','unchanged' FROM environments WHERE id='COPY'`,
		"database not complete": "UPDATE jobs SET step='provisioning' WHERE id=(SELECT id FROM databases WHERE site_id='COPY')",
		"kind cannot be read":   "PRAGMA foreign_keys=OFF; DELETE FROM environments WHERE id='COPY'",
	}
	for name, text := range states {
		t.Run(name, func(t *testing.T) {
			x, prod := newCopyLab(t)
			x.allow(true)
			text := strings.NewReplacer("COPY", x.first.ID, "PROD", prod.ID).Replace(text)
			x.docker.deploy.at = func(step, line string) {
				if step == "look" && line == syncLine {
					labSQL(t, x.SiteManager, text)
				}
			}
			j, r := x.job(secondDigest)
			out := x.Execute(t.Context(), j, r, func() bool { return true })
			if out.State == agent.Success || len(x.docker.deploy.started) != 0 {
				t.Fatal(out, x.docker.deploy.started)
			}
			if name == "kind cannot be read" {
				return // Nothing can be read about it any more.
			}
			code := string(inventory.CICopyNotReady)
			if name == "being deleted" {
				code = "needs_review" // The deletion has no end yet.
			}
			if v := sentBy(t, x.SiteManager, j.ID); v.Reason != string(CINeedsOperator) || v.Code != code {
				t.Fatalf("%+v %v", v, out)
			}
		})
	}
	// Already so when the job starts: nothing is changed at all.
	for name, text := range states {
		if name != "of a restored site" && name != "promotion is open" && name != "promotion began" {
			continue
		}
		t.Run("before: "+name, func(t *testing.T) {
			x, prod := newCopyLab(t)
			x.allow(true)
			j, r := x.job(secondDigest)
			labSQL(t, x.SiteManager, strings.NewReplacer("COPY", x.first.ID, "PROD", prod.ID).Replace(text))
			out := x.Execute(t.Context(), j, r, func() bool { t.Error("started"); return true })
			if out.State == agent.Success || len(x.docker.deploy.started) != 0 || x.now().Candidate.ID != x.first.Candidate.ID {
				t.Fatal(out)
			}
		})
	}
}

// Production never gets the exception: without the record of its own finished
// backup no command starts, whatever the review said.
func TestProductionNeedsItsBackup(t *testing.T) {
	for name, text := range map[string]string{
		"not finished": "UPDATE planned_stages SET state='started' WHERE stage='backup' AND change_id='JOB'",
		"no such step": "DELETE FROM planned_stages WHERE stage='backup' AND change_id='JOB'",
		"of another":   "UPDATE planned_stages SET state='planned' WHERE change_id='JOB' AND stage='backup'; UPDATE planned_stages SET state='done' WHERE change_id<>'JOB'",
	} {
		t.Run(name, func(t *testing.T) {
			x := newJobLab(t)
			j, r := x.job(secondDigest)
			x.docker.deploy.at = func(step, line string) {
				if step == "look" && line == migrateLine {
					labSQL(t, x.SiteManager, strings.ReplaceAll(text, "JOB", j.ID))
				}
			}
			out := x.Execute(t.Context(), j, r, func() bool { return true })
			if out.State != agent.Failed || len(x.docker.deploy.started) != 0 {
				t.Fatal(out, x.docker.deploy.started)
			}
			ends(t, x.SiteManager, j, CINeedsOperator, string(inventory.CIBackupMissing), "")
			if now := x.now(); now.Candidate.Open() || now.Revision != 1 {
				t.Fatal(now)
			}
		})
	}
}

// Killed at the same places as a push to production.
func TestPushToCopyKilled(t *testing.T) {
	for at, want := range map[string]CIReason{
		"look " + migrateLine: CIInterrupted, "wait " + migrateLine: CICommandFailed,
		"remove " + clearLine: CINotSwitched, "ended " + syncLine: CINotSwitched,
	} {
		t.Run(at, func(t *testing.T) {
			x, prod := newCopyLab(t)
			x.allow(true)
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
			if out := x.Recover(j); out.State != agent.Failed || len(x.docker.deploy.started) != started {
				t.Fatal(out)
			}
			if v := sentBy(t, x.SiteManager, j.ID); v.Reason != string(want) {
				t.Fatalf("%+v", v)
			}
			noBackupSaid(t, x.pushSteps(t.Context(), j.ID))
			if len(attemptsOf(t, x.SiteManager, j.ID)) != 0 {
				t.Fatal("a backup")
			}
			x.sameProduction(prod)
			// What became of its data stops the next push to the copy, and only
			// that. Production has no doubt about its own.
			second := map[CIReason]string{CICommandFailed: "migration_doubt", CINotSwitched: "commands_finished"}[want]
			j, r = x.job(secondDigest)
			if out := x.Execute(t.Context(), j, r, func() bool { return true }); second == "" && out.State != agent.Success || second != "" && out.Info != second {
				t.Fatal("again", out)
			}
			must(t, x.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
				doubt, err := db.MigrationDoubt(prod.ID)
				if doubt {
					t.Error("production is in doubt")
				}
				return err
			}))
			g := x.ci.grant(t, prod)
			j, r = pushedJob(t, x.SiteManager, g, inventory.CIFiles{Expected: prod.Revision, Image: prod.Repository + "@" + secondDigest}, "")
			if out := x.Execute(t.Context(), j, r, func() bool { return true }); out.State != agent.Success || len(attemptsOf(t, x.SiteManager, j.ID)) != 1 {
				t.Fatal("production", out)
			}
		})
	}
}

// A push to a copy never waits for the place of a backup. One to production does.
func TestPushToCopyNeedsNoSlot(t *testing.T) {
	x, prod := newCopyLab(t)
	x.allow(true)
	for id, want := range map[string]bool{x.first.ID: false, prod.ID: true} {
		if p := x.lookPush(t.Context(), agent.CIDeployment{Site: id}); p.slot != want {
			t.Error(id == prod.ID, p.slot)
		}
	}
}

// A job for a copy and another change of the pair never mix, whichever comes
// first. The second one finds that what it was reviewed for is gone.
func TestPushToCopyExcludesThePair(t *testing.T) {
	t.Run("promotion waits", func(t *testing.T) {
		x, prod := newCopyLab(t)
		x.allow(true)
		// The copy has something to promote.
		x.first = x.pushed(updateDigest, secondDigest)
		promotes, promotion := reviewDeployment(t, x.SiteManager, prod, "stage-promote", management.Selection{})
		var tried agent.Result
		x.docker.deploy.at = func(step, line string) {
			if step == "wait" && line == migrateLine {
				x.docker.deploy.at = nil
				ctx, stop := context.WithTimeout(t.Context(), time.Second)
				defer stop()
				tried = x.Execute(ctx, promotes, promotion, func() bool { t.Error("both ran"); return true })
			}
		}
		x.first = x.pushed(thirdDigest)
		if tried.State == agent.Success || tried.State == "" {
			t.Fatal(tried)
		}
		if out := x.Execute(t.Context(), promotes, promotion, func() bool { t.Error("promoted something else"); return true }); out.Info != "stale_plan" {
			t.Fatal(out)
		}
		x.sameProduction(prod)
	})
	t.Run("push waits", func(t *testing.T) {
		x, prod := newCopyLab(t)
		x.allow(true)
		x.first = x.pushed(updateDigest, secondDigest)
		x.docker.deploy.started = nil
		promotes, promotion := reviewDeployment(t, x.SiteManager, prod, "stage-promote", management.Selection{})
		j, r := x.job(thirdDigest)
		var tried agent.Result
		x.pg.dump = func() error { // The safety backup of the promotion.
			x.pg.dump = nil
			ctx, stop := context.WithTimeout(t.Context(), time.Second)
			defer stop()
			tried = x.Execute(ctx, j, r, func() bool { t.Error("both ran"); return true })
			return nil
		}
		if out := x.Execute(t.Context(), promotes, promotion, func() bool { return true }); out.State != agent.Success {
			t.Fatal(out)
		}
		if tried.State == agent.Success || tried.State == "" {
			t.Fatal(tried)
		}
		if now := x.now(); now.Revision != x.first.Revision || now.Candidate.Open() {
			t.Fatal(now)
		}
		if now := x.ci.site(t, prod.Domain); !strings.HasSuffix(now.Active.Image, secondDigest) {
			t.Fatal(now.Active)
		}
	})
	t.Run("deletion after a push", func(t *testing.T) {
		x, prod := newCopyLab(t)
		x.allow(true)
		noTimers(t)
		deletes, deletion := reviewDeployment(t, x.SiteManager, x.first, "stage-retire", management.Selection{})
		x.pushed(secondDigest)
		if out := x.Execute(t.Context(), deletes, deletion, func() bool { t.Error("deleted something else"); return true }); out.Info != "stale_plan" {
			t.Fatal(out)
		}
		x.sameProduction(prod)
	})
	t.Run("push after a deletion", func(t *testing.T) {
		x, prod := newCopyLab(t)
		x.allow(true)
		noTimers(t)
		j, r := x.job(secondDigest)
		deletes, deletion := reviewDeployment(t, x.SiteManager, x.first, "stage-retire", management.Selection{})
		// It ends halfway here, because this lab has no PostgreSQL that could lock
		// the database. The files lab deletes a whole copy.
		if out := x.Execute(t.Context(), deletes, deletion, func() bool { return true }); out.Info != "retirement_pending" {
			t.Fatal(out)
		}
		if out := x.Execute(t.Context(), j, r, func() bool { t.Error("ran in a deleted copy"); return true }); out.State == agent.Success {
			t.Fatal(out)
		}
		if len(x.docker.deploy.started) != 0 {
			t.Fatal(x.docker.deploy.started)
		}
		x.sameProduction(prod)
	})
}

// pushed deploys versions one after the other.
func (x *jobLab) pushed(digests ...string) site.Site {
	x.t.Helper()
	for _, digest := range digests {
		if strings.HasSuffix(x.now().Active.Image, digest) {
			continue
		}
		j, r := x.job(digest)
		if out := x.execute(j, r); out.State != agent.Success {
			x.t.Helper()
			x.t.Fatal(digest, out)
		}
	}
	return x.now()
}

func noTimers(t *testing.T) {
	t.Helper()
	dir, unit := scheduleDir, retirementUnit
	t.Cleanup(func() { scheduleDir, retirementUnit = dir, unit })
	base, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	scheduleDir = filepath.Join(base, "systemd/system")
	must(t, os.MkdirAll(scheduleDir, 0755))
	retirementUnit = func(context.Context, string, bool) error { return nil }
}

// Commands changed the data of the copy, but its version did not. A promotion
// that was reviewed before does not go on as if nothing had happened.
func TestPromotionSeesCommandsOfThePush(t *testing.T) {
	for name, fail := range map[string]func(*jobLab){
		"not switched": func(x *jobLab) {
			x.docker.deploy.did = func(line string) engine.CommandResult {
				if line == syncLine {
					x.stopKey()
				}
				return ended(0)
			}
		},
		"command failed": func(x *jobLab) { x.docker.deploy.did = fails(migrateLine, ended(1)) },
	} {
		t.Run(name, func(t *testing.T) {
			x, prod := newCopyLab(t)
			x.allow(true)
			x.first = x.pushed(secondDigest)
			j, r := reviewDeployment(t, x.SiteManager, prod, "stage-promote", management.Selection{})
			fail(x)
			pushes, push := x.job(thirdDigest)
			if out := x.execute(pushes, push); out.State != agent.Failed {
				t.Fatal(out)
			}
			x.docker.deploy.did = nil
			if now := x.now(); now.Revision != x.first.Revision || now.Candidate.Open() {
				t.Fatal(now)
			}
			if out := x.Execute(t.Context(), j, r, func() bool { t.Error("went on"); return true }); out != (agent.Result{State: agent.Failed, Info: "stale_plan"}) {
				t.Fatal(out)
			}
			x.sameProduction(prod)
			// Whoever reviews it again can promote the version that is online there.
			j, r = reviewDeployment(t, x.SiteManager, prod, "stage-promote", management.Selection{})
			if out := x.Execute(t.Context(), j, r, func() bool { return true }); out.State != agent.Success {
				t.Fatal(out)
			}
		})
	}
}

// A promotion afterwards takes the tested version. Production runs its own
// commands after its own backup, and keeps its own switch.
func TestPromoteAfterPushToCopy(t *testing.T) {
	x, prod := newCopyLab(t)
	must(t, x.atOnce(t.Context(), func(db *inventory.Store) error { return db.SetCICommands(prod.ID, false) }))
	x.allow(true)
	j, r := x.job(secondDigest)
	if out := x.execute(j, r); out.State != agent.Success {
		t.Fatal(out)
	}
	x.docker.deploy.started = nil
	j, r = reviewDeployment(t, x.SiteManager, prod, "stage-promote", management.Selection{})
	if out := x.Execute(t.Context(), j, r, func() bool { return true }); out.State != agent.Success {
		t.Fatal(out)
	}
	now := x.ci.site(t, prod.Domain)
	if now.Revision != prod.Revision+1 || !strings.HasSuffix(now.Active.Image, secondDigest) || now.Database.ID != prod.Database.ID || len(x.docker.deploy.started) != 3 {
		t.Fatal(now.Active, x.docker.deploy.started)
	}
	if x.ci.page(t, prod).RunCommands || !x.ci.page(t, x.first).RunCommands {
		t.Fatal("the switch went with it")
	}
}
