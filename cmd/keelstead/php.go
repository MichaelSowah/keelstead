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
	Images(ctx context.Context, kind string) ([]management.PHPImage, error)
	InstallImage(ctx context.Context, version string) error
}

// imageCommand is for the versions of PHP, Node.js and Python.
func imageCommand(kind string, args []string, out, errs io.Writer, m phpManager) int {
	name, valid := "PHP", management.PHPVersion
	if kind == "node" {
		name, valid = "Node.js", management.NodeVersion
	} else if kind == "python" {
		name, valid = "Python", management.PythonVersion
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	switch {
	case len(args) == 1 && args[0] == "list":
		list, err := m.Images(ctx, kind)
		if err != nil {
			return operationError(errs, err)
		}
		if len(list) == 0 {
			fmt.Fprintf(out, "This release has no %s images\n", name)
			return 0
		}
		w := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
		fmt.Fprintln(w, strings.ToUpper(name)+"\tIMAGE\tSECURITY FIXES UNTIL\tSITES")
		for _, p := range list {
			var sites []string
			for _, s := range p.Sites {
				if s.Newer {
					s.Domain += " (newer image available)"
				}
				sites = append(sites, s.Domain)
			}
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", p.Release(), p.State, p.SupportUntil, strings.Join(sites, ", "))
		}
		w.Flush()
		return 0
	case len(args) == 2 && args[0] == "install" && valid(args[1]):
		if err := m.InstallImage(ctx, args[1]); err != nil {
			return operationError(errs, err)
		}
		fmt.Fprintf(out, "%s %s is on this server. No site changed.\n", name, args[1])
		return 0
	}
	fmt.Fprintln(errs, usage)
	return 2
}
