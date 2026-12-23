// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"flag"
	"fmt"
	"io"

	"github.com/keelstead/keelstead/internal/host"
	"github.com/keelstead/keelstead/internal/inventory"
)

func startedIn(m inventory.Migration) string {
	if m.Folder == "" {
		return ""
	}
	return " folder=" + m.Folder
}

func printPlan(out io.Writer, p inventory.MigrationPlan) {
	fmt.Fprintf(out, "Production history: %d jobs, staging history: %d jobs\n", len(p.Production), len(p.Staging))
	for _, name := range p.Retained {
		fmt.Fprintln(out, "Production only, retain:", name)
	}
	for _, name := range p.Applied {
		fmt.Fprintln(out, "Already applied:", name)
	}
	for _, m := range p.Pending {
		fmt.Fprintf(out, "Pending: %s image=%s%s staging-job=%s\n", m.Name, m.Image, startedIn(m), m.Job)
	}
	if len(p.Pending) == 0 {
		fmt.Fprintln(out, "No pending migrations.")
	}
}

func printMigrations(out io.Writer, items []inventory.Migration) {
	for _, r := range items {
		fmt.Fprintf(out, "%s %s %s db=%s config=%d image=%s%s started=%s finished=%s review=%s\n", r.Job, r.Name, r.Step, r.Database, r.Config, r.Image, startedIn(r), r.Started, r.Finished, r.Review)
	}
}

func migrationsCommand(args []string, out, errs io.Writer, m host.SiteManager) int {
	invalid := func() int { fmt.Fprintln(errs, usage); return 2 }
	if len(args) == 0 {
		return invalid()
	}
	f := flag.NewFlagSet("migrations", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	target := f.String("compare", "", "production domain")
	job := f.String("review", "", "migration job")
	outcome := f.String("outcome", "", "database outcome")
	checked := f.Bool("history-reviewed", false, "operator checked application ledger")
	if f.Parse(args[1:]) != nil || f.NArg() != 0 {
		return invalid()
	}
	switch {
	case f.NFlag() == 0:
		items, err := m.Migrations(args[0])
		if err != nil {
			return operationError(errs, err)
		}
		printMigrations(out, items)
	case f.NFlag() == 1 && *target != "":
		plan, err := m.CompareMigrations(args[0], *target)
		if err != nil {
			return operationError(errs, err)
		}
		printPlan(out, plan)
	case f.NFlag() == 3 && *checked && *job != "" && (*outcome == "applied" || *outcome == "not-applied" || *outcome == "historical"):
		if err := m.ReviewMigration(args[0], *job, *outcome); err != nil {
			return operationError(errs, err)
		}
		fmt.Fprintln(out, "Recorded review:", *job, *outcome)
	default:
		return invalid()
	}
	return 0
}
