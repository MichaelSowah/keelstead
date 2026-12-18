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

func runCommand(args []string, out, errs io.Writer, m host.SiteManager) int {
	sep := slices.Index(args, "--")
	if sep < 1 || sep+1 >= len(args) {
		fmt.Fprintln(errs, usage)
		return 2
	}
	flags := flag.NewFlagSet("run", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	o := host.RunOptions{Args: args[sep+1:]}
	flags.StringVar(&o.Image, "image", "", "approved digest")
	flags.StringVar(&o.MigrationID, "migration-id", "", "stable migration identifier")
	flags.BoolVar(&o.HistoryReviewed, "history-reviewed", false, "operator checked prior migration outcomes")
	flags.BoolVar(&o.Migration, "migration", false, "migration role")
	flags.BoolVar(&o.BackupConfirmed, "backup-confirmed", false, "operator verified a recoverable backup")
	if err := flags.Parse(args[1:sep]); err != nil || flags.NArg() != 0 || (o.Image != "" && site.Image(o.Image) != nil) || o.Migration != o.BackupConfirmed || o.Migration != (o.MigrationID != "") || o.HistoryReviewed && !o.Migration {
		fmt.Fprintln(errs, usage)
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	code, err := m.Run(ctx, args[0], o, out)
	if err != nil {
		if code > 0 {
			fmt.Fprintln(errs, err)
			return code
		}
		return operationError(errs, err)
	}
	return code
}
