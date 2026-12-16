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
	"time"

	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/host"
)

func backupCommand(args []string, in io.Reader, out, errs io.Writer, m host.SiteManager) int {
	if len(args) == 1 && args[0] == "create" {
		return createBackup("", "", "", out, errs, m)
	}
	if len(args) == 3 && args[0] == "run" && backup.ValidID(args[1]) && (args[2] == "host" || backup.ValidID(args[2])) {
		return createBackup("", args[1], args[2], out, errs, m)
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
		id, err := m.ScheduleBackup(domain, daily, errs)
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
			return 0
		}
		if len(args) == 2 {
			r, err := m.VerifyBackup(args[1])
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

func createBackup(domain, server, scope string, out, errs io.Writer, m host.SiteManager) int {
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
		return operationError(errs, err)
	}
	fmt.Fprintf(out, "Backup: %s\nScope: %s\nCompleted: %s\nBytes: %d\nSHA256: %s\n", r.ID, r.Scope, r.Completed.Format(time.RFC3339), r.Size, r.SHA256)
	return 0
}
