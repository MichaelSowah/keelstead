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
	"syscall"

	"github.com/keelstead/keelstead/internal/site"
)

type runtimeChanger interface {
	ChangeRuntime(context.Context, string, site.Serving, bool, int64) error
}

// runtimeCommand changes where a site answers and its limits. A new port or
// health path is only saved by a restart that passes its check.
func runtimeCommand(args []string, out, errs io.Writer, m runtimeChanger) int {
	invalid := func() int { fmt.Fprintln(errs, usage); return 2 }
	if len(args) < 2 {
		return invalid()
	}
	domain, err := site.Domain(args[0])
	if err != nil {
		fmt.Fprintln(errs, err)
		return 2
	}
	var v site.Serving
	f := flag.NewFlagSet("runtime", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	f.IntVar(&v.Port, "port", 0, "port of the application in its container")
	f.StringVar(&v.Health, "health", "", "path that answers HTTP 200")
	f.Int64Var(&v.MemoryMiB, "memory", 0, "memory limit in MiB")
	f.IntVar(&v.GraceSeconds, "grace", 0, "seconds to finish requests")
	restart := f.Bool("restart", false, "apply now")
	revision := f.Int64("expected-revision", 0, "active revision")
	if f.Parse(args[1:]) != nil || f.NArg() != 0 {
		return invalid()
	}
	bad := v == (site.Serving{}) || !*restart && (v.Port != 0 || v.Health != "")
	f.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "port":
			bad = bad || v.Port < 1 || v.Port > 65535
		case "health":
			bad = bad || v.Health == ""
		case "memory":
			bad = bad || v.MemoryMiB < 1
		case "grace":
			bad = bad || v.GraceSeconds < 1
		case "expected-revision":
			bad = bad || *revision < 1
		}
	})
	if bad {
		return invalid()
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err = m.ChangeRuntime(ctx, domain, v, *restart, *revision); err != nil {
		return operationError(errs, err)
	}
	if *restart {
		fmt.Fprintln(out, "The new settings are saved and online.")
	} else {
		fmt.Fprintln(out, "Saved for the next restart or deployment.")
	}
	return 0
}
