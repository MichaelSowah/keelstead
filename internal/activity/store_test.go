// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package activity

import (
	"bytes"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

var noon = time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func fixture(t *testing.T) (*Store, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "activity.db")
	s, err := Open(path)
	check(t, err)
	t.Cleanup(func() { s.Close() })
	return s, path
}

func TestOpen(t *testing.T) {
	s, path := fixture(t)
	check(t, Check(path))
	_, err := s.SaveDraft("site", 0, []byte("{}"), noon)
	check(t, err)
	check(t, s.Close())
	s, err = Open(path)
	check(t, err)
	if d, err := s.Draft("site"); err != nil || string(d.Document) != "{}" {
		t.Fatal("lost a draft", err)
	}
	check(t, s.Close())
	check(t, os.Chmod(path, 0644))
	if _, err = Open(path); err == nil {
		t.Fatal("opened a file that others can read")
	}
	check(t, os.Remove(path))
	check(t, os.Symlink(filepath.Join(t.TempDir(), "elsewhere"), path))
	if _, err = Open(path); err == nil {
		t.Fatal("followed a link")
	}
}

// Lost history must not stop anything. A file of a later version is no damage.
func TestOpenDamaged(t *testing.T) {
	for name, damage := range map[string]func(*testing.T, string){
		"text": func(t *testing.T, path string) { check(t, os.WriteFile(path, bytes.Repeat([]byte("x"), 8192), 0600)) },
		"journal": func(t *testing.T, path string) {
			check(t, os.WriteFile(path, []byte("no database"), 0600))
			check(t, os.WriteFile(path+"-journal", []byte("old"), 0600))
		},
		"layout": func(t *testing.T, path string) { edit(t, path, "DROP TABLE outputs") },
		"foreign": func(t *testing.T, path string) {
			check(t, os.Remove(path))
			check(t, os.WriteFile(path, nil, 0600))
			edit(t, path, "CREATE TABLE other(x)")
		},
	} {
		t.Run(name, func(t *testing.T) {
			s, path := fixture(t)
			check(t, s.Close())
			damage(t, path)
			var group sync.WaitGroup
			failed := make(chan error, 8)
			for range 8 {
				group.Go(func() {
					s, err := Open(path)
					if err == nil {
						_, err = s.Draft("site")
						err = errors.Join(err, s.Close())
					}
					failed <- err
				})
			}
			group.Wait()
			for range 8 {
				check(t, <-failed)
			}
			if _, err := os.Stat(path + ".damaged"); err != nil {
				t.Fatal(err)
			}
		})
	}
	s, path := fixture(t)
	check(t, s.Close())
	edit(t, path, "PRAGMA user_version=2")
	if _, err := Open(path); err == nil {
		t.Fatal("changed a file of a later version")
	}
	if _, err := os.Stat(path + ".damaged"); err == nil {
		t.Fatal("moved a file of a later version")
	}
}

func edit(t *testing.T, path, query string) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	check(t, err)
	defer db.Close()
	_, err = db.Exec(query)
	check(t, err)
}

func TestDraftNumbers(t *testing.T) {
	s, _ := fixture(t)
	first, err := s.SaveDraft("site", 0, []byte("one"), noon)
	check(t, err)
	second, err := s.SaveDraft("site", first, []byte("two"), noon)
	check(t, err)
	if second <= first {
		t.Fatal(first, second)
	}
	// Another tab still shows the first one.
	for _, stale := range []int64{0, first} {
		if _, err = s.SaveDraft("site", stale, []byte("lost"), noon); !errors.Is(err, ErrDraftChanged) {
			t.Fatal(stale, err)
		}
	}
	gone, err := s.SaveDraft("site", second, nil, noon)
	check(t, err)
	if d, err := s.Draft("site"); err != nil || d.Document != nil || d.Number != gone {
		t.Fatal("kept a discarded draft", err)
	}
	if _, err = s.SaveDraft("site", second, []byte("lost"), noon); !errors.Is(err, ErrDraftChanged) {
		t.Fatal("continued a discarded draft", err)
	}
	if _, err = s.SaveDraft("site", gone, make([]byte, MaxDraft+1), noon); err == nil {
		t.Fatal("saved a large draft")
	}
	if d, err := s.Draft("other"); err != nil || d.Number != 0 {
		t.Fatal(d, err)
	}
}

func TestRuns(t *testing.T) {
	s, _ := fixture(t)
	run := func(n int) Run {
		due := noon.Add(time.Duration(n) * time.Minute)
		return Run{ID: fmt.Sprint("run-", n), Job: "job", Site: "site", Due: due, Started: due}
	}
	check(t, s.BeginRun(run(0)))
	again := run(0)
	again.ID = "other"
	for name, r := range map[string]Run{"same minute": again, "same ID": run(0), "still running": run(1)} {
		if err := s.BeginRun(r); !errors.Is(err, ErrRecorded) {
			t.Error(name, err)
		}
	}
	check(t, s.SkipRun(run(1), "running", noon))
	if open, err := s.OpenRuns(); err != nil || len(open) != 1 || open[0].ID != "run-0" || !open[0].Due.Equal(noon) || open[0].Exit != -1 {
		t.Fatal(open, err)
	}
	check(t, s.EndRun("run-0", "failed", "", 3, noon.Add(time.Minute)))
	if err := s.EndRun("run-0", "ok", "", 0, noon); err == nil {
		t.Fatal("ended a run twice")
	}
	if err := s.BeginRun(again); !errors.Is(err, ErrRecorded) {
		t.Fatal("ran the same minute twice", err)
	}
	manual := again
	manual.Manual = true
	check(t, s.BeginRun(manual))
	check(t, s.EndRun(manual.ID, "interrupted", "", -1, noon))
	for n := 2; n < 70; n++ {
		check(t, s.BeginRun(run(n)))
		check(t, s.SaveOutput(run(n).ID, "site", Output{Body: []byte("x")}, noon))
		check(t, s.EndRun(run(n).ID, "ok", "", 0, noon))
	}
	runs, err := s.JobRuns("job")
	check(t, err)
	// The last run was still in progress when the oldest ones left.
	if len(runs) != Runs+1 || runs[0].ID != "run-69" || runs[0].State != "ok" || runs[0].Exit != 0 {
		t.Fatal(len(runs), runs[0])
	}
	if _, found, err := s.Output("run-2", "site", noon); err != nil || found {
		t.Fatal("kept the output of a run that is gone", err)
	}
	check(t, s.ForgetJob("job"))
	if runs, err = s.JobRuns("job"); err != nil || len(runs) != 0 {
		t.Fatal(len(runs), err)
	}
	if _, found, err := s.Output("run-69", "site", noon); err != nil || found {
		t.Fatal("kept the output of a removed job", err)
	}
}

// The clock can go back, so the latest run is the one that was recorded last.
func TestRunsAfterClockWentBack(t *testing.T) {
	s, _ := fixture(t)
	add := func(id string, due time.Time, state string) {
		t.Helper()
		check(t, s.BeginRun(Run{ID: id, Job: "job", Site: "site", Due: due, Started: due}))
		check(t, s.SaveOutput(id, "site", Output{Body: []byte("x")}, noon))
		check(t, s.EndRun(id, state, "", 0, noon))
	}
	for n := range Runs {
		add(fmt.Sprint("run-", n), noon.Add(time.Duration(n)*time.Minute), "failed")
	}
	add("back-1", noon.Add(-24*time.Hour), "ok")
	add("back-2", noon.Add(-23*time.Hour), "ok")
	runs, err := s.JobRuns("job")
	if err != nil || len(runs) != Runs+1 || runs[0].ID != "back-2" || runs[1].ID != "back-1" || runs[Runs].ID != "run-1" {
		t.Fatal(len(runs), runs[0].ID, err)
	}
	for id, want := range map[string]bool{"back-1": true, "back-2": true, "run-0": false} {
		if _, found, err := s.Output(id, "site", noon); err != nil || found != want {
			t.Error(id, found, err)
		}
	}
	if r, _, err := s.LastRun("job"); err != nil || r.ID != "back-2" {
		t.Error(r.ID, err)
	}
	if failing, err := s.FailingJobs(); err != nil || failing["job"] {
		t.Error("an old failure hides the runs of today", err)
	}
}

func TestOutputs(t *testing.T) {
	s, _ := fixture(t)
	body := append(bytes.Repeat([]byte("a"), 100), bytes.Repeat([]byte("b"), MaxOutput)...)
	check(t, s.SaveOutput("one", "site", Output{Body: body}, noon))
	o, found, err := s.Output("one", "site", noon)
	if err != nil || !found || !o.Cut || !bytes.Equal(o.Body, body[100:]) {
		t.Fatal(found, o.Cut, len(o.Body), err)
	}
	if _, found, err = s.Output("one", "another site", noon); err != nil || found {
		t.Fatal("another site sees the output", err)
	}
	if _, found, err = s.Output("one", "site", noon.Add(Kept+time.Second)); err != nil || found {
		t.Fatal("shows an output after 30 days", err)
	}
	check(t, s.SaveOutput("two", "site", Output{}, noon.Add(Kept+time.Second)))
	var n int
	check(t, s.db.QueryRow("SELECT count(*) FROM outputs").Scan(&n))
	if n != 1 {
		t.Fatal("kept", n)
	}
	_, err = s.SaveDraft("site", 0, []byte("{}"), noon)
	check(t, err)
	check(t, s.SaveOutput("three", "other", Output{}, noon))
	check(t, s.Forget("site"))
	check(t, s.db.QueryRow("SELECT (SELECT count(*) FROM outputs)*10+(SELECT count(*) FROM drafts)").Scan(&n))
	if n != 10 {
		t.Fatal("a removed site left data, or took another one's", n)
	}
}

func TestStartsThatDidNotHappen(t *testing.T) {
	s, _ := fixture(t)
	run := Run{ID: "one", Job: "job", Site: "site", Due: noon, Started: noon}
	check(t, s.BeginRun(run))
	check(t, s.DropStart("one"))
	check(t, s.BeginRun(run)) // The same start is tried again.
	check(t, s.SkipStart("one", "deployment", noon.Add(time.Second)))
	r, found, err := s.Run("one")
	if err != nil || !found || r.State != "skipped" || r.Reason != "deployment" || !r.Started.IsZero() || r.Finished.IsZero() {
		t.Fatal(r, err)
	}
	run.ID = "two"
	if err = s.BeginRun(run); !errors.Is(err, ErrRecorded) {
		t.Fatal("the minute of a skipped start is free again", err)
	}
	check(t, s.DropStart("one")) // It is not in progress.
	if _, found, _ = s.Run("one"); !found {
		t.Fatal("dropped a finished record")
	}
	run.Due, run.Started = noon.Add(time.Minute), noon.Add(time.Minute)
	check(t, s.BeginRun(run))
	if ok, err := s.StopRun("two", "rollback"); err != nil || !ok {
		t.Fatal(ok, err)
	}
	if list, err := s.SiteRuns("site", noon, noon.Add(time.Hour)); err != nil || len(list) != 2 || list[0].Reason != "rollback" || list[1].Reason != "deployment" {
		t.Fatal(list, err)
	}
	check(t, s.EndRun("two", "stopped", "rollback", 143, noon))
	if ok, err := s.StopRun("two", "x"); err != nil || ok {
		t.Fatal(ok, err)
	}
	if _, found, err = s.Run("three"); err != nil || found {
		t.Fatal(err)
	}
}

func TestFailingJobs(t *testing.T) {
	s, _ := fixture(t)
	at := noon
	add := func(job string, states ...string) {
		for _, state := range states {
			at = at.Add(time.Minute)
			r := Run{ID: job + at.String(), Job: job, Site: "site-" + job, Due: at, Started: at}
			if state == "skipped" {
				check(t, s.SkipRun(r, "busy", at))
				continue
			}
			check(t, s.BeginRun(r))
			if state != "running" {
				check(t, s.EndRun(r.ID, state, "", -1, at))
			}
		}
	}
	add("bad", "ok", "failed", "timed_out", "skipped", "stopped", "failed", "interrupted", "running")
	add("two", "failed", "failed")
	add("good", "failed", "failed", "failed", "ok")
	add("old", "failed", "failed", "ok", "failed", "failed")
	got, err := s.FailingJobs()
	if err != nil || len(got) != 1 || !got["bad"] {
		t.Fatal(got, err)
	}
	if r, found, err := s.LastRun("bad"); err != nil || !found || r.State != "running" {
		t.Fatal(r, err)
	}
	if _, found, err := s.LastRun("none"); err != nil || found {
		t.Fatal(err)
	}
	if jobs, err := s.Jobs("site-two"); err != nil || len(jobs) != 1 || jobs[0] != "two" {
		t.Fatal(jobs, err)
	}
}
