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

	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/host"
	"github.com/keelstead/keelstead/internal/inventory"
)

type retirementReader interface {
	Retired(context.Context) ([]inventory.RetiredSite, error)
	PreviewPurge(context.Context, string) (host.PurgePreview, error)
}

func showRetired(out io.Writer, s inventory.RetiredSite) {
	fmt.Fprintf(out, "%s  %s  %s  %s  application=%s  retired=%s UTC", s.ID, s.Domain, s.Kind, s.Type, s.Application, s.Archived)
	if s.Replacement != "" {
		fmt.Fprintf(out, "  domain reused by %s (preserved)", s.Replacement)
	}
	if s.Pending != "" {
		fmt.Fprintf(out, "  pending purge=%s", s.Pending)
	}
	fmt.Fprintln(out)
}

func retiredCommand(args []string, out, errs io.Writer, reader retirementReader) int {
	list := len(args) == 1 && args[0] == "retired"
	preview := (len(args) == 2 || len(args) == 3 && args[2] == "--check") && args[0] == "purge" && backup.ValidID(args[1])
	if !list && !preview {
		if m, ok := reader.(purgeCLI); ok && len(args) >= 3 && args[0] == "purge" && backup.ValidID(args[1]) {
			ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
			defer stop()
			return purgeCommand(ctx, args, out, errs, m, inventoryTTY)
		}
		fmt.Fprintln(errs, "Read-only commands: keelstead site retired | keelstead site purge UUID [--check]")
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	if list {
		rows, err := reader.Retired(ctx)
		if err != nil {
			fmt.Fprintln(errs, "Cannot list retired environments:", err)
			return 1
		}
		fmt.Fprintf(out, "Retired environments (%d).\n", len(rows))
		for _, s := range rows {
			showRetired(out, s)
		}
		return 0
	}
	p, err := reader.PreviewPurge(ctx, args[1])
	if err != nil {
		fmt.Fprintln(errs, "Preview refused:", err)
		return 1
	}
	fmt.Fprintln(out, "Read-only preview. Nothing will be removed.")
	showRetired(out, p.RetiredSite)
	fmt.Fprintf(out, "Retirement %s  inventory schema %d\n", p.Job, p.Schema)
	fmt.Fprintln(out, "Referenced rows:", strings.Join(p.Payload, ", "))
	for _, job := range p.Candidates {
		fmt.Fprintln(out, "Deployment:", job)
	}
	for _, release := range p.Releases {
		fmt.Fprintln(out, "Referenced release:", release)
	}
	for _, resource := range p.Resources {
		fmt.Fprintln(out, "Resource:", resource)
	}
	fmt.Fprintf(out, "Estimated logical size of inspected files and database: %d bytes. Disk space recoverable is unknown.\n", p.Bytes)
	if p.Incomplete {
		fmt.Fprintln(out, "Incomplete inspection. Unverified resources are excluded from the estimate.")
	}
	for _, item := range p.History {
		fmt.Fprintln(out, "Retain:", item)
	}
	fmt.Fprintln(out, "Keep Docker images and volumes, Caddy configuration, history, backups and off-site copies.")
	if p.Database.ID != "" {
		fmt.Fprintln(out, host.DatabaseWaiver)
	} else {
		fmt.Fprintln(out, "Recovery coverage unproven. Removal requires inventory 27 and a fresh check with --backup=UUID or --waive-backup.")
	}
	for _, reason := range p.Blockers {
		fmt.Fprintln(out, "Blocked:", reason)
	}
	if len(p.Blockers) > 0 {
		return 1
	}
	fmt.Fprintln(out, "No blockers found in the inspected state. This preview cannot authorize removal.")
	return 0
}
