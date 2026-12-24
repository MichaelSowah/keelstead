// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"context"
	"errors"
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

// folderFlags adds --root and --default-root. The returned function gives nil
// without a choice and an empty value for the default.
func folderFlags(flags *flag.FlagSet) func() (*string, bool) {
	var root *string
	var none, twice bool
	flags.Func("root", "folder inside the release", func(v string) error {
		if v == "" {
			return errors.New("use --default-root for no folder")
		}
		twice = twice || root != nil
		root = &v
		return nil // Explain an invalid name with the refusal, not the usage.
	})
	flags.BoolVar(&none, "default-root", false, "no folder")
	return func() (*string, bool) {
		if none && root == nil {
			return new(string), true
		}
		return root, !none && !twice
	}
}

// fileFlags adds --files and --no-files with the same rules.
func fileFlags(flags *flag.FlagSet) func() (*string, bool) {
	var files *string
	var none, invalid bool
	flags.Func("files", "directory of files served before the upstream", func(v string) error {
		invalid = invalid || files != nil || v == ""
		files = &v
		return nil
	})
	flags.BoolFunc("no-files", "serve no files before the upstream", func(v string) error {
		none, invalid = true, invalid || v != "true"
		return nil
	})
	return func() (*string, bool) {
		if none && files == nil {
			return new(string), !invalid
		}
		return files, !none && !invalid
	}
}

func parseRun(args []string) (o host.RunOptions, ok bool) {
	sep := slices.Index(args, "--")
	if sep < 1 || sep+1 >= len(args) {
		return o, false
	}
	flags := flag.NewFlagSet("run", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	o.Args = args[sep+1:]
	folder := folderFlags(flags)
	flags.StringVar(&o.Image, "image", "", "approved digest")
	flags.StringVar(&o.MigrationID, "migration-id", "", "stable migration identifier")
	flags.BoolVar(&o.HistoryReviewed, "history-reviewed", false, "operator checked prior migration outcomes")
	flags.BoolVar(&o.Migration, "migration", false, "migration role")
	flags.BoolVar(&o.BackupConfirmed, "backup-confirmed", false, "operator verified a recoverable backup")
	if err := flags.Parse(args[1:sep]); err != nil || flags.NArg() != 0 || (o.Image != "" && site.Image(o.Image) != nil) || o.Migration != o.BackupConfirmed || o.Migration != (o.MigrationID != "") || o.HistoryReviewed && !o.Migration {
		return o, false
	}
	o.Folder, ok = folder()
	return o, ok && (o.Folder == nil || o.Image != "")
}

func runCommand(args []string, out, errs io.Writer, m host.SiteManager) int {
	o, ok := parseRun(args)
	if !ok {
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
