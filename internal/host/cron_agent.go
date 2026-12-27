// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/activity"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/site"
)

const (
	// cronWake is how often the agent looks at the clock and for runs that it
	// does not follow yet. A clock that jumps is noticed as fast.
	cronWake = 10 * time.Second
	// cronBack is how far a clock may go back before the agent takes the new
	// time. Until then it waits, and no minute comes twice. Each job that is due
	// meanwhile gets one record, and the screens say when it goes on.
	cronBack = 3 * time.Hour
	// cronLook is how far back the latest missed time is searched.
	cronLook = 31 * 24 * time.Hour
)

// cronAgent starts the jobs of every minute. It keeps the last minute whose
// starts all have a record in a small file, so that the next agent can tell
// what was missed. Each start also has its own record, so a minute that comes
// again starts nothing twice.
type cronAgent struct {
	m    SiteManager
	last time.Time // The latest minute that was handed out.
	all  sync.WaitGroup
	// told is the minute up to which a job waits, once its record says so.
	told map[string]time.Time

	mu        sync.Mutex
	saved     time.Time
	pending   map[time.Time]int
	following map[string]bool
}

func (l layout) cronMinute() string { return filepath.Join(l.data, "cron.minute") }

func (m SiteManager) newCronAgent() *cronAgent {
	c := &cronAgent{m: m, last: m.host.lastCron(), told: map[string]time.Time{}, pending: map[time.Time]int{}, following: map[string]bool{}}
	c.saved = c.last
	return c
}

// lastCron reads the last minute. A damaged file is as good as none.
func (l layout) lastCron() (last time.Time) {
	if raw, err := os.ReadFile(l.cronMinute()); err == nil {
		last, _ = time.Parse(time.RFC3339, strings.TrimSpace(string(raw)))
	}
	return
}

// cronGoesOn is the time after which jobs start. This is now, or a later one
// while the agent waits because the clock went back.
func (l layout) cronGoesOn(now time.Time) (from time.Time, waits bool) {
	last := l.lastCron()
	if back := last.Sub(now.UTC().Truncate(time.Minute)); back > 0 && back <= cronBack {
		return last, back > time.Minute
	}
	return now, false
}

// serveCron runs until the agent stops. Jobs go on without it.
func (m SiteManager) serveCron(ctx context.Context) {
	c := m.newCronAgent()
	defer c.all.Wait()
	m.forgetLeftJobs(ctx)
	for {
		c.wake(ctx, time.Now())
		now := time.Now()
		if sleep(ctx, min(cronWake, now.Truncate(time.Minute).Add(time.Minute).Sub(now))) != nil {
			return
		}
	}
}

type dueJob struct {
	inventory.CronJob
	schedule site.Schedule
}

// wake starts what is due, records what was missed and follows every run that
// goes on. It waits for none of them.
func (c *cronAgent) wake(ctx context.Context, now time.Time) {
	jobs, paused, ready, err := c.m.cronJobsOn(ctx)
	if err != nil || !ready {
		return
	}
	c.adopt(ctx)
	minute := now.UTC().Truncate(time.Minute)
	if !minute.After(c.last) && c.last.Sub(minute) <= cronBack {
		// A correction of some seconds can cross the edge of a minute. All that
		// is due in that minute has just started.
		if c.last.Sub(minute) > time.Minute {
			c.skipClock(jobs, minute)
		}
		return
	}
	if paused {
		c.all.Go(func() { c.m.releaseLeftPauses(ctx) })
	}
	from := c.last
	if from.IsZero() || minute.Before(from) {
		from = minute.Add(-time.Minute) // The first minute, or another time.
	}
	c.last = minute
	c.begin(minute)
	for _, j := range jobs {
		if missed := missedTime(j.schedule, from, minute); !missed.IsZero() {
			c.skipMissed(j, missed)
		}
		if !j.schedule.Matches(minute) {
			continue
		}
		c.begin(minute)
		c.all.Go(func() {
			r, err := c.m.startCron(ctx, scheduledRun(j.CronJob, minute))
			known := errors.Is(err, activity.ErrRecorded) || errors.Is(err, site.ErrMissing) || errors.Is(err, errCronOffline) || errors.Is(err, errCronUnapproved)
			if err == nil || known {
				c.done(minute)
			}
			if err == nil && r.State == "running" {
				c.follow(ctx, r)
			}
		})
	}
	c.done(minute)
}

// scheduledRun has the same ID however often this minute is tried.
func scheduledRun(j inventory.CronJob, due time.Time) activity.Run {
	return activity.Run{ID: uuid.NewSHA1(uuid.MustParse(j.ID), []byte(due.Format(time.RFC3339))).String(), Job: j.ID, Site: j.SiteID, Due: due}
}

// cronJobsOn lists the jobs that are on and whose site is online.
func (m SiteManager) cronJobsOn(ctx context.Context) (jobs []dueJob, paused, ready bool, err error) {
	err = m.inventoryContext(ctx, false, func(db *inventory.Store, _ inventory.Server) (e error) {
		if ready, e = db.CommandsReady(); e != nil || !ready {
			return
		}
		if paused, e = db.CronPaused(""); e != nil {
			return
		}
		list, e := db.CronJobs("")
		if e != nil || len(list) == 0 {
			return
		}
		items, e := db.Sites()
		if e != nil {
			return
		}
		online := map[string]bool{}
		for _, s := range items {
			online[s.ID] = runsJobs(s)
		}
		for _, j := range list {
			schedule, _, e := j.Valid()
			if e == nil && j.Enabled && j.Approved && online[j.SiteID] {
				jobs = append(jobs, dueJob{j, schedule})
			}
		}
		return
	})
	return
}

// missedTime is the latest time of a schedule between two minutes, both
// excluded. One record says that Keelstead was not running. A record for every
// minute of a weekend would push out the whole history of the job.
func missedTime(s site.Schedule, from, to time.Time) time.Time {
	for t := to.Add(-time.Minute); t.After(from) && to.Sub(t) <= cronLook; t = t.Add(-time.Minute) {
		if s.Matches(t) {
			return t
		}
	}
	if next := s.Next(from, 1); to.Sub(from) > cronLook && len(next) == 1 && next[0].Before(to) {
		return next[0]
	}
	return time.Time{}
}

func (c *cronAgent) skipMissed(j dueJob, due time.Time) {
	_, _ = c.m.skipCron(scheduledRun(j.CronJob, due), cronMissed)
}

// skipClock records once for each job that a start does not happen because the
// clock went back. Its minute has a record of the first time, so this one
// follows a second later. A new agent makes the same ID, and records nothing.
func (c *cronAgent) skipClock(jobs []dueJob, minute time.Time) {
	for _, j := range jobs {
		if c.told[j.ID].Equal(c.last) || !j.schedule.Matches(minute) {
			continue
		}
		r := scheduledRun(j.CronJob, minute)
		r.ID = uuid.NewSHA1(uuid.MustParse(j.ID), []byte(cronClock+c.last.Format(time.RFC3339))).String()
		if c.m.host.withActivity(func(a *activity.Store) error {
			_, known, err := a.Run(r.ID)
			for n := 1; !known && err == nil && n < 60; n++ {
				r.Due = minute.Add(time.Duration(n) * time.Second)
				if err = a.SkipRun(r, cronClock, time.Now()); !errors.Is(err, activity.ErrRecorded) {
					break
				}
				err = nil // An earlier jump to the same place.
			}
			return err
		}) == nil {
			c.told[j.ID] = c.last
		}
	}
}

func (c *cronAgent) begin(minute time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pending[minute]++
}

// done saves the latest minute before which nothing is open any more.
func (c *cronAgent) done(minute time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.pending[minute]--; c.pending[minute] > 0 {
		return
	}
	delete(c.pending, minute)
	save := minute
	for open := range c.pending {
		if !open.After(save) {
			save = open.Add(-time.Minute)
		}
	}
	if save.Equal(c.saved) || save.Before(c.saved) && c.saved.Sub(save) <= cronBack {
		return
	}
	path := c.m.host.cronMinute()
	if publishWith(path, func(tmp string) error { return os.WriteFile(tmp, []byte(save.Format(time.RFC3339)+"\n"), 0600) }, os.Rename) == nil {
		c.saved = save
	}
}

// adopt follows the runs of an earlier agent and of the terminal.
func (c *cronAgent) adopt(ctx context.Context) {
	if _, err := os.Lstat(c.m.host.activity()); err != nil {
		return
	}
	var open []activity.Run
	_ = c.m.host.withActivity(func(a *activity.Store) (e error) { open, e = a.OpenRuns(); return })
	for _, r := range open {
		c.all.Go(func() { c.follow(ctx, r) })
	}
}

func (c *cronAgent) follow(ctx context.Context, r activity.Run) {
	c.mu.Lock()
	busy := c.following[r.ID]
	c.following[r.ID] = true
	c.mu.Unlock()
	if busy {
		return
	}
	_ = c.m.followCron(ctx, r) // The next wake tries again.
	c.mu.Lock()
	delete(c.following, r.ID)
	c.mu.Unlock()
}

// releaseLeftPauses clears what a killed program left, if nobody has the host.
// Every write does this when it begins and ends.
func (m SiteManager) releaseLeftPauses(ctx context.Context) {
	free, err := tryLock(m.host.data)
	if err != nil || free == nil {
		return
	}
	free.Close()
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	_ = m.inventoryContext(ctx, true, func(*inventory.Store, inventory.Server) error { return nil })
}
