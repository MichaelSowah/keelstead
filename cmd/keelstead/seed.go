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

	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/host"
)

func seedCommand(args []string, out, errs io.Writer, m host.SiteManager) int {
	f := flag.NewFlagSet("seed", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	baseline := f.String("baseline", "", "prepared clone ID")
	mask := f.String("mask", "", "private masking policy")
	check := f.Bool("check", false, "review before provisioning")
	confirm := f.String("confirm", "", "confirmation token")
	if len(args) < 2 || f.Parse(args[2:]) != nil || f.NArg() != 0 || !backup.ValidID(*baseline) || *mask == "" || *check == (*confirm != "") {
		fmt.Fprintln(errs, usage)
		return 2
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	token, e := m.SeedStage(ctx, args[0], args[1], *baseline, *mask, *confirm)
	if e != nil {
		return operationError(errs, e)
	}
	if *check {
		fmt.Fprintf(out, "Production database: %s\nNew private stage: %s\nMask policy: %s\nReview every keep rule before copying. Column coverage will be checked again during import.\nConfirmation: %s\n", args[0], args[1], *mask, token)
	} else {
		fmt.Fprintln(out, "Masked database and migration history ready. Review staged data before authorizing an image.")
	}
	return 0
}
