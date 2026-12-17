// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"

	"github.com/keelstead/keelstead/internal/host"
	"github.com/keelstead/keelstead/internal/site"
)

func processCommand(role string, args []string, out, errs io.Writer, m host.SiteManager) int {
	invalid := func() int { fmt.Fprintln(errs, usage); return 2 }
	if role == "worker" && len(args) == 1 && args[0] == "--upgrade" {
		if err := m.UpgradeWorkers(context.Background()); err != nil {
			return operationError(errs, err)
		}
		fmt.Fprintln(out, "Worker inventory ready (schema 25). Running processes unchanged.")
		return 0
	}

	if len(args) < 2 {
		return invalid()
	}
	// Group mutations stay unavailable until deployment and recovery
	// handle every slot. Inspection is read-only on all supported schemas.
	if role == "worker" && len(args) == 2 && args[1] == "--list" {
		groups, err := m.WorkerGroups(context.Background(), args[0])
		if err != nil {
			return operationError(errs, err)
		}
		printWorkerGroups(out, groups)
		return 0
	}

	if role == "worker" && len(args) == 3 && args[1] == "--force" {
		confirm, ok := strings.CutPrefix(args[2], "--confirm=")
		if args[2] == "--check" {
			confirm = ""
		} else if !ok || confirm == "" {
			return invalid()
		}
		token, e := m.ForceWorker(context.Background(), args[0], confirm)
		if e != nil {
			return operationError(errs, e)
		}
		if confirm == "" && token == "" {
			fmt.Fprintln(out, "Drain completed. No workers need forced removal. Reconcile enabled processes.")
		} else if confirm == "" {
			fmt.Fprintln(out, "Forcing this draining worker can lose or duplicate in-flight jobs. Check the queue before retrying rollback.")
			fmt.Fprintln(out, "Confirmation:", token)
		} else {
			fmt.Fprintln(out, "Worker removed. Retry the interrupted operation or reconcile enabled processes.")
		}
		return 0
	}
	req := site.Process{Role: role}
	f := flag.NewFlagSet(role, flag.ContinueOnError)
	f.SetOutput(io.Discard)
	status := f.Bool("status", false, "inspect the production process")
	disable := f.Bool("disable", false, "stop and remove the command")
	f.BoolVar(&req.Enabled, "enable", false, "run a long-lived command")
	f.IntVar(&req.GraceSeconds, "drain-timeout", 30, "graceful stop wait in seconds")
	flags := args[1:]
	cmd := slices.Index(flags, "--")
	if cmd >= 0 {
		req.Args = flags[cmd+1:]
		flags = flags[:cmd]
	}
	if f.Parse(flags) != nil || f.NArg() != 0 {
		return invalid()
	}
	if req.Enabled {
		if *disable || *status || req.Validate() != nil {
			return invalid()
		}
	} else if cmd >= 0 || f.NFlag() != 1 || *disable == *status {
		return invalid()
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if !*status {
		if err := m.SetProcess(ctx, args[0], req); err != nil {
			return operationError(errs, err)
		}
	}
	r, err := m.ProcessStatus(ctx, args[0], role)
	if err != nil {
		return operationError(errs, err)
	}
	fmt.Fprintf(out, "%s: %s enabled=%t draining=%t drain=%ds deployment=%s\n", role, r.State, r.Enabled, r.Draining, r.GraceSeconds, r.Deployment)
	if role == "scheduler" {
		if r.BlockedBy != "" {
			fmt.Fprintln(out, "Waiting for", r.BlockedBy)
		}
		owner := r.Owner
		if owner == "" {
			owner = "none"
		}
		fmt.Fprintln(out, "Scheduler owner:", owner)
	}
	return 0
}

func printWorkerGroups(out io.Writer, groups []host.WorkerGroupStatus) {
	if len(groups) == 0 {
		fmt.Fprintln(out, "No worker groups.")
	}
	for _, g := range groups {
		fmt.Fprintf(out, "%s desired=%d running=%d draining=%d\n", g.Name, g.Desired, g.Running, g.Draining)
		for _, slot := range g.Slots {
			fmt.Fprintf(out, "  slot=%d state=%s draining=%t deployment=%s container=%s", slot.Number, slot.State, slot.Draining, slot.Deployment, slot.Container)
			if slot.InspectionError != "" {
				fmt.Fprintf(out, " error=%q", slot.InspectionError)
			}
			fmt.Fprintln(out)
		}
	}
}
