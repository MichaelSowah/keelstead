// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"context"
	"strings"
	"time"

	"github.com/keelstead/keelstead/internal/activity"
	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

const (
	// errNoClear refuses a purge of a site without a clear command.
	errNoClear = agent.Refusal("command_missing")
	// purgeName is how the logs call a run of the clear command.
	purgeName = "Purge cache"

	laravelClear = "php artisan cache:clear"
)

func clearOf(s site.Site) *site.ClearCommand {
	if rules := rulesOf(s.Route); rules != nil {
		return rules.Clear
	}
	return nil
}

// clearedBy are the same settings with this clear command.
func clearedBy(rules *site.Routing, clear *site.ClearCommand) *site.Routing {
	if rules == nil && clear == nil {
		return nil
	}
	next := site.Routing{Format: 1}
	if rules != nil {
		next = *rules
	}
	next.Clear = clear
	next = next.Current()
	return &next
}

// siteJob finds a cron job, or the clear command as a job that no clock starts.
// So a purge has the runner, the limits, the output and the pause of a cron job.
func siteJob(db *inventory.Store, siteID, id string) (inventory.CronJob, error) {
	if id != management.PurgeJob(siteID) {
		return db.CronJob(siteID, id)
	}
	s, err := siteByID(db, siteID)
	if err != nil {
		return inventory.CronJob{}, err
	}
	command := clearOf(s)
	if command == nil {
		return inventory.CronJob{}, errNoClear
	}
	const never = "0 0 1 1 *" // It is not enabled.
	return inventory.CronJob{ID: id, SiteID: siteID, Name: purgeName, Schedule: never, Command: command.Command, Approved: command.Approved}, nil
}

func cacheState(r siteRouting) string {
	return planHash("cache-state/v1", r.site.ID, r.active.AssetCache, r.active.AssetExcept, clearOf(r.site))
}

// ManagementCache reads what the screen Cache policy shows.
func (m SiteManager) ManagementCache(ctx context.Context, id string) (out management.CacheState, err error) {
	var s site.Site
	err = m.readSite(ctx, id, func(_ *inventory.Store, r siteRouting) error {
		s = r.site
		out = management.CacheState{State: cacheState(r), Container: s.Container(), Staging: s.EnvironmentName == "staging", Upgrade: r.upgrade, JobID: management.PurgeJob(s.ID),
			Saved: management.CacheSetting{Engine: management.NoCacheEngine, Lifetime: r.active.AssetCache, Excluded: r.active.AssetExcept}}
		return nil
	})
	if err != nil {
		return out, err
	}
	if c := clearOf(s); c != nil {
		words, e := site.CommandWords(c.Text)
		if e != nil {
			return out, e
		}
		out.Approved, out.Saved.Engine = c.Approved, management.AppCacheEngine
		out.Saved.Command = &management.CommandLine{Text: c.Text, Words: words, Limit: c.Limit}
		m.missing(ctx, s, []site.NumberedCommand{{Command: c.Command, Words: words}}, func(int) { out.Saved.Command.Missing = true })
	} else if s.Container() && s.Revision > 0 {
		words := strings.Fields(laravelClear)
		if m.definition(ctx, s, s.Active, words) == "" {
			out.Suggested = laravelClear
		}
	}
	if !m.host.hasActivity() {
		return out, nil
	}
	err = m.host.withActivity(func(a *activity.Store) error {
		last, found, e := a.LastRun(out.JobID)
		if e != nil || !found {
			return e
		}
		run := managedRun(last)
		o, found, e := a.Output(last.ID, s.ID, time.Now())
		if found {
			run.Output, run.Cut = strings.ToValidUTF8(string(o.Body), "\uFFFD"), o.Cut
		}
		out.Run = &run
		return e
	})
	return out, err
}

// cacheChange is a change of the cache policy that can be applied.
type cacheChange struct {
	siteRouting
	route    *site.Route
	document management.RoutingDocument
	changes  []string
	// command is set when somebody has to approve it.
	command *site.NumberedCommand
}

func newCacheChange(db *inventory.Store, s site.Site, in management.Selection) (c cacheChange, err error) {
	const invalid = agent.Refusal("invalid")
	if c.siteRouting, err = readRouting(db, s); err != nil {
		return c, err
	}
	if c.upgrade != "" {
		return c, &management.RoutingError{Code: "upgrade_required", Command: c.upgrade}
	}
	if in.Cache == nil || s.Recovery {
		return c, invalid
	}
	if in.Cache.State != cacheState(c.siteRouting) {
		return c, agent.Refusal("stale_plan")
	}
	c.document = c.active
	in.Cache.Change(&c.document)
	if c.route, _, err = c.checked(c.document); err != nil {
		return c, err
	}
	c.changes = management.RoutingChanges(c.active, c.document)
	before := clearOf(s)
	var after *site.ClearCommand
	if entered := in.Cache.Command; entered != nil {
		if !s.Container() {
			return c, site.InField("engine", invalid)
		}
		list, e := site.CommandSet{Commands: []site.Command{*entered}}.List()
		if e != nil {
			return c, site.InField(management.FieldCommand, invalid)
		}
		after = &site.ClearCommand{Command: *entered, Approved: true}
		if before == nil || *before != *after {
			c.command = &list[0]
		}
	}
	switch {
	case c.command != nil:
		c.changes = append(c.changes, "Clear command: "+after.Text)
	case before != nil && after == nil:
		c.changes = append(c.changes, "Removed the clear command")
	}
	if len(c.changes) == 0 {
		return c, invalid
	}
	next := site.Route{}
	if c.route != nil {
		next = *c.route
	}
	next.Rules = clearedBy(next.Rules, after)
	c.route = next.Clean()
	return c, nil
}

// cachePlan reviews a change of the cache policy. The same function runs again
// under the host lock before the change.
func (m SiteManager) cachePlan(ctx context.Context, db *inventory.Store, s site.Site, b agent.Binding, p management.DeploymentPlan, in management.Selection) (management.DeploymentPlan, error) {
	c, err := newCacheChange(db, s, in)
	if err != nil {
		return p, err
	}
	if err = m.noPurge(s); err != nil {
		return p, err
	}
	p.Changes = c.changes
	if c.command != nil {
		p.Commands = []management.PlannedCommand{{Position: 1, Text: c.command.Text, Words: c.command.Words, Limit: c.command.Limit, Include: true}}
	}
	next := s
	next.Route = c.route
	before, after, err := renderChange(db, next)
	if err != nil {
		return p, err
	}
	p.Reload = s.Revision > 0 && !bytes.Equal(before.File, after.File)
	if p.CurrentLines, err = c.lines(s.Route); err != nil {
		return p, err
	}
	if p.Lines, err = c.lines(c.route); err != nil {
		return p, err
	}
	b.Action = ""
	p.Plan = planHash("cache/v1", b, p, s.Spec, s.Route, c.route, s.Mode, in.Cache)
	if in.ReviewedPlan != "" {
		return p, nil
	}
	if !bytes.Equal(before.File, after.File) {
		if err = m.tryRoute(ctx, db, next, inventory.VisitorChange{All: true}, after); err != nil {
			return p, err
		}
	}
	if c.command != nil {
		m.missing(ctx, s, []site.NumberedCommand{*c.command}, func(int) { p.Commands[0].Missing = true })
	}
	return p, nil
}

// noPurge refuses a change while the clear command runs.
func (m SiteManager) noPurge(s site.Site) error {
	running, err := m.jobRunning(management.PurgeJob(s.ID))
	if err == nil && running {
		err = errJobRunning
	}
	return err
}

// saveCache puts a reviewed change into use, and into a draft of the Routing tab
// that waits.
func (m SiteManager) saveCache(ctx context.Context, domain string, in management.Selection) error {
	return m.updateSite(ctx, domain, false, func(db *inventory.Store, s site.Site) error {
		if err := m.noPurge(s); err != nil {
			return err
		}
		c, err := newCacheChange(db, s, in)
		if err != nil {
			return err
		}
		if err = m.applySettings(ctx, db, s, c.route, c.code); err != nil {
			return err
		}
		_ = m.host.withActivity(func(a *activity.Store) error { return keepInDraft(a, s, in.Cache.Change, c.document) })
		// Without a command its history goes. A purge that began meanwhile still
		// has the old command, which was approved, and keeps its record.
		if lock, e := m.host.lockRuns(ctx, false); e == nil && lock != nil {
			defer lock.Close()
			if m.noPurge(s) == nil {
				_ = m.forgetJobs(db, s.ID)
			}
		}
		return nil
	})
}
