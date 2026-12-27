// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"context"
	"flag"
	"fmt"
	"io"

	"github.com/keelstead/keelstead/internal/host"
	"github.com/keelstead/keelstead/internal/site"
)

func deleteCommand(args []string, out, errs io.Writer, m host.SiteManager) int {
	if len(args) == 0 {
		fmt.Fprintln(errs, usage)
		return 2
	}
	flags := flag.NewFlagSet("delete", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	confirm := flags.String("confirm", "", "confirmation from preview")
	if err := flags.Parse(args[1:]); err != nil || flags.NArg() != 0 {
		return 2
	}
	domain, err := site.Domain(args[0])
	if err != nil {
		return 2
	}
	if *confirm != "" {
		if err = m.Delete(context.Background(), domain, *confirm); err != nil {
			return operationError(errs, err)
		}
		fmt.Fprintln(out, "Site retired and history archived:", domain)
		return 0
	}
	s, err := m.Status(domain)
	if err != nil {
		return operationError(errs, err)
	}
	fmt.Fprintf(out, "Preview only: %s (%s)\nType: %s  State: %s  Revision: %d\n", s.Domain, s.ID, s.Type, s.State(), s.Revision)
	if s.Direct() {
		if s.Revision > 0 {
			fmt.Fprintln(out, "Remove HTTPS route:", s.Mode)
		}
		if s.Type == "proxy" {
			fmt.Fprintln(out, "Leave upstream services untouched.")
		} else {
			fmt.Fprintln(out, "Retain static release directories.")
		}
	} else if s.Revision > 0 {
		fmt.Fprintf(out, "Remove %s HTTPS route and container %s\n", s.Mode, s.Active.ContainerID)
	}
	if s.Candidate.Open() {
		fmt.Fprintln(out, "Discard candidate:", s.Candidate.ID)
	}
	for _, d := range s.Databases() {
		fmt.Fprintf(out, "Retain database %s (%s) and disable every login, also of users you added.\n", d.Name, d.Physical())
	}
	fmt.Fprintf(out, "Retain encrypted settings, storage, backups, releases and history under the original ID.\nTo confirm, run:\nkeelstead site delete %s --confirm=%s\n", s.Domain, host.Confirmation(s))
	return 0
}
