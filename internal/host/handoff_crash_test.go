// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/routing"
	"github.com/keelstead/keelstead/internal/site"
)

// Only the Docker and Caddy fixtures cross the process boundary in this
// file. The real queue, writer, route journal and inventory survive SIGKILL.
type handoffState struct {
	Dirs           [5]string
	Step           string
	TargetRevision int64
	Port           uint16
	Routes         routing.Config
	Live           map[string]string
	Identities     map[string]site.Process
	Starts         []string
	Deployments    map[string]string
}

// Physical observations are deliberately omitted from site.Process JSON.
func (s handoffState) encode() ([]byte, error) {
	s.Deployments = make(map[string]string)
	for k, p := range s.Identities {
		s.Deployments[k] = p.DeploymentID
	}
	return json.Marshal(s)
}

func readHandoff(t *testing.T, path string) handoffState {
	t.Helper()
	var s handoffState
	must(t, json.Unmarshal(read(t, path), &s))
	for k, p := range s.Identities {
		p.DeploymentID = s.Deployments[k]
		s.Identities[k] = p
	}
	return s
}

type crashHandoff struct {
	*replicaDocker
	routes   *testRoutes
	state    handoffState
	manager  SiteManager
	path     string
	bindings int
}

func (d *crashHandoff) kill(step string) {
	if d.state.Step != step {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.state.Live, d.state.Identities, d.state.Starts, d.state.Routes = d.live, d.identities, d.starts, d.routes.file
	buf, err := d.state.encode()
	if err != nil {
		panic(err)
	}
	if err = os.WriteFile(d.path, buf, 0600); err != nil {
		panic(err)
	}
	if err = syscall.Kill(os.Getpid(), syscall.SIGKILL); err != nil {
		panic(err)
	}
}
func (d *crashHandoff) DrainProcess(ctx context.Context, s site.Site, p site.Process) error {
	if p.Role == "scheduler" {
		d.kill("intent")
	}
	if d.state.Step == "partial-drain" && p.Group == "mail" {
		// Only one goroutine may publish the service snapshot, even
		// if SIGKILL delivery lags behind the syscall returning.
		if p.Slot != 1 {
			<-ctx.Done()
			return ctx.Err()
		}
		// Allow only the first group to finish. Wait for both removals
		// to be durable before simulating a process failure.
		for ctx.Err() == nil {
			n := 0
			err := d.manager.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
				ps, e := db.Processes(s)
				for _, q := range ps {
					if q.Group == "imports" && !q.Draining {
						n++
					}
				}
				return e
			})
			if err != nil {
				return err
			}
			if n == 2 {
				d.kill("partial-drain")
			}
			time.Sleep(5 * time.Millisecond)
		}
		return ctx.Err()
	}
	return d.replicaDocker.DrainProcess(ctx, s, p)
}
func (d *crashHandoff) Binding(ctx context.Context, s site.Site) (uint16, error) {
	// The last web readiness check after route installation reads the
	// candidate binding before and after its HTTP probe.
	if !equal(d.state.Routes, d.routes.file) {
		d.bindings++
		if d.bindings == 2 {
			d.kill("before-commit")
		}
	}
	return d.replicaDocker.Binding(ctx, s)
}
func (d *crashHandoff) InspectProcess(ctx context.Context, s site.Site, p site.Process) (string, error) {
	if s.Revision == d.state.TargetRevision {
		d.kill("after-commit")
		if len(d.live) == 2 {
			d.kill("partial-start")
		}
	}
	return d.replicaDocker.InspectProcess(ctx, s, p)
}

// A recovery may confirm the active route or restore the old one. A
// second forward install would repeat the traffic switch.
type recoveryRoutes struct{ *testRoutes }

func (recoveryRoutes) Install(context.Context, routing.Config, routing.Config, bool) error {
	return errors.New("attempted a second switch during recovery")
}

func TestHandoffCrash(t *testing.T) {
	if path := os.Getenv("KS_HANDOFF_STATE"); path != "" {
		state := readHandoff(t, path)
		l := state.Dirs
		routes := &testRoutes{file: state.Routes}
		docker := &stageDocker{testDocker: &testDocker{port: state.Port}, runtime: "go1.26.0"}
		r := &replicaDocker{processDocker: &processDocker{stageDocker: docker}, live: state.Live, identities: state.Identities, starts: state.Starts}
		d := &crashHandoff{replicaDocker: r, routes: routes, state: state, path: path}
		d.manager = SiteManager{layout{l[0], l[1], l[2], l[3], l[4]}, func() []Check { return nil }, func() error { return nil }, func() (candidateEngine, error) { return d, nil }, routes}
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		must(t, d.manager.ServeAgent(ctx))
		t.Fatal("missed kill point")
	}
	for _, op := range []string{"deploy", "rollback"} {
		for _, step := range []string{"intent", "partial-drain", "before-commit", "after-commit", "partial-start"} {
			t.Run(op+"/"+step, func(t *testing.T) {
				m, r, o := handoffFixture(t, 2)
				revision := int64(1)
				if op == "rollback" {
					_, e := m.Promote(t.Context(), previewPromotion(t, m, o), io.Discard)
					must(t, e)
					revision = 2
				}
				l := m.host
				run, err := os.MkdirTemp("/tmp", "ks-handoff-")
				must(t, err)
				defer os.RemoveAll(run)
				path := filepath.Join(run, "services")
				routes := m.router.(*testRoutes)
				state := handoffState{[5]string{l.config, l.data, l.logs, run, l.sites}, step, revision + 1, r.port, routes.file, r.live, r.identities, r.starts, nil}
				buf, err := state.encode()
				must(t, err)
				must(t, os.WriteFile(path, buf, 0600))
				q, err := agent.Open(filepath.Join(l.data, "queue.db"), read(t, l.key()), m)
				must(t, err)
				req := agent.Request{ID: uuid.NewString(), Operation: "deploy", Domain: stageSource, ExpectedRevision: 1, Image: stageRepo + "@sha256:" + strings.Repeat("c", 64), Mode: "local"}
				if op == "rollback" {
					req = agent.Request{ID: uuid.NewString(), Operation: op, Domain: stageSource, ExpectedRevision: revision}
				}
				_, err = q.Submit(req)
				must(t, err)
				must(t, q.Close())
				ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
				defer cancel()
				cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestHandoffCrash$")
				cmd.Env = append(os.Environ(), "KS_HANDOFF_STATE="+path)
				out, err := cmd.CombinedOutput()
				if err == nil || ctx.Err() != nil || cmd.ProcessState == nil || cmd.ProcessState.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
					t.Fatalf("%v %s", err, out)
				}
				after := readHandoff(t, path)
				r.live, r.identities, r.starts, routes.file = after.Live, after.Identities, after.Starts, after.Routes
				if len(r.live) != map[string]int{"intent": 5, "partial-drain": 2, "before-commit": 0, "after-commit": 0, "partial-start": 2}[step] {
					t.Fatal("missed service boundary", r.live)
				}
				var intent int
				for _, p := range replicas(t, m) {
					if p.Draining {
						intent++
					}
				}
				if intent != map[string]int{"intent": 5, "partial-drain": 2}[step] {
					t.Fatal("wrong persisted intents", intent)
				}
				committed := step == "after-commit" || step == "partial-start"
				want := revision
				if committed {
					want++
				}
				before, err := m.recorded(stageSource)
				must(t, err)
				if before.Revision != want || equal(after.Routes, state.Routes) != (step == "intent" || step == "partial-drain") {
					t.Fatal("wrong route at kill", before.Revision)
				}
				m.router = recoveryRoutes{routes}
				must(t, m.Reconcile(t.Context()))
				live, err := m.recorded(stageSource)
				must(t, err)
				if live.Active.ID != before.Active.ID || live.Revision != want || len(r.live) != 5 || !committed && !equal(routes.file, state.Routes) {
					t.Fatal("repeated switch or incomplete recovery", live.Revision, r.live)
				}
				if committed && !equal(routes.file, after.Routes) {
					t.Fatal("committed target moved")
				}
				for _, p := range replicas(t, m) {
					key := replicaKey(p)
					if p.Draining || r.live[key] == "" || r.identities[key].DeploymentID != live.Active.ID || p.Role == "worker" && p.ContainerID != r.live[key] {
						t.Fatal(key, p, r.live)
					}
				}
				assertOwner(t, m, live.Active.ID)
				must(t, m.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
					change, e := db.PendingRoute()
					if change.ID != "" {
						return errors.New("unfinished switch")
					}
					return e
				}))
			})
		}
	}
}
