// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/management"
)

type fakeCron struct {
	state management.CronState
	run   management.CronRun
	asked string
	fail  error
}

func (f *fakeCron) CronJobs(context.Context, string) (management.CronState, error) {
	return f.state, f.fail
}
func (f *fakeCron) RunCron(_ context.Context, _, job string) (management.CronRun, error) {
	f.asked = "run " + job
	return f.run, f.fail
}
func (f *fakeCron) SwitchCron(_ context.Context, _, job string, on bool) error {
	f.asked = map[bool]string{true: "on ", false: "off "}[on] + job
	return f.fail
}

func TestCronCommand(t *testing.T) {
	f := &fakeCron{}
	run := func(want int, args []string, parts ...string) {
		t.Helper()
		var out, errs bytes.Buffer
		if code := cronCommand(args, &out, &errs, f); code != want {
			t.Fatal(args, code, errs.String())
		}
		for _, part := range parts {
			if text := out.String() + errs.String(); !strings.Contains(text, part) {
				t.Errorf("%q: no %q in %q", args, part, text)
			}
		}
	}
	const domain = "shop.example.com"
	for _, args := range [][]string{nil, {"list"}, {"list", domain, "x"}, {"run", domain}, {"stop", domain, "x"}, {"pause", "bad domain", "x"}} {
		run(2, args, "keelstead site cron list DOMAIN")
	}
	run(0, []string{"list", domain}, "has no cron jobs")
	job := management.CronJob{Name: "Reports", Schedule: "0 6 * * *", Template: "Custom", On: true, Approved: true, Next: []string{"2026-12-28T06:00:00Z"}, RunsTwice: true, Failing: true,
		Command: management.CommandLine{Words: []string{"php", "two words"}, Limit: 60}, Last: &management.CronRun{Start: "2026-12-27T06:00:00Z", State: "skipped", Reason: "offline"}}
	old := job
	old.Approved, old.On = false, false
	f.state = management.CronState{Jobs: []management.CronJob{job, old}, Paused: true, ClockBackUntil: "2026-12-27T10:26:00Z"}
	run(0, []string{"list", domain}, `["php" "two words"]`, "0 6 * * *", "Next run: 2026-12-28", "came from a backup", "already runs this", "Keelstead was not running", "Needs attention", "version changes now", "The clock of the server went back, and no job starts before 2026-12-27T10:26:00Z.")
	code, seconds := 3, int64(5)
	f.run = management.CronRun{State: "failed", ExitCode: &code, Duration: &seconds, Output: "no", Cut: true}
	run(3, []string{"run", domain, "Reports"}, "no\n", "failed with exit code 3 after 5s", "beginning")
	code = 0
	f.run.State, f.run.Cut = "ok", false
	run(0, []string{"run", domain, "Reports"}, "finished after 5s")
	f.run = management.CronRun{State: "skipped", Reason: "overlap"}
	run(1, []string{"run", domain, "Reports"}, "the previous run was still going")
	f.run = management.CronRun{State: "running"}
	run(1, []string{"run", domain, "Reports"}, "The job goes on")
	run(0, []string{"pause", domain, "Reports"}, "Reports is off")
	if f.asked != "off Reports" {
		t.Fatal(f.asked)
	}
	run(0, []string{"resume", domain, "Reports"}, "Reports is on")
	f.fail = errors.New("no such job")
	run(1, []string{"resume", domain, "Reports"}, "no such job")
	run(1, []string{"list", domain}, "no such job")
	run(1, []string{"run", domain, "Reports"}, "no such job")
}
