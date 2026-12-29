// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

func (l *scheduleLab) attempt(a Attempt) string {
	l.Helper()
	a.ID = uuid.NewString()
	must(l.T, os.MkdirAll(l.host.attempts(), 0700))
	data, _ := json.Marshal(a)
	must(l.T, os.WriteFile(filepath.Join(l.host.attempts(), a.ID+".json"), data, 0600))
	return a.ID
}

func (l *scheduleLab) history() []Attempt {
	l.Helper()
	list, err := l.BackupHistory()
	must(l.T, err)
	return list
}

// systemd does not start a second run while one still works.
func TestSkippedSlots(t *testing.T) {
	hourly := management.ScheduleSettings{Frequency: management.Hourly, Minute: 5}
	at := func(clock string) time.Time {
		v, err := time.Parse("15:04:05", clock)
		must(t, err)
		return v
	}
	for name, c := range map[string]struct {
		set       management.ScheduleSettings
		from, now string
		want      []string
	}{
		"short run":              {hourly, "10:05:00", "10:20:00", nil},
		"longer than an hour":    {hourly, "10:05:00", "11:30:00", []string{"11:05"}},
		"longer than two hours":  {hourly, "10:05:03", "12:05:30", []string{"11:05", "12:05"}},
		"ends as the next is up": {hourly, "10:05:00", "11:05:01", nil},
		"missed run at noon":     {hourly, "10:50:00", "11:10:00", []string{"11:05"}},
		"daily":                  {management.ScheduleSettings{Frequency: management.Daily, Time: "11:00"}, "10:05:00", "12:00:00", nil},
	} {
		var got []string
		for _, slot := range skippedSlots(c.set, at(c.from), at(c.now)) {
			got = append(got, slot.Format("15:04"))
		}
		if !slices.Equal(got, c.want) {
			t.Error(name, got)
		}
	}
}

func TestScheduleNamesSkipped(t *testing.T) {
	l := scheduled(t, "*:05", 7)
	now := time.Date(2026, 12, 20, 13, 0, 0, 0, time.UTC)
	must(t, os.MkdirAll(l.host.attempts(), 0700))
	must(t, l.nameSkipped(l.s.ServerID, l.r.Scope, now.Add(-2*time.Hour-time.Minute), now))
	var got []string
	for _, a := range l.history() {
		if a.Kind != "scheduled" || a.State != "skipped" || a.Reason != "still_running" || a.Scope != l.s.ID {
			t.Error(a)
		}
		got = append(got, a.Started.Format("15:04"))
	}
	if !slices.Equal(got, []string{"12:05", "11:05"}) {
		t.Error(got)
	}
	rows, _, _, err := l.ManagementCatalogue(t.Context(), l.s.ID, 0)
	must(t, err)
	if len(rows) < 2 || rows[0].State != "skipped" {
		t.Errorf("%+v", rows)
	}
	list, err := l.ManagementBackups(t.Context(), l.s.ID)
	must(t, err)
	if s := list.Schedule; s == nil || s.Health != management.ScheduleActive || !strings.Contains(s.HealthText, "was skipped") || s.Last != "" {
		t.Errorf("%+v", s)
	}
}

// The whole of a scheduled run, as the timer starts it.
func TestScheduledRun(t *testing.T) {
	l := scheduled(t, "02:00", 7)
	l.daily(1, 6)
	old := l.put(9 * day)
	run := l.StartScheduled(t.Context(), l.s.ServerID, l.s.ID)
	r, err := l.ScheduledBackup(t.Context(), l.s.ServerID, l.s.ID, "test")
	must(t, err)
	gone, err := run.Keep(t.Context())
	must(t, err)
	must(t, run.End())
	if len(gone) != 1 || gone[0].ID != old || !l.left()[r.ID] {
		t.Fatal(gone)
	}

	// A failed check stops the deletion, not the backup, and the page says so.
	l.put(9 * day)
	l.damage(l.put(time.Hour))
	l.attempt(Attempt{Kind: "offsite", Scope: r.ID, State: "complete", Archive: r.ID, Started: time.Now(), Finished: time.Now()})
	run = l.StartScheduled(t.Context(), l.s.ServerID, l.s.ID)
	if gone, err = run.Keep(t.Context()); err == nil || len(gone) != 0 {
		t.Fatal(gone, err)
	}
	must(t, run.End())
	list, err := l.ManagementBackups(t.Context(), l.s.ID)
	must(t, err)
	if s := list.Schedule; s.Health != management.ScheduleAttention || !strings.Contains(s.HealthText, "failed its check") {
		t.Errorf("%+v", s)
	}
	if e := l.backupHealth(time.Now()).Err; e == nil || !strings.Contains(e.Error(), "kept_damaged") {
		t.Error(e)
	}
	rows, _, _, err := l.ManagementCatalogue(t.Context(), l.s.ID, 0)
	must(t, err)
	for _, row := range rows {
		if row.Kind == "retention" {
			t.Error("the list of backups shows a failed deletion")
		}
	}
	// The next complete run settles it.
	_, err = l.ScheduledBackup(t.Context(), l.s.ServerID, l.s.ID, "test")
	must(t, err)
	if list, err = l.ManagementBackups(t.Context(), l.s.ID); err != nil || list.Schedule.Health != management.ScheduleActive {
		t.Errorf("%+v %v", list.Schedule, err)
	}
}

func TestScheduleKeepsLastRuns(t *testing.T) {
	l := scheduled(t, "*:05", 7)
	now := time.Now().UTC()
	kept := l.put(0)
	at := func(n int) time.Time { return now.Add(-time.Duration(n) * time.Hour) }
	stay, goes := map[string]bool{}, []string{}
	add := func(stays bool, a Attempt) {
		a.Finished = a.Started
		if a.State == "" {
			a.State = "failed"
		}
		if id := l.attempt(a); stays {
			stay[id] = true
		} else {
			goes = append(goes, id)
		}
	}
	add(true, Attempt{Kind: "scheduled", Scope: l.s.ID, Started: now.Add(time.Hour)})
	for n := range 103 {
		add(n < 100, Attempt{Kind: "scheduled", Scope: l.s.ID, Started: at(n)})
	}
	for n := range 3 {
		add(true, Attempt{Kind: "scheduled", Scope: "host", Started: at(900 + n)})
		add(true, Attempt{Kind: "manual", Scope: l.s.Domain, Started: at(900 + n)})
		add(n == 0, Attempt{Kind: "retention", Scope: l.s.ID, Started: at(900 + n)})
	}
	add(true, Attempt{Kind: "offsite", Scope: kept, Schedule: l.row.ID, Started: at(900)})
	add(false, Attempt{Kind: "offsite", Scope: uuid.NewString(), Schedule: l.row.ID, Started: at(900)})
	add(true, Attempt{Kind: "offsite", Scope: uuid.NewString(), Started: at(900)})
	add(true, Attempt{Kind: "verify", Scope: uuid.NewString(), Schedule: l.row.ID, RequestID: uuid.NewString(), Started: at(900)})
	must(t, l.trimAttempts(l.s.ID, now))
	left := l.history()
	for _, a := range left {
		if !stay[a.ID] {
			t.Error("stayed", a)
		}
	}
	if len(left) != len(stay) {
		t.Error("left", len(left), "of", len(stay), "and", len(goes), "had to go")
	}
}

// Before schema 35 a run leaves nothing that the version before cannot read.
func TestScheduledRunOldSchema(t *testing.T) {
	m, _ := backupFixture(t)
	s, err := m.Create(site.Spec{Domain: "old.test", Type: "static", Health: "/"})
	must(t, err)
	run := m.StartScheduled(t.Context(), s.ServerID, s.ID)
	_, err = m.ScheduledBackup(t.Context(), s.ServerID, s.ID, "test")
	must(t, err)
	run.started = run.started.Add(-5 * time.Hour)
	gone, err := run.Keep(t.Context())
	must(t, errors.Join(err, run.End()))
	history, err := m.BackupHistory()
	must(t, err)
	if len(gone) != 0 || len(history) != 1 || history[0].State != "complete" {
		t.Error(gone, history)
	}
}

// Each kind has its own time before somebody should look.
func TestScheduleHealth(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		kind string
		age  time.Duration
		want string
	}{
		{management.Hourly, 5 * time.Hour, "active"}, {management.Hourly, 7 * time.Hour, "attention"},
		{management.Daily, 35 * time.Hour, "active"}, {management.Daily, 37 * time.Hour, "attention"},
		{management.Weekly, 8 * day, "active"}, {management.Weekly, 9 * day, "attention"},
	} {
		if got, text := (scheduleRecord{}).health(management.ScheduleSettings{Frequency: c.kind}, now.Add(-c.age), now, false); got != c.want || (text == "") != (got == "active") {
			t.Error(c, got, text)
		}
	}
	scope := uuid.NewString()
	run := func(ago int, a Attempt) Attempt {
		a.Started = now.Add(-time.Duration(ago) * time.Hour)
		a.Finished = a.Started
		if a.Scope == "" {
			a.Scope = scope
		}
		if a.Kind == "" {
			a.Kind = "scheduled"
		}
		return a
	}
	done := run(3, Attempt{State: "complete", Archive: "copy"})
	for name, c := range map[string]struct {
		history    []Attempt
		code, text string
	}{
		"complete":      {[]Attempt{done}, "active", ""},
		"failed":        {[]Attempt{run(1, Attempt{State: "failed", Reason: "storage"}), done}, "failed", "too little space"},
		"partial":       {[]Attempt{run(1, Attempt{State: "partial", Skipped: []string{"shop.test"}}), done}, "failed", "shop.test"},
		"copy failed":   {[]Attempt{run(1, Attempt{Kind: "offsite", Scope: "copy", State: "failed"}), done}, "failed", "its copy"},
		"copy repeated": {[]Attempt{run(1, Attempt{Kind: "offsite", Scope: "copy", State: "complete"}), run(2, Attempt{Kind: "offsite", Scope: "copy", State: "failed"}), done}, "active", ""},
		"not deleted":   {[]Attempt{run(1, Attempt{Kind: "retention", State: "failed", Reason: "not_deleted"}), done}, "attention", "could not be deleted"},
		"other site":    {[]Attempt{run(1, Attempt{Scope: "host", State: "failed"}), done}, "active", ""},
		"by hand":       {[]Attempt{run(1, Attempt{Kind: "manual", State: "failed"}), done}, "active", ""},
	} {
		code, text := recordOf(c.history, scope).health(management.ScheduleSettings{Frequency: management.Daily}, now.Add(-time.Hour), now, false)
		if code != c.code || !strings.Contains(text, c.text) || (c.text == "") != (text == "") {
			t.Error(name, code, text)
		}
	}
}

// Doctor asks the schedule. A weekly server is fine after eight days.
func TestDoctorAsksSchedule(t *testing.T) {
	for calendar, limit := range map[string]time.Duration{"02:00": 36 * time.Hour, "Sun 02:00": 7*day + 36*time.Hour, "*:05": 6 * time.Hour} {
		m, _ := newServer(t)
		s, err := m.Create(site.Spec{Domain: "shop.test", Type: "static", Health: "/"})
		must(t, err)
		l := scheduledOn(t, m, s, "host", calendar, 0)
		run, err := l.ScheduledBackup(t.Context(), s.ServerID, "host", "test")
		must(t, err)
		late := func(age time.Duration) bool {
			err := l.backupHealth(run.Completed.Add(age)).Err
			return err != nil && strings.Contains(err.Error(), "check host backup age")
		}
		if late(limit-time.Minute) || !late(limit+time.Hour) {
			t.Error(calendar, l.backupHealth(run.Completed.Add(limit-time.Minute)).Err, l.backupHealth(run.Completed.Add(limit+time.Hour)).Err)
		}
	}
}

// The terminal has the same rules as the page.
func TestScheduleCommand(t *testing.T) {
	l := scheduled(t, "02:00", 0)
	var calls []string
	timers := scheduler{dir: scheduleDir, ctl: func(args ...string) error { calls = append(calls, args[0]); return nil }}
	row := func() (r inventory.BackupSchedule) {
		must(t, l.withInventory(false, func(db *inventory.Store, _ inventory.Server) (err error) {
			r, err = db.BackupSchedule(l.s.ID)
			return
		}))
		return
	}
	days := func(n int) *int { return &n }
	set := func(calendar string, keep *int) error {
		timers.keep = keep
		_, _, err := l.schedule(l.s.Domain, calendar, timers)
		return err
	}
	first := row()
	must(t, set("*:05", days(7)))
	if r := row(); r.Kind != "hourly" || r.Keep != 7 || r.ID != first.ID || len(calls) != 3 {
		t.Error(r, calls)
	}
	// Without a period the one before stays.
	must(t, set("02:00", nil))
	if r := row(); r.Kind != "daily" || r.Keep != 7 {
		t.Error(r)
	}
	if set("Sun 02:00", nil) == nil || set("02:00", days(8)) == nil || row().Kind != "daily" {
		t.Error("accepted a period that does not fit")
	}
	// Only another period leaves the timer alone.
	calls = nil
	must(t, set("02:00", days(30)))
	if row().Keep != 30 || len(calls) != 0 {
		t.Error(row(), calls)
	}
	for n := range management.BackupSlots - 20 {
		must(t, os.MkdirAll(filepath.Join(l.host.backups(), "entry-"+uuid.NewString()), 0700))
		_ = n
	}
	var refused agent.Refusal
	if err := set("02:00", days(90)); !errors.As(err, &refused) || refused != "backup_list_full" || row().Keep != 30 {
		t.Error(err, row())
	}
	if text := l.listWarning(); !strings.Contains(text, "entries in backups") {
		t.Error(text)
	}
	must(t, l.withInventory(true, func(db *inventory.Store, h inventory.Server) error { return l.unschedule(db, h, l.s.ID, timers) }))
	if row() != (inventory.BackupSchedule{}) {
		t.Error(row())
	}
}

func TestCheckSchedule(t *testing.T) {
	size := int64(100)
	set := management.ScheduleSettings{Frequency: management.Daily, Time: "02:00", Retention: 7, Enabled: true}
	facts := func(free int64, count int) management.ScheduleFacts {
		return management.ScheduleFacts{Upgrade: "upgrade", Stats: &management.ScheduleStats{LastBytes: &size, FreeBytes: free, Count: count, Capacity: management.BackupSlots}}
	}
	ready := scheduleRow{ready: true}
	code := func(row scheduleRow, f management.ScheduleFacts, s management.ScheduleSettings) string {
		_, err := checkSchedule(row, f, s)
		if wrong := management.ProblemOf(err); wrong != nil {
			return wrong.Code + " " + wrong.Field
		}
		var refused agent.Refusal
		errors.As(err, &refused)
		return string(refused)
	}
	off, plain, hourly := set, set, set
	off.Enabled = false
	plain.Retention = 0
	hourly.Frequency, hourly.Time = management.Hourly, ""
	for _, c := range []struct {
		name, got, want string
	}{
		{"fits", code(ready, facts(800, 0), set), ""},
		{"no space", code(ready, facts(799, 0), set), "insufficient_storage"},
		{"list", code(ready, facts(800, management.BackupSlots-7), set), "backup_list_full"},
		{"last place", code(ready, facts(800, management.BackupSlots-8), set), ""},
		{"turned off", code(ready, facts(0, management.BackupSlots), off), ""},
		{"unknown space", code(ready, management.ScheduleFacts{}, set), "unavailable"},
		{"old schema", code(scheduleRow{}, facts(0, 0), set), "upgrade_required retention"},
		{"old schema, hourly", code(scheduleRow{}, facts(0, 0), hourly), "upgrade_required frequency"},
		{"old schema, as before", code(scheduleRow{}, management.ScheduleFacts{}, plain), ""},
	} {
		if c.got != c.want {
			t.Error(c.name, c.got)
		}
	}
}

// What other schedules will still need is not free for this one.
func TestScheduleFacts(t *testing.T) {
	l := scheduled(t, "02:00", 7)
	l.daily(0, 2)
	facts := func(id string) (f management.ScheduleFacts) {
		must(t, l.withInventory(false, func(db *inventory.Store, h inventory.Server) (err error) {
			_, f, err = l.scheduleFacts(t.Context(), db, h, id)
			return
		}))
		return
	}
	mine, server := facts(l.s.ID).Stats, facts("").Stats
	if *mine.LastBytes != l.r.Size || mine.Count != 3 || mine.Scheduled != 3 || mine.Capacity != management.BackupSlots {
		t.Errorf("%+v", mine)
	}
	// Eight are needed for seven days, and three are there.
	if server.LastBytes != nil || server.Count != 8 || server.Scheduled != 0 {
		t.Errorf("%+v", server)
	}
}

// A timer from before schema 35 has no row. It works as before, and nothing
// deletes its backups.
func TestScheduleWithoutRow(t *testing.T) {
	l := scheduled(t, "02:00", 7)
	must(t, l.withInventory(true, func(db *inventory.Store, _ inventory.Server) error { return db.RemoveBackupSchedule(l.s.ID) }))
	list, err := l.ManagementBackups(t.Context(), l.s.ID)
	must(t, err)
	want := management.ScheduleSettings{Frequency: management.Daily, Time: "02:00", Enabled: true}
	if s := list.Schedule; s == nil || s.Settings != want || s.Health != management.ScheduleActive || s.Daily != "02:00" {
		t.Fatalf("%+v", s)
	}
	run := l.StartScheduled(t.Context(), l.s.ServerID, l.s.ID)
	l.daily(20, 25)
	r, err := l.ScheduledBackup(t.Context(), l.s.ServerID, l.s.ID, "test")
	must(t, err)
	if gone, err := run.Keep(t.Context()); err != nil || len(gone) != 0 || r.Schedule != "" {
		t.Error(gone, err, r.Schedule)
	}
	// Turned off and without a row it is a removed one.
	target := timerFor(l.s.ServerID, l.s.ID)
	must(t, os.Remove(filepath.Join(scheduleDir, "timers.target.wants", target.name(".timer"))))
	if list, err = l.ManagementBackups(t.Context(), l.s.ID); err != nil || list.Schedule != nil {
		t.Error(list.Schedule, err)
	}
	l.save("02:00", 0)
	if list, err = l.ManagementBackups(t.Context(), l.s.ID); err != nil || list.Schedule == nil || list.Schedule.Health != management.ScheduleDisabled {
		t.Error(list.Schedule, err)
	}
	// The two say different things after a change that was cut off.
	l.save("Sun 02:00", 14)
	if list, err = l.ManagementBackups(t.Context(), l.s.ID); err != nil || list.Schedule.Health != management.ScheduleAttention || list.Schedule.HealthText != differs {
		t.Error(list.Schedule, err)
	}
}

// The form for a new site makes the same schedule as the page of backups.
func TestSetupSchedule(t *testing.T) {
	h := setupHostLab(t, 35)
	id := uuid.NewString()
	if _, out := h.run(t, id, "setup", laravelForm()); out.State != agent.Success {
		t.Fatal(out)
	}
	must(t, h.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
		row, err := db.BackupSchedule(id)
		if row.ID == "" || row.Kind != "daily" || row.Keep != 0 {
			t.Error(row)
		}
		return err
	}))
}
