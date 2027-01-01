// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"database/sql"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/routing"
	"github.com/keelstead/keelstead/internal/site"
)

type agentLab struct {
	t    *testing.T
	path string
}

func labAgent(t *testing.T, m SiteManager) (agentLab, func()) {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "ks-a-")
	must(t, err)
	m.host.run = dir
	a := agentLab{t, filepath.Join(dir, "agent.sock")}
	ctx, cancel := context.WithCancel(t.Context())
	result := make(chan error, 1)
	go func() { result <- m.ServeAgent(ctx) }()
	stopped := false
	stop := func() {
		if stopped {
			return
		}
		stopped = true
		cancel()
		e := <-result
		os.RemoveAll(dir)
		must(t, e)
	}
	t.Cleanup(stop)
	for range 500 {
		// The socket file can exist before the listener accepts connections.
		if _, err = agent.Call(a.path, agent.Message{Version: agent.Version, Action: "status"}); err == nil {
			return a, stop
		}
		time.Sleep(5 * time.Millisecond)
	}
	stop()
	t.Fatal("agent startup timed out")
	return a, stop
}
func (a agentLab) call(action, id string, r *agent.Request) agent.Reply {
	a.t.Helper()
	res, err := agent.Call(a.path, agent.Message{Version: agent.Version, Action: action, ID: id, Input: r})
	must(a.t, err)
	return res
}
func (a agentLab) wait(id, want string) agent.Job {
	a.t.Helper()
	for range 1000 {
		j := a.call("get", id, nil).Job
		if j.State == want {
			return *j
		}
		if j.Finished != "" {
			a.t.Fatalf("want %s got %+v", want, j)
		}
		time.Sleep(10 * time.Millisecond)
	}
	a.t.Fatal("timeout", id, want)
	return agent.Job{}
}
func (a agentLab) success(r agent.Request) agent.Job {
	a.t.Helper()
	r.ID = uuid.NewString()
	a.call("submit", "", &r)
	return a.wait(r.ID, agent.Success)
}
func TestAgentPromotionDeploymentAndBackup(t *testing.T) {
	m, _, o := promotionFixture(t, "docker", "")
	o = previewPromotion(t, m, o)
	a, stop := labAgent(t, m)
	j := a.success(agent.Request{Operation: "promote", Domain: o.Production, Stage: o.Stage, Baseline: o.Baseline, Confirm: o.Confirm, Schema: o.Schema, StageRevision: o.StageRevision, ExpectedRevision: 1})
	history, err := m.BackupHistory()
	must(t, err)
	if len(history) != 1 || history[0].RequestID != j.ID || history[0].State != "complete" {
		t.Fatal(history)
	}
	rb := a.success(agent.Request{Operation: "rollback", Domain: stageSource, ExpectedRevision: 2})
	deploy := a.success(agent.Request{Operation: "deploy", Domain: stageSource, ExpectedRevision: 3, Image: stageRepo + "@sha256:" + strings.Repeat("c", 64), Mode: "local"})
	for _, r := range []agent.Request{{Operation: "backup", Domain: stageSource, ExpectedRevision: 4}, {Operation: "backup"}} {
		b := a.success(r)
		_, err = m.VerifyBackup(b.Result)
		must(t, err)
	}
	stop()
	db, err := sql.Open("sqlite", m.host.database())
	must(t, err)
	defer db.Close()
	// Each published version names its job, which the agent needs for the person.
	prod, err := m.recorded(stageSource)
	must(t, err)
	releases, err := m.ManagementReleases(t.Context(), prod.ID, 25)
	must(t, err)
	for n, want := range []string{deploy.ID, rb.ID, j.ID} {
		if releases[n].Request != want {
			t.Fatalf("version %d: %q, want %q", releases[n].Revision, releases[n].Request, want)
		}
	}
	for _, item := range []agent.Job{j, rb, deploy} {
		var n int
		must(t, db.QueryRow("SELECT count(*) FROM jobs WHERE request_id=? AND finished_at IS NOT NULL", item.ID).Scan(&n))
		want := 2
		if item.Operation == "promote" {
			want++
		}
		if n != want {
			t.Fatalf("%s has %d linked jobs", item.Operation, n)
		}
		if res := m.Recover(item); res.State != agent.Success {
			t.Fatal(res)
		}
	}
	must(t, m.Reconcile(t.Context()))
	must(t, m.Reconcile(t.Context()))
	s, err := m.recorded(stageSource)
	must(t, err)
	if s.Revision != 4 {
		t.Fatal("unexpected replay")
	}
}
func TestAgentWaitAndDirectFallback(t *testing.T) {
	m, _, _ := promotionFixture(t, "docker", "")
	guard, e := lock(m.host.data)
	must(t, e)
	defer guard.Close()
	a, stop := labAgent(t, m)
	r := agent.Request{ID: uuid.NewString(), Operation: "backup", Domain: stageSource, ExpectedRevision: 1}
	a.call("submit", "", &r)
	a.wait(r.ID, "waiting")
	other := r
	other.ID = uuid.NewString()
	a.call("submit", "", &other)
	a.call("cancel", other.ID, nil)
	a.wait(other.ID, agent.Cancelled)
	a.call("pause", "", nil)
	stop()
	must(t, guard.Close())
	_, e = m.ChangeSettings(stageSource, map[string]site.Setting{"CHANGE": {Value: "new"}})
	must(t, e)
	a, _ = labAgent(t, m)
	if !a.call("status", "", nil).Status.Paused {
		t.Fatal("lost pause")
	}
	a.call("resume", "", nil)
	a.wait(r.ID, agent.Failed)
	if history, err := m.BackupHistory(); err != nil || len(history) != 0 {
		t.Fatal("executed stale request", history, err)
	}
}

// Kill a real dispatcher between the two databases, without allowing
// deferred cleanup or the queue acknowledgement to run.
type crashBackend struct {
	SiteManager
	before bool
}

func (b crashBackend) Execute(ctx context.Context, j agent.Job, r agent.Request, start func() bool) agent.Result {
	res := b.SiteManager.Execute(ctx, j, r, func() bool {
		ok := start()
		if ok && b.before {
			os.Exit(41)
		}
		return ok
	})
	if res.State == agent.Success {
		os.Exit(42)
	}
	os.Exit(43)
	return res
}

func TestAgentCrashBoundary(t *testing.T) {
	if root := os.Getenv("KEELSTEAD_CRASH_SANDBOX"); root != "" {
		l := layout{root + "/etc", root + "/state", root + "/log", root + "/run", root + "/srv/sites"}
		sites, e := filepath.EvalSymlinks(l.sites)
		must(t, e)
		l.sites = sites
		m := SiteManager{host: l, supported: func() error { return nil }, router: &testRoutes{}}
		q, e := agent.Open(filepath.Join(l.data, "queue.db"), read(t, l.key()), crashBackend{m, os.Getenv("KEELSTEAD_PHASE") == "before"})
		must(t, e)
		_, e = q.Submit(agent.Request{ID: os.Getenv("KEELSTEAD_REQUEST"), Operation: "backup"})
		must(t, e)
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		must(t, q.Serve(ctx, filepath.Join(os.Getenv("KEELSTEAD_SOCKET_DIR"), "agent.sock")))
		t.Fatal("did not reach crash point")
	}
	for phase, exit := range map[string]int{"before": 41, "after": 42} {
		t.Run(phase, func(t *testing.T) {
			m, _ := backupFixture(t)
			_, e := m.Create(site.Spec{Domain: "www.example.com", Type: "static", Health: "/"})
			must(t, e)
			dir, e := os.MkdirTemp("/tmp", "ks-c-")
			must(t, e)
			defer os.RemoveAll(dir)
			r := agent.Request{ID: uuid.NewString(), Operation: "backup"}
			cmd := exec.Command(os.Args[0], "-test.run=^TestAgentCrashBoundary$")
			cmd.Env = append(os.Environ(), "KEELSTEAD_CRASH_SANDBOX="+filepath.Dir(m.host.data), "KEELSTEAD_PHASE="+phase, "KEELSTEAD_REQUEST="+r.ID, "KEELSTEAD_SOCKET_DIR="+dir)
			out, e := cmd.CombinedOutput()
			if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != exit {
				t.Fatalf("wrong crash point: %v %s", e, out)
			}
			a, stop := labAgent(t, m)
			j := a.call("submit", "", &r).Job
			ev, e := m.JobJournal(r.ID)
			if phase == "before" {
				if j.State != agent.Review || len(a.call("status", "", nil).Status.Holds) != 1 || e == nil {
					t.Fatal(j, ev, e)
				}
				a.call("ack", r.ID, nil)
			} else {
				must(t, e)
				if j.State != agent.Success || j.Result != ev.Result || len(ev.Backups) != 1 {
					t.Fatal(j, ev)
				}
				_, e = m.VerifyBackup(j.Result)
				must(t, e)
			}
			stop()
			must(t, m.Reconcile(t.Context()))
			must(t, m.Reconcile(t.Context()))
			h, e := m.BackupHistory()
			must(t, e)
			want := 0
			if phase == "after" {
				want = 1
			}
			if len(h) != want {
				t.Fatal("replay", h)
			}
		})
	}
}

func TestAgentRestoreExcludesQueue(t *testing.T) {
	src, identity := backupFixture(t)
	_, e := src.Create(site.Spec{Domain: "www.example.com", Type: "static", Health: "/"})
	must(t, e)
	a, stop := labAgent(t, src)
	a.success(agent.Request{Operation: "backup"})
	a.call("pause", "", nil)
	a.call("submit", "", &agent.Request{ID: uuid.NewString(), Operation: "backup"})
	stop()
	r, _, data := openBackup(t, src, identity, "")
	target, try := restoreFixture(t, src, r.ID, data)
	p, e := try("")
	must(t, e)
	original := inventoryUUID(t, target)
	_, e = try(p.Confirmation)
	must(t, e)
	if id := inventoryUUID(t, target); id == original || id == inventoryUUID(t, src) {
		t.Fatal("restore did not rotate identity")
	}
	if _, e = os.Stat(filepath.Join(target.host.data, "queue.db")); !os.IsNotExist(e) {
		t.Fatal("queue imported")
	}
	a, _ = labAgent(t, target)
	if len(a.call("list", "", nil).Jobs) != 0 {
		t.Fatal("restored pending requests")
	}
}

type heldSwitch struct {
	router
	entered, release chan struct{}
}

func (s heldSwitch) Install(ctx context.Context, from, to routing.Config, recovering bool) error {
	if !recovering {
		close(s.entered)
		<-s.release
	}
	return s.router.Install(ctx, from, to, recovering)
}

func TestAgentSwitchCannotBeCancelled(t *testing.T) {
	m, _, o := promotionFixture(t, "docker", "")
	o = previewPromotion(t, m, o)
	h := heldSwitch{m.router, make(chan struct{}), make(chan struct{})}
	m.router = h
	a, _ := labAgent(t, m)
	defer func() {
		select {
		case <-h.release:
		default:
			close(h.release)
		}
	}()
	r := agent.Request{ID: uuid.NewString(), Operation: "promote", Domain: o.Production, ExpectedRevision: 1, Stage: o.Stage, StageRevision: o.StageRevision, Baseline: o.Baseline, Schema: o.Schema, Confirm: o.Confirm}
	a.call("submit", "", &r)
	select {
	case <-h.entered:
	case <-time.After(10 * time.Second):
		t.Fatal("no route switch")
	}
	if _, e := agent.Call(a.path, agent.Message{Action: "cancel", Version: agent.Version, ID: r.ID}); e == nil {
		t.Fatal("cancelled a switch")
	}
	if g, e := lock(m.host.data); e == nil {
		g.Close()
		t.Fatal("writer lock released during switch")
	}
	ev, e := m.JobJournal(r.ID)
	must(t, e)
	if len(ev.Jobs) != 3 || ev.Jobs[0].Operation != "site.promote.intent" || ev.Jobs[2].Step != "switching" {
		t.Fatal(ev)
	}
	b := agent.Request{ID: uuid.NewString(), Operation: "backup", Domain: o.Production, ExpectedRevision: 1}
	a.call("submit", "", &b)
	// The independent backup executor can take this job immediately, but
	// cannot start it while the switching promotion owns the writer.
	waiting := a.wait(b.ID, "waiting")
	status := a.call("status", "", nil).Status
	if waiting.Started != "" || !strings.Contains(waiting.WaitReason, r.ID) || status.Backup == nil || status.Backup.ID != b.ID || status.Backup.WaitReason != waiting.WaitReason {
		t.Fatalf("missing writer dependency %+v status %+v", waiting, status)
	}
	close(h.release)
	a.wait(r.ID, agent.Success)
	a.wait(b.ID, agent.Failed)
}

func TestAgentRestartDuringDirectWrite(t *testing.T) {
	m, _, _ := promotionFixture(t, "docker", "")
	a, stop := labAgent(t, m)
	a.call("pause", "", nil)
	r := agent.Request{ID: uuid.NewString(), Operation: "backup", Domain: stageSource, ExpectedRevision: 1}
	a.call("submit", "", &r)
	stop()
	err := m.inventoryContext(t.Context(), true, func(db *inventory.Store, h inventory.Server) error {
		a, _ = labAgent(t, m)
		a.call("resume", "", nil)
		a.wait(r.ID, "waiting")
		if _, e := m.JobJournal(r.ID); e == nil {
			t.Fatal("agent wrote while direct writer active")
		}
		return nil
	})
	must(t, err)
	a.wait(r.ID, agent.Success)
}

func TestJournalRecoveryWithBusyWriter(t *testing.T) {
	m, _, o := promotionFixture(t, "docker", "")
	r := queuedPromotion(previewPromotion(t, m, o))
	a, stop := labAgent(t, m)
	a.call("submit", "", &r)
	job := a.wait(r.ID, agent.Success)
	stop()

	// Simulate an old agent that recovered a committed switch only in its queue.
	db, err := sql.Open("sqlite", m.host.database())
	must(t, err)
	_, err = db.Exec("UPDATE request_journal SET state='started',result='',finished_at=NULL WHERE id=?", r.ID)
	must(t, err)
	must(t, db.Close())
	guard, err := lock(m.host.data)
	must(t, err)
	defer guard.Close()
	result := m.Recover(job)
	if result.State != agent.Switched {
		t.Fatal(result)
	}
	ev, err := m.JobJournal(r.ID)
	must(t, err)
	if ev.State != "started" {
		t.Fatal("wrote to busy inventory", ev)
	}
	must(t, guard.Close())
	must(t, m.Reconcile(t.Context()))
	must(t, m.Reconcile(t.Context()))
	ev, err = m.JobJournal(r.ID)
	must(t, err)
	if ev.State != agent.Switched || ev.Result != result.Info || !strings.Contains(ev.Result, "revision 2") {
		t.Fatal(ev)
	}

	// A rebuilt queue must preserve the hold's inventory and site identities.
	must(t, os.Remove(filepath.Join(m.host.data, "queue.db")))
	a, _ = labAgent(t, m)
	recovered := a.call("submit", "", &r).Job
	if recovered.State != ev.State || recovered.Inventory != job.Inventory || recovered.StageID != job.StageID || recovered.Environment != job.Environment {
		t.Fatal(recovered)
	}
	a.call("ack", r.ID, nil)
	if len(a.call("status", "", nil).Status.Holds) != 0 {
		t.Fatal("hold remained after acknowledgement")
	}
}

func TestJournalUncertainMigration(t *testing.T) {
	m, _, _ := promotionFixture(t, "docker", "")
	r := agent.Request{ID: uuid.NewString(), Domain: stageSource, ExpectedRevision: 1, Operation: "migrate"}
	binding, err := m.Bind(r)
	must(t, err)
	j := agent.Job{ID: r.ID, Binding: binding}
	var migration string
	must(t, m.writeSite(stageSource, func(db *inventory.Store, s site.Site) error {
		if err := db.BeginRequest(r.ID, r.Operation, s.ID, [32]byte{1}); err != nil {
			return err
		}
		first, err := db.BeginCommand(s, true)
		if err != nil {
			return err
		}
		if err = db.FinishCommand(first, 0); err != nil {
			return err
		}
		migration, err = db.BeginCommand(s, true)
		if err != nil {
			return err
		}
		return db.FinishCommand(migration, -1)
	}))
	must(t, m.Reconcile(t.Context()))
	ev, err := m.JobJournal(j.ID)
	must(t, err)
	if ev.State != agent.Review || len(ev.Jobs) != 2 || ev.Jobs[1].Step != "uncertain" || m.CanAcknowledge(j) == nil {
		t.Fatal(ev)
	}
	must(t, m.ReviewMigration(stageSource, migration, "historical"))
	must(t, m.CanAcknowledge(j))
	j.Inventory = uuid.NewString()
	if m.CanAcknowledge(j) == nil {
		t.Fatal("acknowledged in a different inventory")
	}
}
