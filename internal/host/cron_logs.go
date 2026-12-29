// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"encoding/json"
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
	names := map[string]string{management.PurgeJob(id): purgeName}
	if err = m.deploymentRead(ctx, id, func(db *inventory.Store, s site.Site) error {
		jobs, e := db.CronJobs(s.ID)
		for _, j := range jobs {
			names[j.ID] = j.Name
		}
		return e
	}); err != nil || !m.host.hasActivity() {
		return
	}
	more, room := false, management.LogBytes
	err = m.host.withActivity(func(a *activity.Store) error {
		runs, e := a.SiteRuns(id, since, until.Add(time.Second-1))
		for len(runs) > 0 && !more && e == nil {
			second := runs[0].At()
			end := slices.IndexFunc(runs, func(r activity.Run) bool { return !r.At().Equal(second) })
			if end < 0 {
				end = len(runs)
			}
			group := slices.Clone(runs[:end])
			runs = runs[end:]
			slices.Reverse(group)
			var lines []management.LogLine
			for _, r := range group {
				var text []string
				if text, e = runLines(a, id, r); e != nil {
					return e
				}
				for _, line := range text {
					at := second.Add(time.Duration(len(lines)))
					lines = append(lines, management.LogLine{Time: at.Format(time.RFC3339Nano), Stream: "cron", Text: "[" + names[r.Job] + "] " + line})
				}
			}
			for i := len(lines) - 1; i >= 0; i-- {
				if !second.Add(time.Duration(i)).Before(until) {
					continue
				}
				size, _ := json.Marshal(lines[i].Text)
				if len(out.Lines) == limit || len(size) > room {
					more = true
					break
				}
				room -= len(size)
				before = second.Add(time.Duration(i))
				out.Lines = append(out.Lines, lines[i])
			}
		}
		return e
	})
	slices.Reverse(out.Lines)
	if !more {
		before = time.Time{}
	}
	out.Truncated = more && len(out.Lines) < limit
	return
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
