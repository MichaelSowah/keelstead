// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"context"
	"encoding/hex"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/host"
)

func restoreCommand(args []string, in io.Reader, out, errs io.Writer, m host.SiteManager) int {
	invalid := func() int { fmt.Fprintln(errs, usage); return 2 }
	if len(args) < 2 || !backup.ValidID(args[0]) {
		return invalid()
	}
	flags := flag.NewFlagSet("restore", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	path := flags.String("archive", "", "private decrypted host tar")
	target := flags.String("to", "", "new private .test site for a scoped archive")
	check := flags.Bool("check", false, "check source and target")
	token := flags.String("confirm", "", "reviewed confirmation")
	if flags.Parse(args[1:]) != nil || flags.NArg() != 0 || *path == "" || *check == (*token != "") {
		return invalid()
	}
	if !*check {
		if b, e := hex.DecodeString(*token); e != nil || len(b) != 32 {
			return invalid()
		}
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	start := time.Now()
	if *target != "" {
		p, e := m.RestoreSite(ctx, args[0], *path, *target, *token, in)
		if e != nil {
			return operationError(errs, e)
		}
		fmt.Fprintf(out, "Source: %s revision %d\nPrivate target: %s\n", p.Source, p.Revision, p.Target)
		if p.Image != "" {
			fmt.Fprintln(out, "Image:", p.Image)
		}
		if len(p.Users) > 0 {
			fmt.Fprintln(out, "Database users to add again on the copy, with new passwords:")
			for _, u := range p.Users {
				fmt.Fprintln(out, " ", u)
			}
		}
		if len(p.Accounts) > 0 {
			fmt.Fprintln(out, "SFTP accounts that the copy does not get, because their name is taken on this server:")
			for _, name := range p.Accounts {
				fmt.Fprintln(out, " ", name)
			}
		}
		host.PrintKept(out, p.Kept, 0)
		if p.NoFiles != "" {
			fmt.Fprintf(out, "Warning: the site was stopped, so the copy gets its data but no version and no files. Afterwards deploy %s. Until then only the archive has its files, so keep it.\n", p.NoFiles)
		}
		if *check {
			fmt.Fprintln(out, "Confirmation:", p.Confirmation)
		} else if p.Stopped || p.Revision == 0 {
			fmt.Fprintln(out, "Data imported without starting the application. Deploy explicitly to start it.")
		} else {
			fmt.Fprintln(out, "Verified private recovery over HTTPS. Processes remain suspended.")
		}
		return 0
	}
	plan, err := m.Restore(ctx, args[0], *path, *token, in)
	if err != nil {
		return operationError(errs, err)
	}
	fmt.Fprintf(out, "Source: %s\nTarget: %s\nRecovery point: %s\nRetired: %d\n", plan.Source, plan.Target, plan.RecoveryPoint.UTC().Format(time.RFC3339), plan.Retired)
	if plan.Retired > 0 {
		fmt.Fprintln(out, "Warning: this snapshot can reintroduce retired data removed after capture. It remains retired.")
	}
	for _, s := range plan.Sites {
		fmt.Fprintf(out, "%s %s revision=%d database=%t uploads=%t stopped=%t\n", s.Domain, s.Type, s.Revision, s.Database.ID != "", s.Uploads, s.Stopped)
	}
	host.PrintKept(out, plan.Kept, 0)
	for _, s := range plan.NotStarted {
		fmt.Fprintf(out, "Warning: %s is stopped, because its version could not be made ready: %q\n", s.Domain, s.Reason)
		fmt.Fprintf(out, "Correct the cause, then try again: keelstead site start %s\n", s.Domain)
	}
	fmt.Fprintln(out, "Private recovery only. Application schedules and workers are suspended.")
	if *check {
		fmt.Fprintln(out, "Confirmation:", plan.Confirmation)
	} else {
		fmt.Fprintln(out, "Restored and verified local routes in", time.Since(start).Round(time.Millisecond))
	}
	return 0
}
