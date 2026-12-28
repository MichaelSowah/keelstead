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
	"text/tabwriter"

	"github.com/keelstead/keelstead/internal/management"
)

type phpManager interface {
	PHPImages(context.Context) ([]management.PHPImage, error)
	InstallPHP(ctx context.Context, version string) error
}

func phpCommand(args []string, out, errs io.Writer, m phpManager) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	switch {
	case len(args) == 1 && args[0] == "list":
		list, err := m.PHPImages(ctx)
		if err != nil {
			return operationError(errs, err)
		}
		if len(list) == 0 {
			fmt.Fprintln(out, "This release has no PHP images")
			return 0
		}
		w := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
		fmt.Fprintln(w, "PHP\tIMAGE\tSECURITY FIXES UNTIL\tSITES")
		for _, p := range list {
			var sites []string
			for _, s := range p.Sites {
				if s.Newer {
					s.Domain += " (newer image available)"
				}
				sites = append(sites, s.Domain)
			}
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", p.PHP, p.State, p.SupportUntil, strings.Join(sites, ", "))
		}
		w.Flush()
		return 0
	case len(args) == 2 && args[0] == "install" && management.PHPVersion(args[1]):
		if err := m.InstallPHP(ctx, args[1]); err != nil {
			return operationError(errs, err)
		}
		fmt.Fprintf(out, "PHP %s is on this server. No site changed.\n", args[1])
		return 0
	}
	fmt.Fprintln(errs, usage)
	return 2
}
