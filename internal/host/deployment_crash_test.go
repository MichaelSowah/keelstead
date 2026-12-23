// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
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
		must(t, json.Unmarshal([]byte(os.Getenv("KS_ROUTES")), &m.router.(*testRoutes).file))
		point, op := os.Getenv("KS_POINT"), os.Getenv("KS_ACTION")
		kill := killCrashChild
		must(t, m.withInventory(true, func(db *inventory.Store, h inventory.Server) error {
			name := stageSource
			if op == "stage-root" {
				name = stageTarget
			}
			s, e := db.Site(name)
			must(t, e)
			if point == "before" {
				kill()
			}
			must(t, db.BeginRequest(os.Getenv("KS_JOB"), op, s.ID, [32]byte{}))
			if point == "intent" {
				kill()
			}
			switch op {
			case "uploads-enable":
				must(t, db.UploadIntent(s))
				if point == "allocate" {
					kill()
				}
				if point == "directory" {
					must(t, os.MkdirAll(filepath.Join(l.sites, s.ApplicationID, s.ID, "uploads"), 0700))
					kill()
				}
				if point == "ownership" {
					_, e = m.host.uploadDir(s, true, os.Geteuid())
					must(t, e)
					kill()
				}
				must(t, m.ensureUploads(db, &s, os.Geteuid()))
			case "worker-disable", "worker-scale", "scheduler-disable":
				ps, e := db.Processes(s)
				must(t, e)
				switch op {
				case "scheduler-disable":
					must(t, db.SetProcessState(s, ps[0], false, true))
				case "worker-disable":
					must(t, db.ResizeWorker(s, ps[0], 0))
				case "worker-scale":
					must(t, db.ResizeWorker(s, ps[0], 2))
				}
			case "worker-enable", "scheduler-enable":
				role, _, _ := strings.Cut(op, "-")
				must(t, db.EnableProcess(s, site.Process{Role: role, Enabled: true, Args: []string{"/app/bin/" + role}, GraceSeconds: 30}))
			case "memory":
				must(t, db.SetMemory(s, 512))
			case "approve-repository":
				must(t, db.Authorize(s, stageRepo))
			case "stop":
				must(t, db.RecordDrain(s.ID))
			default:
				var r agent.Request
				must(t, json.Unmarshal([]byte(os.Getenv("KS_INPUT")), &r))
				port, e := strconv.Atoi(os.Getenv("KS_PORT"))
				must(t, e)
				d := &testDocker{port: uint16(port), stopped: op == "start"}
				m.connect = func() (candidateEngine, error) { return d, nil }
				m.services = func() []Check { return nil }
				ctx := context.WithValue(t.Context(), writerKey{}, queuedWriter{db, h})
				// Die after durable effects but before FinishRequest.
				if got := m.dispatch(ctx, db, r, site.Origin{}); got.State != agent.Success {
					t.Fatal(got)
				}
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
		{"worker-disable", "commit", agent.Review}, {"worker-scale", "commit", agent.Review},
		{"scheduler-disable", "commit", agent.Review}, {"uploads-enable", "directory", agent.Review}, {"uploads-enable", "ownership", agent.Review},
		{"worker-enable", "commit", agent.Review}, {"scheduler-enable", "commit", agent.Review},
		{"env-set", "commit", agent.Success}, {"env-unset", "commit", agent.Success},
		{"uploads-enable", "allocate", agent.Review}, {"uploads-enable", "commit", agent.Success},
		{"memory", "before", agent.Failed}, {"memory", "intent", agent.Failed},
		{"memory", "commit", agent.Success}, {"approve-repository", "commit", agent.Success},
		{"approve-repository", "finished", agent.Success}, {"stop", "drain", agent.Review},
		{"launch", "commit", agent.Success}, {"stage-root", "commit", agent.Success}, {"stage-root", "intent", agent.Failed}, {"discard", "commit", agent.Success},
		{"activate", "commit", agent.Switched}, {"start", "commit", agent.Review}, {"restart", "commit", agent.Switched},
	} {
		t.Run(tc.op+"/"+tc.point, func(t *testing.T) {
			m, d := deploymentLab(t)
			if tc.op == "stage-root" {
				m, d = deploymentLabAt(t, 28)
			}
			s, e := m.Create(site.Spec{Domain: stageSource, Type: "docker", Health: "/", Port: 8080})
			must(t, e)
			op := tc.op
			in := management.Selection{Memory: 512}
			if tc.op == "approve-repository" {
				in = management.Selection{Repository: stageRepo}
			}
			switch op {
			case "env-set":
				value := "fixture"
				in = management.Selection{Name: "MARKER", Kind: "setting", Mode: "add", Value: &value, Draft: "test"}
			case "env-unset":
				_, e = m.ChangeSettings(s.Domain, map[string]site.Setting{"MARKER": {Value: "fixture"}})
				must(t, e)
				in = management.Selection{Name: "MARKER"}
			case "uploads-enable":
				in = management.Selection{}
			case "launch":
				must(t, m.Authorize(s.Domain, stageRepo))
				in = management.Selection{Digest: strings.TrimPrefix(sourceImage, stageRepo+"@")}
			case "stage-root":
				s = stagedFolder(t, m, s)
				in = management.Selection{Folder: choose("web")}
			case "discard", "activate", "start", "restart", "stop", "worker-enable", "scheduler-enable", "worker-scale", "worker-disable", "scheduler-disable":
				must(t, m.Authorize(s.Domain, stageRepo))
				c, err := m.Launch(t.Context(), s.Domain, sourceImage, 0)
				must(t, err)
				in = management.Selection{Candidate: c.ID}
				if op == "activate" {
					in.Visibility = "local"
				} else if op != "discard" {
					must(t, m.Activate(t.Context(), s.Domain, c.ID, "local", 0))
					if op == "start" {
						must(t, m.Lifecycle(t.Context(), s.Domain, "stop", 1))
					}
					in = management.Selection{}
				}
			}
			if management.ProcessAction(op) {
				s, e = m.recorded(s.Domain)
				must(t, e)
				m.connect = func() (candidateEngine, error) {
					return &catalogueDocker{replicaDocker: &replicaDocker{processDocker: &processDocker{stageDocker: &stageDocker{testDocker: d}}}}, nil
				}
				in = management.Selection{Definition: "app-scheduler-v1", Drain: 30}
				if op == "worker-enable" {
					in.Definition = "app-worker-v1"
					in.Group = "default"
					in.Replicas = 1
				}
				if !strings.HasSuffix(op, "-enable") {
					role, _, _ := strings.Cut(op, "-")
					must(t, m.withInventory(true, func(db *inventory.Store, _ inventory.Server) error {
						return db.EnableProcess(s, site.Process{Role: role, Enabled: true, Args: []string{"/custom"}, GraceSeconds: 30})
					}))
					in = management.Selection{}
					if role == "worker" {
						in.Group = "default"
					}
					if op == "worker-scale" {
						in.Replicas = 2
					}
				}
			}
			j, r := reviewDeployment(t, m, s, op, in)
			data, e := json.Marshal(r)
			must(t, e)

			routes, e := json.Marshal(m.router.(*testRoutes).file)
			must(t, e)
			child := exec.Command(os.Args[0], "-test.run=^TestDashboardJournalCrash$")
			child.Env = append(os.Environ(), "KS_ACTION_CHILD="+filepath.Dir(m.host.data), "KS_POINT="+tc.point, "KS_ACTION="+tc.op, "KS_JOB="+j.ID, "KS_INPUT="+string(data), "KS_ROUTES="+string(routes), "KS_PORT="+strconv.Itoa(int(d.port)))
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
			if op == "restart" || op == "uploads-enable" && tc.point == "commit" {
				want = 2
			}
			if tc.want == agent.Failed {
				want = 0
			}
			if len(records.Jobs) != want {
				t.Fatalf("expected %d linked effects: %+v", want, records)
			}
		})
	}
}

// SIGKILL delivery may lag the syscall on macOS. Never run deferred
// cleanup, release the handoff mutex or cross the next crash boundary.
func killCrashChild() {
	if err := syscall.Kill(os.Getpid(), syscall.SIGKILL); err != nil {
		panic(err)
	}
	select {}
}
