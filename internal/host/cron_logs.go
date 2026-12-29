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

	"github.com/keelstead/keelstead/internal/activity"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

// ManagementCronLogs is ManagementLogs for the runs of the cron jobs. An
// output has no times, so its lines have the second in which their run started,
// and its last line says how the run ended. The nanoseconds only number the
// lines of one second, for the next page.
func (m SiteManager) ManagementCronLogs(ctx context.Context, id string, since, until time.Time, limit int) (out management.LogPage, before time.Time, err error) {
	out.Status, out.Lines = "ok", []management.LogLine{}
	if limit < 1 || limit > site.MaxTail || !since.Before(until) {
		return out, before, errors.New("invalid log window")
	}
	var names map[string]string
	if err = m.deploymentRead(ctx, id, func(db *inventory.Store, s site.Site) error {
		var e error
		names, e = jobNames(db, s.ID)
		return e
	}); err != nil {
		return
	}
	page := &newestRows{limit: limit, budget: management.LogBytes}
	if err = m.cronRows(id, names, logWindow{since: since, until: until, done: page.done}, func(row logRow) error {
		page.add(row)
		return nil
	}); err != nil {
		return
	}
	rows, before := page.result()
	for _, row := range rows {
		out.Lines = append(out.Lines, management.LogLine{Time: row.at.Format(time.RFC3339Nano), Stream: "cron", Text: row.text})
	}
	out.Truncated = page.more && len(out.Lines) < limit
	return out, before, nil
}

func jobNames(db *inventory.Store, id string) (map[string]string, error) {
	names := map[string]string{management.PurgeJob(id): purgeName}
	jobs, err := db.CronJobs(id)
	for _, j := range jobs {
		names[j.ID] = j.Name
	}
	return names, err
}

// cronRows gives the lines of the runs, the oldest first or, for a page, the
// newest second first.
func (m SiteManager) cronRows(id string, names map[string]string, w logWindow, emit func(logRow) error) error {
	if !m.host.hasActivity() {
		return nil
	}
	return m.host.withActivity(func(a *activity.Store) error {
		runs, err := a.SiteRuns(id, w.since, w.until.Add(time.Second-1))
		if err != nil {
			return err
		}
		if w.done == nil {
			slices.Reverse(runs)
		}
		for len(runs) > 0 {
			second := runs[0].At()
			end := slices.IndexFunc(runs, func(r activity.Run) bool { return !r.At().Equal(second) })
			if end < 0 {
				end = len(runs)
			}
			group := runs[:end]
			runs = runs[end:]
			if w.done != nil {
				if w.done(second.Add(time.Second)) {
					return nil
				}
				slices.Reverse(group)
			}
			line := 0
			for _, r := range group {
				text, err := runLines(a, id, r)
				if err != nil {
					return err
				}
				for _, t := range text {
					at := second.Add(time.Duration(line))
					if line++; !at.Before(w.until) {
						continue
					}
					if err = emit(logRow{at, management.CronSource, "", "[" + names[r.Job] + "] " + t}); err != nil {
						return err
					}
				}
			}
		}
		return nil
	})
}

func (r *siteReader) cron(_ context.Context, w logWindow, emit func(logRow) error) error {
	return r.m.cronRows(r.site.ID, r.jobs, w, func(row logRow) error {
		row.text = r.hide(row.text)
		return emit(row)
	})
}

func runLines(a *activity.Store, siteID string, r activity.Run) ([]string, error) {
	o, _, err := a.Output(r.ID, siteID, time.Now())
	if err != nil {
		return nil, err
	}
	var lines []string
	if text := strings.TrimRight(strings.ToValidUTF8(string(o.Body), "\uFFFD"), "\n"); text != "" {
		lines = strings.Split(text, "\n")
	}
	return append(lines, runSummary(r)), nil
}

// runSummary says in one line how a run ended.
func runSummary(r activity.Run) string {
	took := r.Finished.Sub(r.Started).Round(time.Second)
	switch r.State {
	case "running":
		return "running"
	case "ok":
		return fmt.Sprintf("finished after %s", took)
	case "timed_out":
		return fmt.Sprintf("reached its time limit after %s", took)
	case "stopped":
		if r.Reason == cronRollback {
			return "stopped by a rollback"
		}
		return "stopped"
	case "interrupted":
		return "interrupted, nobody knows whether it finished"
	case "skipped":
		switch r.Reason {
		case cronOverlap:
			return "skipped, the previous run was still going"
		case cronBusy:
			return "skipped, the server was busy"
		case cronMissed:
			return "skipped, Keelstead was not running"
		case cronClock:
			return "skipped, the clock of the server went back"
		}
		return "skipped, a deployment was in progress"
	}
	switch {
	case r.Reason == inventory.StepMissing:
		return "failed, the version online does not have this program"
	case r.Reason == cronStartFailed:
		return "failed, it could not start"
	case r.Exit < 0:
		return fmt.Sprintf("failed after %s", took)
	}
	return fmt.Sprintf("failed with exit code %d after %s", r.Exit, took)
}
