// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"context"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/host"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/site"
)

func TestInvalidWorker(t *testing.T) {
	for _, args := range []string{
		"", "--upgrade", "--enable", "--enable private-input", "--disable -- private-input",
		"--enable --drain-timeout=0 -- private-input", "--enable --drain-timeout=61 -- private-input",
		"--status --disable", "--status -- private-input", "--group= --status", "--group=Bad --disable",
		"--group=mail --group=other --disable", "--list --group=mail", "--suspended --resume",
		"--scale=0", "--scale=33", "--scale=1 --enable -- task", "--scale=1 --drain-timeout=3",
		"--status --replicas=1", "--enable --replicas=0 -- task", "--enable --replicas=33 -- task",
		"--resume --replicas=2", "--resume -- task", "--resume --disable", "--force", "--force --confirm=",
		"--force --check --confirm=bad", "--force --check=false", "--check", "--disable --confirm=bad",
	} {
		var errs bytes.Buffer
		if got := processCommand("worker", strings.Fields("app.test "+args), io.Discard, &errs, nil); got != 2 || strings.Contains(errs.String(), "private-input") {
			t.Fatal(args)
		}
	}
	for _, args := range []string{"--group=mail --status", "--scale=1", "--resume", "--list", "--suspended", "--force", "--force --confirm=", "--check", "--force --check=false", "--force --check --confirm=token", "--force --check --disable", "--force --group=abc --check", "--enable --replicas=1 -- task"} {
		if got := processCommand("scheduler", strings.Fields("app.test "+args), io.Discard, io.Discard, nil); got != 2 {
			t.Fatal(args)
		}
	}
}

type cliProcesses struct {
	processControl
	req                site.Process
	op, group, confirm string
	count              int
}

func (m *cliProcesses) SetProcess(_ context.Context, _ string, p site.Process) error {
	m.req = p
	m.group = p.Group
	m.op = "disable"
	if p.Enabled {
		m.op = "enable"
	}
	return nil
}

func (m *cliProcesses) DisableWorkerGroup(_ context.Context, _, group string) (bool, error) {
	m.op, m.group = "disable", group
	return group != "typo", nil
}

func (m *cliProcesses) WorkerGroup(_ context.Context, _, group string) (host.WorkerGroupStatus, error) {
	if group == "typo" {
		return host.WorkerGroupStatus{Name: group}, nil
	}
	return host.WorkerGroupStatus{Name: group, Desired: 4}, nil
}

func (m *cliProcesses) ProcessStatus(_ context.Context, _, role string) (host.ProcessStatus, error) {
	return host.ProcessStatus{State: "running", Enabled: true}, nil
}

func (m *cliProcesses) ScaleWorkers(_ context.Context, _, group string, n int) error {
	m.op, m.group, m.count = "scale", group, n
	return nil
}

func (m *cliProcesses) ResumeWorker(_ context.Context, _, group string) error {
	m.op, m.group = "resume", group
	return nil
}

func (m *cliProcesses) ForceWorkerGroup(_ context.Context, _, group, confirm string) (string, error) {
	m.op, m.group, m.confirm = "force", group, confirm
	return "token", nil
}

func (m *cliProcesses) ForceWorker(_ context.Context, _, confirm string) (string, error) {
	m.op, m.confirm = "legacy-force", confirm
	return "token", nil
}

func (m *cliProcesses) SuspendedProcesses(context.Context, string) ([]inventory.SuspendedProcess, error) {
	return []inventory.SuspendedProcess{
		{Process: site.Process{Role: "worker", Group: "mail", Enabled: true, Replicas: 4, Generation: "new", GraceSeconds: 17, Args: []string{"task", "two words"}}},
		{Process: site.Process{Role: "worker", Group: "mail", Replicas: 2, Generation: "old"}},
		{Process: site.Process{Role: "worker", Group: "other", Enabled: true}, Active: true},
		{Process: site.Process{Role: "scheduler", Enabled: true}},
	}, nil
}

func TestWorkerCLI(t *testing.T) {
	for _, tc := range []struct{ args, op, group, confirm, want string }{
		{"--group=mail --status", "", "", "", "mail desired=4"},
		{"--status", "", "", "", "worker: running enabled=true"},
		{"--disable", "disable", "", "", "worker: running"},
		{"--group=mail --disable", "disable", "mail", "", "Worker group mail disabled."},
		{"--scale=4", "scale", "default", "", "default desired=4"},
		{"--group mail --scale 4", "scale", "mail", "", "mail desired=4"},
		{"--resume", "resume", "default", "", "default desired=4"},
		{"--group=mail --resume", "resume", "mail", "", "mail desired=4"},
		{"--force --check", "legacy-force", "", "", "Confirmation: token"},
		{"--force --confirm=token", "legacy-force", "", "token", "Worker removed."},
		{"--group=mail --force --check", "force", "mail", "", "Confirmation: token"},
		{"--force --group=mail --confirm=token", "force", "mail", "token", "Worker removal complete."},
		{"--enable -- task", "enable", "", "", "worker: running"},
		{"--enable --replicas=4 -- task", "enable", "", "", "default desired=4"},
		{"--group=mail --enable --replicas=4 --drain-timeout=21 -- task --group=other --", "enable", "mail", "", "mail desired=4"},
	} {
		t.Run(tc.args, func(t *testing.T) {
			m := new(cliProcesses)
			var out bytes.Buffer
			if got := processCommand("worker", strings.Fields("app.test "+tc.args), &out, &out, m); got != 0 || m.op != tc.op || m.group != tc.group || m.confirm != tc.confirm || !strings.Contains(out.String(), tc.want) {
				t.Fatalf("got %d %+v %q", got, m, out.String())
			}
			if m.op == "scale" && m.count != 4 || strings.Contains(tc.args, "replicas=4") && m.req.Replicas != 4 {
				t.Fatalf("wrong count %+v", m)
			}
			if m.req.Enabled && m.req.Group == "mail" && (m.req.GraceSeconds != 21 || !slices.Equal(m.req.Args, []string{"task", "--group=other", "--"})) {
				t.Fatal(m.req)
			}
		})
	}
}

func TestMissingWorkerGroup(t *testing.T) {
	for action, code := range map[string]int{"--status": 1, "--disable": 0} {
		var out, errs bytes.Buffer
		got := processCommand("worker", []string{"app.test", "--group=typo", action}, &out, &errs, new(cliProcesses))
		if got != code || strings.TrimSpace(out.String()+errs.String()) != "No worker group named typo" {
			t.Fatal(action, got, out.String(), errs.String())
		}
	}
}

func TestSuspendedCLI(t *testing.T) {
	for _, flags := range []string{"--suspended", "--list --suspended"} {
		var out bytes.Buffer
		if got := processCommand("worker", strings.Fields("app.test "+flags), &out, &out, new(cliProcesses)); got != 0 {
			t.Fatal(out.String())
		}
		for _, want := range []string{`worker group=mail replicas=4 state=suspended generation=new drain=17s command=["task","two words"]`, "replicas=2 state=inactive generation=old", "state=name-in-use", "scheduler state=manual-enable"} {
			if !strings.Contains(out.String(), want) {
				t.Fatal(out.String())
			}
		}
	}
}

func TestWorkerListShowsPartialResults(t *testing.T) {
	var out bytes.Buffer
	printWorkerGroups(&out, []host.WorkerGroupStatus{{Name: "mail", Desired: 3, Running: 2, Slots: []host.WorkerSlotStatus{
		{Number: 1, State: "running"}, {Number: 2, State: "unknown", InspectionError: "conflicting worker container abc"}, {Number: 3, State: "running"},
	}}})
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 4 || !strings.Contains(lines[1], "slot=1 state=running") || !strings.Contains(lines[2], "slot=2 state=unknown") || !strings.Contains(lines[2], `error="conflicting worker container abc"`) || !strings.Contains(lines[3], "slot=3 state=running") {
		t.Fatal(out.String())
	}
}

func (m *cliProcesses) ForceScheduler(_ context.Context, _, confirm string) (host.SchedulerReview, string, error) {
	m.op, m.confirm = "scheduler-force", confirm
	return host.SchedulerReview{ID: "exact-container", Legacy: true, Draining: true, Processes: []engine.SchedulerProcess{{PID: 42, Executable: "php8.4"}}}, "token", nil
}

func TestSchedulerForceReview(t *testing.T) {
	m := &cliProcesses{}
	var out bytes.Buffer
	for _, arg := range []string{"--check", "--confirm=token"} {
		out.Reset()
		if processCommand("scheduler", []string{"app.test", "--force", arg}, &out, io.Discard, m) != 0 || m.op != "scheduler-force" {
			t.Fatal(arg)
		}
		if arg == "--check" {
			for _, detail := range []string{"Legacy container without init", "Scheduler drain pending", "42\tphp8.4"} {
				if !strings.Contains(out.String(), detail) {
					t.Fatal(out.String())
				}
			}
			if m.confirm != "" || !strings.Contains(out.String(), "exact-container") || !strings.Contains(out.String(), "lose a running scheduled task") || !strings.Contains(out.String(), "Confirmation: token") {
				t.Fatal(out.String())
			}
		} else if m.confirm != "token" || !strings.Contains(out.String(), "reconcile") {
			t.Fatal(out.String())
		}
	}
}
