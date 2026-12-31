// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/host"
)

func promoteCommand(args []string, in io.Reader, out, errs io.Writer, m host.SiteManager) int {
	invalid := func() int { fmt.Fprintln(errs, usage); return 2 }
	if len(args) < 2 {
		return invalid()
	}
	req := host.PromotionRequest{Stage: args[0], Production: args[1], Version: version}
	f := flag.NewFlagSet("promote", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	f.StringVar(&req.Baseline, "baseline", "", "clone baseline UUID")
	f.Int64Var(&req.StageRevision, "stage-revision", 0, "tested staging revision")
	f.StringVar(&req.Upstream, "upstream", "", "approved production origin for a proxy")
	check := f.Bool("check", false, "preview the promotion")
	f.StringVar(&req.Confirm, "confirm", "", "confirmation from --check")
	f.StringVar(&req.Schema, "schema", "", "unchanged or expand")
	commands := f.Bool("commands-stdin", false, "JSON list of tested argument arrays")
	if f.Parse(args[2:]) != nil || f.NArg() != 0 || uuid.Validate(req.Baseline) != nil || req.StageRevision < 1 || *check == (req.Confirm != "") {
		return invalid()
	}
	if *check && (*commands || req.Schema != "") || req.Schema != "" && req.Schema != "unchanged" && req.Schema != "expand" || *commands != (req.Schema == "expand") {
		return invalid()
	}
	if !*check {
		if b, err := hex.DecodeString(req.Confirm); err != nil || len(b) != 32 {
			return invalid()
		}
	}
	if *commands {
		const limit = 1 << 20
		data, err := io.ReadAll(io.LimitReader(in, limit+1))
		if err != nil || len(data) > limit || json.Unmarshal(data, &req.Commands) != nil || len(req.Commands) == 0 {
			fmt.Fprintln(errs, "Expected a JSON list of command argument arrays up to 1 MiB")
			return 2
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, 6*time.Hour)
	defer cancel()
	plan, err := m.Promote(ctx, req, out)
	if err != nil {
		return operationError(errs, err)
	}
	if *check {
		fmt.Fprintf(out, "Staging: %s revision=%d deployment=%s\nProduction: %s revision=%d config=%d mode=%s\n", plan.Stage.Domain, plan.Stage.Revision, plan.Stage.Active.ID, plan.Production.Domain, plan.Production.Revision, plan.Production.Config, plan.Production.Mode)
		switch plan.Production.Type {
		case "static":
			fmt.Fprintln(out, "Static digest:", plan.Target.Digest)
			showPromotedFolder(out, plan)
		case "proxy":
			fmt.Fprintln(out, "Production upstream:", plan.Target.Origin.URL, plan.Target.Origin.Address)
			showPromotedFiles(out, plan)
		default:
			fmt.Fprintln(out, "Image:", plan.Target.Image)
			if v := plan.Target.Tree; plan.Target.FromFiles() {
				fmt.Fprintln(out, "Files:", v.Files)
				fmt.Fprintln(out, strings.TrimSpace("From: "+v.Origin+" "+v.Revision))
				fmt.Fprintln(out, "The backup before it does not hold the files of the site and its kept folders yet.")
			}
			showImage(out, plan.Target)
			if plan.Production.StopsFirst(plan.Target) {
				fmt.Fprintln(out, "The version online stops before this one starts, because the site has kept folders.")
			}
			showPromotedFolder(out, plan)
		}
		showPromotedServing(out, plan)
		for _, p := range plan.Processes {
			fmt.Fprintf(out, "%s: generation=%s drain=%ds\n", p.Role, p.Generation, p.GraceSeconds)
		}
		printPlan(out, plan.Migrations)
		fmt.Fprintln(out, "Confirmation:", plan.Confirmation)
	} else {
		fmt.Fprintf(out, "Promoted %s revision %d to %s revision %d. Verified HTTPS.\n", plan.Stage.Domain, plan.Stage.Revision, plan.Production.Domain, plan.Production.Revision+1)
	}
	return 0
}

// showPromotedServing stays silent if staging answers where production does.
func showPromotedServing(out io.Writer, plan host.PromotionPlan) {
	from, to := plan.Production, plan.Target.Serving
	if to.Port != 0 && to.Port != from.Port {
		fmt.Fprintf(out, "Port: %d (now %d)\n", to.Port, from.Port)
	}
	if to.Health != "" && to.Health != from.Health {
		fmt.Fprintf(out, "Health path: %s (now %s)\n", to.Health, from.Health)
	}
}

// showPromotedFolder stays silent for a site that never used folders.
func showPromotedFolder(out io.Writer, plan host.PromotionPlan) {
	if plan.Target.Folder != "" || plan.Production.Active.Folder != "" {
		showFolder(out, plan.Production.Spec, plan.Target.Folder)
	}
}

func showPromotedFiles(out io.Writer, plan host.PromotionPlan) {
	showServed(out, plan.Target, plan.Served, plan.Removed != nil)
	if plan.Removed == nil {
		return
	}
	amount := "the uploaded files"
	if n := *plan.Removed; n.Files > 0 {
		amount = fmt.Sprintf("%d files, %d bytes", n.Files, n.Bytes)
	}
	fmt.Fprintf(out, "Warning: this removes %s from production. The application answers those addresses instead and may return 404.\n", amount)
}
