// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"text/tabwriter"

	"github.com/keelstead/keelstead/internal/host"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

type routingManager interface {
	Routing(context.Context, string) (management.RoutingState, error)
	PreviewRoutingRevert(string, int64) (host.RoutingRevert, error)
	RevertRouting(context.Context, string, int64, string) error
}

func routingCommand(args []string, out, errs io.Writer, m routingManager) int {
	invalid := func() int {
		fmt.Fprintln(errs, usage)
		return 2
	}
	if len(args) < 2 {
		return invalid()
	}
	domain, err := site.Domain(args[1])
	if err != nil {
		return invalid()
	}
	if args[0] == "revert" {
		flags := flag.NewFlagSet("routing revert", flag.ContinueOnError)
		flags.SetOutput(io.Discard)
		number := flags.Int64("version", 0, "version to go back to")
		confirm := flags.String("confirm", "", "confirmation from preview")
		if flags.Parse(args[2:]) != nil || flags.NArg() != 0 || !management.ValidRevision(*number) {
			return invalid()
		}
		return revertRouting(domain, *number, *confirm, out, errs, m)
	}
	if len(args) != 2 || args[0] != "show" && args[0] != "history" {
		return invalid()
	}
	state, err := m.Routing(context.Background(), domain)
	if err != nil {
		return operationError(errs, err)
	}
	if args[0] == "history" {
		return routingHistory(domain, state, out)
	}
	if state.Active > 0 {
		fmt.Fprintf(out, "# Version %d of the settings for %s\n", state.Active, domain)
	} else {
		fmt.Fprintf(out, "# %s has no settings of its own\n", domain)
	}
	if n := len(state.Draft.Changes); n > 0 {
		fmt.Fprintf(out, "# A draft from %s waits in the dashboard. Changes: %d\n", state.Draft.Saved, n)
	}
	if state.Upgrade != "" {
		fmt.Fprintln(out, "# To change them, first run:", state.Upgrade)
	}
	// These lines are for reading. The real file has other sites as well.
	for _, line := range state.Lines {
		fmt.Fprintln(out, line)
	}
	return 0
}

func routingHistory(domain string, state management.RoutingState, out io.Writer) int {
	if len(state.History) == 0 {
		fmt.Fprintln(out, "No routing settings were applied to", domain)
		return 0
	}
	tw := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "VERSION\tAPPLIED\tIN USE\tCHANGE")
	for _, v := range state.History {
		used := ""
		if v.Active {
			used = "yes"
		}
		fmt.Fprintf(tw, "%d\t%s\t%s\t%s\n", v.Number, v.Applied, used, v.Label)
	}
	tw.Flush()
	return 0
}

func revertRouting(domain string, number int64, confirm string, out, errs io.Writer, m routingManager) int {
	if confirm != "" {
		if err := m.RevertRouting(context.Background(), domain, number, confirm); err != nil {
			return operationError(errs, err)
		}
		fmt.Fprintf(out, "Settings of version %d are in use for %s.\n", number, domain)
		return 0
	}
	r, err := m.PreviewRoutingRevert(domain, number)
	if err != nil {
		return operationError(errs, err)
	}
	fmt.Fprintf(out, "Preview only: %s goes back to the settings of version %d\n", r.Domain, r.Number)
	for _, change := range r.Changes {
		fmt.Fprintln(out, "-", change)
	}
	if len(r.Loosens) > 0 {
		fmt.Fprintln(out, "WARN  This lets in visitors who are kept out now:")
		for _, reason := range r.Loosens {
			fmt.Fprintln(out, "-", reason)
		}
	}
	fmt.Fprintln(out, "Domains and certificates stay as they are.")
	if r.Reload {
		fmt.Fprintln(out, "Caddy reloads once. The site stays online.")
	}
	fmt.Fprintf(out, "\n")
	for _, line := range r.Lines {
		fmt.Fprintln(out, line)
	}
	fmt.Fprintf(out, "\nTo confirm, run:\nkeelstead site routing revert %s --version=%d --confirm=%s\n", r.Domain, r.Number, r.Token)
	return 0
}
