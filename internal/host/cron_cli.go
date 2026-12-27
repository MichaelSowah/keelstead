// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/activity"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

// CronJobs reads the scheduled jobs of a site for the terminal.
func (m SiteManager) CronJobs(ctx context.Context, domain string) (management.CronState, error) {
	s, err := m.recorded(domain)
	if err != nil {
		return management.CronState{}, err
	}
	if !s.Container() {
		return management.CronState{}, errContainerOnly
	}
	out, err := m.ManagementCron(ctx, s.ID)
	if err == nil && out.Upgrade != "" {
		err = fmt.Errorf("%w; run %s first", site.CommandsUpgrade, out.Upgrade)
	}
	return out, err
}

// namedCron finds a job by its name or its ID.
func (m SiteManager) namedCron(ctx context.Context, domain, name string) (site.Site, management.CronJob, error) {
	state, err := m.CronJobs(ctx, domain)
	if err != nil {
		return site.Site{}, management.CronJob{}, err
	}
	i := slices.IndexFunc(state.Jobs, func(j management.CronJob) bool { return j.Name == name || j.ID == name })
	if i < 0 {
		return site.Site{}, management.CronJob{}, fmt.Errorf("this site has no cron job %q", name)
	}
	s, err := m.recorded(domain)
	return s, state.Jobs[i], err
}

// SwitchCron turns a job on or off. Root in a terminal does this without a
// preview, as one click does on the screen.
func (m SiteManager) SwitchCron(ctx context.Context, domain, name string, on bool) error {
	_, j, err := m.namedCron(ctx, domain, name)
	if err != nil {
		return err
	}
	err = m.updateSite(ctx, domain, false, func(db *inventory.Store, s site.Site) error { return m.switchCron(db, s, j.ID, on) })
	return cronText(err)
}

// RunCron starts a job now and waits for its end. A cancelled context leaves it
// running, and the agent records how it ends.
func (m SiteManager) RunCron(ctx context.Context, domain, name string) (out management.CronRun, err error) {
	s, j, err := m.namedCron(ctx, domain, name)
	if err != nil {
		return out, err
	}
	r, err := m.startCron(ctx, activity.Run{ID: uuid.NewString(), Job: j.ID, Site: s.ID, Due: time.Now(), Manual: true})
	if err != nil {
		return out, cronText(err)
	}
	if r.State == "running" {
		if err = m.followCron(ctx, r); ctx.Err() != nil {
			return managedRun(r), nil
		} else if err != nil {
			return managedRun(r), err
		}
	}
	err = m.host.withActivity(func(a *activity.Store) error {
		if found, ok, e := a.Run(r.ID); e != nil {
			return e
		} else if ok {
			r = found
		}
		o, _, e := a.Output(r.ID, s.ID, time.Now())
		out = managedRun(r)
		out.Output, out.Cut = strings.ToValidUTF8(string(o.Body), "\uFFFD"), o.Cut
		return e
	})
	return
}

// CronSummary says in one line how a run ended.
func CronSummary(r management.CronRun) string {
	run := activity.Run{State: r.State, Reason: r.Reason, Exit: -1}
	if r.ExitCode != nil {
		run.Exit = *r.ExitCode
	}
	if r.Duration != nil {
		run.Started = time.Unix(0, 0)
		run.Finished = run.Started.Add(time.Duration(*r.Duration) * time.Second)
	}
	return runSummary(run)
}

func cronText(err error) error {
	switch {
	case errors.Is(err, errCronUnapproved):
		return errors.New("this cron job came from a backup; save it with your password in the dashboard first")
	case errors.Is(err, errCronOffline):
		return errors.New("this site has no running version")
	}
	return err
}
