// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

func cached(t *testing.T, m SiteManager, id string) management.CacheState {
	t.Helper()
	out, err := m.ManagementCache(t.Context(), id)
	must(t, err)
	return out
}

func caching(now management.CacheState, lifetime, command string, excluded ...string) management.Selection {
	c := management.CacheChange{State: now.State, Engine: management.NoCacheEngine, Lifetime: lifetime, Excluded: excluded}
	if command != "" {
		c.Engine, c.Command = management.AppCacheEngine, &site.Command{Text: command, Limit: 5}
	}
	return management.Selection{Cache: &c}
}

func reviewCache(t *testing.T, m SiteManager, s site.Site, in management.Selection) (management.DeploymentPlan, error) {
	t.Helper()
	p, _, err := m.ManagementDeployment(t.Context(), s.ID, management.SaveCache, in)
	return p, err
}

func TestCachePolicy(t *testing.T) {
	m, lab, s := newDraftLabAt(t, 35)
	now := cached(t, m, s.ID)
	if now.Saved.Engine != "Disabled" || now.Saved.Lifetime != "Off" || !now.Container || now.Saved.Command != nil || now.Run != nil {
		t.Fatalf("%+v", now)
	}
	// Somebody works on the Routing tab at the same time.
	d := lab.state(t, m, s.ID).Document
	d.Forward = true
	draft, err := save(t, m, s.ID, 0, d)
	must(t, err)

	p, err := reviewCache(t, m, s, caching(now, "1 week", "", "/downloads/"))
	if err != nil || len(management.Requires(p)) != 0 || !p.Reload || len(p.Changes) != 2 || !strings.Contains(strings.Join(p.Lines, "\n"), "max-age=604800") {
		t.Fatalf("%+v %v", p, err)
	}
	s = applyDeployment(t, m, s, management.SaveCache, caching(now, "1 week", "", "/downloads/"))
	loads := lab.reloads

	// The command changes no line of the Caddyfile, and needs the password.
	now = cached(t, m, s.ID)
	in := caching(now, "1 week", "php artisan cache:clear", "/downloads/")
	p, err = reviewCache(t, m, s, in)
	if err != nil || !slices.Equal(management.Requires(p), []string{"password"}) || p.Reload || len(p.Commands) != 1 || len(p.Commands[0].Words) != 3 {
		t.Fatalf("%+v %v", p, err)
	}
	s = applyDeployment(t, m, s, management.SaveCache, in)
	if _, err = reviewCache(t, m, s, caching(now, "Off", "")); !errors.Is(err, agent.Refusal("stale_plan")) {
		t.Fatal("an old page", err)
	}
	now = cached(t, m, s.ID)
	if now.Saved.Engine != "Application" || !now.Approved || now.Saved.Command.Text != "php artisan cache:clear" || now.Saved.Command.Limit != 5 || !slices.Equal(now.Saved.Excluded, []string{"/downloads/"}) || lab.reloads > loads+1 {
		t.Fatalf("%d %+v", lab.reloads-loads, now)
	}
	// The same command again needs none.
	p, err = reviewCache(t, m, s, caching(now, "1 day", "php artisan cache:clear", "/downloads/"))
	if err != nil || len(management.Requires(p)) != 0 || len(p.Commands) != 0 {
		t.Fatalf("%+v %v", p, err)
	}

	// The draft has the new lifetime, and applying it keeps the command.
	state := lab.state(t, m, s.ID)
	if state.Draft.Document == nil || state.Draft.Document.AssetCache != "1 week" || !state.Draft.Document.Forward {
		t.Fatalf("%+v", state.Draft)
	}
	s = applyDeployment(t, m, s, management.RoutingApply, management.Selection{RoutingDraft: state.Draft.Number})
	if c := clearOf(s); c == nil || !c.Approved || !s.Route.Rules.ForwardedServer || draft.Number == state.Draft.Number {
		t.Fatalf("%+v", s.Route.Rules)
	}

	now = cached(t, m, s.ID)
	for name, in := range map[string]management.Selection{
		"nothing":     caching(now, "1 week", "php artisan cache:clear", "/downloads/"),
		"a path":      caching(now, "1 week", "php artisan cache:clear", "downloads"),
		"a wildcard":  caching(now, "1 week", "php artisan cache:clear", "/a*"),
		"a quote":     caching(now, "1 week", `php "artisan`),
		"a pipe only": caching(now, "1 week", "   "),
	} {
		if _, err = reviewCache(t, m, s, in); err == nil {
			t.Error("accepted", name)
		}
	}
	s = applyDeployment(t, m, s, management.SaveCache, caching(now, "Off", ""))
	if clearOf(s) != nil || s.Route.Rules.Assets != nil {
		t.Fatalf("%+v", s.Route.Rules)
	}
	_ = s
}

// On an older inventory everything stays as it is.
func TestCacheNeedsUpgrade(t *testing.T) {
	m, _, s := newDraftLabAt(t, 34)
	now := cached(t, m, s.ID)
	var wrong *management.RoutingError
	if _, err := reviewCache(t, m, s, caching(now, "1 day", "")); now.Upgrade == "" || !errors.As(err, &wrong) || wrong.Code != "upgrade_required" || wrong.Command != now.Upgrade {
		t.Fatalf("%+v %v", now, err)
	}
}

func TestPurge(t *testing.T) {
	setup, s := commandsLabAt(t, 35)
	setup.router = &draftLab{routeLab: &routeLab{testRoutes: setup.router.(*testRoutes)}}
	h := cronLabOn(t, setup, s)
	job := management.PurgeJob(s.ID)
	purge := func() (management.CronRun, error) {
		return h.ManagementCronRun(t.Context(), s.ID, job, uuid.NewString())
	}
	if _, err := purge(); !errors.Is(err, errNoClear) {
		t.Fatal(err)
	}
	s = applyDeployment(t, h.SiteManager, s, management.SaveCache, caching(cached(t, h.SiteManager, s.ID), "Off", "php artisan cache:clear"))
	run, err := purge()
	if err != nil || run.State != "running" {
		t.Fatalf("%+v %v", run, err)
	}
	if again, err := purge(); err != nil || again.State != "skipped" {
		t.Fatalf("two at once: %+v %v", again, err)
	}
	now := cached(t, h.SiteManager, s.ID)
	if now.JobID != job {
		t.Fatal(now.JobID)
	}
	if _, err = reviewCache(t, h.SiteManager, s, caching(now, "Off", "")); !errors.Is(err, errJobRunning) {
		t.Fatal(err)
	}
	// A deployment waits for it, as for a cron job.
	must(t, h.withInventory(true, func(db *inventory.Store, _ inventory.Server) error {
		if e := h.pauseCron(t.Context(), db, s); !errors.Is(e, errJobRunning) {
			t.Error("a deployment does not wait:", e)
		}
		return db.ResumeCron(s.ID)
	}))
	h.engine.end(run.ID, 0)
	for range 200 {
		if now = cached(t, h.SiteManager, s.ID); now.Run != nil && now.Run.State != "running" && now.Run.ID == run.ID {
			break
		}
		sleep(t.Context(), cronPoll)
	}
	runs, err := h.ManagementCronRuns(t.Context(), s.ID, job)
	must(t, err)
	if len(runs.Runs) != 2 || runs.Runs[1].State != "ok" || len(h.jobs(t).Jobs) != 0 {
		t.Fatalf("%+v", runs)
	}
	// Its history stays when a cron job goes, and goes with the command.
	must(t, h.withInventory(false, func(db *inventory.Store, _ inventory.Server) error { return h.forgetJobs(db, s.ID) }))
	if h.history(t, job) == "" {
		t.Fatal("the history is gone")
	}
	s = applyDeployment(t, h.SiteManager, s, management.SaveCache, caching(cached(t, h.SiteManager, s.ID), "Off", ""))
	if h.history(t, job) != "" {
		t.Fatal("the history stays")
	}
}
