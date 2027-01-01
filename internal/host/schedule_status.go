// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
)

const differs = "The timer on the server and the saved schedule differ. Save the schedule again."

// scheduleRow is one schedule in the inventory. ready is false before schema 35,
// where the timer is all there is.
type scheduleRow struct {
	inventory.BackupSchedule
	ready bool
}

// removed reports a timer that somebody removed. Its files stay, turned off.
func (r scheduleRow) removed(enabled bool) bool { return r.ready && r.ID == "" && !enabled }

// settings puts the timer and the row together. ok is false if one of them is
// for another kind, which a change that was cut off can leave behind.
func (r scheduleRow) settings(calendar string, enabled bool) (s management.ScheduleSettings, ok bool) {
	s, ok = management.ReadCalendar(calendar)
	s.Enabled, s.Retention = enabled, r.Keep
	kind := strings.ToLower(s.Frequency)
	if r.ID == "" {
		return s, ok && kind == "daily"
	}
	return s, ok && kind == r.Kind
}

func (m SiteManager) describe(s *management.BackupSchedule, row scheduleRow, t timerTarget, enabled bool) {
	set, same := row.settings(s.Daily, enabled)
	s.Settings = set
	if s.Offsite {
		s.To = cmp.Or(row.Destination, management.FileDestination)
	}
	if set.Frequency != management.Daily {
		s.Daily = ""
	}
	if s.Inconsistent || !same || row.Destination != "" && !s.Offsite {
		s.Inconsistent, s.Health, s.HealthText = true, management.ScheduleAttention, differs
	}
	history, err := m.BackupHistory()
	if err != nil {
		if s.Health == "" {
			s.Health, s.HealthText = management.ScheduleAttention, "The list of runs cannot be read."
		}
		return
	}
	r := recordOf(history, t.scope)
	if r.last != nil {
		s.Last = catalogueTime(r.last.Started)
	}
	if s.Inconsistent {
		return
	}
	if !enabled {
		s.Health = management.ScheduleDisabled
		return
	}
	s.Health, s.HealthText = r.health(set, r.since(t), time.Now(), s.LastFailed)
}

// since is when the time for the next backup began. A new schedule, or one that
// changed, is not late yet.
func (r scheduleRecord) since(t timerTarget) (since time.Time) {
	if info, e := os.Stat(t.path(".timer")); e == nil {
		since = info.ModTime()
	}
	if r.last != nil && r.last.State == "complete" && r.last.Finished.After(since) {
		since = r.last.Finished
	}
	return since
}

// scheduleFacts reads the row and what the form needs for its estimate. What
// the other schedules will still need is not free any more.
func (m SiteManager) scheduleFacts(ctx context.Context, db *inventory.Store, h inventory.Server, id string) (row scheduleRow, facts management.ScheduleFacts, err error) {
	if row.ready, err = db.ProtectionReady(); err != nil {
		return
	}
	if !row.ready {
		if facts.Upgrade, err = db.NextStep(); err != nil {
			return
		}
	}
	all, err := db.BackupSchedules()
	if err != nil {
		return
	}
	row.BackupSchedule = all[id]
	if facts.Stats, err = m.scheduleStats(ctx, h, id, all); err != nil && ctx.Err() == nil {
		err = nil // The page says that it does not know.
	}
	return
}

func (m SiteManager) scheduleStats(ctx context.Context, h inventory.Server, id string, all map[string]inventory.BackupSchedule) (*management.ScheduleStats, error) {
	root, err := m.host.captureRoot()
	if err != nil {
		return nil, err
	}
	free, err := backup.Room(ctx, root)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(m.host.backups())
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	stats := &management.ScheduleStats{Count: len(entries), Capacity: management.BackupSlots}
	type scope struct {
		newest Receipt
		count  int
	}
	scopes := map[string]*scope{"host": {}}
	for site := range all {
		scopes[scopeOf(site)] = &scope{}
	}
	if scopes[scopeOf(id)] == nil {
		scopes[scopeOf(id)] = &scope{}
	}
	for _, entry := range entries {
		if err = ctx.Err(); err != nil {
			return nil, err
		}
		if !backup.ValidID(entry.Name()) {
			continue
		}
		r, e := m.readReceipt(entry.Name())
		if e != nil || r.ServerID != h.ID || scopes[r.Scope] == nil || r.Size <= 0 {
			continue
		}
		s := scopes[r.Scope]
		if r.Completed.After(s.newest.Completed) {
			s.newest = r
		}
		if r.Schedule != "" && r.Schedule == all[rowSite(r.Scope)].ID {
			s.count++
		}
	}
	mine := scopes[scopeOf(id)]
	stats.Scheduled = mine.count
	if mine.newest.ID != "" {
		stats.LastBytes = &mine.newest.Size
	}
	for site, other := range all {
		if site == id {
			continue
		}
		disk, e := timerFor(h.ID, site).disk()
		set, ok := scheduleRow{other, true}.settings(disk.Daily, disk.Enabled)
		if e != nil || !ok || !disk.Enabled {
			continue
		}
		s := scopes[scopeOf(site)]
		more := set.Growth(s.count)
		stats.Count += more
		need := uint64(more) * uint64(s.newest.Size)
		free -= min(free, need)
	}
	stats.FreeBytes = int64(min(free, 1<<62))
	return stats, nil
}

// checkSchedule refuses what the server cannot keep. The page knows the same
// numbers, but it is never the only check.
func checkSchedule(row scheduleRow, facts management.ScheduleFacts, next management.ScheduleSettings) (*management.ScheduleEstimate, error) {
	if !row.ready {
		if !next.Plain() {
			field := "frequency"
			if next.Frequency == management.Daily {
				field = "retention"
			}
			return nil, &management.RoutingError{Code: "upgrade_required", Field: field, Command: facts.Upgrade}
		}
		return nil, nil
	}
	if facts.Stats == nil {
		return nil, fmt.Errorf("cannot read the free space of the server: %w", agent.Refusal("unavailable"))
	}
	e := next.Estimate(*facts.Stats)
	if next.Enabled && e.NoSpace {
		return nil, fmt.Errorf("too little space: this keeps %d backups of %d bytes, and %d bytes are free: %w", e.Copies, *facts.Stats.LastBytes, facts.Stats.FreeBytes, agent.Refusal("insufficient_storage"))
	}
	if next.Enabled && e.Over {
		return nil, fmt.Errorf("too many backups on the server: this needs room for %d, and the limit is %d: %w", e.Total, facts.Stats.Capacity, agent.Refusal("backup_list_full"))
	}
	return &e, nil
}

func scopeOf(site string) string {
	if site == "" {
		return "host"
	}
	return site
}
