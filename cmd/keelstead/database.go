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

func databaseCommand(args []string, out, errs io.Writer, m host.SiteManager) int {
	if len(args) == 1 && args[0] == "list" {
		sites, err := m.List()
		if err != nil {
			return operationError(errs, err)
		}
		fmt.Fprintln(out, "SITE\tNAME\tDATABASE\tOWNER\tSTATE")
		for _, s := range sites {
			for _, d := range s.Databases() {
				fmt.Fprintf(out, "%s\t%s\t%s\t%s\t%s\n", s.Domain, d.Name, d.Physical(), d.Role(true), d.State)
			}
		}
		return 0
	}
	usageError := func() int {
		fmt.Fprintln(errs, usage)
		return 2
	}
	if len(args) < 3 || site.DatabaseName(args[2]) != nil {
		return usageError()
	}
	var d site.Database
	var err error
	switch args[0] {
	case "create":
		c := site.DatabaseChoice{Name: args[2]}
		flags := flag.NewFlagSet("create", flag.ContinueOnError)
		flags.SetOutput(io.Discard)
		flags.StringVar(&c.Owner, "owner", "", "login that owns the tables")
		if flags.Parse(args[3:]) != nil || flags.NArg() != 0 {
			return usageError()
		}
		d, err = m.CreateDatabase(context.Background(), args[1], c)
	case "status":
		if len(args) != 3 {
			return usageError()
		}
		d, err = m.Database(context.Background(), args[1], args[2])
	default:
		return usageError()
	}
	if err != nil {
		return operationError(errs, err)
	}
	fmt.Fprintf(out, "Database %s (%s) ready. Application login %s and owner %s verified.\n", d.Name, d.Physical(), d.Role(false), d.Role(true))
	return 0
}
