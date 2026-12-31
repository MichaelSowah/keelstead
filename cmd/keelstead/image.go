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
	"strings"
	"syscall"

	"github.com/keelstead/keelstead/internal/host"
	"github.com/keelstead/keelstead/internal/site"
)

type imageManager interface {
	ImageSettings(context.Context, string, host.ImageChoice) (host.ImageState, error)
	ChangeStart(context.Context, string, string, int64) error
}

// siteImageCommand shows and changes what only a Docker site has: its kept
// folders, its own start command and whether two versions may run at once.
func siteImageCommand(args []string, out, errs io.Writer, m imageManager) int {
	invalid := func() int { fmt.Fprintln(errs, usage); return 2 }
	if len(args) < 1 {
		return invalid()
	}
	domain, err := site.Domain(args[0])
	if err != nil {
		fmt.Fprintln(errs, err)
		return 2
	}
	var change host.ImageChoice
	f := flag.NewFlagSet("image", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	f.Func("keep", "folder to keep", func(path string) error { change.Folders = append(change.Folders, path); return nil })
	none := f.Bool("no-folders", false, "keep no folder")
	start := f.String("start", "", "start command")
	own := f.Bool("default-start", false, "start command of the image")
	overlap := f.String("overlap", "", "yes or no")
	revision := f.Int64("expected-revision", 0, "active revision")
	if f.Parse(args[1:]) != nil || f.NArg() != 0 {
		return invalid()
	}
	given := map[string]bool{}
	f.Visit(func(f *flag.Flag) { given[f.Name] = true })
	starts := given["start"] || given["default-start"]
	settings := given["keep"] || given["no-folders"] || given["overlap"]
	if given["keep"] && *none || given["no-folders"] && !*none || given["start"] && (*own || *start == "") || given["default-start"] && !*own ||
		given["overlap"] && *overlap != "yes" && *overlap != "no" || starts && settings || given["expected-revision"] && (!starts || *revision < 1) {
		return invalid()
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if starts {
		if err = m.ChangeStart(ctx, domain, *start, *revision); err != nil {
			return operationError(errs, err)
		}
		fmt.Fprintln(out, "The start command is saved and online.")
		return 0
	}
	if *none {
		change.Folders = []string{}
	}
	if given["overlap"] {
		change.Overlap = new(*overlap == "yes")
	}
	v, err := m.ImageSettings(ctx, domain, change)
	if err != nil {
		return operationError(errs, err)
	}
	folders := "none"
	if len(v.Folders) > 0 {
		folders = strings.Join(v.Folders, ", ")
	}
	fmt.Fprintln(out, "Kept folders:", folders)
	line := v.Start
	if line == "" {
		line = "the one of the image"
	}
	fmt.Fprintln(out, "Start command:", line)
	if v.StopsFirst {
		fmt.Fprintln(out, "A new version starts after the one online has stopped. The site is off in between.")
	} else {
		fmt.Fprintln(out, "The version online answers until a new one is ready.")
	}
	if v.Overlap {
		fmt.Fprintln(out, "Warning: two versions can use the same data at once. If the application is not made for that, the data can be damaged.")
	}
	if settings {
		fmt.Fprintln(out, "Saved for the next version. Data in a folder that is no longer listed stays on the disk.")
	}
	return 0
}
