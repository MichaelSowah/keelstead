// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/keelstead/keelstead/internal/host"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

type cronManager interface {
	CronJobs(context.Context, string) (management.CronState, error)
	RunCron(ctx context.Context, domain, job string) (management.CronRun, error)
	SwitchCron(ctx context.Context, domain, job string, on bool) error
}

func cronCommand(args []string, out, errs io.Writer, m cronManager) int {
	want := map[string]int{"list": 2, "run": 3, "pause": 3, "resume": 3}
	if len(args) == 0 || len(args) != want[args[0]] {
		fmt.Fprintln(errs, usage)
		return 2
	}
	domain, err := site.Domain(args[1])
	if err != nil {
		fmt.Fprintln(errs, usage)
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	switch args[0] {
	case "list":
		state, err := m.CronJobs(ctx, domain)
		if err != nil {
			return operationError(errs, err)
		}
		showCron(out, domain, state)
	case "run":
		r, err := m.RunCron(ctx, domain, args[2])
		if err != nil {
			return operationError(errs, err)
		}
		if r.State == "running" {
			fmt.Fprintln(errs, "The job goes on. Keelstead records how it ends.")
			return 1
		}
		if r.Cut {
			fmt.Fprintln(errs, "The beginning of the output is missing.")
		}
		fmt.Fprint(out, r.Output)
		if r.Output != "" && !strings.HasSuffix(r.Output, "\n") {
			fmt.Fprintln(out)
		}
		fmt.Fprintf(errs, "%s: %s\n", args[2], host.CronSummary(r))
		if r.ExitCode != nil && *r.ExitCode > 0 {
			return *r.ExitCode
		}
		if r.State != "ok" {
			return 1
		}
	default:
		on := args[0] == "resume"
		if err := m.SwitchCron(ctx, domain, args[2], on); err != nil {
			return operationError(errs, err)
		}
		if on {
			fmt.Fprintf(out, "%s is on.\n", args[2])
		} else {
			fmt.Fprintf(out, "%s is off. A run that has started goes on.\n", args[2])
		}
	}
	return 0
}

func showCron(out io.Writer, domain string, state management.CronState) {
	if len(state.Jobs) == 0 {
		fmt.Fprintln(out, domain, "has no cron jobs.")
		return
	}
	if state.Paused {
		fmt.Fprintln(out, "Its version changes now, and no job starts until that is over.")
	}
	if state.ClockBackUntil != "" {
		fmt.Fprintf(out, "The clock of the server went back, and no job starts before %s.\n", state.ClockBackUntil)
	}
	for _, j := range state.Jobs {
		fmt.Fprintf(out, "%s\n  Schedule: %s (%s, UTC)\n  Command (at most %d min): %q\n", j.Name, j.Schedule, j.Template, j.Command.Limit, j.Command.Words)
		switch {
		case !j.Approved:
			fmt.Fprintln(out, "  Off. It came from a backup. Save it with your password in the dashboard to use it.")
		case !j.On:
			fmt.Fprintln(out, "  Off")
		default:
			fmt.Fprintln(out, "  Next run:", j.Next[0])
		}
		if j.RunsTwice {
			fmt.Fprintln(out, "  Warning: the scheduler of this site already runs this command.")
		}
		if j.Last != nil {
			fmt.Fprintf(out, "  Last run: %s, %s\n", j.Last.Start, host.CronSummary(*j.Last))
		}
		if j.Failing {
			fmt.Fprintln(out, "  Needs attention: the last three runs failed.")
		}
	}
}
