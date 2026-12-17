// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

//go:build linux

package host

import (
	"context"
	"encoding/json"
	"fmt"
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
	"github.com/keelstead/keelstead/internal/site"
)

// Use only the disposable PostgreSQL lab. Inject SIGKILL from the test
// adapters at the next service call, without production crash hooks.
type killDocker struct {
	*stageDocker
	phase string
}

func (d *killDocker) point(phase string) {
	if d.phase == phase {
		if err := syscall.Kill(os.Getpid(), syscall.SIGKILL); err != nil {
			panic(err)
		}
	}
}
func (d *killDocker) Pull(ctx context.Context, image string) (string, error) {
	switch d.pulls {
	case 0:
		d.point("backup")
	case 1:
		d.point("migration1")
	case 2:
		d.point("migration2") // Candidate intent is durable, no container yet.
	}
	return d.testDocker.Pull(ctx, image)
}

func (d *killDocker) Create(context.Context, site.Site, site.Environment) (string, error) {
	return "interrupted", nil
}
func (d *killDocker) Start(ctx context.Context, s site.Site) error {
	if err := d.testDocker.Start(ctx, s); err != nil {
		return err
	}
	d.point("candidate")
	return nil
}
func (d *killDocker) Remove(ctx context.Context, s site.Site) error {
	if s.Candidate.Step == "draining" {
		d.point("commit")
	}
	return d.testDocker.Remove(ctx, s)
}
func probeSQL(ctx context.Context, s site.Site, sql string) (string, error) {
	out, e := exec.CommandContext(ctx, "/usr/sbin/runuser", "-u", "postgres", "--", "psql", "-XqAt", "-v", "ON_ERROR_STOP=1", "-d", s.Database.Physical(), "-c", sql).CombinedOutput()
	return strings.TrimSpace(string(out)), e
}
func (d *killDocker) Command(ctx context.Context, s site.Site, _ site.Environment, args []string, _ io.Writer) (int, error) {
	// Record every call. No uniqueness constraint can mask a replay.
	sql := "INSERT INTO effects VALUES (1)"
	if args[1] == "second-private-command" {
		sql = "INSERT INTO effects VALUES (2)"
	}
	_, e := probeSQL(ctx, s, sql)
	if e != nil {
		return 1, e
	}
	d.point("migration-running")
	return 0, nil
}

func loadTestRoutes(t *testing.T, m SiteManager) {
	must(t, m.withInventory(false, func(db *inventory.Store, h inventory.Server) error {
		s, e := db.Site(stageSource)
		if e != nil {
			return e
		}
		routes, _, e := renderChange(db, s)
		m.router.(*testRoutes).file = routes
		return e
	}))
}

func runCrashAgent(t *testing.T, root string) {
	l := layout{root + "/etc", root + "/state", root + "/log", root + "/run", root + "/srv/sites"}
	m := SiteManager{host: l, services: func() []Check { return nil }, supported: func() error { return nil }, router: &testRoutes{}}
	live, e := m.recorded(stageSource)
	must(t, e)
	d := &killDocker{&stageDocker{testDocker: &testDocker{port: live.Active.Port}}, os.Getenv("KS_PHASE")}
	m.connect = func() (candidateEngine, error) { return d, nil }
	loadTestRoutes(t, m)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	if id := os.Getenv("KS_RESCUE_ID"); id != "" {
		b := &boundaryBackend{SiteManager: m, phase: d.phase, id: id}
		b.q, e = agent.Open(filepath.Join(l.data, "queue.db"), read(t, l.key()), b)
		must(t, e)
		defer b.q.Close()
		must(t, b.q.Serve(ctx, filepath.Join(root, "test.sock")))
		t.Fatal("missed decision boundary")
	}

	must(t, m.ServeAgent(ctx))
	t.Fatal("missed crash boundary")
}

func TestQueuedMigrationCrash(t *testing.T) {
	requireBackupLab(t)
	if root := os.Getenv("KS_CRASH_ROOT"); root != "" {
		runCrashAgent(t, root)
		return
	}
	for _, tc := range []struct {
		phase string
		count int
		steps int
	}{{"backup", 0, 0}, {"migration-running", 1, 1}, {"migration1", 1, 1}, {"migration2", 2, 3}, {"candidate", 2, 3}, {"commit", 2, 4}} {
		t.Run(tc.phase, func(t *testing.T) {
			m, r := queuedMigrationFixture(t)
			live, e := m.recorded(stageSource)
			must(t, e)
			_, e = probeSQL(t.Context(), live, "CREATE TABLE effects (n integer)")
			must(t, e)
			// Pause the real queue first so only the child can execute this request.
			a, stop := labAgent(t, m)
			a.call("pause", "", nil)
			a.call("submit", "", &r)
			stop()
			root := filepath.Dir(m.host.data)
			ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestQueuedMigrationCrash$", "-test.v")
			cmd.Env = append(os.Environ(), "KS_CRASH_ROOT="+root, "KS_PHASE="+tc.phase)
			cmd.Stdout = os.Stdout
			cmd.Stderr = os.Stderr
			must(t, cmd.Start())
			defer cmd.Process.Kill()
			socket := filepath.Join(root, "run", "agent.sock")
			for i := 0; i < 500; i++ {
				if _, e = os.Stat(socket); e == nil {
					break
				}
				time.Sleep(5 * time.Millisecond)
			}
			_, _ = agent.Call(socket, agent.Message{Version: agent.Version, Action: "resume"})
			e = cmd.Wait()
			if ctx.Err() != nil || e == nil || cmd.ProcessState.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
				t.Fatal("missed SIGKILL", e)
			}
			ev, e := m.JobJournal(r.ID)
			must(t, e)
			if len(ev.Backups) != 1 || ev.Backups[0].State != "complete" || len(ev.Jobs) != tc.steps+1 || ev.State != "started" || ev.Jobs[0].Operation != "site.promote.intent" || ev.Jobs[0].Step != "migration" || ev.Jobs[0].ID != ev.Backups[0].Archive {
				b, _ := json.Marshal(ev)
				t.Fatal(string(b))
			}
			for i := 0; i < tc.count; i++ {
				if tc.phase == "migration-running" && ev.Jobs[i+1].Finished == "" && ev.Jobs[i+1].Step == "running" {
					continue
				}
				if ev.Jobs[i+1].Step != "exit-0" {
					t.Fatal(ev)
				}
			}
			_, e = m.VerifyBackup(ev.Backups[0].Archive)
			must(t, e)
			loadTestRoutes(t, m)
			a, stop = labAgent(t, m)
			want, revision := agent.Review, int64(1)
			if tc.phase == "commit" {
				want, revision = agent.Switched, 2
			}
			recovered := a.wait(r.ID, want)
			ev, e = m.JobJournal(r.ID)
			must(t, e)
			if ev.State != want || ev.Result != recovered.Result || len(ev.Jobs) != tc.steps+1 {
				t.Fatal("journal disagrees with recovery", ev, recovered)
			}
			if len(a.call("status", "", nil).Status.Holds) != 1 {
				t.Fatal("missing review hold")
			}
			if tc.phase == "migration-running" {
				engine, err := m.connect()
				must(t, err)
				d := engine.(*stageDocker)
				d.commandErr = fmt.Errorf("command still running")
				if m.Reconcile(t.Context()) == nil {
					t.Fatal("lost running command")
				}
				_, err = agent.Call(a.path, agent.Message{Version: agent.Version, Action: "ack", ID: r.ID})
				if err == nil || !strings.Contains(err.Error(), "unsettled") || len(a.call("status", "", nil).Status.Holds) != 1 {
					t.Fatal("released live migration", err)
				}
				d.commandErr = nil
			}

			must(t, m.Reconcile(t.Context()))
			must(t, m.Reconcile(t.Context()))
			a.call("ack", r.ID, nil)
			if got := a.call("submit", "", &r).Job; got.State != want {
				t.Fatal(got)
			}
			stop()
			ev, e = m.JobJournal(r.ID)
			must(t, e)
			if ev.State != want || ev.Result != recovered.Result || len(ev.Jobs) != tc.steps+1 {
				t.Fatal("offline journal lost recovered result", ev)
			}
			after, e := m.recorded(stageSource)
			must(t, e)
			if after.Revision != revision || after.Candidate.Open() {
				t.Fatal("incorrect recovered revision or candidate", after.Revision)
			}
			rows, e := probeSQL(t.Context(), live, "SELECT count(*) FROM effects")
			must(t, e)
			if rows != fmt.Sprint(tc.count) {
				t.Fatal("unexpected migration effects", rows)
			}
			history, e := m.BackupHistory()
			must(t, e)
			if len(history) != 1 {
				t.Fatal("repeated promotion backup")
			}
			t.Logf("verified %s with %s database writes and revision %d", want, rows, revision)
		})
	}
}

// Submit on the real queue at a deterministic progress boundary. Kill
// before the executor can copy its inventory outcome into queue.db.
type boundaryBackend struct {
	SiteManager
	q         *agent.Queue
	phase, id string
}

func (b *boundaryBackend) Execute(ctx context.Context, j agent.Job, r agent.Request, start func() bool) agent.Result {
	hit := false
	ctx = agent.WithProgress(ctx, func(step string) {
		if step != b.phase {
			return
		}
		hit = true
		if _, err := b.q.Submit(agent.Request{ID: b.id, Operation: "rollback", Domain: rescue, ExpectedRevision: 2}); err != nil {
			panic(err)
		}
		if step == "promotion intent committed" {
			syscall.Kill(os.Getpid(), syscall.SIGKILL)
		}
	})
	result := b.SiteManager.Execute(ctx, j, r, start)
	if hit && result.State == agent.Cancelled {
		syscall.Kill(os.Getpid(), syscall.SIGKILL)
	}
	panic("missed decision boundary")
}

func TestSafetyDecisionCrash(t *testing.T) {
	requireBackupLab(t)
	if root := os.Getenv("KS_CRASH_ROOT"); root != "" {
		runCrashAgent(t, root)
		return
	}
	for _, step := range []string{"migration", "candidate"} {
		for _, phase := range []string{"promotion backup verified", "promotion intent committed"} {
			t.Run(step+"/"+phase, func(t *testing.T) {
				var m SiteManager
				var r agent.Request
				if step == "migration" {
					m, r = queuedMigrationFixture(t)
				} else {
					manager, _, o := promotionFixture(t, "docker", "")
					m = manager
					r = queuedPromotion(previewPromotion(t, m, o))
				}
				setupRescue(t, m)
				before, e := m.recorded(stageSource)
				must(t, e)
				q, e := agent.Open(filepath.Join(m.host.data, "queue.db"), read(t, m.host.key()), m)
				must(t, e)
				_, e = q.Submit(r)
				must(t, e)
				must(t, q.Close())
				id := uuid.NewString()
				ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
				defer cancel()
				cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestSafetyDecisionCrash$")
				cmd.Env = append(os.Environ(), "KS_CRASH_ROOT="+filepath.Dir(m.host.data), "KS_RESCUE_ID="+id, "KS_PHASE="+phase)
				out, e := cmd.CombinedOutput()
				if e == nil || ctx.Err() != nil || cmd.ProcessState == nil || cmd.ProcessState.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
					t.Fatalf("missed decision crash: %v %s", e, out)
				}
				ev, e := m.JobJournal(r.ID)
				must(t, e)
				if len(ev.Backups) != 1 || ev.Backups[0].State != "complete" {
					t.Fatal(ev)
				}
				_, e = m.VerifyBackup(ev.Backups[0].Archive)
				must(t, e)
				want := agent.Cancelled
				if phase == "promotion intent committed" {
					want = agent.Review
					if ev.State != "started" || len(ev.Jobs) != 1 || ev.Jobs[0].Operation != "site.promote.intent" || ev.Jobs[0].Step != step {
						t.Fatal(ev)
					}
				} else if ev.State != agent.Cancelled || len(ev.Jobs) != 0 {
					t.Fatal(ev)
				}
				a, _ := labAgent(t, m)
				a.wait(r.ID, want)
				a.wait(id, agent.Success)
				if got := a.call("submit", "", &r).Job.State; got != want {
					t.Fatal("replay", got)
				}
				after, e := m.recorded(stageSource)
				must(t, e)
				if before != after {
					t.Fatal("unexpected production effect")
				}
				ev, e = m.JobJournal(r.ID)
				must(t, e)
				if ev.State != want || len(ev.Backups) != 1 {
					t.Fatal(ev)
				}
			})
		}
	}
}

// A real SIGKILL releases the writer and ticket locks but leaves the
// on-disk ticket and journal. Neither a restart nor a different writer on
// the same domain may legitimize that unfinished operation.
func TestRollbackDeadWriter(t *testing.T) {
	requireBackupLab(t)
	if root := os.Getenv("KS_CRASH_ROOT"); root != "" {
		runCrashAgent(t, root)
		return
	}
	for _, op := range []string{"migrate", "promote", "deploy"} {
		t.Run(op, func(t *testing.T) {
			m, r := queuedMigrationFixture(t)
			setupRescue(t, m)
			phase := "migration-running"
			switch op {
			case "migrate":
				r = migrationRequest()
			case "deploy":
				r = nextDeploy(stageSource)
				phase = "commit"
			}
			live, err := m.recorded(stageSource)
			must(t, err)
			_, err = probeSQL(t.Context(), live, "CREATE TABLE effects (n integer)")
			must(t, err)
			q, err := agent.Open(filepath.Join(m.host.data, "queue.db"), read(t, m.host.key()), m)
			must(t, err)
			_, err = q.Submit(r)
			must(t, err)
			must(t, q.Close())
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestRollbackDeadWriter$")
			cmd.Env = append(os.Environ(), "KS_CRASH_ROOT="+filepath.Dir(m.host.data), "KS_PHASE="+phase)
			out, err := cmd.CombinedOutput()
			if err == nil || ctx.Err() != nil || cmd.ProcessState == nil || cmd.ProcessState.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
				t.Fatalf("missed crash: %v %s", err, out)
			}
			ev, err := m.JobJournal(r.ID)
			must(t, err)
			if len(ev.Jobs) == 0 || ev.Jobs[len(ev.Jobs)-1].Finished != "" {
				t.Fatal(ev)
			}
			refuse := func(e error) {
				t.Helper()
				if e == nil || !strings.Contains(e.Error(), "site reconcile") {
					t.Fatalf("expected reconcile refusal: %v", e)
				}
			}
			// Inspect before the restarted agent can reap the dead ticket.
			refuse(m.Rollback(ctx, rescue, 2))
			a, _ := labAgent(t, m)
			check := func() {
				t.Helper()
				rb := agent.Request{ID: uuid.NewString(), Operation: "rollback", Domain: rescue, ExpectedRevision: 2}
				_, e := agent.Call(a.path, agent.Message{Version: agent.Version, Action: "submit", Input: &rb})
				refuse(e)
			}
			check()
			other, err := waitLock(targets(ctx, stageSource), m.host.data)
			must(t, err)
			defer other.Close()
			refuse(m.Rollback(ctx, rescue, 2))
			check()
			if s := a.call("status", "", nil).Status; s.Queued != 0 || s.BlockReason != "" {
				t.Fatal(s)
			}
		})
	}
}
