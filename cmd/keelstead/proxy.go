// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/keelstead/keelstead/internal/site"
)

type follower interface {
	Follow(ctx context.Context, domain string, on bool) error
}

// followCommand switches whether a reverse proxy takes a new address of its
// upstream by itself.
func followCommand(args []string, out, errs io.Writer, m follower) int {
	if len(args) != 2 || args[1] != "--on" && args[1] != "--off" {
		fmt.Fprintln(errs, usage)
		return 2
	}
	domain, err := site.Domain(args[0])
	if err != nil {
		fmt.Fprintln(errs, err)
		return 2
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	on := args[1] == "--on"
	if err = m.Follow(ctx, domain, on); err != nil {
		return operationError(errs, err)
	}
	if on {
		fmt.Fprintln(out, "This site now takes a new address of its upstream by itself, if it is public, has the right certificate and answers.")
	} else {
		fmt.Fprintln(out, "This site keeps its address until you approve another one.")
	}
	return 0
}

// showForward tells what the upstream gets. A version from before these choices
// has none.
func showForward(out io.Writer, s site.Site) {
	switch s.Active.Host {
	case site.SendsVisitor:
		fmt.Fprintln(out, "Host for the upstream: the domain that the visitor asked for")
	case site.SendsUpstream:
		fmt.Fprintln(out, "Host for the upstream:", s.Active.Origin.Name())
	default:
		return
	}
	if s.Follows {
		fmt.Fprintln(out, "Follows DNS changes: yes")
	}
}
