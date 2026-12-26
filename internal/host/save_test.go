// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/routing"
	"github.com/keelstead/keelstead/internal/site"
)

func saving(name, value string, restart bool) management.Selection {
	return management.Selection{Name: name, Kind: "setting", Mode: "add", Value: &value, Draft: "test", Restart: restart}
}

func (m SiteManager) saveStages(t *testing.T, id, state, code string, restart bool) (string, int64) {
	t.Helper()
	stages, revision, e := m.ManagementSave(t.Context(), id, restart, state, code)
	must(t, e)
	return stageLine(stages), revision
}

func TestSaveAndRestart(t *testing.T) {
	m, _, _, s := updateLab(t)
	j, r := reviewDeployment(t, m, s, "env-set", saving("MARKER", "one", true))
	out := m.Execute(t.Context(), j, r, func() bool { return true })
	if out != (agent.Result{State: agent.Success, Info: "complete"}) || m.Recover(j) != out {
		t.Fatal(out, m.Recover(j))
	}
	after, e := m.recorded(s.Domain)
	must(t, e)
	if after.Revision != 2 || after.Config != s.Config+1 || after.Active.Config != after.Config || after.Active.Image != s.Active.Image || after.Candidate.Open() {
		t.Fatal(after)
	}
	journal, e := m.JobJournal(j.ID)
	must(t, e)
	var ops []string
	for _, v := range journal.Jobs {
		ops = append(ops, v.Operation)
	}
	if !slices.Equal(ops, []string{"site.env", "site.env.restart", "site.private", "site.restart"}) {
		t.Fatal(ops)
	}
	if line, rev := m.saveStages(t, j.ID, out.State, "", false); line != "save done, restart done" || rev != 2 {
		t.Fatal(line, rev)
	}
	// Removing one works the same way. Saving for later never restarts.
	after = applyDeployment(t, m, after, "env-unset", management.Selection{Name: "MARKER", Restart: true})
	if after.Revision != 3 || after.Active.Config != after.Config {
		t.Fatal(after)
	}
	after = applyDeployment(t, m, after, "env-set", saving("LATER", "one", false))
	if after.Revision != 3 || after.Active.Config == after.Config {
		t.Fatal(after)
	}
}

func TestSaveRestartFails(t *testing.T) {
	for name, tc := range map[string]struct {
		breaks func(*pullHook, *brokenRoutes)
		code   string
	}{
		"start": {func(d *pullHook, _ *brokenRoutes) { d.startErr = errors.New("exec format error") }, "restart_failed"},
		"image": {func(d *pullHook, _ *brokenRoutes) {
			d.imageID = "new"
			d.pull = func() error { return engine.ErrImagePull }
		}, "image_pull_failed"},
		"switch": {func(_ *pullHook, r *brokenRoutes) { r.broken = true }, "restart_failed"},
	} {
		t.Run(name, func(t *testing.T) {
			m, d, routes, s := updateLab(t)
			if name == "image" {
				d.local = map[string]string{}
			}
			j, r := reviewDeployment(t, m, s, "env-set", saving("MARKER", "one", true))
			tc.breaks(d, routes)
			out := m.Execute(t.Context(), j, r, func() bool { return true })
			if out != (agent.Result{State: agent.Failed, Info: tc.code}) || m.Recover(j) != out {
				t.Fatal(out, m.Recover(j))
			}
			after, e := m.recorded(s.Domain)
			must(t, e)
			if after.Revision != 1 || after.Active.ID != s.Active.ID || after.Active.Config != s.Active.Config || after.Config != s.Config+1 || after.Candidate.Open() {
				t.Fatal(after)
			}
			if line, rev := m.saveStages(t, j.ID, out.State, tc.code, false); line != "save done, restart failed "+tc.code || rev != 0 {
				t.Fatal(line, rev)
			}
			// The saved change is used once the site can start again.
			d.startErr, d.pull, routes.broken = nil, nil, false
			after = applyDeployment(t, m, after, "restart", management.Selection{})
			if after.Revision != 2 || after.Active.Config != after.Config {
				t.Fatal(after)
			}
		})
	}
}

func TestSaveRestartRefusals(t *testing.T) {
	m, _ := deploymentLab(t)
	s, e := m.Create(site.Spec{Domain: stageSource, Type: "docker", Health: "/", Port: 8080})
	must(t, e)
	refuse := func(code string) {
		t.Helper()
		if _, _, e := m.ManagementDeployment(t.Context(), s.ID, "env-set", saving("MARKER", "one", true)); e != agent.Refusal(code) {
			t.Fatal(e)
		}
		if _, _, e := m.ManagementDeployment(t.Context(), s.ID, "env-set", saving("MARKER", "one", false)); e != nil {
			t.Fatal(e)
		}
	}
	refuse("deployment_required")
	must(t, m.Authorize(s.Domain, stageRepo))
	c, e := m.Launch(t.Context(), s.Domain, sourceImage, 0)
	must(t, e)
	must(t, m.Activate(t.Context(), s.Domain, c.ID, "local", 0))
	must(t, m.Lifecycle(t.Context(), s.Domain, "stop", 1))
	refuse("site_stopped")
}

// A change reviewed during a deployment is saved after it, whatever version
// is online by then.
func TestSaveWaitsForDeployment(t *testing.T) {
	for _, finish := range []string{"activate", "discard"} {
		t.Run(finish, func(t *testing.T) {
			m, _, _, s := updateLab(t)
			c, e := m.Launch(t.Context(), s.Domain, stageRepo+"@"+updateDigest, 1)
			must(t, e)
			j, r := reviewDeployment(t, m, s, "env-set", saving("MARKER", "one", true))
			if open, e := m.OpenReleases([]string{s.ID, j.ID}); e != nil || len(open) != 1 || !open[s.ID] {
				t.Fatal(open, e)
			}
			if got := m.Execute(t.Context(), j, r, func() bool { t.Fatal("started"); return true }); got.State != "waiting" {
				t.Fatal(got)
			}
			in, want := management.Selection{Candidate: c.ID}, sourceImage
			if finish == "activate" {
				in.Visibility, want = "local", stageRepo+"@"+updateDigest
			}
			s = applyDeployment(t, m, s, finish, in)
			if open, e := m.OpenReleases([]string{s.ID}); e != nil || len(open) != 0 {
				t.Fatal(open, e)
			}
			if got := m.Execute(t.Context(), j, r, func() bool { return true }); got.State != agent.Success {
				t.Fatal(got)
			}
			after, e := m.recorded(s.Domain)
			must(t, e)
			if after.Revision != s.Revision+1 || after.Active.Image != want || after.Active.Config != 1 || after.Config != 1 {
				t.Fatal(after)
			}
		})
	}
	// The same variable was added meanwhile, in the terminal.
	m, _, _, s := updateLab(t)
	j, r := reviewDeployment(t, m, s, "env-set", saving("MARKER", "one", false))
	_, e := m.ChangeSettings(s.Domain, map[string]site.Setting{"MARKER": {Value: "two"}})
	must(t, e)
	if got := m.Execute(t.Context(), j, r, func() bool { t.Fatal("started"); return true }); got.State != agent.Failed {
		t.Fatal(got)
	}
	// Another variable does not matter.
	s = applyDeployment(t, m, s, "env-set", saving("OTHER", "one", false))
	j, r = reviewDeployment(t, m, s, "env-set", saving("THIRD", "one", false))
	_, e = m.ChangeSettings(s.Domain, map[string]site.Setting{"FOURTH": {Value: "two"}})
	must(t, e)
	if got := m.Execute(t.Context(), j, r, func() bool { return true }); got.State != agent.Success {
		t.Fatal(got)
	}
}

func TestRollbackKeepsVariables(t *testing.T) {
	m, _, _, s := updateLab(t)
	s = applyDeployment(t, m, s, "update", management.Selection{Digest: updateDigest})
	s = applyDeployment(t, m, s, "env-set", saving("MARKER", "one", true))
	s = applyDeployment(t, m, s, "env-set", saving("LATER", "one", false))
	p, _, e := m.ManagementRollback(t.Context(), s.ID)
	must(t, e)
	if !p.Eligible || p.Refusal != "" || p.TargetRevision != 1 || !slices.Equal(p.Changed, []string{"MARKER"}) {
		t.Fatalf("%+v", p)
	}
	must(t, m.Rollback(t.Context(), s.Domain, s.Revision))
	after, e := m.recorded(s.Domain)
	must(t, e)
	if after.Active.Image != sourceImage || after.Active.Config != 1 || after.Config != 2 || after.Revision != s.Revision+1 {
		t.Fatal(after)
	}
	must(t, m.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
		env, e := m.environment(db, after, after.Active)
		if e == nil && !slices.Equal(env.Values, []string{"MARKER=one"}) {
			t.Fatal(env.Values)
		}
		return e
	}))
}

func TestSaveCrash(t *testing.T) {
	if root := os.Getenv("KS_UPDATE_CHILD"); root != "" {
		updateCrashChild(t, root)
		return
	}
	var lock sync.Mutex
	seen := map[string]int{}
	t.Run("points", func(t *testing.T) {
		for n := 1; n <= 24; n++ {
			t.Run(strconv.Itoa(n), func(t *testing.T) {
				t.Parallel()
				row := crashSave(t, n)
				lock.Lock()
				defer lock.Unlock()
				seen[row]++
			})
		}
	})
	t.Log(seen)
	for _, row := range []string{"nothing", "saved", "switched", "finished"} {
		if seen[row] == 0 {
			t.Error("never interrupted at:", row)
		}
	}
}

func crashSave(t *testing.T, point int) string {
	m, d := deploymentLab(t)
	s := onlineSite(t, m, stageSource)
	routes := m.router.(*testRoutes)
	root := filepath.Dir(m.host.data)
	saved, e := json.Marshal(routes.file)
	must(t, e)
	must(t, os.WriteFile(root+"/routes.json", saved, 0600))
	in := saving("MARKER", "one", true)
	j, r := reviewDeployment(t, m, s, "env-set", in)
	job, e := json.Marshal(j)
	must(t, e)
	input, e := json.Marshal(r)
	must(t, e)
	child := exec.Command(os.Args[0], "-test.run=^TestSaveCrash$")
	child.Env = append(os.Environ(), "KS_UPDATE_CHILD="+root, "KS_POINT="+strconv.Itoa(point), "KS_JOB="+string(job), "KS_INPUT="+string(input), "KS_PORT="+strconv.Itoa(int(d.port)))
	log, err := child.CombinedOutput()
	finished := err == nil
	if !finished && (child.ProcessState == nil || child.ProcessState.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL) {
		t.Fatalf("missing kill %v %s", err, log)
	}
	must(t, json.Unmarshal(read(t, root+"/routes.json"), &routes.file))
	repairEngine(&m, d)
	got := m.Recover(j)
	if again := m.Recover(j); again != got {
		t.Fatal("changed its mind", got, again)
	}
	after, e := m.recorded(s.Domain)
	must(t, e)
	must(t, m.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
		if e := requireSettled(db); e != nil {
			return e
		}
		items, e := db.Sites()
		if e != nil {
			return e
		}
		want, e := routing.Render(items)
		if e == nil && !equal(want, routes.file) {
			t.Fatal("visitors do not reach the recorded version")
		}
		return e
	}))
	if after.Candidate.Open() {
		t.Fatal("left a private copy", after.Candidate)
	}
	switch {
	case finished:
		if got.State != agent.Success || after.Revision != 2 {
			t.Fatal(got, after)
		}
		return "finished"
	case after.Revision == 2:
		if got.State != agent.Switched || after.Active.Config != 1 {
			t.Fatal(got, after)
		}
		return "switched"
	case after.Revision != 1 || after.Active.ID != s.Active.ID || got.State != agent.Failed:
		t.Fatal(got, after)
	case after.Config == s.Config:
		if strings.Contains(got.Info, "restart") {
			t.Fatal(got)
		}
		after = applyDeployment(t, m, after, "env-set", in)
		if after.Revision != 2 {
			t.Fatal(after)
		}
		return "nothing"
	}
	if got.Info != inventory.RestartFailed {
		t.Fatal(got)
	}
	if line, _ := m.saveStages(t, j.ID, got.State, got.Info, false); line != "save done, restart failed restart_failed" {
		t.Fatal(line)
	}
	after = applyDeployment(t, m, after, "restart", management.Selection{})
	if after.Revision != 2 || after.Active.Config != 1 {
		t.Fatal(after)
	}
	return "saved"
}

// A review of a variable is about the value that is there now. Somebody else
// may replace or remove it before the confirmation.
func TestVariableReviewNeedsTheSameVariable(t *testing.T) {
	replace := func(name, value string) management.Selection {
		in := saving(name, value, false)
		in.Mode = "replace"
		return in
	}
	type step struct {
		op string
		in management.Selection
	}
	remove := step{"env-unset", management.Selection{Name: "KEPT"}}
	for name, tc := range map[string]struct {
		first     step
		meanwhile []step
		stale     bool
	}{
		"replace after a replacement":     {step{"env-set", replace("KEPT", "mine")}, []step{{"env-set", replace("KEPT", "theirs")}}, true},
		"remove after a replacement":      {remove, []step{{"env-set", replace("KEPT", "theirs")}}, true},
		"replace after a new one":         {step{"env-set", replace("KEPT", "mine")}, []step{remove, {"env-set", saving("KEPT", "theirs", false)}}, true},
		"remove after a removal":          {remove, []step{remove}, true},
		"add after another came and went": {step{"env-set", saving("NEW", "mine", false)}, []step{{"env-set", saving("NEW", "theirs", false)}, {"env-unset", management.Selection{Name: "NEW"}}}, true},
		"add after another":               {step{"env-set", saving("NEW", "mine", false)}, []step{{"env-set", saving("NEW", "theirs", false)}}, true},
		"other variables changed":         {step{"env-set", replace("KEPT", "mine")}, []step{{"env-set", saving("OTHER", "theirs", false)}, {"env-set", replace("OTHER", "again")}, {"env-unset", management.Selection{Name: "OTHER"}}}, false},
	} {
		t.Run(name, func(t *testing.T) {
			m, _, _, s := updateLab(t)
			s = applyDeployment(t, m, s, "env-set", saving("KEPT", "first", false))
			j, r := reviewDeployment(t, m, s, tc.first.op, tc.first.in)
			for _, v := range tc.meanwhile {
				s = applyDeployment(t, m, s, v.op, v.in)
			}
			out := m.Execute(t.Context(), j, r, func() bool { return true })
			after, e := m.recorded(s.Domain)
			must(t, e)
			if tc.stale {
				if out.State != agent.Failed || out.Info != "stale_plan" && out.Info != "setting_conflict" || after.Config != s.Config {
					t.Fatal(out, after.Config, s.Config)
				}
			} else if out.State != agent.Success || after.Config != s.Config+1 {
				t.Fatal(out)
			}
		})
	}
}
