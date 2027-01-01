// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/host"
	"github.com/keelstead/keelstead/internal/management"
)

func backupCommand(args []string, in io.Reader, out, errs io.Writer, m host.SiteManager) int {
	if len(args) == 3 && args[0] == "cutover" {
		token := strings.TrimPrefix(args[2], "--confirm=")
		if args[2] == "--check" {
			token = ""
		} else if token == "" || token == args[2] {
			return 2
		}
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer cancel()
		plan, e := m.Cutover(ctx, args[1], token)
		if e != nil {
			return operationError(errs, e)
		}
		fmt.Fprintln(out, "Public HTTPS:", plan.Domain)
		if token == "" {
			fmt.Fprintln(out, "Reviewed revision:", plan.Revision, "Production integrations and outbound traffic will be enabled. Keep the original host offline.")
			fmt.Fprintln(out, "Confirmation:", plan.Confirmation)
		} else {
			fmt.Fprintln(out, "Verified public route. Workers and schedulers remain suspended.")
			showReturned(out, plan.Returned)
		}
		return 0
	}
	if len(args) == 1 && args[0] == "history" {
		log, e := m.BackupHistory()
		if e != nil {
			return operationError(errs, e)
		}
		showHistory(out, log, m.BackupWarnings)
		return 0
	}
	if len(args) == 3 && args[0] == "prune" && strings.HasPrefix(args[1], "--keep=") {
		keep, e := strconv.Atoi(strings.TrimPrefix(args[1], "--keep="))
		token := strings.TrimPrefix(args[2], "--confirm=")
		if e != nil || args[2] != "--check" && (token == "" || token == args[2]) {
			fmt.Fprintln(errs, usage)
			return 2
		}
		if args[2] == "--check" {
			token = ""
		}
		plan, e := m.Prune(keep, token)
		if e != nil {
			return operationError(errs, e)
		}
		for _, r := range plan.Remove {
			fmt.Fprintln(out, r.ID, r.Scope, r.Completed.Format(time.RFC3339))
		}
		if token == "" && plan.Confirmation != "" {
			fmt.Fprintln(out, "Confirmation:", plan.Confirmation)
		} else {
			fmt.Fprintln(out, "Pruned:", len(plan.Remove))
		}
		return 0
	}
	if len(args) > 0 && args[0] == "restore" {
		return restoreCommand(args[1:], in, out, errs, m)
	}
	if len(args) > 1 && args[0] == "push" && backup.ValidID(args[1]) {
		name := ""
		if len(args) == 3 {
			name, _ = strings.CutPrefix(args[2], "--to=")
		}
		if len(args) > 3 || len(args) == 3 && (name == "" || name == args[2]) {
			fmt.Fprintln(errs, usage)
			return 2
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		return pushBackup(ctx, m, args[1], name, out, errs)
	}
	args, offsite, to := offsiteArg(args)
	if offsite {
		if args[0] != "schedule" && args[0] != "create" && (args[0] != "run" || to != "") {
			fmt.Fprintln(errs, usage)
			return 2
		}
	}
	if len(args) == 1 && args[0] == "create" {
		return createBackup("", "", "", offsite, to, out, errs, m)
	}
	if len(args) == 3 && args[0] == "run" && backup.ValidID(args[1]) && (args[2] == "host" || backup.ValidID(args[2])) {
		return createBackup("", args[1], args[2], offsite, "", out, errs, m)
	}
	if len(args) == 2 && args[0] == "unschedule" && backup.ValidID(args[1]) {
		if err := m.UnscheduleBackup(args[1], errs); err != nil {
			return operationError(errs, err)
		}
		fmt.Fprintln(out, "Disabled schedule:", args[1])
		return 0
	}
	if len(args) > 1 && args[0] == "schedule" {
		if domain, calendar, keep, ok := scheduleArgs(args[1:]); ok {
			id, set, err := m.ScheduleBackup(domain, calendar, keep, offsite, to, errs)
			if err != nil {
				return operationError(errs, err)
			}
			showSchedule(out, id, set, offsite)
			return 0
		}
	}
	if len(args) >= 2 && args[0] == "verify" && backup.ValidID(args[1]) {
		if len(args) == 3 && args[2] == "--stdin" {
			manifest, err := backup.Verify(in, args[1])
			if err != nil {
				return operationError(errs, err)
			}
			fmt.Fprintf(out, "Verified manifest %s (%d environments, %d members)\n", manifest.ID, len(manifest.Environments), len(manifest.Entries))
			if c := manifest.Coverage; c != nil {
				fmt.Fprintf(out, "Retirement coverage v1 SHA256: %s\n", c.Digest())
				for _, target := range c.Targets {
					state := "captured"
					if target.Incomplete {
						state = "incomplete"
					}
					fmt.Fprintf(out, "  %s %s %s\n", target.Environment, state, target.Fingerprint())
				}
			}
			return 0
		}
		if len(args) == 2 {
			r, err := m.CheckBackup(args[1])
			if err != nil {
				return operationError(errs, err)
			}
			fmt.Fprintln(out, "Verified ciphertext SHA256:", r.SHA256)
			return 0
		}
	}
	fmt.Fprintln(errs, usage)
	return 2
}

// offsiteArg takes --offsite or --offsite=NAME from the end.
func offsiteArg(args []string) (rest []string, offsite bool, name string) {
	if len(args) < 2 {
		return args, false, ""
	}
	last := args[len(args)-1]
	if name, offsite = strings.CutPrefix(last, "--offsite="); offsite {
		offsite = name != ""
	} else {
		name, offsite = "", last == "--offsite"
	}
	if offsite {
		args = args[:len(args)-1]
	}
	return args, offsite, name
}

func createBackup(domain, server, scope string, offsite bool, to string, out, errs io.Writer, m host.SiteManager) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, 6*time.Hour)
	defer cancel()
	var r host.Receipt
	var err error
	var run host.ScheduledRun
	if server != "" {
		run = m.StartScheduled(server, scope)
		defer func() {
			if e := run.End(); e != nil {
				fmt.Fprintln(errs, "The list of runs is not complete:", e)
			}
		}()
		r, err = m.ScheduledBackup(ctx, server, scope, version)
	} else {
		r, err = m.Backup(ctx, domain, version)
	}
	if err != nil {
		var partial *host.PartialBackup
		if errors.As(err, &partial) {
			for _, site := range partial.Saved {
				fmt.Fprintln(out, "Fallback site backup:", site.ID, site.Scope, site.SHA256)
				host.PrintKept(out, site.Kept, site.KeptMore)
				if offsite {
					pushBackup(ctx, m, site.ID, to, out, errs)
				}
			}
		}
		cleanCopies(ctx, run, offsite, errs)
		return operationError(errs, err)
	}
	fmt.Fprintf(out, "Backup: %s\nScope: %s\nCompleted: %s\nBytes: %d\nSHA256: %s\n", r.ID, r.Scope, r.Completed.Format(time.RFC3339), r.Size, r.SHA256)
	host.PrintKept(out, r.Kept, r.KeptMore)
	keepScheduled(ctx, run, out, errs)
	code := 0
	if offsite {
		code = pushBackup(ctx, m, r.ID, to, out, errs)
	}
	cleanCopies(ctx, run, offsite, errs)
	return code
}

func cleanCopies(ctx context.Context, run host.ScheduledRun, offsite bool, errs io.Writer) {
	if !offsite {
		return
	}
	if err := run.Clean(ctx); err != nil {
		fmt.Fprintln(errs, "Old copies at the destination stay:", err)
	}
}

// keepScheduled never fails the run, because its backup is complete.
func keepScheduled(ctx context.Context, run host.ScheduledRun, out, errs io.Writer) {
	gone, err := run.Keep(ctx)
	for _, r := range gone {
		fmt.Fprintln(out, "Deleted old backup:", r.ID, r.Scope, r.Completed.Format(time.RFC3339))
	}
	if err != nil {
		fmt.Fprintln(errs, "Old backups of this schedule stay:", err)
	}
}

// scheduleArgs reads [DOMAIN] FREQUENCY [--keep=DAYS]. keep is nil without one.
func scheduleArgs(args []string) (domain, calendar string, keep *int, ok bool) {
	if args[0] != "" && !strings.HasPrefix(args[0], "--") {
		domain, args = args[0], args[1:]
	}
	if len(args) < 1 || len(args) > 2 {
		return "", "", nil, false
	}
	name, value, _ := strings.Cut(args[0], "=")
	switch name {
	case "--hourly":
		calendar = "*:" + value
	case "--daily":
		calendar = value
	case "--weekly":
		day, clock, _ := strings.Cut(value, "@")
		calendar = day + " " + clock
		for _, full := range management.Weekdays() {
			if strings.EqualFold(day, full) || strings.EqualFold(day, full[:3]) {
				calendar = full[:3] + " " + clock
			}
		}
	default:
		return "", "", nil, false
	}
	if set, valid := management.ReadCalendar(calendar); !valid || "--"+strings.ToLower(set.Frequency) != name {
		return "", "", nil, false
	}
	if len(args) == 2 {
		days, found := strings.CutPrefix(args[1], "--keep=")
		n, e := strconv.Atoi(days)
		if days == "manual" {
			n, e = 0, nil
		} else if n < 1 {
			found = false
		}
		if !found || e != nil {
			return "", "", nil, false
		}
		keep = &n
	}
	return domain, calendar, keep, true
}

func showSchedule(out io.Writer, id string, set management.ScheduleSettings, offsite bool) {
	fmt.Fprintf(out, "Schedule: %s\n%s: %s UTC\n", id, set.Frequency, set.Calendar())
	if set.Retention == 0 {
		fmt.Fprintln(out, "Keep: manual, this schedule deletes nothing")
	} else {
		fmt.Fprintf(out, "Keep: %d days, at least the newest two. Only backups made by this schedule are deleted.\n", set.Retention)
		if offsite {
			fmt.Fprintln(out, "How long copies stay at a destination is a setting of the destination. Nothing is deleted at the one of offsite.json.")
		}
	}
	fmt.Fprintln(out, "If a run was missed, it can start now.")
}

func pushBackup(ctx context.Context, m host.SiteManager, id, to string, out, errs io.Writer) int {
	if err := m.PushBackup(ctx, id, to); err != nil {
		return operationError(errs, fmt.Errorf("off-site copy incomplete, retry keelstead backup push %s: %w", id, err))
	}
	fmt.Fprintln(out, "Verified off-site archive and receipt:", id)
	return 0
}

// showHistory also has what each backup that is still there lacks.
func showHistory(out io.Writer, log []host.Attempt, warnings func(string) ([]host.KeptWarning, int)) {
	for _, a := range log {
		detail := "attempt=" + a.ID
		if a.Reason != "" {
			detail += " reason=" + a.Reason
		}
		if a.Blame != "" {
			detail += " largest=" + strconv.Quote(a.Blame)
		}
		if a.RetryOf != "" {
			detail += " retry-of=" + a.RetryOf
		}
		fmt.Fprintln(out, a.Started.Format(time.RFC3339), a.Kind, a.Scope, a.State, a.Archive, strings.Join(a.Skipped, ","), detail)
		if a.Archive != "" && a.Kind != "verify" && a.Kind != "offsite" {
			kept, more := warnings(a.Archive)
			host.PrintKept(out, kept, more)
		}
	}
}
