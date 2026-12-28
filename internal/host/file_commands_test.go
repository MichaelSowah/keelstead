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

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

const (
	configLine = "php artisan config:cache"
	viewLine   = "php artisan view:cache"
)

// laravel makes the engine do what Laravel's own commands do: config:cache
// writes every variable that it sees into a file of the version.
func laravel(t *testing.T, d *setupDocker) {
	d.deploy.inside = func(r *labRun) engine.CommandResult {
		t.Helper()
		if r.Use != filesUse || r.Network {
			t.Errorf("%+v", r.CommandRun)
		}
		list, err := r.site.Candidate.SavedContents()
		must(t, err)
		for _, m := range list.Mounts {
			if m.Target == "/app/bootstrap/cache" && r.line() == configLine {
				must(t, os.WriteFile(filepath.Join(m.Source, "config.php"), []byte(strings.Join(r.env.Values, "\n")), 0600))
			}
			if m.Target == "/app/storage" {
				must(t, os.WriteFile(filepath.Join(m.Source, "touched"), []byte(r.line()), 0600))
			}
		}
		return ended(0)
	}
}

// makingFiles calls do once for each run of the commands that create files, inside
// the first one. That one fails if do returns an error.
func (h *setupHost) makingFiles(t *testing.T, do func(run fileRun, until time.Time) error) {
	h.docker.deploy.inside = func(r *labRun) engine.CommandResult {
		list, err := r.site.Candidate.Tree.FileCommands()
		if r.Use == filesUse && err == nil && slices.Equal(r.Args, list[0].Words) {
			run := fileRun{site: r.site, env: r.env, commands: list}
			db, err := sql.Open("sqlite", h.host.database())
			must(t, err)
			defer db.Close()
			must(t, db.QueryRow("SELECT job_id FROM file_command_runs WHERE id=?", r.ID).Scan(&run.job))
			if do(run, r.until) != nil {
				return ended(1)
			}
		}
		return ended(0)
	}
}

func (h *filesLab) runs(job string) (out []inventory.FileRun) {
	h.t.Helper()
	must(h.t, h.withInventory(false, func(db *inventory.Store, _ inventory.Server) (err error) {
		out, err = db.FileRuns(job)
		return
	}))
	return
}

func (h *filesLab) started() []string {
	out := h.docker.deploy.started
	h.docker.deploy.started = nil
	return out
}

// The commands run in a container like that of a migration, but without its
// rights, and leave their output, an end and no container.
func TestFileCommandsRun(t *testing.T) {
	h := newFilesLab(t)
	laravel(t, h.docker)
	_, err := h.ChangeSettings(h.domain, map[string]site.Setting{"APP_NAME": {Value: "store"}, "API_TOKEN": {Value: "hidden-token", Secret: true}})
	must(t, err)
	r := commitOf(t, h.SiteManager, "one")
	r.Tree.Commands = cacheCommands
	s := h.deploy(r)
	if got := h.started(); !slices.Equal(got, []string{configLine, viewLine}) || len(h.docker.deploy.runs) != 0 {
		t.Fatal(got, h.docker.deploy.runs)
	}
	if got := string(read(t, filepath.Join(h.mount(s.Active, "/app/bootstrap/cache"), "config.php"))); !strings.Contains(got, "APP_NAME=store") {
		t.Fatal(got)
	}
	runs := h.runs(s.Active.ID)
	if len(runs) != 2 {
		t.Fatalf("%+v", runs)
	}
	for i, r := range runs {
		if r.Number != i+1 || r.State != inventory.StepOK || r.Exit == nil || *r.Exit != 0 || r.Folders != s.Active.Tree.Key || r.Finished == "" || r.Output != "" {
			t.Fatalf("%+v", r)
		}
	}
	// Only a run that failed keeps what the commands printed, without secrets.
	inside := h.docker.deploy.inside
	h.docker.deploy.inside = func(r *labRun) engine.CommandResult {
		if end := inside(r); r.line() != viewLine {
			return end
		}
		return ended(3)
	}
	var failed string
	h.docker.deploy.at = func(string, string) { failed = h.now().Candidate.ID }
	r = commitOf(t, h.SiteManager, "two")
	r.Tree.Commands = cacheCommands
	if _, err = h.launch(r); !errors.Is(err, agent.Refusal(site.FilesCommand)) {
		t.Fatal(err)
	}
	h.docker.deploy.at = nil
	if runs = h.runs(failed); len(runs) != 2 || runs[0].State != inventory.StepOK || runs[1].State != inventory.StepFailed {
		t.Fatalf("%+v", runs)
	}
	for _, r := range runs {
		if !strings.Contains(r.Output, "ran "+r.Command) || !strings.Contains(r.Output, "[redacted]") || strings.Contains(r.Output, "hidden-token") {
			t.Fatalf("%+v", r)
		}
	}
	// It is no command of a deployment, which would make the folders the site's.
	must(t, h.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
		v, err := db.RequestVersion("")
		if len(v.Steps) != 0 {
			t.Error(v)
		}
		return err
	}))
}

// Every end that is not good stops the start, leaves the version that is online
// where it is, and says why.
func TestFileCommandsFail(t *testing.T) {
	done := engine.CommandResult{State: engine.CommandDone, Code: 0, TimedOut: true}
	for name, c := range map[string]struct {
		change func(*filesLab, *engine.CommandResult)
		state  string
		exit   int
	}{
		"a failure":              {func(_ *filesLab, r *engine.CommandResult) { *r = ended(3) }, inventory.StepFailed, 3},
		"no time left":           {func(_ *filesLab, r *engine.CommandResult) { *r = done }, inventory.StepTimedOut, 124},
		"removed by somebody":    {func(_ *filesLab, r *engine.CommandResult) { r.State, r.Code = engine.CommandMissing, -1 }, inventory.StepUnknown, -1},
		"it never started":       {func(_ *filesLab, r *engine.CommandResult) { r.State, r.Code = engine.CommandCreated, -1 }, inventory.StepFailed, -1},
		"no program":             {func(h *filesLab, _ *engine.CommandResult) { h.docker.deploy.missing = "php" }, inventory.StepMissing, -1},
		"Docker does not answer": {func(h *filesLab, _ *engine.CommandResult) { h.docker.deploy.lost = errors.New("no answer") }, inventory.StepUnknown, -1},
	} {
		t.Run(name, func(t *testing.T) {
			h := newFilesLab(t)
			first := h.deploy(commitOf(t, h.SiteManager, "one"))
			var job string
			h.docker.deploy.inside = func(r *labRun) engine.CommandResult {
				end := ended(0)
				if r.line() == viewLine {
					t.Error("went on")
				}
				c.change(h, &end)
				return end
			}
			h.docker.deploy.at = func(step, line string) {
				if step == "create" {
					job = h.now().Candidate.ID
					if name == "Docker does not answer" || name == "no program" {
						var end engine.CommandResult
						c.change(h, &end)
					}
				}
			}
			r := commitOf(t, h.SiteManager, "two")
			r.Tree.Commands = cacheCommands
			creates := h.docker.creates
			_, err := h.launch(r)
			if !errors.Is(err, agent.Refusal(site.FilesCommand)) || !strings.Contains(err.Error(), "command 1") {
				t.Fatal(err)
			}
			if h.docker.deploy.lost != nil {
				// Nor can the container of the version be removed until it does.
				h.docker.deploy.lost = nil
				must(t, h.Reconcile(t.Context()))
			}
			h.docker.deploy.at = nil
			if s := h.now(); s.Active != first.Active || s.Candidate.Open() || h.docker.creates != creates {
				t.Fatal(s.Candidate)
			}
			runs := h.runs(job)
			if len(runs) != 2 || runs[0].State != c.state || runs[1].State != inventory.StepSkipped || (runs[0].Exit == nil) != (c.exit < 0) || c.exit >= 0 && *runs[0].Exit != c.exit {
				t.Fatalf("%+v", runs)
			}
			// The next start makes the folders again and uses nothing of this one.
			if entries, _ := os.ReadDir(filepath.Join(h.host.sites, first.ID, first.ID, madeFolders, "x")); len(entries) != 0 {
				t.Fatal(entries)
			}
			h.docker.deploy.missing = ""
			laravel(t, h.docker)
			h.started()
			s := h.deploy(r)
			if got := h.started(); !slices.Equal(got, []string{configLine, viewLine}) {
				t.Fatal(got)
			}
			if _, err := os.Lstat(filepath.Join(h.mount(s.Active, "/app/bootstrap/cache"), "config.php")); err != nil || len(h.docker.deploy.runs) != 0 {
				t.Fatal(err, h.docker.deploy.runs)
			}
		})
	}
}

// Whoever waits for the start can give up, and the agent can be killed. Nothing
// of the old commands may write into the folders that are made next.
func TestFileCommandsStop(t *testing.T) {
	h := newFilesLab(t)
	r := commitOf(t, h.SiteManager, "one")
	r.Tree.Commands = cacheCommands
	var job string
	stopped := false
	ctx, cancel := context.WithCancel(t.Context())
	h.docker.deploy.at = func(step, _ string) {
		stopped = stopped || step == "stop"
		if step == "wait" {
			job = h.now().Candidate.ID
			cancel()
		}
	}
	err := h.updateSite(t.Context(), h.domain, false, func(db *inventory.Store, s site.Site) error {
		_, e := h.launchPrivate(ctx, db, s, r, 0, "")
		return e
	})
	if err == nil || !stopped || len(h.docker.deploy.runs) != 0 || h.now().Candidate.Open() {
		t.Fatal(err, h.docker.deploy.runs)
	}
	if runs := h.runs(job); len(runs) != 2 || runs[0].State != inventory.StepUnknown {
		t.Fatalf("%+v", runs)
	}

	h.docker.deploy.at = func(step, _ string) {
		if step == "wait" {
			job = h.now().Candidate.ID
			panic("killed")
		}
	}
	func() {
		defer func() { _ = recover() }()
		_, _ = h.launch(r)
	}()
	h.docker.deploy.at = nil
	if len(h.docker.deploy.runs) != 1 {
		t.Fatal(h.docker.deploy.runs)
	}
	must(t, h.Reconcile(t.Context()))
	if len(h.docker.deploy.runs) != 0 || h.now().Candidate.Open() {
		t.Fatal("left a command", h.docker.deploy.runs)
	}
	if runs := h.runs(job); len(runs) != 2 || runs[0].State != inventory.StepUnknown || runs[1].State != inventory.StepSkipped {
		t.Fatalf("%+v", runs)
	}

	// One that could not be stopped ends before the folders are made anew, and
	// so does nothing else on this server.
	s := h.now()
	h.docker.deploy.runs = map[string]*labRun{
		"left":  {CommandRun: engine.CommandRun{ID: "left", Use: filesUse, Args: []string{"php"}}, site: s},
		"other": {CommandRun: engine.CommandRun{ID: "other", Use: filesUse, Args: []string{"php"}}, site: site.Site{ID: "another"}},
		"cron":  {CommandRun: engine.CommandRun{ID: "cron", Use: "cron", Args: []string{"php"}}, site: s},
	}
	h.docker.deploy.at = func(step, id string) {
		if _, err := os.Lstat(filepath.Join(h.host.sites, s.ID, s.ID, madeFolders, "stay")); step == "end" && err != nil {
			t.Error("made the folders first")
		}
	}
	must(t, os.RemoveAll(filepath.Join(h.host.sites, s.ID, s.ID, madeFolders)))
	must(t, os.MkdirAll(filepath.Join(h.host.sites, s.ID, s.ID, madeFolders, unmade+"x"), 0700))
	must(t, os.Mkdir(filepath.Join(h.host.sites, s.ID, s.ID, madeFolders, "stay"), 0700))
	_, err = h.launch(r)
	must(t, err)
	if h.docker.deploy.runs["left"] != nil || h.docker.deploy.runs["other"] == nil || h.docker.deploy.runs["cron"] == nil {
		t.Fatal(h.docker.deploy.runs)
	}
}

// Each line of the table in the plan, with a cache that holds the variables. A
// folder that is used again has the values that the version gets, and so has one
// that is made.
func TestWhenFileCommandsRun(t *testing.T) {
	h := newFilesLab(t)
	laravel(t, h.docker)
	version := func(page string) site.Release {
		r := commitOf(t, h.SiteManager, page)
		r.Tree.Commands = cacheCommands
		return r
	}
	set := func(value string) {
		t.Helper()
		_, err := h.ChangeSettings(h.domain, map[string]site.Setting{"APP_NAME": {Value: value}})
		must(t, err)
	}
	// cache says what the version that is online reads.
	cache := func(name, want string, ran bool) {
		t.Helper()
		got := string(read(t, filepath.Join(h.mount(h.now().Active, "/app/bootstrap/cache"), "config.php")))
		if !strings.Contains(got, want) {
			t.Error(name, "has an old value", got)
		}
		if n := len(h.started()); n != 0 != ran {
			t.Error(name, "ran", n)
		}
	}
	ctx := t.Context()
	set("one")
	one := h.deploy(version("one"))
	cache("the first start", "APP_NAME=one", true)
	must(t, h.Lifecycle(ctx, h.domain, "restart", 1))
	cache("a restart", "APP_NAME=one", false)
	must(t, h.Lifecycle(ctx, h.domain, "stop", 2))
	must(t, h.Lifecycle(ctx, h.domain, "start", 2))
	cache("a stop and a start", "APP_NAME=one", false)
	must(t, h.ChangeRuntime(ctx, h.domain, site.Serving{MemoryMiB: 300, Port: 9090, Health: "/up"}, true, 2))
	cache("another memory limit, port and health path", "APP_NAME=one", false)
	h.deploy(version("two"))
	cache("a deployment", "APP_NAME=one", true)
	must(t, h.Rollback(ctx, h.domain, 4))
	cache("a rollback", "APP_NAME=one", false)
	set("three")
	must(t, h.Lifecycle(ctx, h.domain, "restart", 5))
	cache("a changed variable", "APP_NAME=three", true)
	must(t, h.Rollback(ctx, h.domain, 6))
	cache("a rollback with changed variables", "APP_NAME=three", true)
	r := version("one")
	r.Image = stageRepo + "@" + secondDigest
	h.deploy(r)
	cache("a newer PHP image", "APP_NAME=three", true)

	// A rollback runs what was saved with the old version.
	r = version("four")
	r.Tree.Commands = site.EncodeCommands([]site.Command{{Text: configLine, Limit: 1}, {Text: "php artisan route:cache", Limit: 1}})
	h.deploy(r)
	h.started()
	h.deploy(version("five"))
	h.started()
	must(t, os.RemoveAll(filepath.Join(h.host.sites, one.ID, one.ID, madeFolders)))
	must(t, h.Rollback(ctx, h.domain, h.now().Revision))
	if got := h.started(); !slices.Equal(got, []string{configLine, "php artisan route:cache"}) {
		t.Fatal(got)
	}

	// With a command that fails, each of them leaves the site as it is.
	h.docker.deploy.inside = nil
	h.docker.deploy.did = fails(configLine, ended(1))
	for name, start := range map[string]func(s site.Site) error{
		"restart":  func(s site.Site) error { return h.Lifecycle(ctx, h.domain, "restart", s.Revision) },
		"rollback": func(s site.Site) error { return h.Rollback(ctx, h.domain, s.Revision) },
		"port": func(s site.Site) error {
			return h.ChangeRuntime(ctx, h.domain, site.Serving{Port: 7070}, true, s.Revision)
		},
		"deploy": func(site.Site) error { _, err := h.launch(version("six")); return err },
	} {
		set(fmt.Sprint(name, time.Now().UnixNano()))
		if name == "rollback" {
			// It keeps the variables of the version that is online.
			must(t, os.RemoveAll(filepath.Join(h.host.sites, one.ID, one.ID, madeFolders)))
		}
		before := h.now()
		if err := start(before); !errors.Is(err, agent.Refusal(site.FilesCommand)) {
			t.Error(name, err)
		}
		if s := h.now(); s.Active != before.Active || s.Revision != before.Revision || s.Candidate.Open() {
			t.Error(name, "changed the site")
		}
	}
}

// Laravel's cache holds the password of the database and the address of the
// site. Whatever changes one of them makes the cache anew.
func TestCachesFollowTheSite(t *testing.T) {
	ownFolders(t)
	cached := func(h *setupHost, s site.Site) string {
		t.Helper()
		lab := &filesLab{h, t, s.Domain}
		return string(read(t, filepath.Join(lab.mount(s.Active, "/app/bootstrap/cache"), "config.php")))
	}
	online := func(h *setupHost, s site.Site) site.Site {
		t.Helper()
		laravel(t, h.docker)
		r := commitOf(t, h.SiteManager, "one")
		r.Image = s.Active.Image
		h.madeFromFiles(t, s, r)
		r.Tree.Commands = cacheCommands
		lab := &filesLab{h, t, s.Domain}
		c, err := lab.launch(r)
		must(t, err)
		must(t, h.Activate(t.Context(), s.Domain, c.ID, s.Mode, s.Revision))
		return lab.now()
	}
	h, routes, s := moveLabAt(t, 33)
	s = online(h, s)
	old := h.password(t, s, false)
	if got := cached(h, s); !strings.Contains(got, old) || !strings.Contains(got, "https://"+oldMain) {
		t.Fatal(got)
	}
	must(t, h.ChangeApplicationPassword(t.Context(), s.Domain, s.Database.Name))
	s = byID(t, h.SiteManager, s.ID)
	if got := cached(h, s); strings.Contains(got, old) || !strings.Contains(got, h.password(t, s, false)) {
		t.Fatal("the cache has the old password")
	}
	s = routes.done(t, h.SiteManager, s, management.ChangeMainName, named("", newMain))
	if got := cached(h, s); !strings.Contains(got, "https://"+newMain) || strings.Contains(got, "https://"+oldMain) {
		t.Fatal("the cache has the old address", got)
	}

	h, public, private := privateSiteAt(t, 33, laravelForm())
	private = online(h, private)
	if _, out := h.publish(t, private, publicName); out.State != agent.Success {
		t.Fatal(out)
	}
	s = byID(t, h.SiteManager, private.ID)
	if got := cached(h, s); !strings.Contains(got, "APP_URL=https://"+publicName) || !strings.Contains(public.served(t), publicName) {
		t.Fatal("the cache has the private address", got)
	}
}

// One password saves these commands with the others of the site. The page shows
// both, and the result of a request shows what they did.
func TestSaveFileCommands(t *testing.T) {
	ownFolders(t)
	h, s := commandsLabAt(t, 33)
	lines := []site.Command{{Text: configLine, Limit: 5}, {Text: `php "two words"`, Limit: 30}}
	set := site.CommandSet{Commands: []site.Command{{Text: "php glueful cache:clear", Limit: 5}}, Files: lines}
	in := management.Selection{CommandSet: &set}
	if state, err := h.ManagementCommands(t.Context(), s.ID); err != nil || state.Files != nil {
		t.Fatal(state, err)
	}
	// This site runs finished images.
	var code agent.Refusal
	if _, _, err := h.ManagementDeployment(t.Context(), s.ID, management.SaveCommands, in); !errors.As(err, &code) || code != "files_image" {
		t.Fatal(err)
	}
	if _, err := h.PreviewCommandSet(s.Domain, set); !errors.Is(err, site.FilesImage) {
		t.Fatal(err)
	}
	r := commitOf(t, h.SiteManager, "one")
	h.madeFromFiles(t, s, r)
	s = byID(t, h.SiteManager, s.ID)
	state, err := h.ManagementCommands(t.Context(), s.ID)
	if err != nil || state.Files == nil || len(state.Files) != 0 {
		t.Fatal(state, err)
	}
	p, _, err := h.ManagementDeployment(t.Context(), s.ID, management.SaveCommands, in)
	must(t, err)
	if !slices.Equal(management.Requires(p), []string{"password"}) || len(p.Commands) != 3 || !p.Commands[0].File || p.Commands[0].Position != 1 ||
		!p.Commands[1].File || !slices.Equal(p.Commands[1].Words, []string{"php", "two words"}) || p.Commands[2].File || p.Commands[2].Position != 1 {
		t.Fatalf("%+v", p.Commands)
	}
	applyDeployment(t, h.SiteManager, s, management.SaveCommands, in)
	if state, err = h.ManagementCommands(t.Context(), s.ID); err != nil || !state.Approved || len(state.Files) != 2 || state.Files[1].Limit != 30 || len(state.Commands) != 1 {
		t.Fatalf("%+v %v", state, err)
	}
	if h.docker.deploy.started != nil {
		t.Fatal("saving ran", h.docker.deploy.started)
	}
	// Whoever does not name them approves them as they are, and sees them.
	set.Files = nil
	if p, _, err = h.ManagementDeployment(t.Context(), s.ID, management.SaveCommands, in); err != nil || len(p.Commands) != 3 {
		t.Fatal(p.Commands, err)
	}
	labSQL(t, h.SiteManager, "UPDATE command_sets SET approved=0;UPDATE file_command_sets SET approved=0")
	if state, err = h.ManagementCommands(t.Context(), s.ID); err != nil || state.Approved {
		t.Fatal(state, err)
	}
	applyDeployment(t, h.SiteManager, s, management.SaveCommands, in)
	if state, err = h.ManagementCommands(t.Context(), s.ID); err != nil || !state.Approved || len(state.Files) != 2 {
		t.Fatalf("%+v %v", state, err)
	}
	// After a deploy command the folders belong to the site, so this one starts
	// anew and a changed variable makes its caches again.
	r.Image, r.Tree.Commands = s.Active.Image, site.EncodeCommands(lines)
	lab := &filesLab{h, t, s.Domain}
	c, err := lab.launch(r)
	must(t, err)
	must(t, h.Activate(t.Context(), s.Domain, c.ID, s.Mode, s.Revision))
	if _, err = h.ChangeSettings(s.Domain, map[string]site.Setting{"APP_NAME": {Value: "new"}}); err != nil {
		t.Fatal(err)
	}
	s = lab.now()
	h.docker.deploy.inside = func(r *labRun) engine.CommandResult { return ended(3) }
	j, q := reviewDeployment(t, h.SiteManager, s, "restart", management.Selection{})
	out := h.Execute(t.Context(), j, q, func() bool { return true })
	results, err := h.ManagementCommandResults(t.Context(), j.ID)
	if err != nil || out.State != agent.Failed || out.Info != string(site.FilesCommand) || len(results) != 2 {
		t.Fatalf("%+v %+v %v", out, results, err)
	}
	for i, r := range results {
		if !r.File || r.Position != i+1 || r.Text != lines[i].Text {
			t.Fatalf("%+v", r)
		}
	}
	if r := results[0]; r.State != "command_failed" || r.ExitCode == nil || *r.ExitCode != 3 || r.StartedAt == "" || r.Duration == nil || !strings.Contains(r.Output, "ran "+configLine) || results[1].State != "skipped" {
		t.Fatalf("%+v", results)
	}
	if lab.now().Active.ID != s.Active.ID {
		t.Fatal("another version is online")
	}
}

// The migration and the commands that change data run once with a new version. A
// start of an older one runs at most the commands that create files.
func TestDataCommandsStayOut(t *testing.T) {
	ownFolders(t)
	h, s := commandsLabAt(t, 33)
	r := commitOf(t, h.SiteManager, "one")
	h.madeFromFiles(t, s, r)
	lab := &filesLab{h, t, s.Domain}
	set := site.CommandSet{Migration: &site.Command{Text: migrateLine, Limit: 5}, Commands: []site.Command{{Text: clearLine, Limit: 5}}, Files: []site.Command{{Text: configLine, Limit: 5}}}
	applyDeployment(t, h.SiteManager, lab.now(), management.SaveCommands, management.Selection{CommandSet: &set})
	must(t, h.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
		_, commands, err := nextTree(db, lab.now())
		if err != nil || commands != site.EncodeCommands(set.Files) {
			t.Error(commands, err)
		}
		r.Tree.Commands = commands
		return nil
	}))
	r.Image = lab.now().Active.Image
	two := commitOf(t, h.SiteManager, "two")
	two.Image, two.Tree.Commands = r.Image, r.Tree.Commands
	lab.deploy(r)
	lab.deploy(two)
	lab.started()
	again := func(name string, start func(s site.Site) error) {
		t.Helper()
		must(t, os.RemoveAll(filepath.Join(h.host.sites, s.ApplicationID, s.ID, madeFolders)))
		must(t, start(lab.now()))
		if got := lab.started(); !slices.Equal(got, []string{configLine}) {
			t.Error(name, got)
		}
	}
	again("rollback", func(s site.Site) error { return h.Rollback(t.Context(), s.Domain, s.Revision) })
	again("restart", func(s site.Site) error { return h.Lifecycle(t.Context(), s.Domain, "restart", s.Revision) })
	// After a restore the saved ones need their password first.
	labSQL(t, h.SiteManager, "UPDATE command_sets SET approved=0;UPDATE file_command_sets SET approved=0")
	must(t, h.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
		if _, _, err := nextTree(db, lab.now()); !errors.Is(err, errUnapproved) {
			t.Error(err)
		}
		return nil
	}))
}
