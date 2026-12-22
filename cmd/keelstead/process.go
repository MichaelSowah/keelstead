// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"

	"github.com/keelstead/keelstead/internal/host"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/site"
)

type processControl interface {
	UpgradeWorkers(context.Context) error
	SetProcess(context.Context, string, site.Process) error
	ProcessStatus(context.Context, string, string) (host.ProcessStatus, error)
	WorkerGroups(context.Context, string) ([]host.WorkerGroupStatus, error)
	WorkerGroup(context.Context, string, string) (host.WorkerGroupStatus, error)
	SuspendedProcesses(context.Context, string) ([]inventory.SuspendedProcess, error)
	ResumeWorker(context.Context, string, string) error
	ScaleWorkers(context.Context, string, string, int) error
	DisableWorkerGroup(context.Context, string, string) (bool, error)
	ForceScheduler(context.Context, string, string) (host.SchedulerReview, string, error)
	ForceWorker(context.Context, string, string) (string, error)
	ForceWorkerGroup(context.Context, string, string, string) (string, error)
}

func processCommand(role string, args []string, out, errs io.Writer, m processControl) int {
	invalid := func() int { fmt.Fprintln(errs, usage); return 2 }
	if role == "worker" && len(args) == 1 && args[0] == "--upgrade" {
		if err := m.UpgradeWorkers(context.Background()); err != nil {
			return operationError(errs, err)
		}
		fmt.Fprintln(out, "Worker inventory ready. Running processes unchanged.")
		return 0
	}

	if len(args) < 2 {
		return invalid()
	}
	domain := args[0]
	req := site.Process{Role: role}
	f := flag.NewFlagSet(role, flag.ContinueOnError)
	f.SetOutput(io.Discard)
	status := f.Bool("status", false, "inspect the production process")
	disable := f.Bool("disable", false, "stop and remove the command")
	f.BoolVar(&req.Enabled, "enable", false, "run a long-lived command")
	f.IntVar(&req.GraceSeconds, "drain-timeout", 30, "graceful stop wait in seconds")
	var scale int
	var resume, force, check, list, suspended bool
	var confirm string
	f.BoolVar(&force, "force", false, "force removal of a stuck process")
	f.BoolVar(&check, "check", false, "preview forced removal")
	f.StringVar(&confirm, "confirm", "", "confirm the reviewed container selection")

	if role == "worker" {
		f.StringVar(&req.Group, "group", "", "worker group name")
		f.IntVar(&req.Replicas, "replicas", 0, "initial replica count")
		f.IntVar(&scale, "scale", 0, "desired replica count")
		f.BoolVar(&resume, "resume", false, "resume the suspended group")
		f.BoolVar(&list, "list", false, "list worker groups")
		f.BoolVar(&suspended, "suspended", false, "show saved process definitions")
	}
	flags := args[1:]
	cmd := slices.Index(flags, "--")
	if cmd >= 0 {
		req.Args = flags[cmd+1:]
		flags = flags[:cmd]
	}
	if f.Parse(flags) != nil || f.NArg() != 0 {
		return invalid()
	}
	// Reject repeated flags as well as conflicting actions. A second group
	// or confirmation must never silently redirect a destructive command.
	seen := map[string]bool{}
	for _, v := range flags {
		if !strings.HasPrefix(v, "-") {
			continue
		}
		k, _, _ := strings.Cut(strings.TrimLeft(v, "-"), "=")
		if seen[k] {
			return invalid()
		}
		seen[k] = true
	}
	if seen["group"] && !site.ValidGroup(req.Group) {
		return invalid()
	}
	if seen["replicas"] && (!req.Enabled || req.Replicas < 1 || req.Replicas > site.MaxReplicas) {
		return invalid()
	}
	if seen["scale"] && (scale < 1 || scale > site.MaxReplicas) {
		return invalid()
	}
	if req.Enabled {
		if req.Validate() != nil {
			return invalid()
		}
	} else if cmd >= 0 || seen["drain-timeout"] {
		return invalid()
	}
	if seen["confirm"] && confirm == "" || force != (seen["check"] || seen["confirm"]) || check && seen["confirm"] {
		return invalid()
	}
	actions := 0
	for _, v := range []bool{*status, *disable, req.Enabled, scale > 0, resume, force, list && !suspended, suspended} {
		if v {
			actions++
		}
	}
	if actions != 1 || (list || suspended) && req.Group != "" {
		return invalid()
	}
	for _, v := range []string{"enable", "disable", "status", "list", "suspended", "resume", "force", "check"} {
		if seen[v] && f.Lookup(v).Value.String() != "true" {
			return invalid()
		}
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	group := req.Group
	if group == "" {
		group = "default"
	}
	switch {
	case suspended:
		saved, e := m.SuspendedProcesses(ctx, domain)
		if e != nil {
			return operationError(errs, e)
		}
		printSuspended(out, saved)
		return 0
	case list:
		groups, e := m.WorkerGroups(ctx, domain)
		if e != nil {
			return operationError(errs, e)
		}
		printWorkerGroups(out, groups)
		return 0
	case force && role == "scheduler":
		target, token, e := m.ForceScheduler(ctx, domain, confirm)
		if e != nil {
			return operationError(errs, e)
		}
		if confirm == "" {
			fmt.Fprintln(out, "Laravel scheduler:", target.ID)
			if target.Legacy {
				fmt.Fprintln(out, "Legacy container without init.")
			}
			if target.Draining {
				fmt.Fprintln(out, "Scheduler drain pending.")
			}
			fmt.Fprintln(out, "PID\tExecutable")
			for _, proc := range target.Processes {
				fmt.Fprintf(out, "%d\t%s\n", proc.PID, proc.Executable)
			}
			fmt.Fprintln(out, "Forced removal can lose a running scheduled task. Wait for completion first. Confirm only as a last resort.")
			fmt.Fprintln(out, "Confirmation:", token)
		} else {
			fmt.Fprintln(out, "Scheduler removed. Run keelstead site reconcile to restart it if enabled. Check scheduler status.")
		}
		return 0
	case force:
		var token string
		var e error
		if req.Group == "" {
			token, e = m.ForceWorker(ctx, domain, confirm)
		} else {
			token, e = m.ForceWorkerGroup(ctx, domain, group, confirm)
		}
		if e != nil {
			return operationError(errs, e)
		}
		if confirm == "" && token == "" {
			fmt.Fprintln(out, "Drain completed. No workers need forced removal. Reconcile enabled processes.")
		} else if confirm == "" {
			if req.Group == "" {
				fmt.Fprintln(out, "Forcing this draining worker can lose or duplicate in-flight jobs. Check the queue before retrying rollback.")
			} else {
				fmt.Fprintf(out, "Forcing draining workers in %s can lose or duplicate in-flight jobs. Check the queue before retrying rollback.\n", group)
			}
			fmt.Fprintln(out, "Confirmation:", token)
		} else if req.Group == "" {
			fmt.Fprintln(out, "Worker removed. Retry the interrupted operation or reconcile enabled processes.")
		} else {
			fmt.Fprintln(out, "Worker removal complete. Retry the interrupted operation or reconcile enabled processes.")
		}
		return 0
	case resume:
		if err := m.ResumeWorker(ctx, domain, group); err != nil {
			return operationError(errs, err)
		}
	case scale > 0:
		if err := m.ScaleWorkers(ctx, domain, group, scale); err != nil {
			return operationError(errs, err)
		}
	case *disable && req.Group != "":
		disabled, err := m.DisableWorkerGroup(ctx, domain, group)
		if err != nil {
			return operationError(errs, err)
		}
		if disabled {
			fmt.Fprintf(out, "Worker group %s disabled.\n", group)
		} else {
			fmt.Fprintln(out, "No worker group named", group)
		}
		return 0
	case !*status:
		if err := m.SetProcess(ctx, domain, req); err != nil {
			return operationError(errs, err)
		}
	}
	if req.Group != "" || req.Replicas != 0 || scale > 0 || resume {
		g, err := m.WorkerGroup(ctx, domain, group)
		if err != nil {
			return operationError(errs, err)
		}
		if g.Desired == 0 && len(g.Slots) == 0 {
			return operationError(errs, fmt.Errorf("No worker group named %s", group))
		}
		printWorkerGroups(out, []host.WorkerGroupStatus{g})
		return 0
	}
	r, err := m.ProcessStatus(ctx, args[0], role)
	if err != nil {
		return operationError(errs, err)
	}
	fmt.Fprintf(out, "%s: %s enabled=%t draining=%t drain=%ds deployment=%s\n", role, r.State, r.Enabled, r.Draining, r.GraceSeconds, r.Deployment)
	if role == "scheduler" {
		if r.BlockedBy != "" {
			fmt.Fprintln(out, "Waiting for", r.BlockedBy)
		}
		owner := r.Owner
		if owner == "" {
			owner = "none"
		}
		fmt.Fprintln(out, "Scheduler owner:", owner)
	}
	return 0
}

func printWorkerGroups(out io.Writer, groups []host.WorkerGroupStatus) {
	if len(groups) == 0 {
		fmt.Fprintln(out, "No worker groups.")
	}
	for _, g := range groups {
		fmt.Fprintf(out, "%s desired=%d running=%d draining=%d\n", g.Name, g.Desired, g.Running, g.Draining)
		for _, slot := range g.Slots {
			fmt.Fprintf(out, "  slot=%d state=%s draining=%t deployment=%s container=%s", slot.Number, slot.State, slot.Draining, slot.Deployment, slot.Container)
			if slot.InspectionError != "" {
				fmt.Fprintf(out, " error=%q", slot.InspectionError)
			}
			fmt.Fprintln(out)
		}
	}
}

func printSuspended(out io.Writer, saved []inventory.SuspendedProcess) {
	if len(saved) == 0 {
		fmt.Fprintln(out, "No suspended processes.")
	}
	for _, p := range saved {
		state := "suspended"
		switch {
		case !p.Enabled:
			state = "inactive"
		case p.Active:
			state = "name-in-use"
		case p.Role == "scheduler":
			state = "manual-enable"
		}
		fmt.Fprint(out, p.Role)
		if p.Role == "worker" {
			fmt.Fprintf(out, " group=%s replicas=%d", p.Group, p.Replicas)
		}
		argv, _ := json.Marshal(p.Args)
		fmt.Fprintf(out, " state=%s generation=%s drain=%ds command=%s\n", state, p.Generation, p.GraceSeconds, argv)
	}
}
