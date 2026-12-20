// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

// Kill a disposable inventory writer before it can report a result. Reopen
// twice to make sure the decision survives a second agent restart.
func TestDashboardJournalCrash(t *testing.T) {
	if root := os.Getenv("KS_ACTION_CHILD"); root != "" {
		l := layout{root + "/etc", root + "/state", root + "/log", root + "/run", root + "/srv/sites"}
		m := SiteManager{host: l, supported: func() error { return nil }, router: &testRoutes{}}
		point, op := os.Getenv("KS_POINT"), os.Getenv("KS_ACTION")
		kill := func() { must(t, syscall.Kill(os.Getpid(), syscall.SIGKILL)) }
		must(t, m.withInventory(true, func(db *inventory.Store, _ inventory.Server) error {
			s, e := db.Site(stageSource)
			must(t, e)
			if point == "before" {
				kill()
			}
			must(t, db.BeginRequest(os.Getenv("KS_JOB"), op, s.ID, [32]byte{}))
			if point == "intent" {
				kill()
			}
			switch op {
			case "memory":
				must(t, db.SetMemory(s, 512))
			case "approve-repository":
				must(t, db.Authorize(s, stageRepo))
			case "stop":
				must(t, db.RecordDrain(s.ID))
			default:
				t.Fatal(op)
			}
			if point == "finished" {
				must(t, db.FinishRequest(agent.Success, "complete"))
			}
			kill()
			return nil
		}))
		t.Fatal("missed journal crash")
	}
	for _, tc := range []struct{ op, point, want string }{
		{"memory", "before", agent.Failed}, {"memory", "intent", agent.Failed},
		{"memory", "commit", agent.Success}, {"approve-repository", "commit", agent.Success},
		{"approve-repository", "finished", agent.Success}, {"stop", "drain", agent.Review},
	} {
		t.Run(tc.op+"/"+tc.point, func(t *testing.T) {
			m, _ := deploymentLab(t)
			s, e := m.Create(site.Spec{Domain: stageSource, Type: "docker", Health: "/", Port: 8080})
			must(t, e)
			op := tc.op
			in := management.Selection{Memory: 512}
			if tc.op == "approve-repository" {
				in = management.Selection{Repository: stageRepo}
			}
			if tc.op == "stop" {
				must(t, m.Authorize(s.Domain, stageRepo))
				c, err := m.Launch(t.Context(), s.Domain, sourceImage, 0)
				must(t, err)
				must(t, m.Activate(t.Context(), s.Domain, c.ID, "local", 0))
				in = management.Selection{}
			}
			j, _ := reviewDeployment(t, m, s, op, in)

			child := exec.Command(os.Args[0], "-test.run=^TestDashboardJournalCrash$")
			child.Env = append(os.Environ(), "KS_ACTION_CHILD="+filepath.Dir(m.host.data), "KS_POINT="+tc.point, "KS_ACTION="+tc.op, "KS_JOB="+j.ID)
			log, err := child.CombinedOutput()
			if err == nil || child.ProcessState == nil || child.ProcessState.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
				t.Fatalf("missing kill %v %s", err, log)
			}
			got := m.Recover(j)
			if got.State != tc.want || m.Recover(j) != got {
				t.Fatalf("recovered %+v, expected %s", got, tc.want)
			}
			records, e := m.JobJournal(j.ID)
			if tc.point == "before" {
				if e == nil || e.Error() != "no committed inventory request" {
					t.Fatalf("unexpected journal: %v", e)
				}
				return
			}
			must(t, e)
			want := 1
			if tc.want == agent.Failed {
				want = 0
			}
			if len(records.Jobs) != want {
				t.Fatalf("expected %d linked effects: %+v", want, records)
			}
		})
	}
}
