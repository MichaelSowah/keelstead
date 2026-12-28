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
		}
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
	if len(args) == 2 && args[0] == "push" && backup.ValidID(args[1]) {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		return pushBackup(ctx, m, args[1], out, errs)
	}
	offsite := len(args) > 1 && args[len(args)-1] == "--offsite"
	if offsite {
		if args[0] != "schedule" && args[0] != "create" && args[0] != "run" {
			fmt.Fprintln(errs, usage)
			return 2
		}
		args = args[:len(args)-1]
	}
	if len(args) == 1 && args[0] == "create" {
		return createBackup("", "", "", offsite, out, errs, m)
	}
	if len(args) == 3 && args[0] == "run" && backup.ValidID(args[1]) && (args[2] == "host" || backup.ValidID(args[2])) {
		return createBackup("", args[1], args[2], offsite, out, errs, m)
	}
	if len(args) == 2 && args[0] == "unschedule" && backup.ValidID(args[1]) {
		if err := m.UnscheduleBackup(args[1], errs); err != nil {
			return operationError(errs, err)
		}
		fmt.Fprintln(out, "Disabled schedule:", args[1])
		return 0
	}
	if (len(args) == 2 || len(args) == 3 && args[1] != "") && args[0] == "schedule" && strings.HasPrefix(args[len(args)-1], "--daily=") {
		domain := ""
		if len(args) == 3 {
			domain = args[1]
		}
		daily := strings.TrimPrefix(args[len(args)-1], "--daily=")
		id, err := m.ScheduleBackup(domain, daily, offsite, errs)
		if err != nil {
			return operationError(errs, err)
		}
		fmt.Fprintf(out, "Schedule: %s\nDaily: %s UTC\n", id, daily)
		return 0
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

func createBackup(domain, server, scope string, offsite bool, out, errs io.Writer, m host.SiteManager) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, 6*time.Hour)
	defer cancel()
	var r host.Receipt
	var err error
	if server != "" {
		r, err = m.ScheduledBackup(ctx, server, scope, version)
	} else {
		r, err = m.Backup(ctx, domain, version)
	}
	if err != nil {
		var partial *host.PartialBackup
		if errors.As(err, &partial) {
			for _, site := range partial.Saved {
				fmt.Fprintln(out, "Fallback site backup:", site.ID, site.Scope, site.SHA256)
				if offsite {
					pushBackup(ctx, m, site.ID, out, errs)
				}
			}
		}
		return operationError(errs, err)
	}
	fmt.Fprintf(out, "Backup: %s\nScope: %s\nCompleted: %s\nBytes: %d\nSHA256: %s\n", r.ID, r.Scope, r.Completed.Format(time.RFC3339), r.Size, r.SHA256)
	printKept(out, r.Kept)
	if offsite {
		return pushBackup(ctx, m, r.ID, out, errs)
	}
	return 0
}

func pushBackup(ctx context.Context, m host.SiteManager, id string, out, errs io.Writer) int {
	if err := m.PushBackup(ctx, id); err != nil {
		return operationError(errs, fmt.Errorf("off-site copy incomplete, retry keelstead backup push %s: %w", id, err))
	}
	fmt.Fprintln(out, "Verified off-site archive and receipt:", id)
	return 0
}

// printKept names what is not in a backup, or only as it was while it changed.
func printKept(out io.Writer, list []host.KeptWarning) {
	for _, w := range list {
		fmt.Fprintf(out, "Warning: look at %d entries in the kept folder %s of %s:\n", w.Count, w.Path, w.Site)
		for _, n := range w.Named {
			fmt.Fprintf(out, "  %q %s\n", n.Path, n.Text())
		}
		if more := w.Count - len(w.Named); more > 0 {
			fmt.Fprintf(out, "  and %d more\n", more)
		}
	}
}
