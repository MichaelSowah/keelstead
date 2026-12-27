// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/activity"
	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

// tick is one wake of the agent. All that it started ends at once.
func (h *cronHost) tick(t *testing.T, c *cronAgent, now time.Time) {
	t.Helper()
	c.wake(t.Context(), now)
	for range 500 {
		for _, id := range h.engine.running() {
			h.engine.end(id, 0)
		}
		c.mu.Lock()
		idle := len(c.pending) == 0 && len(c.following) == 0
		c.mu.Unlock()
		if idle && len(h.engine.running()) == 0 {
			c.all.Wait()
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatal("the agent does not finish")
}

func (h *cronHost) schedule(t *testing.T, name, line string) string {
	t.Helper()
	var id string
	must(t, h.writeSite(h.site.Domain, func(db *inventory.Store, s site.Site) (e error) {
		id, e = db.SaveCron(s, inventory.CronJob{Name: name, Schedule: line, Command: site.Command{Text: reportLine, Limit: 60}, Enabled: true})
		return
	}))
	return id
}

// dues lists the runs of a job as they were recorded, the oldest first.
func (h *cronHost) dues(t *testing.T, job string) string {
	t.Helper()
	var out []string
	must(t, h.host.withActivity(func(a *activity.Store) error {
		list, e := a.JobRuns(job)
		for i := len(list) - 1; i >= 0; i-- {
			word := list[i].Due.Format("01-02 15:04 ") + list[i].State
			if list[i].Reason != "" {
				word += ":" + list[i].Reason
			}
			out = append(out, word)
		}
		return e
	}))
	return strings.Join(out, ", ")
}

func TestCronAgentMinutes(t *testing.T) {
	h := cronLab(t)
	every, five := h.schedule(t, "Every minute", "* * * * *"), h.schedule(t, "Every 5 minutes", "*/5 * * * *")
	c := h.newCronAgent()
	at := func(clock string) {
		t.Helper()
		now, e := time.Parse("01-02 15:04:05", clock)
		must(t, e)
		h.tick(t, c, now.AddDate(2026, 0, 0))
	}
	want := func(job, list string) {
		t.Helper()
		if got := h.dues(t, job); got != list {
			t.Fatalf("got  %s\nwant %s", got, list)
		}
	}
	// Several looks at the clock in one minute start one run.
	at("12-27 10:04:59")
	at("12-27 10:05:00")
	at("12-27 10:05:10")
	at("12-27 10:05:59")
	want(every, "12-27 10:04 ok, 12-27 10:05 ok")
	want(five, "12-27 10:05 ok")
	// The next agent begins in the same minute, and later misses some.
	c = h.newCronAgent()
	at("12-27 10:05:59")
	want(every, "12-27 10:04 ok, 12-27 10:05 ok")
	c = h.newCronAgent()
	at("12-27 10:09:30")
	want(every, "12-27 10:04 ok, 12-27 10:05 ok, 12-27 10:08 skipped:offline, 12-27 10:09 ok")
	want(five, "12-27 10:05 ok")
	c = h.newCronAgent()
	at("12-27 10:21:00")
	want(five, "12-27 10:05 ok, 12-27 10:20 skipped:offline")
	// The clock goes back an hour: nothing until it is where it was, and one
	// record for each job says so.
	at("12-27 09:28:00")
	want(five, "12-27 10:05 ok, 12-27 10:20 skipped:offline")
	at("12-27 09:30:00")
	at("12-27 09:30:10")
	at("12-27 09:35:00")
	c = h.newCronAgent()
	at("12-27 09:40:00")
	at("12-27 10:20:59")
	want(five, "12-27 10:05 ok, 12-27 10:20 skipped:offline, 12-27 09:30 skipped:clock_back")
	at("12-27 10:25:00")
	want(five, "12-27 10:05 ok, 12-27 10:20 skipped:offline, 12-27 09:30 skipped:clock_back, 12-27 10:25 ok")
	// A second time at the same place is another gap.
	at("12-27 09:30:00")
	want(five, "12-27 10:05 ok, 12-27 10:20 skipped:offline, 12-27 09:30 skipped:clock_back, 12-27 10:25 ok, 12-27 09:30 skipped:clock_back")
	// A second over the edge of a minute is no gap.
	at("12-27 10:24:59")
	want(five, "12-27 10:05 ok, 12-27 10:20 skipped:offline, 12-27 09:30 skipped:clock_back, 12-27 10:25 ok, 12-27 09:30 skipped:clock_back")
	// It goes back a day: that is the new time. The old minutes that come
	// again still have their records.
	at("12-26 10:25:00")
	at("12-26 10:30:00")
	want(five, "12-27 10:05 ok, 12-27 10:20 skipped:offline, 12-27 09:30 skipped:clock_back, 12-27 10:25 ok, 12-27 09:30 skipped:clock_back, 12-26 10:25 ok, 12-26 10:30 ok")
	at("12-27 10:25:00")
	want(five, "12-27 10:05 ok, 12-27 10:20 skipped:offline, 12-27 09:30 skipped:clock_back, 12-27 10:25 ok, 12-27 09:30 skipped:clock_back, 12-26 10:25 ok, 12-26 10:30 ok")
	// It jumps ahead: one record, not one for each minute.
	at("12-29 00:02:00")
	want(five, "12-27 10:05 ok, 12-27 10:20 skipped:offline, 12-27 09:30 skipped:clock_back, 12-27 10:25 ok, 12-27 09:30 skipped:clock_back, 12-26 10:25 ok, 12-26 10:30 ok, 12-29 00:00 skipped:offline")
	if n := len(h.engine.jobs); n != 0 {
		t.Fatal(n, "containers left")
	}
}

// The screens and the terminal say that no job starts, and until when.
func TestCronClockBack(t *testing.T) {
	h := cronLab(t)
	job := h.schedule(t, "Every minute", "* * * * *")
	now := time.Now().UTC().Truncate(time.Minute)
	last := now.Add(2 * time.Hour)
	c := h.newCronAgent()
	h.tick(t, c, last)
	state := h.jobs(t)
	until := last.Add(time.Minute).Format(time.RFC3339)
	if state.ClockBackUntil != until || state.Jobs[0].Next[0] != until {
		t.Fatal(state.ClockBackUntil, state.Jobs[0].Next, "want", until)
	}
	h.tick(t, c, now)
	if r := h.jobs(t).Jobs[0].Last; r == nil || r.State != "skipped" || r.Reason != "clock_back" || CronSummary(*r) != "skipped, the clock of the server went back" {
		t.Fatalf("%+v", r)
	}
	p, _, err := h.ManagementDeployment(t.Context(), h.site.ID, management.SaveCron, cronForm(job, "Every minute", "* * * * *", reportLine))
	if err != nil || p.Cron.Next[0] != until {
		t.Fatal(p.Cron, err)
	}
	// Further back than that the agent takes the new time.
	must(t, os.WriteFile(h.host.cronMinute(), []byte(now.Add(5*time.Hour).Format(time.RFC3339)), 0600))
	if state = h.jobs(t); state.ClockBackUntil != "" || state.Jobs[0].Next[0] > until {
		t.Fatal(state.ClockBackUntil, state.Jobs[0].Next)
	}
}

func TestCronMissedTimes(t *testing.T) {
	day := func(s string) time.Time {
		v, e := time.Parse("2006-01-02 15:04", s)
		must(t, e)
		return v
	}
	for _, tc := range [][4]string{
		{"0 3 * * *", "2026-12-27 02:59", "2026-12-27 03:00", ""},
		{"0 3 * * *", "2026-12-27 02:59", "2026-12-27 03:01", "2026-12-27 03:00"},
		{"0 3 * * *", "2026-12-27 03:00", "2026-12-27 03:01", ""},
		{"0 3 * * *", "2026-12-24 12:00", "2026-12-27 12:00", "2026-12-27 03:00"},
		{"0 3 29 2 *", "2028-02-28 12:00", "2028-03-01 00:00", "2028-02-29 03:00"},
		{"0 3 29 2 *", "2027-02-01 12:00", "2027-03-05 00:00", ""},
		{"0 3 1 1 *", "2026-06-01 00:00", "2027-06-01 00:00", "2027-01-01 03:00"},
		{"0 3 13 * fri", "2026-12-10 04:00", "2026-12-12 00:00", "2026-12-11 03:00"},
		{"0 3 13 * fri", "2026-12-11 04:00", "2026-12-14 00:00", "2026-12-13 03:00"},
	} {
		schedule, e := site.ParseSchedule(tc[0])
		must(t, e)
		want := time.Time{}
		if tc[3] != "" {
			want = day(tc[3])
		}
		if got := missedTime(schedule, day(tc[1]), day(tc[2])); !got.Equal(want) {
			t.Error(tc, got)
		}
	}
}

// A new agent goes on with the runs of the last one, and with the starts that
// the last one had not made yet.
func TestCronAgentRestart(t *testing.T) {
	h := cronLab(t)
	job := h.schedule(t, "Reports", "* * * * *")
	ctx, stop := context.WithCancel(t.Context())
	c := h.newCronAgent()
	c.wake(ctx, minute0)
	for len(h.engine.running()) == 0 {
		time.Sleep(time.Millisecond)
	}
	stop()
	c.all.Wait()
	if got := h.dues(t, job); got != "12-27 10:00 running" || len(h.engine.running()) != 1 {
		t.Fatal(got)
	}
	// It still runs in the next minute.
	c = h.newCronAgent()
	c.wake(t.Context(), minute0.Add(time.Minute))
	for !strings.Contains(h.dues(t, job), "overlap") {
		time.Sleep(time.Millisecond)
	}
	h.engine.end(h.engine.running()[0], 1)
	c.all.Wait()
	if got := h.dues(t, job); got != "12-27 10:00 failed, 12-27 10:01 skipped:overlap" {
		t.Fatal(got)
	}
	// An agent that stops while a start waits for memory has no record of it.
	// The next one says that it was missed.
	h.engine.refuse = engine.ErrInsufficientMemory
	cronWait = time.Minute
	ctx, stop = context.WithCancel(t.Context())
	c.wake(ctx, minute0.Add(2*time.Minute))
	time.Sleep(50 * time.Millisecond)
	stop()
	c.all.Wait()
	h.engine.refuse = nil
	c = h.newCronAgent()
	h.tick(t, c, minute0.Add(3*time.Minute))
	if got := h.dues(t, job); got != "12-27 10:00 failed, 12-27 10:01 skipped:overlap, 12-27 10:02 skipped:offline, 12-27 10:03 ok" {
		t.Fatal(got)
	}
}

// A job that is off and a site that is stopped start nothing, and nothing is
// recorded for them.
func TestCronAgentLeavesOthers(t *testing.T) {
	h := cronLab(t)
	job := h.schedule(t, "Reports", "* * * * *")
	c := h.newCronAgent()
	labSQL(t, h.SiteManager, "UPDATE cron_jobs SET enabled=0,approved=0")
	h.tick(t, c, minute0)
	labSQL(t, h.SiteManager, "UPDATE cron_jobs SET enabled=1,approved=1")
	must(t, h.Lifecycle(t.Context(), h.site.Domain, "stop", 0))
	h.tick(t, c, minute0.Add(3*time.Minute))
	if got := h.dues(t, job); got != "" || len(h.engine.started) != 0 {
		t.Fatal(got)
	}
}

// A pause that a killed program left ends within a minute, unless its change
// is unfinished or somebody has the host.
func TestCronAgentReleasesPause(t *testing.T) {
	h := cronLab(t)
	h.schedule(t, "Reports", "0 0 1 1 *")
	labSQL(t, h.SiteManager, "INSERT INTO cron_pauses(site_id,source,holder) SELECT id,'change','"+uuid.NewString()+"' FROM sites")
	c := h.newCronAgent()
	busy, e := tryLock(h.host.data)
	must(t, e)
	h.tick(t, c, minute0)
	if !h.paused(t) {
		t.Fatal("cleared under somebody else")
	}
	busy.Close()
	h.tick(t, c, minute0.Add(time.Minute))
	if h.paused(t) {
		t.Fatal("still paused")
	}
}

func TestCronAgentOlderInventory(t *testing.T) {
	m, _ := deploymentLab(t)
	c := m.newCronAgent()
	c.wake(t.Context(), minute0)
	c.all.Wait()
	for _, path := range []string{m.host.cronMinute(), m.host.activity()} {
		if _, e := os.Lstat(path); !os.IsNotExist(e) {
			t.Fatal("wrote", path)
		}
	}
}

// A minute whose start still waits is not over, however late the others are.
func TestCronMinuteStaysOpen(t *testing.T) {
	h := cronLab(t)
	c := h.newCronAgent()
	saved := func(want time.Time) {
		t.Helper()
		raw, e := os.ReadFile(h.host.cronMinute())
		must(t, e)
		if got := strings.TrimSpace(string(raw)); got != want.Format(time.RFC3339) {
			t.Fatal(got, want)
		}
	}
	one, two := minute0.Add(time.Minute), minute0.Add(2*time.Minute)
	c.begin(one)
	c.begin(two)
	c.done(two)
	saved(minute0)
	c.done(one)
	saved(one)
}

// An emergency rollback has the host while a deployment waits. It must not
// end the pause of that deployment.
func TestEmergencyKeepsPause(t *testing.T) {
	h := cronLab(t)
	h.schedule(t, "Reports", "0 0 1 1 *")
	labSQL(t, h.SiteManager, "INSERT INTO cron_pauses(site_id,source,holder) SELECT id,'change','"+uuid.NewString()+"' FROM sites")
	write := func(ctx context.Context) {
		must(t, h.inventoryContext(ctx, true, func(*inventory.Store, inventory.Server) error { return nil }))
	}
	write(asCaller(t.Context(), emergency))
	if !h.paused(t) {
		t.Fatal("ended the pause of another change")
	}
	write(t.Context())
	if h.paused(t) {
		t.Fatal("still paused")
	}
}
