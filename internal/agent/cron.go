// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"crypto/hmac"
	"database/sql"
	"errors"
	"time"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/management"
)

type cronHost interface {
	ManagementCron(context.Context, string) (management.CronState, error)
	ManagementCronRuns(ctx context.Context, site, job string) (management.CronRuns, error)
	ManagementCronRun(ctx context.Context, site, job, run string) (management.CronRun, error)
	ManagementCronStop(ctx context.Context, site, job string) (management.CronRun, error)
	ManagementCronLogs(ctx context.Context, site string, since, until time.Time, limit int) (management.LogPage, time.Time, error)
}

func (a *authenticator) cronHost() (cronHost, error) {
	host, ok := a.queue.host.(cronHost)
	if !ok {
		return nil, errors.New("cron jobs unavailable")
	}
	return host, nil
}

// cronRead reads the jobs of a site, or the runs of one. The caller has checked
// the session and checks it again after.
func (a *authenticator) cronRead(ctx context.Context, r management.Request) (res management.Response, err error) {
	host, err := a.cronHost()
	if err != nil {
		return res, err
	}
	if r.Action == "cron" {
		var state management.CronState
		state, err = host.ManagementCron(ctx, r.Target)
		res.Cron = &state
		return res, err
	}
	if !backup.ValidID(r.View) {
		return a.deny(ctx, "invalid"), nil
	}
	runs, err := host.ManagementCronRuns(ctx, r.Target, r.View)
	res.CronRuns = &runs
	return res, err
}

// cronNow starts or stops a job, or runs the clear command of the site. It does not wait in the queue behind a
// deployment, which itself may wait for this job. The audit log gets the run
// and never the command.
func (a *authenticator) cronNow(ctx context.Context, r management.Request) (management.Response, error) {
	var empty management.Response
	actor, _, err := a.authenticated(ctx, digest(r.Session), true)
	if errors.Is(err, sql.ErrNoRows) {
		return a.deny(ctx, "session"), nil
	}
	if err != nil {
		return empty, err
	}
	if !hmac.Equal([]byte(r.Proof), []byte(a.proof("session", r.Session))) {
		return a.deny(ctx, "csrf"), nil
	}
	job, ok := management.CronTarget(r.Body)
	purge := r.Action == management.CachePurge
	start := r.Action == management.CronRunNow || purge
	if purge && backup.ValidID(r.Target) {
		job, ok = management.PurgeJob(r.Target), true
	}
	if !ok || !backup.ValidID(actor) || !backup.ValidID(r.Target) || start != backup.ValidID(r.Key) || !start && r.Key != "" || r.Cursor != "" || r.Revision != nil || len(r.Password) != 0 {
		return a.deny(ctx, "invalid"), nil
	}
	host, err := a.cronHost()
	if err != nil {
		return empty, err
	}
	var run management.CronRun
	event := "cron.stop"
	if start {
		// A repeated request finds the run of the first one.
		event = "cron.run"
		if purge {
			event = "cache.purge"
		}
		run, err = host.ManagementCronRun(ctx, r.Target, job, uuid.NewSHA1(uuid.MustParse(job), []byte(actor+"/"+r.Key)).String())
	} else {
		run, err = host.ManagementCronStop(ctx, r.Target, job)
	}
	if err != nil {
		res := a.deny(ctx, planError(err))
		if res.Code == "busy" {
			res.Retry = 1
		}
		return res, nil
	}
	// The action is done. A full disk must not hide its answer.
	_, _ = a.s.db.ExecContext(context.WithoutCancel(ctx), "INSERT INTO audit(actor,event,target,request,outcome) VALUES(?,?,?,?,'accepted')", actor, event, r.Target, run.ID)
	return management.Response{Code: r.Action, CronRun: &run}, nil
}
