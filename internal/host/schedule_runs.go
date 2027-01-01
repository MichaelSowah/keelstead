// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/destination"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
)

// scheduleAttempts is how many runs each schedule remembers.
const scheduleAttempts = 100

// Reasons of attempts that only a schedule has.
const (
	stillRunning  = "still_running"
	keptDamaged   = "kept_damaged"
	notRetained   = "not_deleted"
	skippedState  = "skipped"
	retentionKind = "retention"
)

// copyProblems are sentences for the page. Every code of the package destination
// has one.
var copyProblems = func() map[string]string {
	all := map[string]string{}
	for _, code := range destination.Reasons() {
		text := destination.Reason(code).Error()
		all[code] = strings.ToUpper(text[:1]) + text[1:] + "."
	}
	return all
}()

// ScheduledRun is what a schedule does around its backup.
type ScheduledRun struct {
	m             SiteManager
	server, scope string
	started       time.Time
}

// StartScheduled comes before the backup, so that End knows how long it took.
func (m SiteManager) StartScheduled(server, scope string) ScheduledRun {
	return ScheduledRun{m: m, server: server, scope: scope, started: time.Now()}
}

// ready is false before schema 35. The version before does not know what the
// steps here write, and it can still come back then. A stop of the service must
// not stop this short read.
func (r ScheduledRun) ready() (ready bool, err error) {
	if r.server == "" {
		return false, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	err = r.m.inventoryContext(ctx, false, func(db *inventory.Store, h inventory.Server) (err error) {
		ready, err = db.ProtectionReady()
		ready = ready && h.ID == r.server
		return err
	})
	return ready, err
}

// Keep deletes what the schedule no longer keeps. It comes after a complete
// backup. A failure leaves that backup as good as it is, and the page shows it
// until the next complete run.
func (r ScheduledRun) Keep(ctx context.Context) ([]Receipt, error) {
	if ready, err := r.ready(); err != nil || !ready {
		return nil, err
	}
	gone, err := r.m.retain(ctx, r.server, r.scope, time.Now())
	if err != nil {
		_, note := r.m.trackAttempt(Attempt{ID: uuid.NewString(), Kind: retentionKind, Scope: r.scope}, func() (Receipt, error) { return Receipt{}, retainError{err} })
		var same retainError
		if !errors.As(note, &same) {
			err = errors.Join(err, note)
		}
	}
	return gone, err
}

// retainError keeps a failed deletion apart from a failed backup.
type retainError struct{ error }

func (e retainError) Unwrap() error { return e.error }

func (e retainError) reason() string {
	if errors.Is(e, errKeptDamaged) {
		return keptDamaged
	}
	return notRetained
}

// Clean deletes the old copies at the destination of the schedule. It comes after
// the transfer, whether that worked or not.
func (r ScheduledRun) Clean(ctx context.Context) error {
	if ready, err := r.ready(); err != nil || !ready {
		return err
	}
	return r.m.cleanCopies(ctx, r.scope, time.Now())
}

// End names the runs that did not start because this one still ran, and forgets
// what is older than the last 100 runs.
func (r ScheduledRun) End() error {
	if ready, err := r.ready(); err != nil || !ready {
		return err
	}
	return errors.Join(r.m.nameSkipped(r.server, r.scope, r.started, time.Now()), r.m.trimAttempts(r.scope, time.Now()))
}

// skippedSlots are the times in this span at which the schedule would have
// started again. systemd ignores them while the service still runs. from has the
// clock that cannot jump, so its difference to now is how long it really took.
func skippedSlots(set management.ScheduleSettings, from, now time.Time) (out []time.Time) {
	if set.Frequency != management.Hourly {
		return nil // Six hours are the limit, and the others are a day apart.
	}
	took := now.Sub(from)
	now = now.UTC().Round(0)
	// A run that ends just as the next one is due still lets that one start.
	begin, end := now.Add(-took), now.Add(-2*time.Second)
	for at := begin.Truncate(time.Hour).Add(time.Duration(set.Minute) * time.Minute); !at.After(end) && len(out) < 24; at = at.Add(time.Hour) {
		if at.After(begin) {
			out = append(out, at)
		}
	}
	return out
}

func (m SiteManager) nameSkipped(server, scope string, from, now time.Time) error {
	disk, err := timerFor(server, rowSite(scope)).disk()
	if err != nil || !disk.Enabled {
		return err
	}
	set, _ := management.ReadCalendar(disk.Daily)
	for _, at := range skippedSlots(set, from, now) {
		a := Attempt{ID: uuid.NewString(), Kind: "scheduled", Scope: scope, State: skippedState, Reason: stillRunning, Started: at, Finished: at}
		data, _ := json.Marshal(a)
		if err := writeNew(filepath.Join(m.host.attempts(), a.ID+".json"), data); err != nil {
			return err
		}
	}
	return nil
}

// trimAttempts also takes the checks and copies of backups that a schedule
// deleted. Entries from the time ahead of a wrong clock do not count, or they
// would push out the new ones.
func (m SiteManager) trimAttempts(scope string, now time.Time) error {
	history, err := m.BackupHistory()
	if err != nil {
		return err
	}
	seen := map[string]int{}
	var failed []error
	for _, a := range history {
		limit := scheduleAttempts
		switch {
		case a.Started.After(now) || a.RequestID != "":
			continue // A job still reads what belongs to it.
		case a.Kind == "scheduled" && a.Scope == scope:
		case a.Kind == "fallback" && scope == "host":
		case a.Kind == retentionKind && a.Scope == scope:
			limit = 1
		case a.Schedule != "" && backup.ValidID(a.Scope):
			if _, e := os.Lstat(filepath.Join(m.host.backups(), a.Scope)); !errors.Is(e, os.ErrNotExist) {
				continue
			}
			limit = 0
		default:
			continue
		}
		key := a.Kind + "/" + a.Scope + "/" + a.Destination
		if seen[key]++; seen[key] <= limit {
			continue
		}
		if e := os.Remove(filepath.Join(m.host.attempts(), a.ID+".json")); e != nil && !errors.Is(e, os.ErrNotExist) {
			failed = append(failed, e)
		}
	}
	return errors.Join(failed...)
}

// How old the last backup may be before somebody should look.
func backupAge(set management.ScheduleSettings) time.Duration {
	switch set.Frequency {
	case management.Hourly:
		return 6 * time.Hour
	case management.Weekly:
		return 7*24*time.Hour + 36*time.Hour
	}
	return 36 * time.Hour
}

// scheduleRecord is what the attempts say about one schedule.
type scheduleRecord struct {
	last, retention, skipped *Attempt
	// copyFailed is the reason why the last copy did not arrive.
	copyFailed string
}

func recordOf(history []Attempt, scope string) (r scheduleRecord) {
	for i := range history {
		a := &history[i]
		if a.Scope != scope {
			continue
		}
		switch {
		case a.Kind == retentionKind && r.last == nil && r.retention == nil:
			r.retention = a
		case a.Kind == "scheduled" && a.State == skippedState && r.last == nil && r.skipped == nil:
			r.skipped = a
		case a.Kind == "scheduled" && a.State != skippedState && r.last == nil:
			r.last = a
		}
	}
	if r.last == nil || r.last.State != "complete" {
		return r
	}
	for _, a := range history {
		if a.Kind == "offsite" && a.Scope == r.last.Archive {
			if a.State == "failed" {
				r.copyFailed = cmp.Or(a.Reason, "other")
			}
			break
		}
	}
	return r
}

const shownTime = "2 January 15:04 UTC"

// health is the state for the page and one sentence that says why. since is the
// newest of the last backup and the last change of the schedule.
func (r scheduleRecord) health(set management.ScheduleSettings, since, now time.Time, serviceFailed bool) (code, text string) {
	at := func(a *Attempt) string { return a.Started.UTC().Format(shownTime) }
	switch {
	case r.last != nil && (r.last.State == "failed" || r.last.State == "partial" || r.last.State == "cancelled"):
		why := map[string]string{
			"storage":      "There was too little space on the server.",
			"cancelled":    "It was stopped.",
			"stale_target": "The site does not exist any more.",
		}[r.last.Reason]
		if r.last.State == "partial" {
			why = "Not saved: " + strings.Join(r.last.Skipped, ", ") + "."
		}
		return management.ScheduleFailed, strings.TrimSpace("The run on " + at(r.last) + " failed. " + why)
	case r.copyFailed != "":
		return management.ScheduleFailed, strings.TrimSpace("The backup on " + at(r.last) + " is complete here, but its copy to the other place failed. " + copyProblems[r.copyFailed])
	case serviceFailed:
		return management.ScheduleFailed, "The last run ended with an error."
	case r.retention != nil && r.retention.Reason == keptDamaged:
		return management.ScheduleAttention, "No old backup was deleted, because one of the newest two failed its check."
	case r.retention != nil && r.retention.Destination != "":
		return management.ScheduleAttention, strings.TrimSpace("Old copies at the other place could not be deleted on " + at(r.retention) + ". " + copyProblems[r.retention.Reason])
	case r.retention != nil:
		return management.ScheduleAttention, "Old backups could not be deleted on " + at(r.retention) + "."
	case !since.IsZero() && now.Sub(since) > backupAge(set):
		return management.ScheduleAttention, "The last backup is late. It should run " + strings.ToLower(set.Frequency) + ", and the newest is from " + since.UTC().Format(shownTime) + "."
	case r.skipped != nil:
		return management.ScheduleActive, "The run on " + at(r.skipped) + " was skipped, because the one before it was still running."
	}
	return management.ScheduleActive, ""
}

// listWarning is for the time before the lists stop. Before inventory 35
// nothing makes room again, so doctor stays quiet as it was.
func (m SiteManager) listWarning() string {
	if ready, err := m.schema35(); err != nil || !ready {
		return ""
	}
	for _, dir := range []string{m.host.backups(), m.host.attempts()} {
		names, err := os.ReadDir(dir)
		if err == nil && len(names) >= management.BackupSlots*85/100 {
			return fmt.Sprintf("%d entries in %s, the lists stop at %d", len(names), filepath.Base(dir), management.BackupSlots)
		}
	}
	return ""
}
