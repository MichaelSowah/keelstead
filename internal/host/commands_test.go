// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/activity"
	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

// commandLab is a container engine that runs commands. Its containers stay
// when the agent is killed.
type commandLab struct {
	runs    map[string]*labRun
	started []string // The lines that really started, in order.
	// The version of each command that started, in the same order.
	versions []site.Candidate
	missing  string // A program that the image does not have.
	lost     error  // Docker does not answer.
	refused  error  // Docker makes the container, but does not start it.
	// did decides how a command ends. at is called before each step of the
	// engine, so a test can stop the agent between any two records.
	did func(line string) engine.CommandResult
	at  func(step, line string)
	// inside does what the program of a command would do in its container.
	inside func(r *labRun) engine.CommandResult
}
type labRun struct {
	engine.CommandRun
	site   site.Site
	env    site.Environment
	image  string
	until  time.Time // When its context ends.
	result engine.CommandResult
}

func (r *labRun) line() string { return strings.Join(r.Args, " ") }

func (d *commandLab) step(step, line string) {
	if d.at != nil {
		d.at(step, line)
	}
}

// run is the container of a command, if there is one. A scheduled job that starts
// looks for left containers while a deployment makes and removes them.
func (d *setupDocker) run(id string) *labRun {
	d.lock.Lock()
	defer d.lock.Unlock()
	return d.deploy.runs[id]
}

// keep adds the container of a command, or removes it.
func (d *setupDocker) keep(id string, r *labRun) {
	d.lock.Lock()
	defer d.lock.Unlock()
	delete(d.deploy.runs, id)
	if r == nil {
		return
	}
	if d.deploy.runs == nil {
		d.deploy.runs = map[string]*labRun{}
	}
	d.deploy.runs[id] = r
}

func (d *setupDocker) CheckProgram(_ context.Context, s site.Site, args []string) string {
	d.deploy.step("look", strings.Join(args, " "))
	if s.Candidate.ID == "" || s.Active.ID != s.Candidate.ID {
		return "image_unverified"
	}
	if args[0] == d.deploy.missing {
		return "program_missing"
	}
	return ""
}

func (d *setupDocker) StartCommand(ctx context.Context, s site.Site, env site.Environment, run engine.CommandRun) error {
	l := &d.deploy
	r := &labRun{CommandRun: run, site: s, env: env, image: s.Candidate.Image, result: engine.CommandResult{State: engine.CommandCreated, Code: -1}}
	r.until, _ = ctx.Deadline()
	l.step("create", r.line())
	if run.Args[0] == l.missing {
		return engine.ErrProgramMissing
	}
	if d.run(run.ID) != nil {
		return errors.New("container exists")
	}
	d.keep(run.ID, r)
	l.step("start", r.line())
	if l.refused != nil {
		return l.refused
	}
	r.result.State, r.result.Started = engine.CommandRunning, time.Now()
	l.started = append(l.started, r.line())
	l.versions = append(l.versions, s.Candidate)
	return nil
}

func (d *setupDocker) InspectCommand(_ context.Context, _ site.Site, run engine.CommandRun) (engine.CommandResult, error) {
	r := d.run(run.ID)
	if r == nil {
		return engine.CommandResult{State: engine.CommandMissing, Code: -1}, d.deploy.lost
	}
	return r.result, d.deploy.lost
}

func (d *setupDocker) WaitCommand(ctx context.Context, s site.Site, run engine.CommandRun) (engine.CommandResult, error) {
	l := &d.deploy
	r := d.run(run.ID)
	if r == nil || l.lost != nil {
		return d.InspectCommand(ctx, s, run)
	}
	l.step("wait", r.line())
	if ctx.Err() != nil {
		return r.result, ctx.Err()
	}
	if r.result.State == engine.CommandRunning {
		end := ended(0)
		if l.did != nil {
			end = l.did(r.line())
		}
		if l.inside != nil {
			end = l.inside(r)
		}
		r.result = end
	}
	if r.result.Code == 0 && strings.Contains(r.line(), "migrate") {
		d.pg.tables = d.pg.tables || !d.elsewhere
	}
	l.step("ended", r.line())
	return r.result, nil
}

func (d *setupDocker) StopCommand(ctx context.Context, s site.Site, run engine.CommandRun) (engine.CommandResult, error) {
	if r := d.run(run.ID); r != nil && r.result.State == engine.CommandRunning {
		d.deploy.step("stop", r.line())
		r.result = ended(143)
	}
	return d.InspectCommand(ctx, s, run)
}

// The engine masks. The lab shows what it was asked to hide, line by line.
func (d *setupDocker) CommandOutput(_ context.Context, _ site.Site, run engine.CommandRun, mask []string) (string, bool, error) {
	r := d.run(run.ID)
	if r == nil {
		return "", false, nil
	}
	d.deploy.step("output", r.line())
	text := "ran " + r.line() + "\n" + strings.Join(r.env.Values, "\n")
	for _, secret := range mask {
		text = strings.ReplaceAll(text, secret, "[redacted]")
	}
	return text, false, nil
}

func (d *setupDocker) RemoveCommand(_ context.Context, _ site.Site, run engine.CommandRun) error {
	if r := d.run(run.ID); r != nil {
		d.deploy.step("remove", r.line())
		if r.result.State == engine.CommandRunning {
			return errors.New("still runs")
		}
	}
	d.keep(run.ID, nil)
	return nil
}

func (d *setupDocker) LeftCommands(context.Context, string) (left []engine.LeftCommand, err error) {
	d.lock.Lock()
	defer d.lock.Unlock()
	for id, r := range d.deploy.runs {
		left = append(left, engine.LeftCommand{ID: id, Container: id, SiteID: r.site.ID, Use: r.Use})
	}
	return left, d.deploy.lost
}

func (d *setupDocker) EndCommand(_ context.Context, l engine.LeftCommand) error {
	d.deploy.step("end", l.ID)
	d.keep(l.ID, nil)
	return nil
}

func ended(code int) engine.CommandResult {
	return engine.CommandResult{State: engine.CommandDone, Code: code}
}

func fails(line string, r engine.CommandResult) func(string) engine.CommandResult {
	return func(l string) engine.CommandResult {
		if l == line {
			return r
		}
		return ended(0)
	}
}

const (
	migrateLine = "php glueful migrate:run --force"
	clearLine   = "php glueful cache:clear"
	syncLine    = "php glueful mail:sync-templates"
)

func projectSet() site.CommandSet {
	return site.CommandSet{Migration: &site.Command{Text: migrateLine, Limit: 15},
		Commands: []site.Command{{Text: clearLine, Limit: 5}, {Text: syncLine, Limit: 5}}}
}

func (h *setupHost) save(t *testing.T, domain string, set site.CommandSet) int64 {
	t.Helper()
	var n int64
	must(t, h.writeSite(domain, func(db *inventory.Store, s site.Site) error {
		saved, e := db.Commands(s.ID)
		must(t, e)
		n, e = db.SaveCommands(s, set, saved.Number)
		return e
	}))
	return n
}

// commandsLab has an online site with data and a saved set.
func commandsLab(t *testing.T) (*setupHost, site.Site) { return commandsLabAt(t, 32) }

func commandsLabAt(t *testing.T, schema int) (*setupHost, site.Site) {
	t.Helper()
	h := setupHostLab(t, schema)
	id := uuid.NewString()
	if _, out := h.run(t, id, "setup", laravelForm()); out.State != agent.Success {
		t.Fatal(out)
	}
	h.pg.tables, h.docker.migrations, h.docker.asked = true, 0, 0
	h.save(t, "store.test", projectSet())
	return h, h.online(t, id)
}

func deploying(omit ...int) management.Selection {
	return management.Selection{Digest: secondDigest, Label: "2.0", Backup: true, Omit: omit}
}

// results reads the commands of a job in the words of the inventory.
func (h *setupHost) results(t *testing.T, request string) string {
	t.Helper()
	var out []string
	must(t, h.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
		v, e := db.RequestVersion(request)
		for _, c := range v.Steps {
			text := fmt.Sprint(c.Number, " ", c.State)
			if c.Exit != nil {
				text += fmt.Sprint(" ", *c.Exit)
			}
			out = append(out, text)
		}
		return e
	}))
	return strings.Join(out, ", ")
}

func TestUpdateRunsCommands(t *testing.T) {
	h, s := commandsLab(t)
	p, _, e := h.ManagementDeployment(t.Context(), s.ID, "update", deploying())
	must(t, e)
	if len(management.Requires(p)) != 0 || p.Set != 1 || !p.Approved || !p.BackupRequired || p.Database != s.Database.Name || len(p.Commands) != 3 ||
		!p.Commands[0].Migration || !p.Commands[2].Include || !slices.Equal(p.Commands[1].Words, []string{"php", "glueful", "cache:clear"}) {
		t.Fatalf("%+v", p)
	}
	j, r := reviewDeployment(t, h.SiteManager, s, "update", deploying())
	h.docker.deploy.did = func(line string) engine.CommandResult {
		now, e := h.recorded(s.Domain)
		must(t, e)
		if list := attemptsOf(t, h.SiteManager, j.ID); len(list) != 1 || list[0].State != "complete" || now.Revision != 1 || now.Candidate.Step != "ready" {
			t.Fatal("before the backup or the private check", list, now.Revision, now.Candidate)
		}
		if got := h.page(t, j.ID, "background", ""); got != "backup done, download done, test done, migrate running, switch pending > " {
			t.Fatal(got)
		}
		for _, run := range h.docker.deploy.runs {
			if run.line() != line {
				t.Fatal("two commands at once", run.line())
			}
			migration := line == migrateLine
			limit := 5 * time.Minute
			if migration {
				limit = 15 * time.Minute
			}
			// Only the migration owns the tables, and only it has no network.
			if run.Network == migration || run.Limit != limit || run.Use != "deploy" || !strings.HasSuffix(run.image, secondDigest) ||
				envValue(t, run.env, "DB_USERNAME") != s.Database.Role(migration) || envValue(t, run.env, "MAIL_PASSWORD") != setupPassword {
				t.Fatalf("%+v", run)
			}
		}
		return ended(0)
	}
	if out := h.Execute(t.Context(), j, r, func() bool { return true }); out.State != agent.Success || h.Recover(j) != out {
		t.Fatal(out)
	}
	s = h.closed(t, 2)
	if got := strings.Join(h.docker.deploy.started, "|"); got != migrateLine+"|"+clearLine+"|"+syncLine || len(h.docker.deploy.runs) != 0 || h.docker.migrations != 0 || h.docker.asked != 0 {
		t.Fatal(got, len(h.docker.deploy.runs), h.docker.migrations)
	}
	if got := h.page(t, j.ID, agent.Success, ""); got != "backup done, download done, test done, migrate done, switch done > " {
		t.Fatal(got)
	}
	if got := h.results(t, j.ID); got != "0 ok 0, 1 ok 0, 2 ok 0" {
		t.Fatal(got)
	}
	// The output is kept, and none of it shows a secret.
	var v inventory.Version
	must(t, h.withInventory(false, func(db *inventory.Store, _ inventory.Server) (e error) { v, e = db.RequestVersion(j.ID); return }))
	must(t, h.host.withActivity(func(a *activity.Store) error {
		for _, c := range v.Steps {
			o, found, e := a.Output(c.Job, s.ID, time.Now())
			must(t, e)
			if !found || !strings.HasPrefix(string(o.Body), "ran php glueful ") || strings.Contains(string(o.Body), setupPassword) || !strings.Contains(string(o.Body), "DB_PASSWORD=[redacted]") {
				t.Fatal(found, string(o.Body))
			}
		}
		return nil
	}))
	for _, file := range []string{h.host.database()} {
		if raw := read(t, file); strings.Contains(string(raw), "ran php glueful") {
			t.Fatal("output in", file)
		}
	}
	// The next version runs them again, except the ones left out.
	h.docker.deploy.started, h.docker.deploy.did = nil, nil
	j, out := h.update(t, s, management.Selection{Digest: updateDigest, Omit: []int{0, 2}})
	if out.State != agent.Success || h.results(t, j.ID) != "0 skipped, 1 ok 0, 2 skipped" || strings.Join(h.docker.deploy.started, "|") != clearLine {
		t.Fatal(out, h.results(t, j.ID), h.docker.deploy.started)
	}
	h.closed(t, 3)
}

func TestUpdateCommandRefusals(t *testing.T) {
	h, s := commandsLab(t)
	refused := func(in management.Selection, code agent.Refusal) {
		t.Helper()
		if _, _, e := h.ManagementDeployment(t.Context(), s.ID, "update", in); !errors.Is(e, code) {
			t.Fatal(in, e)
		}
	}
	in := deploying()
	in.Backup = false
	refused(in, "invalid")
	refused(deploying(3), "stale_plan")
	refused(deploying(1, 1), "stale_plan")
	in = deploying()
	in.Migrate = true
	refused(in, "stale_plan")
	// A set that is saved between the review and the click runs nothing.
	j, r := reviewDeployment(t, h.SiteManager, s, "update", deploying())
	h.save(t, s.Domain, site.CommandSet{Migration: &site.Command{Text: "php other", Limit: 15}})
	if out := h.Execute(t.Context(), j, r, func() bool { t.Fatal("started"); return true }); out.Info != "stale_plan" {
		t.Fatal(out)
	}
	// Restored commands wait for the password. Leaving out all of them works.
	h.save(t, s.Domain, projectSet())
	labSQL(t, h.SiteManager, "UPDATE command_sets SET approved=0")
	refused(deploying(), "commands_unapproved")
	if _, out := h.update(t, s, deploying(0, 1, 2)); out.State != agent.Success || h.docker.deploy.started != nil {
		t.Fatal(out, h.docker.deploy.started)
	}
	// An empty set runs nothing, not even the old choice for Laravel.
	s = h.closed(t, 2)
	h.save(t, s.Domain, site.CommandSet{})
	refused(migrating(), "stale_plan")
	j, out := h.update(t, s, management.Selection{Digest: updateDigest})
	if out.State != agent.Success || h.results(t, j.ID) != "" {
		t.Fatal(out)
	}
	// A migration never follows a connection of the developer.
	s = h.closed(t, 3)
	h.save(t, s.Domain, projectSet())
	_, e := h.ChangeSettings(s.Domain, map[string]site.Setting{"DB_HOST": {Value: "db.other.example"}})
	must(t, e)
	refused(deploying(), "migration_target")
	if _, _, e = h.ManagementDeployment(t.Context(), s.ID, "update", deploying(0)); e != nil {
		t.Fatal(e)
	}
}

// Every way in which a command can end badly stops the deployment, keeps the
// old version online and removes the new one.
func TestUpdateCommandFails(t *testing.T) {
	h, s := commandsLab(t)
	slow := ended(143)
	slow.TimedOut = true
	polite := ended(0)
	polite.TimedOut = true
	for _, tc := range []struct {
		name, line string
		end        engine.CommandResult
		code, want string
	}{
		{"migration", migrateLine, ended(1), "command_failed", "0 failed 1, 1 skipped, 2 skipped"},
		{"first", clearLine, ended(255), "command_failed", "0 ok 0, 1 failed 255, 2 skipped"},
		{"last", syncLine, ended(2), "command_failed", "0 ok 0, 1 ok 0, 2 failed 2"},
		{"limit", clearLine, slow, "command_timeout", "0 ok 0, 1 timed_out 143, 2 skipped"},
		{"polite limit", syncLine, polite, "command_timeout", "0 ok 0, 1 ok 0, 2 timed_out 124"},
	} {
		h.docker.deploy.did = fails(tc.line, tc.end)
		j, out := h.update(t, s, deploying())
		if out != (agent.Result{State: agent.Failed, Info: tc.code}) || h.results(t, j.ID) != tc.want {
			t.Fatal(tc.name, out, h.results(t, j.ID))
		}
		if got := h.page(t, j.ID, out.State, out.Info); got != "backup done, download done, test done, migrate failed "+tc.code+", switch skipped > deploy" {
			t.Fatal(tc.name, got)
		}
		s = h.closed(t, 1)
		p, _, e := h.ManagementDeployment(t.Context(), s.ID, "update", deploying())
		must(t, e)
		// A migration that failed is the one reason for the password.
		if failed := tc.line == migrateLine; p.RetryMigration != failed || slices.Contains(management.Requires(p), "password") != failed {
			t.Fatalf("%s %+v", tc.name, p)
		}
	}
	h.docker.deploy.did, h.docker.deploy.started = nil, nil
	if _, out := h.update(t, s, deploying()); out.State != agent.Success || len(h.docker.deploy.started) != 3 {
		t.Fatal(out, h.docker.deploy.started)
	}
	h.closed(t, 2)
}

func TestUpdateProgramMissing(t *testing.T) {
	h, s := commandsLab(t)
	h.save(t, s.Domain, site.CommandSet{Migration: &site.Command{Text: migrateLine, Limit: 15},
		Commands: []site.Command{{Text: clearLine, Limit: 5}, {Text: "bin/console warm", Limit: 5}}})
	h.docker.deploy.missing = "bin/console"
	j, out := h.update(t, s, deploying())
	if out != (agent.Result{State: agent.Failed, Info: "program_missing"}) || h.docker.deploy.started != nil || h.results(t, j.ID) != "0 skipped, 1 skipped, 2 program_missing" {
		t.Fatal(out, h.docker.deploy.started, h.results(t, j.ID))
	}
	h.closed(t, 1)
	if _, out = h.update(t, s, deploying(2)); out.State != agent.Success {
		t.Fatal(out)
	}
}

// Laravel keeps the check of its database, and a migration that left our
// database empty did not end well.
func TestUpdateLaravelCommands(t *testing.T) {
	h, s := commandsLab(t)
	h.save(t, s.Domain, site.CommandSet{Migration: &site.Command{Text: site.LaravelMigration, Limit: 15}})
	h.docker.elsewhere = true
	j, out := h.update(t, s, deploying())
	if out.Info != "migration_target" || h.docker.deploy.started != nil || h.docker.asked != 1 || h.results(t, j.ID) != "0 skipped" {
		t.Fatal(out, h.docker.asked, h.results(t, j.ID))
	}
	h.closed(t, 1)
	h.docker.elsewhere, h.docker.definition = false, "artisan_missing"
	if _, out = h.update(t, s, deploying()); out.Info != "artisan_missing" || h.docker.deploy.started != nil {
		t.Fatal(out)
	}
	h.docker.definition, h.pg.tables = "", false
	h.docker.deploy.did = func(string) engine.CommandResult { h.docker.elsewhere = true; return ended(0) }
	if j, out = h.update(t, s, deploying()); out.Info != "command_failed" || h.results(t, j.ID) != "0 failed 0" {
		t.Fatal(out, h.results(t, j.ID))
	}
	h.docker.elsewhere, h.docker.deploy.did = false, nil
	if _, out = h.update(t, s, deploying()); out.State != agent.Success {
		t.Fatal(out)
	}
}

// killed stops the agent in the middle of a request.
func (h *setupHost) killed(t *testing.T, j agent.Job, r agent.Request) {
	t.Helper()
	defer func() {
		t.Helper()
		if got := recover(); got != "killed" {
			t.Fatal("not killed", got)
		}
	}()
	h.Execute(t.Context(), j, r, func() bool { return true })
}

// The agent is killed between any two records. No command ever starts twice,
// none starts after the kill, and the next deployment begins with the first.
func TestUpdateCommandCrash(t *testing.T) {
	h, s := commandsLab(t)
	lines := []string{migrateLine, clearLine, syncLine}
	for i, line := range lines {
		for step, want := range map[string]string{
			"look": "skipped", "create": "unknown", "start": "interrupted", "wait": "running",
			"ended": "ok 0", "output": "ok 0", "remove": "ok 0",
		} {
			name := fmt.Sprint(step, " ", i)
			h.docker.deploy = commandLab{at: func(at, l string) {
				if at == step && l == line {
					panic("killed")
				}
			}}
			j, r := reviewDeployment(t, h.SiteManager, s, "update", deploying())
			h.killed(t, j, r)
			h.docker.deploy.at = nil
			started := len(h.docker.deploy.started)
			if late := h.StillRuns(j); late != (step == "wait") {
				t.Fatal(name, "still runs", late)
			}
			var out agent.Result
			if step == "wait" {
				// This agent stops as well while it waits.
				ctx, cancel := context.WithCancel(t.Context())
				h.docker.deploy.at = func(string, string) { cancel() }
				if got, done := h.WaitLate(ctx, j); done {
					t.Fatal(name, got)
				}
				h.docker.deploy.at = nil
				if out, _ = h.WaitLate(t.Context(), j); out.State == "" {
					t.Fatal(name, "no result")
				}
				want = "ok 0"
			} else {
				out = h.Recover(j)
			}
			code := "nothing switched"
			if want == "unknown" || want == "interrupted" {
				code = "command_unknown"
			}
			if out != (agent.Result{State: agent.Failed, Info: code}) || h.Recover(j) != out {
				t.Fatal(name, out)
			}
			// What ran is known, and what comes after never started.
			var all []string
			for n := range lines {
				state := "skipped"
				if n < i && step != "look" {
					state = "ok 0"
				} else if n == i {
					state = want
				}
				all = append(all, fmt.Sprint(n, " ", state))
			}
			if got := h.results(t, j.ID); got != strings.Join(all, ", ") {
				t.Fatal(name, got)
			}
			if len(h.docker.deploy.started) != started || len(h.docker.deploy.runs) != 0 {
				t.Fatal(name, "started or left something", h.docker.deploy.started, len(h.docker.deploy.runs))
			}
			for _, l := range lines {
				if n := strings.Count(strings.Join(h.docker.deploy.started, "|"), l); n > 1 {
					t.Fatal(name, "ran twice", l)
				}
			}
			if got := h.page(t, j.ID, out.State, out.Info); !strings.HasSuffix(got, "migrate failed "+code+", switch skipped > deploy") {
				t.Fatal(name, got)
			}
			s = h.closed(t, 1)
		}
	}
	h.docker.deploy = commandLab{}
	if _, out := h.update(t, s, deploying()); out.State != agent.Success || len(h.docker.deploy.started) != 3 {
		t.Fatal(out)
	}
	h.closed(t, 2)
}

// After a server failure Docker may report 255, a stop signal or nothing.
func TestCommandAfterServerStop(t *testing.T) {
	h, s := commandsLab(t)
	for name, tc := range map[string]struct {
		end  func(*commandLab, string)
		want string
	}{
		"lost":     {func(l *commandLab, id string) { l.runs[id].result = ended(255) }, "unknown 255"},
		"signal":   {func(l *commandLab, id string) { l.runs[id].result = ended(143) }, "interrupted 143"},
		"gone":     {func(l *commandLab, id string) { delete(l.runs, id) }, "unknown"},
		"failed":   {func(l *commandLab, id string) { l.runs[id].result = ended(1) }, "failed 1"},
		"finished": {func(l *commandLab, id string) { l.runs[id].result = ended(0) }, "ok 0"},
	} {
		h.docker.deploy = commandLab{at: func(at, l string) {
			if at == "wait" && l == migrateLine {
				panic("killed")
			}
		}}
		j, r := reviewDeployment(t, h.SiteManager, s, "update", deploying())
		h.killed(t, j, r)
		h.docker.deploy.at = nil
		for id := range h.docker.deploy.runs {
			tc.end(&h.docker.deploy, id)
		}
		out := h.Recover(j)
		if got := h.results(t, j.ID); out.State != agent.Failed || got != "0 "+tc.want+", 1 skipped, 2 skipped" {
			t.Fatal(name, out, got)
		}
		s = h.closed(t, 1)
		p, _, e := h.ManagementDeployment(t.Context(), s.ID, "update", deploying())
		must(t, e)
		if p.RetryMigration != (name != "finished") {
			t.Fatal(name, "asks for the password", p.RetryMigration)
		}
	}
}

// Docker does not answer. The end stays open until somebody can read it.
func TestCommandWithoutDocker(t *testing.T) {
	h, s := commandsLab(t)
	j, r := reviewDeployment(t, h.SiteManager, s, "update", deploying())
	h.docker.deploy.at = func(at, l string) {
		if at == "wait" {
			h.docker.deploy.lost = errors.New("no answer")
		}
	}
	h.docker.deploy.did = func(string) engine.CommandResult { panic("killed") }
	h.killed(t, j, r)
	if !h.StillRuns(j) {
		t.Fatal("no answer is not an end")
	}
	out, done := h.WaitLate(t.Context(), j)
	if !done || out.State != agent.Review || h.CanAcknowledge(j) == nil {
		t.Fatal(out, done)
	}
	if _, _, e := h.ManagementDeployment(t.Context(), s.ID, "update", deploying()); e != nil {
		t.Fatal(e)
	}
	// Site reconcile waits as long as the command may still run.
	h.docker.deploy = commandLab{runs: h.docker.deploy.runs}
	if e := h.Reconcile(t.Context()); !errors.Is(e, errStillRuns) {
		t.Fatal(e)
	}
	for _, run := range h.docker.deploy.runs {
		run.result = ended(0)
	}
	must(t, h.Reconcile(t.Context()))
	if got := h.results(t, j.ID); got != "0 ok 0, 1 skipped, 2 skipped" {
		t.Fatal(got)
	}
	must(t, h.CanAcknowledge(j))
	h.closed(t, 1)
}

// A rollback of the same site that waits gets its turn between two commands.
func TestCommandsYield(t *testing.T) {
	h, s := commandsLab(t)
	h.docker.deploy.did = func(line string) engine.CommandResult {
		if line == clearLine {
			live, e := filepath.Glob(filepath.Join(h.host.data, ".admission", "*.active"))
			if e != nil || len(live) != 1 {
				t.Fatal(live, e)
			}
			f, e := os.OpenFile(live[0], os.O_WRONLY, 0)
			must(t, e)
			_, e = f.WriteAt([]byte{1}, 0)
			must(t, errors.Join(e, f.Close()))
		}
		return ended(0)
	}
	j, out := h.update(t, s, deploying())
	if out.State != agent.Cancelled || h.results(t, j.ID) != "0 ok 0, 1 ok 0, 2 skipped" {
		t.Fatal(out, h.results(t, j.ID))
	}
	h.closed(t, 1)
}

// A switch that failed is continued without running anything again.
func TestContinueRunsNoCommands(t *testing.T) {
	h, s := commandsLab(t)
	routes := &brokenRoutes{testRoutes: h.router.(*testRoutes), broken: true}
	h.router = routes
	j, out := h.update(t, s, deploying())
	if out.Info != "ready_to_continue" || h.results(t, j.ID) != "0 ok 0, 1 ok 0, 2 ok 0" {
		t.Fatal(out)
	}
	routes.broken = false
	s, e := h.recorded(s.Domain)
	must(t, e)
	applyDeployment(t, h.SiteManager, s, "activate", management.Selection{Candidate: s.Candidate.ID, Visibility: s.Mode})
	if h.closed(t, 2); len(h.docker.deploy.started) != 3 {
		t.Fatal(h.docker.deploy.started)
	}
}

func commandsForm() *management.Setup {
	form := laravelForm()
	set := projectSet()
	form.Migrate, form.Commands = false, &set
	return form
}

const setupLine = "register=done repository=done database=done variables=done check=done "

func TestSetupRunsCommands(t *testing.T) {
	h := setupHostLab(t, 32)
	id := uuid.NewString()
	p, j, r := h.review(t, id, "setup", commandsForm())
	if !slices.Equal(management.Requires(p), []string{"password"}) || len(p.Commands) != 3 || p.Set != 1 || !slices.Contains(p.Stages, "migrate") {
		t.Fatalf("%+v", p)
	}
	h.docker.deploy.did = func(string) engine.CommandResult {
		if s, e := h.recorded("store.test"); e != nil || s.Revision != 0 || s.Candidate.Step != "ready" {
			t.Fatal(s, e)
		}
		return ended(0)
	}
	out := h.Execute(t.Context(), j, r, func() bool { return true })
	if out.State != agent.Success || h.results(t, j.ID) != "0 ok 0, 1 ok 0, 2 ok 0" || h.docker.migrations != 0 {
		t.Fatal(out, h.results(t, j.ID))
	}
	s := h.online(t, id)
	must(t, h.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
		set, e := db.Commands(id)
		must(t, e)
		if n, e := db.VersionSet(s.Active.ID); e != nil || n != 1 || set.Number != 1 || !set.Approved {
			t.Fatal(n, set, e)
		}
		c, e := db.SetupChange(id, j.ID)
		if strings.Contains(c.Options, "glueful") {
			t.Fatal("a second copy of the commands")
		}
		return e
	}))
}

func TestSetupCommandsNeedSchema(t *testing.T) {
	h := setupHostLab(t, 30)
	form := commandsForm()
	form.Environment = uuid.NewString()
	if _, _, e := h.ManagementDeployment(t.Context(), form.Environment, "setup", management.Selection{Draft: uuid.NewString(), Setup: form}); !errors.Is(e, agent.Refusal("needs_32")) {
		t.Fatal(e)
	}
}

// Nothing goes online behind commands that did not all end well, and trying
// again starts with the first one, after a backup.
func TestSetupCommandFails(t *testing.T) {
	h := setupHostLab(t, 32)
	id := uuid.NewString()
	h.docker.deploy.did = fails(clearLine, ended(1))
	j, out := h.run(t, id, "setup", commandsForm())
	got, next := h.stages(t, j, out)
	if out.Info != "command_failed" || next != "continue" || got != setupLine+"migrate=failed:command_failed online=skipped workers=skipped schedule=skipped" || h.results(t, j.ID) != "0 ok 0, 1 failed 1, 2 skipped" {
		t.Fatal(out, got, next, h.results(t, j.ID))
	}
	s, e := h.recorded("store.test")
	must(t, e)
	if s.Revision != 0 || s.Candidate.Open() {
		t.Fatal(s)
	}
	h.docker.deploy.did, h.docker.deploy.started = nil, nil
	p, j, r := h.review(t, id, "setup-continue", nil)
	if !slices.Equal(management.Requires(p), []string{"password"}) || len(p.Commands) != 3 || p.RetryMigration {
		t.Fatalf("%+v", p)
	}
	if out = h.Execute(t.Context(), j, r, func() bool { return true }); out.State != agent.Success || len(h.docker.deploy.started) != 3 || len(attemptsOf(t, h.SiteManager, j.ID)) != 1 {
		t.Fatal(out, h.docker.deploy.started)
	}
	h.online(t, id)
}

// Only the switch is repeated once the commands are done. The release starts
// anew for it, and the commands do not.
func TestSetupContinuesAfterCommands(t *testing.T) {
	h := setupHostLab(t, 32)
	id := uuid.NewString()
	routes := &brokenRoutes{testRoutes: h.router.(*testRoutes), broken: true}
	h.router = routes
	if _, out := h.run(t, id, "setup", commandsForm()); out.State != agent.Failed {
		t.Fatal(out)
	}
	routes.broken = false
	p, _, _ := h.review(t, id, "setup-continue", nil)
	if len(p.Commands) != 0 || len(management.Requires(p)) != 0 {
		t.Fatalf("%+v", p)
	}
	j, out := h.run(t, id, "setup-continue", nil)
	if out.State != agent.Success || len(h.docker.deploy.started) != 3 || h.results(t, j.ID) != "" {
		t.Fatal(out, h.docker.deploy.started, h.results(t, j.ID))
	}
	s := h.online(t, id)
	must(t, h.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
		done, known, e := db.VersionDone(s.Active.ID)
		if !done || !known {
			t.Fatal("lost the version")
		}
		return e
	}))
}

func TestSetupCommandCrash(t *testing.T) {
	for _, step := range []string{"look", "create", "start", "ended", "output", "remove"} {
		h := setupHostLab(t, 32)
		id := uuid.NewString()
		h.docker.deploy.at = func(at, l string) {
			if at == step && l == clearLine {
				panic("killed")
			}
		}
		_, j, r := h.review(t, id, "setup", commandsForm())
		h.killed(t, j, r)
		h.docker.deploy.at = nil
		started := len(h.docker.deploy.started)
		out := h.Recover(j)
		want := agent.Result{State: agent.Failed, Info: "setup_interrupted"}
		if step == "create" || step == "start" {
			want.Info = "command_unknown"
		}
		got, next := h.stages(t, j, out)
		if out != want || h.Recover(j) != out || next != "continue" || !strings.HasPrefix(got, setupLine+"migrate=failed:"+want.Info) || len(h.docker.deploy.started) != started {
			t.Fatal(step, out, got, next)
		}
		s, e := h.recorded("store.test")
		must(t, e)
		if s.Revision != 0 || s.Candidate.Open() {
			t.Fatal(step, s)
		}
		h.docker.deploy.started = nil
		if _, out = h.run(t, id, "setup-continue", nil); out.State != agent.Success || len(h.docker.deploy.started) != 3 {
			t.Fatal(step, out, h.docker.deploy.started)
		}
		h.online(t, id)
	}
}

// A private site runs its commands before anybody can open it. Going online
// repeats none of them, also after a lost answer and a repeated request.
func TestPutOnlineRunsNoCommands(t *testing.T) {
	h := setupHostLab(t, 32)
	id := uuid.NewString()
	form := commandsForm()
	form.Access, form.Domain = "private", privateName
	j, out := h.run(t, id, "setup", form)
	if out.State != agent.Success || h.results(t, j.ID) != "0 ok 0, 1 ok 0, 2 ok 0" {
		t.Fatal(out)
	}
	s, e := h.recorded(form.Domain)
	must(t, e)
	h.tools.points = func(context.Context, string) (string, error) { return "here", nil }
	in := management.Selection{Address: "store.test"}
	p, _, e := h.ManagementDeployment(t.Context(), id, "publish", in)
	must(t, e)
	if p.CommandsChanged || len(p.Commands) != 0 {
		t.Fatalf("%+v", p)
	}
	set := projectSet()
	set.Commands = set.Commands[:1]
	h.save(t, form.Domain, set)
	if p, _, e = h.ManagementDeployment(t.Context(), id, "publish", in); e != nil || !p.CommandsChanged {
		t.Fatal(p.CommandsChanged, e)
	}
	// The answer to the first request is lost: the agent is killed after the
	// site went online, and somebody sends the request again.
	j, r := reviewDeployment(t, h.SiteManager, s, "publish", in)
	h.docker.crash = func() {
		if now, e := h.recorded("store.test"); e == nil && now.Revision == 2 {
			panic("killed")
		}
	}
	h.killed(t, j, r)
	h.docker.crash = nil
	if out = h.Recover(j); out.State != agent.Success && out.State != agent.Switched || h.Recover(j) != out {
		t.Fatal(out)
	}
	if again := h.Execute(t.Context(), j, r, func() bool { t.Fatal("ran again"); return true }); again.State == agent.Success {
		t.Fatal(again)
	}
	s, e = h.recorded("store.test")
	must(t, e)
	if s.Revision != 2 || s.Private || len(h.docker.deploy.started) != 3 {
		t.Fatal(s.Revision, h.docker.deploy.started)
	}
	// The new commands run with the next deployment.
	if _, out = h.update(t, s, deploying()); out.State != agent.Success || len(h.docker.deploy.started) != 5 {
		t.Fatal(out, h.docker.deploy.started)
	}
}

// A site from before saved commands migrates as it did, with its password.
func TestOldLaravelBehavesAsBefore(t *testing.T) {
	h, s := commandsLab(t)
	labSQL(t, h.SiteManager, "DELETE FROM command_sets")
	p, _, e := h.ManagementDeployment(t.Context(), s.ID, "update", migrating())
	must(t, e)
	if !slices.Equal(management.Requires(p), []string{"password"}) || p.Set != 0 || p.Commands != nil {
		t.Fatalf("%+v", p)
	}
	j, out := h.update(t, s, migrating())
	if out.State != agent.Success || h.docker.migrations != 1 || h.docker.deploy.started != nil || h.results(t, j.ID) != "" {
		t.Fatal(out, h.docker.migrations)
	}
	s = h.closed(t, 2)
	if _, out = h.update(t, s, management.Selection{Digest: updateDigest}); out.State != agent.Success || h.docker.migrations != 1 {
		t.Fatal(out)
	}
}

// stagedLab has a staging copy of an online site with saved commands.
func stagedLab(t *testing.T) (*setupHost, site.Site, site.Site) { return stagedLabAt(t, 32) }

func stagedLabAt(t *testing.T, schema int) (*setupHost, site.Site, site.Site) {
	t.Helper()
	h, prod := commandsLabAt(t, schema)
	prod, st := h.stage(t, prod)
	return h, prod, st
}

// stage makes a copy of a site and puts its first version online.
func (h *setupHost) stage(t *testing.T, prod site.Site) (site.Site, site.Site) {
	t.Helper()
	in := management.Selection{StageDomain: stageTarget}
	prod = applyDeployment(t, h.SiteManager, prod, "stage-prepare", in)
	facts, e := h.ManagementStaging(t.Context(), prod.ID)
	must(t, e)
	in.Baseline = facts.BaselineID
	prod = applyDeployment(t, h.SiteManager, prod, "stage-create", in)
	st, e := h.recorded(stageTarget)
	must(t, e)
	st = applyDeployment(t, h.SiteManager, st, "stage-approve-repository", management.Selection{Repository: prod.Repository})
	// The first version of a copy is the one of production.
	st = h.stageLaunch(t, st, updateDigest)
	st = applyDeployment(t, h.SiteManager, st, "stage-activate", onStage(st))
	if len(h.docker.deploy.started) != 3 {
		t.Fatal(h.docker.deploy.started)
	}
	h.docker.deploy.started = nil
	return prod, st
}

func (h *setupHost) stageLaunch(t *testing.T, st site.Site, digest string) site.Site {
	t.Helper()
	return applyDeployment(t, h.SiteManager, st, "stage-launch", management.Selection{Digest: digest})
}

// finished lists the commands of a review that ended well before.
func (h *setupHost) finished(t *testing.T, s site.Site, op string, in management.Selection) (list []int) {
	t.Helper()
	p, _, err := h.ManagementDeployment(t.Context(), s.ID, op, in)
	must(t, err)
	for _, c := range p.Commands {
		if c.Finished {
			list = append(list, c.Position)
		}
	}
	return
}

// Who deploys a version again sees which commands ended well with this code.
// They still run, unless they are left out.
func TestReviewNamesFinishedCommands(t *testing.T) {
	h, s := commandsLab(t)
	in := management.Selection{Digest: updateDigest, Backup: true}
	if list := h.finished(t, s, "update", in); list != nil {
		t.Fatal("never ran", list)
	}
	h.docker.deploy.did = fails(syncLine, ended(3))
	if _, out := h.update(t, s, in); out.State != agent.Failed {
		t.Fatal(out)
	}
	h.docker.deploy.did = nil
	if list := h.finished(t, s, "update", in); !slices.Equal(list, []int{0, 1}) {
		t.Fatal(list)
	}
	if list := h.finished(t, s, "update", management.Selection{Digest: updateDigest, Omit: []int{0}}); !slices.Equal(list, []int{0, 1}) {
		t.Fatal("left out", list)
	}
	// The newest run decides. One that was left out, never came or had no program
	// says nothing.
	killed := engine.CommandResult{State: engine.CommandDone, Code: 255}
	for i, step := range []struct {
		line string
		end  engine.CommandResult
		omit []int
		want []int
	}{
		{migrateLine, ended(1), nil, []int{1}},
		{syncLine, ended(3), []int{0}, []int{1}},
		{syncLine, ended(3), nil, []int{0, 1}},
		{syncLine, ended(3), []int{0, 1}, []int{0, 1}},
		{migrateLine, killed, nil, []int{1}},
		{syncLine, ended(3), nil, []int{0, 1}},
		{clearLine, killed, nil, []int{0}},
		{syncLine, ended(3), nil, []int{0, 1}},
	} {
		h.docker.deploy.did = fails(step.line, step.end)
		if _, out := h.update(t, s, management.Selection{Digest: updateDigest, Backup: !slices.Contains(step.omit, 0), Omit: step.omit}); out.State != agent.Failed {
			t.Fatal(i, out)
		}
		if list := h.finished(t, s, "update", in); !slices.Equal(list, step.want) {
			t.Fatal(i, list)
		}
	}
	h.docker.deploy.did = nil
	// A copy or a restored site has a database of its own. Nothing ran there.
	must(t, h.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
		set, err := db.Commands(s.ID)
		must(t, err)
		all, err := set.List()
		must(t, err)
		c := site.Candidate{Image: stageRepo + "@" + updateDigest}
		if list, err := db.FinishedCommands(s, c, "", all); err != nil || len(list) != 2 {
			t.Fatal(list, err)
		}
		other := s
		other.Database.ID = uuid.NewString()
		list, err := db.FinishedCommands(other, c, "", all)
		if list != nil {
			t.Fatal("another database", list)
		}
		return err
	}))
	// Other code, and another command in the same place.
	if list := h.finished(t, s, "update", management.Selection{Digest: secondDigest, Backup: true}); list != nil {
		t.Fatal(list)
	}
	set := projectSet()
	set.Commands[0], set.Commands[1] = set.Commands[1], set.Commands[0]
	h.save(t, s.Domain, set)
	if list := h.finished(t, s, "update", in); !slices.Equal(list, []int{0, 2}) {
		t.Fatal("moved", list)
	}
	set.Migration.Text += " --seed"
	h.save(t, s.Domain, set)
	if list := h.finished(t, s, "update", in); !slices.Equal(list, []int{2}) {
		t.Fatal("another migration", list)
	}
}

// The migration of a promotion can fail before there is a release that tells its
// code. A run that ended well before it is then no longer the last word.
func TestFailedPromotionIsTheNewestRun(t *testing.T) {
	h, prod, st := stagedLab(t)
	in := management.Selection{Digest: secondDigest, Backup: true}
	h.docker.deploy.did = fails(syncLine, ended(3))
	if _, out := h.update(t, prod, in); out.State != agent.Failed {
		t.Fatal(out)
	}
	h.docker.deploy.did = nil
	st = h.stageLaunch(t, st, secondDigest)
	st = applyDeployment(t, h.SiteManager, st, "stage-activate", onStage(st))
	seen := func(want ...int) {
		t.Helper()
		for _, op := range []string{"update", "stage-promote"} {
			choice := in
			if op != "update" {
				choice = management.Selection{}
			}
			if list := h.finished(t, prod, op, choice); !slices.Equal(list, want) {
				t.Fatal(op, list)
			}
		}
	}
	seen(0, 1)
	h.docker.deploy.did = fails(migrateLine, ended(1))
	j, r := reviewDeployment(t, h.SiteManager, prod, "stage-promote", management.Selection{})
	if out := h.Execute(t.Context(), j, r, func() bool { return true }); out.State != agent.Failed {
		t.Fatal(out)
	}
	seen(1)
}

func onStage(st site.Site, omit ...int) management.Selection {
	return management.Selection{Candidate: st.Candidate.ID, Visibility: "local", Omit: omit}
}

var stagedDigests = []string{secondDigest, "sha256:" + strings.Repeat("7", 64), "sha256:" + strings.Repeat("8", 64)}

// Three deployments in staging and one promotion: each version runs its
// commands once in staging, and production runs its own set once.
func TestPromotionRunsCommands(t *testing.T) {
	h, prod, st := stagedLab(t)
	must(t, h.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
		set, e := db.Commands(st.ID)
		if set.Number != 1 || !set.Approved || set.Migration == nil || set.Migration.Text != migrateLine {
			t.Fatal(set)
		}
		return e
	}))
	h.docker.deploy.did = func(line string) engine.CommandResult {
		for _, run := range h.docker.deploy.runs {
			if got := envValue(t, run.env, "DB_DATABASE"); got != st.Database.Physical() || got == prod.Database.Physical() {
				t.Fatal("staging used", got)
			}
		}
		return ended(0)
	}
	for i, digest := range stagedDigests {
		st = h.stageLaunch(t, st, digest)
		if len(h.docker.deploy.started) != 3*i {
			t.Fatal("ran before it goes online", h.docker.deploy.started)
		}
		p, _, e := h.ManagementDeployment(t.Context(), st.ID, "stage-activate", onStage(st))
		must(t, e)
		if len(p.Commands) != 3 || p.BackupRequired || p.Database != st.Database.Name || len(management.Requires(p)) != 0 {
			t.Fatalf("%+v", p)
		}
		st = applyDeployment(t, h.SiteManager, st, "stage-activate", onStage(st))
		if len(h.docker.deploy.started) != 3*(i+1) {
			t.Fatal(h.docker.deploy.started)
		}
	}
	h.docker.deploy.started = nil
	h.docker.deploy.did = func(line string) engine.CommandResult {
		now, e := h.recorded(prod.Domain)
		must(t, e)
		if now.Revision != prod.Revision || (line == migrateLine) == now.Candidate.Open() {
			t.Fatal(line, "at the wrong moment", now.Candidate)
		}
		for _, run := range h.docker.deploy.runs {
			if envValue(t, run.env, "DB_DATABASE") != prod.Database.Name || envValue(t, run.env, "DB_USERNAME") != prod.Database.Role(line == migrateLine) ||
				run.Network == (line == migrateLine) || !strings.HasSuffix(run.image, stagedDigests[2]) {
				t.Fatalf("%+v", run)
			}
		}
		return ended(0)
	}
	p, _, e := h.ManagementDeployment(t.Context(), prod.ID, "stage-promote", management.Selection{})
	must(t, e)
	if len(p.Commands) != 3 || p.Set != 1 || p.Database != prod.Database.Name || !slices.Equal(management.Requires(p), []string{"domain"}) {
		t.Fatalf("%+v %v", p.CommandReview, management.Requires(p))
	}
	j, r := reviewDeployment(t, h.SiteManager, prod, "stage-promote", management.Selection{})
	if out := h.Execute(t.Context(), j, r, func() bool { return true }); out.State != agent.Success || h.Recover(j) != out {
		t.Fatal(out)
	}
	if got := strings.Join(h.docker.deploy.started, "|"); got != migrateLine+"|"+clearLine+"|"+syncLine || h.results(t, j.ID) != "0 ok 0, 1 ok 0, 2 ok 0" {
		t.Fatal(got, h.results(t, j.ID))
	}
	// A rollback runs nothing.
	prod, e = h.recorded(prod.Domain)
	must(t, e)
	h.docker.deploy.started = nil
	must(t, h.Rollback(t.Context(), prod.Domain, prod.Revision))
	if h.docker.deploy.started != nil {
		t.Fatal(h.docker.deploy.started)
	}
}

func TestPromotionNeedsTestedMigration(t *testing.T) {
	h, prod, st := stagedLab(t)
	refused := func(code agent.Refusal) {
		t.Helper()
		if _, _, e := h.ManagementDeployment(t.Context(), prod.ID, "stage-promote", management.Selection{}); !errors.Is(e, code) {
			t.Fatal(e)
		}
	}
	// Left out in staging, so nobody knows what it does.
	st = h.stageLaunch(t, st, stagedDigests[0])
	st = applyDeployment(t, h.SiteManager, st, "stage-activate", onStage(st, 0))
	refused("migration_untested")
	st = h.stageLaunch(t, st, stagedDigests[1])
	applyDeployment(t, h.SiteManager, st, "stage-activate", onStage(st))
	if _, _, e := h.ManagementDeployment(t.Context(), prod.ID, "stage-promote", management.Selection{}); e != nil {
		t.Fatal(e)
	}
	// Another command than staging tested.
	set := projectSet()
	set.Migration.Text = "php glueful migrate:run --force --step"
	h.save(t, prod.Domain, set)
	refused("migration_untested")
	h.save(t, prod.Domain, projectSet())
	labSQL(t, h.SiteManager, "UPDATE command_sets SET approved=0 WHERE site_id='"+prod.ID+"'")
	refused("commands_unapproved")
}

// Every command of a promotion fails once, and the agent is killed around each
// one. Production stays on its version, and nothing runs twice.
func TestPromotionCommandStops(t *testing.T) {
	h, prod, st := stagedLab(t)
	st = h.stageLaunch(t, st, secondDigest)
	applyDeployment(t, h.SiteManager, st, "stage-activate", onStage(st))
	unchanged := func(name string) {
		t.Helper()
		must(t, h.Reconcile(t.Context()))
		now, e := h.recorded(prod.Domain)
		must(t, e)
		if now.Revision != prod.Revision || now.Active != prod.Active || now.Candidate.Open() || len(h.docker.deploy.runs) != 0 {
			t.Fatal(name, now)
		}
	}
	ran := false
	for i, line := range []string{migrateLine, clearLine, syncLine} {
		h.docker.deploy = commandLab{did: fails(line, ended(3))}
		j, r := reviewDeployment(t, h.SiteManager, prod, "stage-promote", management.Selection{})
		if out := h.Execute(t.Context(), j, r, func() bool { return true }); out != (agent.Result{State: agent.Failed, Info: "command_failed"}) || h.Recover(j) != out || len(h.docker.deploy.started) != i+1 {
			t.Fatal(line, out, h.docker.deploy.started)
		}
		unchanged(line)
		for _, step := range []string{"look", "create", "start", "ended", "output", "remove"} {
			h.docker.deploy = commandLab{at: func(at, l string) {
				if at == step && l == line {
					panic("killed")
				}
			}}
			j, r = reviewDeployment(t, h.SiteManager, prod, "stage-promote", management.Selection{})
			h.killed(t, j, r)
			h.docker.deploy.at = nil
			started := len(h.docker.deploy.started)
			out := h.Recover(j)
			// The migration of production stays, whatever stopped after it.
			want := "migrated_not_switched"
			if step == "look" {
				want = "nothing switched" // Every program is looked for first.
			} else if step == "create" || step == "start" {
				want = "command_unknown"
			}
			wanted := agent.Result{State: agent.Failed, Info: want}
			if out != wanted || h.Recover(j) != out || len(h.docker.deploy.started) != started {
				t.Fatal(line, step, out, h.results(t, j.ID))
			}
			unchanged(line + " " + step)
			// Also a migration whose promotion never got as far as a release.
			if list := h.finished(t, prod, "stage-promote", management.Selection{}); slices.Contains(list, 0) != (i > 0 || want == "migrated_not_switched" || ran) {
				t.Fatal(line, step, "the next review names", list)
			}
			ran = ran || want == "migrated_not_switched"
			if h.planned(t) != 0 {
				t.Fatal(line, step, "left commands planned")
			}
		}
	}
	h.docker.deploy = commandLab{}
	// The copy goes on with other code, which production never had.
	st, e := h.recorded(st.Domain)
	must(t, e)
	st = h.stageLaunch(t, st, stagedDigests[1])
	applyDeployment(t, h.SiteManager, st, "stage-activate", onStage(st))
	if list := h.finished(t, prod, "stage-promote", management.Selection{}); list != nil {
		t.Fatal("other code", list)
	}
	h.docker.deploy = commandLab{}
	applyDeployment(t, h.SiteManager, prod, "stage-promote", management.Selection{})
	if len(h.docker.deploy.started) != 3 {
		t.Fatal(h.docker.deploy.started)
	}
}

// A private release goes online after its commands, and a second try for the
// same release does not repeat them.
func TestActivateRunsCommands(t *testing.T) {
	h, s := commandsLab(t)
	launch := func() site.Site {
		return applyDeployment(t, h.SiteManager, s, "launch", management.Selection{Digest: secondDigest})
	}
	s = launch()
	in := management.Selection{Candidate: s.Candidate.ID, Visibility: s.Mode}
	if _, _, e := h.ManagementDeployment(t.Context(), s.ID, "activate", in); !errors.Is(e, errNoBackup) {
		t.Fatal("migrates without a backup", e)
	}
	in.Omit = []int{0}
	for i, line := range []string{clearLine, syncLine} {
		h.docker.deploy = commandLab{did: fails(line, ended(1))}
		j, r := reviewDeployment(t, h.SiteManager, s, "activate", in)
		out := h.Execute(t.Context(), j, r, func() bool { return true })
		if out != (agent.Result{State: agent.Failed, Info: "command_failed"}) || h.Recover(j) != out || len(h.docker.deploy.started) != i+1 {
			t.Fatal(line, out)
		}
		s = h.closed(t, 1)
		for _, step := range []string{"look", "create", "start", "ended", "output", "remove"} {
			s = launch()
			in.Candidate = s.Candidate.ID
			h.docker.deploy = commandLab{at: func(at, l string) {
				if at == step && l == line {
					panic("killed")
				}
			}}
			j, r = reviewDeployment(t, h.SiteManager, s, "activate", in)
			h.killed(t, j, r)
			h.docker.deploy.at = nil
			started := len(h.docker.deploy.started)
			if out = h.Recover(j); out.State != agent.Failed || h.Recover(j) != out || len(h.docker.deploy.started) != started {
				t.Fatal(line, step, out)
			}
			if out.Info == "ready_to_continue" {
				// Everything ran. Only the switch is left, and it repeats nothing.
				if line != syncLine {
					t.Fatal(line, step, out)
				}
				s = applyDeployment(t, h.SiteManager, s, "discard", management.Selection{Candidate: s.Candidate.ID})
			}
			s = h.closed(t, 1)
		}
		s = launch()
		in.Candidate = s.Candidate.ID
	}
	h.docker.deploy = commandLab{}
	routes := &brokenRoutes{testRoutes: h.router.(*testRoutes), broken: true}
	h.router = routes
	j, r := reviewDeployment(t, h.SiteManager, s, "activate", in)
	if out := h.Execute(t.Context(), j, r, func() bool { return true }); out != (agent.Result{State: agent.Failed, Info: "ready_to_continue"}) {
		t.Fatal(out)
	}
	routes.broken, in.Omit = false, nil
	s = applyDeployment(t, h.SiteManager, s, "activate", in)
	if s.Revision != 2 || len(h.docker.deploy.started) != 2 {
		t.Fatal(s.Revision, h.docker.deploy.started)
	}
}

// Until its first command starts, a private release is as good as before. A
// refusal keeps it, and the next try runs every command.
func TestActivateAgainAfterRefusal(t *testing.T) {
	h, s := commandsLab(t)
	s = applyDeployment(t, h.SiteManager, s, "launch", management.Selection{Digest: secondDigest})
	in := management.Selection{Candidate: s.Candidate.ID, Visibility: s.Mode, Omit: []int{0}}
	planned := func() (known bool) {
		must(t, h.withInventory(false, func(db *inventory.Store, _ inventory.Server) (e error) {
			_, known, e = db.VersionDone(s.Candidate.ID)
			return
		}))
		return
	}
	connect, away := h.connect, false
	h.connect = func() (candidateEngine, error) {
		if planned() {
			away = true
			return nil, errors.New("cannot connect to Docker")
		}
		return connect()
	}
	j, r := reviewDeployment(t, h.SiteManager, s, "activate", in)
	out := h.Execute(t.Context(), j, r, func() bool { return true })
	h.connect = connect
	now, e := h.recorded(s.Domain)
	must(t, e)
	if !away || out.State != agent.Failed || now.Candidate.Step != "ready" || now.Candidate.ID != s.Candidate.ID || now.Revision != s.Revision || len(h.docker.deploy.started) != 0 || planned() {
		t.Fatalf("%+v %+v started %v planned %v", out, now.Candidate, h.docker.deploy.started, planned())
	}
	if got := h.Recover(j); got != out {
		t.Fatal(got, out)
	}
	s = applyDeployment(t, h.SiteManager, s, "activate", in)
	if s.Revision != 2 || !slices.Equal(h.docker.deploy.started, []string{clearLine, syncLine}) {
		t.Fatal(s.Revision, h.docker.deploy.started)
	}
}

// Saving runs nothing, names what the active version does not have, and never
// replaces a set that nobody saw.
func TestSaveCommands(t *testing.T) {
	h, s := commandsLab(t)
	set := site.CommandSet{Migration: &site.Command{Text: "php glueful migrate:run --force", Limit: 20}, Commands: []site.Command{{Text: `bin/console "two words"`, Limit: 5}}}
	in := management.Selection{CommandSet: &set}
	h.docker.deploy.missing = "bin/console"
	p, _, e := h.ManagementDeployment(t.Context(), s.ID, management.SaveCommands, in)
	must(t, e)
	if !slices.Equal(management.Requires(p), []string{"password"}) || p.Set != 1 || p.Database != s.Database.Name || len(p.Commands) != 2 ||
		p.Commands[0].Missing || !p.Commands[1].Missing || !slices.Equal(p.Commands[1].Words, []string{"bin/console", "two words"}) {
		t.Fatalf("%+v", p.CommandReview)
	}
	j, r := reviewDeployment(t, h.SiteManager, s, management.SaveCommands, in)
	h.docker.deploy.missing = "" // Only a hint. The plan stays the same.
	if out := h.Execute(t.Context(), j, r, func() bool { return true }); out != (agent.Result{State: agent.Success, Info: "complete"}) || h.Recover(j) != out {
		t.Fatal(out)
	}
	if h.docker.deploy.started != nil {
		t.Fatal("saving ran", h.docker.deploy.started)
	}
	// Both were reviewed against set 2. The second would replace an unseen one.
	first, a := reviewDeployment(t, h.SiteManager, s, management.SaveCommands, in)
	second, b := reviewDeployment(t, h.SiteManager, s, management.SaveCommands, in)
	if out := h.Execute(t.Context(), first, a, func() bool { return true }); out.State != agent.Success {
		t.Fatal(out)
	}
	if out := h.Execute(t.Context(), second, b, func() bool { t.Fatal("started"); return true }); out.Info != "stale_plan" {
		t.Fatal(out)
	}
	state, e := h.ManagementCommands(t.Context(), s.ID)
	must(t, e)
	if state.Set != 3 || !state.Approved || state.Migration == nil || state.Migration.Limit != 20 || len(state.Commands) != 1 || state.Commands[0].Missing || state.Database != "store" || state.Saved == "" {
		t.Fatalf("%+v", state)
	}
	// After a restore the same set needs the password once more.
	labSQL(t, h.SiteManager, "UPDATE command_sets SET approved=0")
	if state, e = h.ManagementCommands(t.Context(), s.ID); e != nil || state.Approved {
		t.Fatal(state, e)
	}
	applyDeployment(t, h.SiteManager, s, management.SaveCommands, in)
	if state, e = h.ManagementCommands(t.Context(), s.ID); e != nil || !state.Approved || state.Set != 4 {
		t.Fatal(state, e)
	}
	// Without a database of Keelstead there is nothing that it may migrate.
	_, e = h.ChangeSettings(s.Domain, map[string]site.Setting{"DB_HOST": {Value: "db.other.example"}})
	must(t, e)
	if _, _, e = h.ManagementDeployment(t.Context(), s.ID, management.SaveCommands, in); !errors.Is(e, errMigrates) {
		t.Fatal(e)
	}
	set.Migration = nil
	if _, _, e = h.ManagementDeployment(t.Context(), s.ID, management.SaveCommands, in); e != nil {
		t.Fatal(e)
	}
	// A kill after the save finds it, one before finds nothing.
	j, r = reviewDeployment(t, h.SiteManager, s, management.SaveCommands, in)
	h.Execute(t.Context(), j, r, func() bool { return true })
	labSQL(t, h.SiteManager, "UPDATE request_journal SET state='started',result='',finished_at=NULL WHERE id='"+j.ID+"'")
	if out := h.Recover(j); out != (agent.Result{State: agent.Success, Info: "complete"}) {
		t.Fatal(out)
	}
	if out := h.Recover(agent.Job{ID: uuid.NewString(), Operation: j.Operation, Domain: j.Domain, Binding: j.Binding}); out.State != agent.Failed || out.Info != "refused before changes" {
		t.Fatal(out)
	}
}

func TestCommandsNeedSchema(t *testing.T) {
	h := setupHostLab(t, 30)
	id := uuid.NewString()
	if _, out := h.run(t, id, "setup", laravelForm()); out.State != agent.Success {
		t.Fatal(out)
	}
	set := projectSet()
	if _, _, e := h.ManagementDeployment(t.Context(), id, management.SaveCommands, management.Selection{CommandSet: &set}); !errors.Is(e, errNeeds32) {
		t.Fatal(e)
	}
	state, e := h.ManagementCommands(t.Context(), id)
	if e != nil || state.Upgrade != "keelstead inventory upgrade --to=31" || state.Commands == nil || state.Set != 0 {
		t.Fatal(state, e)
	}
}

func TestCommandResults(t *testing.T) {
	h, s := commandsLab(t)
	h.docker.deploy.did = fails(clearLine, ended(7))
	j, r := reviewDeployment(t, h.SiteManager, s, "update", deploying())
	during := ""
	h.docker.deploy.at = func(at, line string) {
		if at == "wait" && line == clearLine {
			list, e := h.ManagementCommandResults(t.Context(), j.ID)
			must(t, e)
			during = list[0].State + " " + list[1].State + " " + list[2].State
		}
	}
	if out := h.Execute(t.Context(), j, r, func() bool { return true }); out.Info != "command_failed" {
		t.Fatal(out)
	}
	if during != "done running waiting" {
		t.Fatal(during)
	}
	list, e := h.ManagementCommandResults(t.Context(), j.ID)
	must(t, e)
	if len(list) != 3 || !list[0].Migration || list[0].State != "done" || *list[0].ExitCode != 0 || list[0].Duration == nil || !strings.HasPrefix(list[0].Output, "ran php glueful") ||
		list[1].State != "command_failed" || *list[1].ExitCode != 7 || list[1].Text != clearLine || strings.Contains(list[1].Output, setupPassword) ||
		list[2].State != "skipped" || list[2].ExitCode != nil || list[2].Output != "" {
		t.Fatalf("%+v", list)
	}
	if list, e = h.ManagementCommandResults(t.Context(), uuid.NewString()); e != nil || list != nil {
		t.Fatal(list, e)
	}
}

// CI brings a version and nothing else. Everybody can see that its commands
// did not run.
func TestCIRunsNoCommands(t *testing.T) {
	h, s := commandsLab(t)
	h.services = func() []Check { return nil }
	g, e := h.BindCI(s.Domain, "local", "SHA256:key")
	must(t, e)
	out, e := h.DeployCI(t.Context(), g, stageRepo+"@"+secondDigest, 1)
	must(t, e)
	if out.Commands != management.CISkipped || h.docker.deploy.started != nil {
		t.Fatal(out, h.docker.deploy.started)
	}
	state, e := h.ManagementCommands(t.Context(), s.ID)
	must(t, e)
	env, e := h.ManagementEnvironment(t.Context(), s.ID)
	must(t, e)
	ci, e := h.ManagementCI(t.Context(), s.ID)
	must(t, e)
	status, e := h.CIStatus(g)
	must(t, e)
	if !state.CISkipped || !env.CISkipped || len(ci.Items) != 1 || ci.Items[0].Code != management.CISkipped || status.Commands != management.CISkipped {
		t.Fatal(state.CISkipped, env.CISkipped, ci, status)
	}
	// A deployment from the dashboard runs them, and the notice ends.
	s = h.closed(t, 2)
	if _, out := h.update(t, s, deploying()); out.State != agent.Success {
		t.Fatal(out)
	}
	if env, e = h.ManagementEnvironment(t.Context(), s.ID); e != nil || env.CISkipped {
		t.Fatal(env.CISkipped, e)
	}
}

func TestCommandSetFromTerminal(t *testing.T) {
	h, s := commandsLab(t)
	set := site.CommandSet{Commands: []site.Command{{Text: "php a", Limit: 5}}}
	p, e := h.PreviewCommandSet(s.Domain, set)
	must(t, e)
	other := site.CommandSet{Commands: []site.Command{{Text: "php b", Limit: 5}}}
	if _, e = h.SaveCommandSet(t.Context(), s.Domain, other, p.Token); e == nil {
		t.Fatal("saved commands that nobody saw")
	}
	n, e := h.SaveCommandSet(t.Context(), s.Domain, set, p.Token)
	must(t, e)
	saved, e := h.CommandSet(s.Domain)
	if e != nil || n != 2 || saved.Number != 2 || !saved.Approved || saved.Commands[0].Text != "php a" {
		t.Fatal(n, saved, e)
	}
	if _, e = h.SaveCommandSet(t.Context(), s.Domain, set, p.Token); e == nil {
		t.Fatal("used one preview twice")
	}
	old := setupHostLab(t, 30)
	s = old.laravel(t)
	if _, e = old.PreviewCommandSet(s.Domain, set); !errors.Is(e, site.CommandsUpgrade) {
		t.Fatal(e)
	}
	if _, e = old.CommandSet(s.Domain); !errors.Is(e, site.CommandsUpgrade) {
		t.Fatal(e)
	}
}

// A site restored on its own brings its commands. They wait for the password,
// and the old site's results never answer for the new one.
func TestRestoredCommandsWait(t *testing.T) {
	src, docker, key := deploymentLabKey(t, 32)
	_, e := src.Create(site.Spec{Domain: stageSource, Type: "docker", Health: "/", Port: 8080})
	must(t, e)
	must(t, src.Authorize(stageSource, stageRepo))
	c, e := src.Launch(t.Context(), stageSource, sourceImage, 0)
	must(t, e)
	must(t, src.Activate(t.Context(), stageSource, c.ID, "local", 0))
	set := site.CommandSet{Commands: []site.Command{{Text: "php glueful cache:clear", Limit: 7}}}
	p, e := src.PreviewCommandSet(stageSource, set)
	must(t, e)
	_, e = src.SaveCommandSet(t.Context(), stageSource, set, p.Token)
	must(t, e)
	r, _, data := openBackup(t, src, key, stageSource)
	path := filepath.Join(t.TempDir(), "site.tar")
	must(t, os.WriteFile(path, data, 0600))
	restore := func(name string) (SiteManager, error) {
		target, _, _ := deploymentLabKey(t, 32)
		target.connect = func() (candidateEngine, error) { return docker, nil }
		run := func(confirm string) (ImportPlan, error) {
			return target.RestoreSite(t.Context(), r.ID, path, name, confirm, strings.NewReader(string(read(t, src.host.key()))))
		}
		plan, e := run("")
		if e == nil {
			_, e = run(plan.Confirmation)
		}
		return target, e
	}
	target, e := restore("copy.test")
	must(t, e)
	s, e := target.recorded("copy.test")
	must(t, e)
	state, e := target.ManagementCommands(t.Context(), s.ID)
	must(t, e)
	if state.Set != 1 || state.Approved || len(state.Commands) != 1 || state.Commands[0].Limit != 7 || state.Commands[0].Text != "php glueful cache:clear" {
		t.Fatalf("%+v", state)
	}
}

// Docker accepted the start, and then nobody finds the container. The command
// may have changed data, so its end is unknown.
func TestCommandVanishes(t *testing.T) {
	h, s := commandsLab(t)
	h.docker.deploy.at = func(at, line string) {
		if at == "start" && line == clearLine {
			clear(h.docker.deploy.runs)
		}
	}
	j, out := h.update(t, s, deploying())
	if out != (agent.Result{State: agent.Failed, Info: "command_unknown"}) || !strings.HasPrefix(h.results(t, j.ID), "0 ok 0, 1 unknown") {
		t.Fatal(out, h.results(t, j.ID))
	}
	h.closed(t, 1)
}

// A command can break the version that waits. It must not go online then.
func TestCommandsBreakTheVersion(t *testing.T) {
	h, s := commandsLab(t)
	port := h.docker.port
	h.docker.deploy.at = func(at, line string) {
		if at == "ended" && line == syncLine {
			h.docker.port++
		}
	}
	j, out := h.update(t, s, deploying())
	h.docker.port = port
	if out != (agent.Result{State: agent.Failed, Info: "readiness_failed"}) || h.results(t, j.ID) != "0 ok 0, 1 ok 0, 2 ok 0" {
		t.Fatal(out, h.results(t, j.ID))
	}
	h.closed(t, 1)

	h, prod, st := stagedLab(t)
	st = h.stageLaunch(t, st, secondDigest)
	applyDeployment(t, h.SiteManager, st, "stage-activate", onStage(st))
	port = h.docker.port
	h.docker.deploy.at = func(at, line string) {
		if at == "ended" && line == syncLine {
			h.docker.port++
		}
	}
	j, r := reviewDeployment(t, h.SiteManager, prod, "stage-promote", management.Selection{})
	out = h.Execute(t.Context(), j, r, func() bool { return true })
	h.docker.port = port
	now, e := h.recorded(prod.Domain)
	must(t, e)
	if out.State != agent.Failed || out.Info != "migrated_not_switched: readiness_failed" || now.Active != prod.Active || now.Candidate.Open() {
		t.Fatal(out, now)
	}
}

// planned counts the commands that still wait for their turn.
func (h *setupHost) planned(t *testing.T) (n int) {
	t.Helper()
	db, err := sql.Open("sqlite", h.host.database())
	must(t, err)
	defer db.Close()
	must(t, db.QueryRow("SELECT count(*) FROM command_steps WHERE state='planned'").Scan(&n))
	return
}

// The migration of production has run and stays, but its new version does not
// get online. The result says so and why, and no command waits for ever.
func TestPromotionStopsAfterMigration(t *testing.T) {
	refused := errors.New("refused")
	cases := []struct {
		name, info, steps string
		set               site.CommandSet
		stop              func(h *setupHost)
		kill              bool
	}{
		{"start", "migrated_not_switched", "0 ok 0, 1 skipped, 2 skipped", projectSet(),
			func(h *setupHost) { h.docker.starting = func() error { return refused } }, false},
		{"memory", "migrated_not_switched: capacity", "0 ok 0, 1 skipped, 2 skipped", projectSet(),
			func(h *setupHost) { h.docker.starting = func() error { return engine.ErrBridgePool } }, false},
		{"route", "migrated_not_switched", "0 ok 0, 1 skipped, 2 skipped", projectSet(),
			func(h *setupHost) {
				h.docker.starting = func() error { h.router.(*testRoutes).reject = func() {}; return nil }
			}, false},
		{"only a migration", "migrated_not_switched", "0 ok 0", site.CommandSet{Migration: projectSet().Migration},
			func(h *setupHost) { h.docker.starting = func() error { return refused } }, false},
		{"killed", "migrated_not_switched", "0 ok 0, 1 skipped, 2 skipped", projectSet(),
			func(h *setupHost) { h.docker.starting = func() error { panic("killed") } }, true},
		{"only a migration, killed", "migrated_not_switched", "0 ok 0", site.CommandSet{Migration: projectSet().Migration},
			func(h *setupHost) { h.docker.starting = func() error { panic("killed") } }, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h, prod, st := stagedLab(t)
			for _, domain := range []string{prod.Domain, st.Domain} {
				h.save(t, domain, c.set)
			}
			st = h.stageLaunch(t, st, secondDigest)
			applyDeployment(t, h.SiteManager, st, "stage-activate", onStage(st))
			j, r := reviewDeployment(t, h.SiteManager, prod, "stage-promote", management.Selection{})
			c.stop(h)
			var out agent.Result
			if c.kill {
				h.killed(t, j, r)
				h.docker.starting = nil
				out = h.Recover(j)
			} else {
				out = h.Execute(t.Context(), j, r, func() bool { return true })
			}
			h.docker.starting = nil
			if out != (agent.Result{State: agent.Failed, Info: c.info}) || h.Recover(j) != out || h.results(t, j.ID) != c.steps || h.planned(t) != 0 {
				t.Fatalf("%+v %q", out, h.results(t, j.ID))
			}
			now, err := h.recorded(prod.Domain)
			must(t, err)
			if now.Active != prod.Active || now.Revision != prod.Revision || now.Candidate.Open() {
				t.Fatalf("%+v", now)
			}
			receipt, err := h.ManagementSafety(t.Context(), j.ID)
			if must(t, err); receipt == "" {
				t.Fatal("no backup named")
			}
			if list := h.finished(t, now, "stage-promote", management.Selection{}); !slices.Equal(list, []int{0}) {
				t.Fatal("the migration ended well", list)
			}
			applyDeployment(t, h.SiteManager, now, "stage-promote", management.Selection{})
			// Also what an older program or a killed terminal left.
			labSQL(t, h.SiteManager, "UPDATE command_steps SET state='planned' WHERE state='skipped'")
			must(t, h.Reconcile(t.Context()))
			if h.planned(t) != 0 {
				t.Fatal("site reconcile left commands planned")
			}
		})
	}
}

// An agent that is told to stop finishes what it started. The command is
// neither ended nor left without a result.
func TestCommandSurvivesCancel(t *testing.T) {
	h, s := commandsLab(t)
	ctx, cancel := context.WithCancel(t.Context())
	h.docker.deploy.at = func(at, line string) {
		if at == "wait" && line == clearLine {
			cancel()
		}
	}
	j, r := reviewDeployment(t, h.SiteManager, s, "update", deploying())
	h.Execute(ctx, j, r, func() bool { return true })
	if got := h.results(t, j.ID); !strings.HasPrefix(got, "0 ok 0, 1 ok 0") {
		t.Fatal(got)
	}
}

// Another root folder of the version that is online is not a new version.
func TestFolderChangeRunsNoCommands(t *testing.T) {
	h, _, st := stagedLab(t)
	st = h.stageLaunch(t, st, secondDigest)
	st = applyDeployment(t, h.SiteManager, st, "stage-activate", onStage(st))
	h.docker.deploy.started = nil
	st = applyDeployment(t, h.SiteManager, st, "stage-root", management.Selection{Folder: choose("web")})
	p, _, e := h.ManagementDeployment(t.Context(), st.ID, "stage-activate", onStage(st))
	must(t, e)
	if len(p.Commands) != 0 {
		t.Fatal("offers commands", p.Commands)
	}
	revision := st.Revision
	st = applyDeployment(t, h.SiteManager, st, "stage-activate", onStage(st))
	if st.Revision != revision+1 || st.Active.Folder != "web" || h.docker.deploy.started != nil {
		t.Fatal(st.Revision, st.Active.Folder, h.docker.deploy.started)
	}
}

// Nor is the same version on another port.
func TestPortChangeRunsNoCommands(t *testing.T) {
	h, _, st := stagedLab(t)
	st = h.stageLaunch(t, st, secondDigest)
	st = applyDeployment(t, h.SiteManager, st, "stage-activate", onStage(st))
	h.docker.deploy.started = nil
	st = applyDeployment(t, h.SiteManager, st, "stage-launch", management.Selection{Digest: secondDigest, Port: 3000})
	p, _, e := h.ManagementDeployment(t.Context(), st.ID, "stage-activate", onStage(st))
	must(t, e)
	if len(p.Commands) != 0 {
		t.Fatal("offers commands", p.Commands)
	}
	st = applyDeployment(t, h.SiteManager, st, "stage-activate", onStage(st))
	if st.Port != 3000 || h.docker.deploy.started != nil {
		t.Fatal(st.Port, h.docker.deploy.started)
	}
}

// What changed between two commands was not part of the review.
func TestCommandsStopAfterAnotherChange(t *testing.T) {
	change := func(h *setupHost) {
		h.docker.deploy.did = func(line string) engine.CommandResult {
			if line == clearLine {
				labSQL(t, h.SiteManager, "UPDATE sites SET config=config+1")
			}
			return ended(0)
		}
	}
	h, s := commandsLab(t)
	change(h)
	j, out := h.update(t, s, deploying())
	if out.State != agent.Failed || out.Info != "stale_plan" || h.results(t, j.ID) != "0 ok 0, 1 ok 0, 2 skipped" {
		t.Fatal(out, h.results(t, j.ID))
	}
	h = setupHostLab(t, 32)
	change(h)
	j, out = h.run(t, uuid.NewString(), "setup", commandsForm())
	if out.State != agent.Failed || out.Info != "stale_plan" || h.results(t, j.ID) != "0 ok 0, 1 ok 0, 2 skipped" {
		t.Fatal(out, h.results(t, j.ID))
	}
}

// Staging works on copies, but a migration that failed or that nobody saw end
// may have changed them halfway. Only the password repeats it.
func TestStagingRepeatsMigrationWithPassword(t *testing.T) {
	for name, end := range map[string]engine.CommandResult{"failed": ended(1), "unknown": {State: engine.CommandMissing, Code: -1}} {
		h, _, st := stagedLab(t)
		st = h.stageLaunch(t, st, secondDigest)
		plan := func() management.DeploymentPlan {
			p, _, e := h.ManagementDeployment(t.Context(), st.ID, "stage-activate", onStage(st))
			must(t, e)
			return p
		}
		if p := plan(); p.RetryMigration || p.Migrate || len(management.Requires(p)) != 0 {
			t.Fatal(name, "a first migration", p.RetryMigration, p.Migrate, management.Requires(p))
		}
		h.docker.deploy.did = fails(migrateLine, end)
		j, r := reviewDeployment(t, h.SiteManager, st, "stage-activate", onStage(st))
		if out := h.Execute(t.Context(), j, r, func() bool { return true }); out.State != agent.Failed {
			t.Fatal(name, out)
		}
		h.docker.deploy.did = nil
		st, _ = h.recorded(st.Domain)
		st = h.stageLaunch(t, st, secondDigest)
		p := plan()
		if !p.RetryMigration || !p.Migrate || !slices.Equal(management.Requires(p), []string{"password"}) {
			t.Fatal(name, p.RetryMigration, p.Migrate, management.Requires(p))
		}
		if !(management.Verification{Environment: st.ID, Operation: "stage-activate", Plan: p.Plan}).Valid() {
			t.Fatal("nobody can enter the password for it")
		}
		// Without the migration there is nothing to repeat.
		p, _, e := h.ManagementDeployment(t.Context(), st.ID, "stage-activate", onStage(st, 0))
		must(t, e)
		if p.Migrate || len(management.Requires(p)) != 0 {
			t.Fatal(name, p.Migrate, management.Requires(p))
		}
	}
}

// The request of an activation or a promotion can be cancelled at any moment.
// A command that runs goes on, those after it run, and the checked version is
// not thrown away.
func TestActivationSurvivesCancel(t *testing.T) {
	for _, op := range []string{"stage-activate", "stage-promote"} {
		for _, line := range []string{clearLine, syncLine} {
			h, prod, st := stagedLab(t)
			st = h.stageLaunch(t, st, secondDigest)
			s, in := st, onStage(st)
			if op == "stage-promote" {
				applyDeployment(t, h.SiteManager, st, "stage-activate", onStage(st))
				s, in = prod, management.Selection{}
			}
			ctx, cancel := context.WithCancel(t.Context())
			h.docker.deploy.at = func(at, l string) {
				if at == "wait" && l == line {
					cancel()
				}
			}
			j, r := reviewDeployment(t, h.SiteManager, s, op, in)
			out := h.Execute(ctx, j, r, func() bool { return true })
			if ctx.Err() == nil {
				t.Fatal("not cancelled")
			}
			if got := h.results(t, j.ID); got != "0 ok 0, 1 ok 0, 2 ok 0" {
				t.Fatal(op, line, got, out)
			}
			now, e := h.recorded(s.Domain)
			must(t, e)
			if now.Revision != s.Revision+1 && !now.Candidate.Open() {
				t.Fatal(op, line, "lost a version whose commands ended well", out)
			}
		}
	}
}
