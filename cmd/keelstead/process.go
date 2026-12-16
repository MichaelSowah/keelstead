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
	"syscall"

	"github.com/keelstead/keelstead/internal/host"
	"github.com/keelstead/keelstead/internal/site"
)

func processCommand(role string, args []string, out, errs io.Writer, m host.SiteManager) int {
	invalid := func() int { fmt.Fprintln(errs, usage); return 2 }
	if len(args) < 2 {
		return invalid()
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
		owner := r.Owner
		if owner == "" {
			owner = "none"
		}
		fmt.Fprintln(out, "Scheduler owner:", owner)
	}
	return 0
}
