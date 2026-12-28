// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/site"
)

func fileList(t *testing.T, lines ...string) []site.NumberedCommand {
	t.Helper()
	var set site.CommandSet
	for _, line := range lines {
		set.Commands = append(set.Commands, site.Command{Text: line, Limit: 5})
	}
	list, err := set.List()
	workerCheck(t, err)
	return list
}

func TestFileRuns(t *testing.T) {
	s, _, old := setupFixture(t, 33)
	shop := approvedSite(t, s, old.ServerID, "shop.test")
	key, list := digestOf("a"), fileList(t, "php one", "php two", "php three")
	states := func(job string) string {
		t.Helper()
		runs, err := s.FileRuns(job)
		workerCheck(t, err)
		var out []string
		for i, r := range runs {
			if r.Number != i+1 || r.Command != list[i].Text || r.Folders != key || r.Job != job {
				t.Fatalf("%+v", r)
			}
			out = append(out, r.State)
		}
		return strings.Join(out, " ")
	}
	open := func(id string) bool {
		t.Helper()
		all, err := s.OpenCommands()
		workerCheck(t, err)
		return all[id]
	}
	job, err := s.BeginFiles(shop)
	workerCheck(t, err)
	if err = s.PlanFileRuns(old.ID, job, key, list); err == nil {
		t.Fatal("planned for another site")
	}
	workerCheck(t, s.PlanFileRuns(shop.ID, job, key, list))
	if s.PlanFileRuns(shop.ID, job, key, list) == nil {
		t.Fatal("planned twice")
	}
	if _, err = s.BeginFileRun(job, 2); err == nil {
		t.Fatal("the second one first")
	}
	one, err := s.BeginFileRun(job, 1)
	workerCheck(t, err)
	if _, err = s.BeginFileRun(job, 1); err == nil || !open(one) || states(job) != "started planned planned" {
		t.Fatal(err, open(one), states(job))
	}
	workerCheck(t, s.FinishFileRun(one, StepOK, 0, "made it", false))
	if open(one) || s.FinishFileRun(one, StepOK, 0, "", false) == nil {
		t.Fatal("ended twice")
	}
	two, err := s.BeginFileRun(job, 2)
	workerCheck(t, err)
	// The end of the output counts, in whole characters.
	workerCheck(t, s.FinishFileRun(two, StepFailed, 3, "x"+strings.Repeat("é", 40000)+"\xff", false))
	runs, err := s.FileRuns(job)
	workerCheck(t, err)
	if r := runs[1]; states(job) != "ok failed skipped" || *r.Exit != 3 || !r.Cut || len(r.Output) > 65536 || len(r.Output) < 65534 || !strings.HasPrefix(r.Output, "é") || !strings.HasSuffix(r.Output, "é?") || r.Started == "" || r.Finished == "" {
		t.Fatal(states(job), r.Exit, r.Cut, len(r.Output))
	}
	if runs[0].Output != "made it" || runs[0].Cut || *runs[0].Exit != 0 || runs[2].Started != "" || runs[2].Exit != nil {
		t.Fatalf("%+v", runs)
	}
	if _, err = s.BeginFileRun(job, 3); err == nil {
		t.Fatal("started after a failure")
	}
	workerCheck(t, s.EndFiles(job, false))

	// An agent that stopped leaves one open. When its job ends, so does the
	// claim on the container.
	job, err = s.BeginFiles(shop)
	workerCheck(t, err)
	workerCheck(t, s.PlanFileRuns(shop.ID, job, key, list))
	one, err = s.BeginFileRun(job, 1)
	workerCheck(t, err)
	workerCheck(t, s.AbandonFiles(shop.ID))
	if open(one) || states(job) != "unknown skipped skipped" {
		t.Fatal(open(one), states(job))
	}
	if _, err = s.BeginFileRun(job, 2); err == nil {
		t.Fatal("started for an ended job")
	}

	// They say nothing about the data of the site and are no deploy commands.
	if owned, err := s.OwnsFolders(shop.ID); err != nil || owned {
		t.Fatal(owned, err)
	}
	if p, err := s.PendingCommand(); err != nil || p.ID != "" {
		t.Fatal(p, err)
	}
	// Only the newest runs keep their text.
	for range fileOutputs - 1 {
		job, err = s.BeginFiles(shop)
		workerCheck(t, err)
		workerCheck(t, s.PlanFileRuns(shop.ID, job, key, list[:1]))
		workerCheck(t, s.EndFiles(job, true))
	}
	var texts int
	workerCheck(t, s.db.QueryRow("SELECT count(*) FROM file_command_runs WHERE output<>''").Scan(&texts))
	if texts != 0 {
		t.Fatal("old output stays", texts)
	}
}
