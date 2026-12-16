// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"context"
	"fmt"
	"io"

	"github.com/keelstead/keelstead/internal/host"
	"github.com/keelstead/keelstead/internal/site"
)

func databaseCommand(args []string, out, errs io.Writer, m host.SiteManager) int {
	if len(args) == 1 && args[0] == "list" {
		sites, err := m.List()
		if err != nil {
			return operationError(errs, err)
		}
		fmt.Fprintln(out, "SITE\tNAME\tDATABASE\tSTATE")
		for _, s := range sites {
			if d := s.Database; d.ID != "" {
				fmt.Fprintf(out, "%s\t%s\t%s\t%s\n", s.Domain, d.Name, d.Physical(), d.State)
			}
		}
		return 0
	}
	if len(args) != 3 || (args[0] != "create" && args[0] != "status") || site.DatabaseName(args[2]) != nil {
		fmt.Fprintln(errs, usage)
		return 2
	}
	d, err := m.Database(context.Background(), args[1], args[2], args[0] == "create")
	if err != nil {
		return operationError(errs, err)
	}
	fmt.Fprintf(out, "Database %s (%s) ready. Application and migration roles verified.\n", d.Name, d.Physical())
	return 0
}
