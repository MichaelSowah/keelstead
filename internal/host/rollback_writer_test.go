// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/site"
)

// Hold the actual journal open while the simulated runtime is executing a
// migration or draining the previous container after a committed switch.
type heldRuntime struct {
	candidateEngine
	entered, release chan struct{}
	once             sync.Once
}

func (d *heldRuntime) hold(ctx context.Context) {
	d.once.Do(func() {
		close(d.entered)
		select {
		case <-d.release:
		case <-ctx.Done():
		}
	})
}
func (d *heldRuntime) Command(ctx context.Context, s site.Site, env site.Environment, args []string, out io.Writer) (int, error) {
	d.hold(ctx)
	return d.candidateEngine.Command(ctx, s, env, args, out)
}
func (d *heldRuntime) Remove(ctx context.Context, s site.Site) error {
	if s.Candidate.Step == "draining" {
		d.hold(ctx)
	}
	return d.candidateEngine.Remove(ctx, s)
}

func migrationRequest() agent.Request {
	return agent.Request{ID: uuid.NewString(), Operation: "migrate", Domain: stageSource, ExpectedRevision: 1, Image: sourceImage, MigrationID: "add-orders", BackupConfirmed: true, Commands: [][]string{{"migrate", "orders"}}}
}

func TestRollbackLiveWriter(t *testing.T) {
	for _, operation := range []string{"migrate", "promote", "deploy"} {
		for _, caller := range []string{"direct", "queued"} {
			t.Run(operation+"/"+caller, func(t *testing.T) {
				m, _, o := promotionFixture(t, "docker", "")
				var r agent.Request
				switch operation {
				case "migrate":
					must(t, m.writeSite(stageSource, func(db *inventory.Store, s site.Site) error {
						return planImportDB(db, &s, site.Database{Name: "app"}, read(t, m.host.key()))
					}))
					r = migrationRequest()
				case "promote":
					r = queuedPromotion(previewPromotion(t, m, o))
				case "deploy":
					r = nextDeploy(stageSource)
				}
				exerciseRollbackWait(t, m, r, caller)
			})
		}
	}
}

func exerciseRollbackWait(t *testing.T, m SiteManager, r agent.Request, caller string) {
	t.Helper()
	setupRescue(t, m)
	d, err := m.connect()
	must(t, err)
	held := &heldRuntime{candidateEngine: d, entered: make(chan struct{}), release: make(chan struct{})}
	m.connect = func() (candidateEngine, error) { return held, nil }
	a, _ := labAgent(t, m)
	release := sync.OnceFunc(func() { close(held.release) })
	defer release()
	a.call("submit", "", &r)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	select {
	case <-held.entered:
	case <-ctx.Done():
		t.Fatal("missed running operation", a.call("get", r.ID, nil).Job)
	}
	ev, e := m.JobJournal(r.ID)
	must(t, e)
	if len(ev.Jobs) == 0 || ev.Jobs[len(ev.Jobs)-1].Finished != "" {
		t.Fatal(ev)
	}
	step := ev.Jobs[len(ev.Jobs)-1].Step
	if step != "draining" && step != "running" {
		t.Fatal(ev)
	}
	if r.Operation == "promote" && ev.Jobs[0].Operation != "site.promote.intent" {
		t.Fatal(ev)
	}

	if caller == "direct" {
		blocked := make(chan string, 1)
		wait := WithWaitReporter(ctx, func(reason string) error {
			if strings.HasPrefix(reason, "active ") {
				select {
				case blocked <- reason:
				default:
				}
			}
			return nil
		})
		done := make(chan error, 1)
		go func() { done <- m.Rollback(wait, rescue, 2) }()
		select {
		case <-blocked:
		case err := <-done:
			t.Fatalf("rollback did not wait: %v", err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		release()
		must(t, <-done)
	} else {
		rb := agent.Request{ID: uuid.NewString(), Operation: "rollback", Domain: rescue, ExpectedRevision: 2}
		a.call("submit", "", &rb)
		assertQueuedWait(t, a, rb.ID, r.ID)
		release()
		a.wait(rb.ID, agent.Success)
	}
	a.wait(r.ID, agent.Success)
	after, err := m.recorded(rescue)
	must(t, err)
	if after.Revision != 3 || after.Active.Image != sourceImage {
		t.Fatal("wrong rollback release", after.Revision)
	}
}

// The rollback qualified while the writer was alive. A failed drain
// must invalidate it before any backup signal and again at writer handoff.
func TestRollbackWriterFailsWhileWaiting(t *testing.T) {
	for _, mode := range []string{"free", "copy"} {
		for _, caller := range []string{"direct", "queued"} {
			t.Run(mode+"/"+caller, func(t *testing.T) {
				m, d, _ := promotionFixture(t, "docker", "")
				setupRescue(t, m)
				var finish func() (Receipt, error)
				if mode == "copy" {
					finish = slowCapture(t, m, rescue, rescue)
				}
				a, _ := labAgent(t, m)
				deploy := nextDeploy(stageSource)
				ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
				defer cancel()
				c, err := m.Launch(ctx, stageSource, deploy.Image, 1)
				must(t, err)
				d.removeErr = errors.New("drain failed")
				held := &heldRuntime{candidateEngine: d, entered: make(chan struct{}), release: make(chan struct{})}
				m.connect = func() (candidateEngine, error) { return held, nil }
				release := sync.OnceFunc(func() { close(held.release) })
				defer release()
				switched := make(chan error, 1)
				go func() { switched <- m.Activate(ctx, stageSource, c.ID, "local", 1) }()
				select {
				case <-held.entered:
				case e := <-switched:
					t.Fatal(e)
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				}
				rb := agent.Request{ID: uuid.NewString(), Operation: "rollback", Domain: rescue, ExpectedRevision: 2}
				done := make(chan error, 1)
				if caller == "queued" {
					a.call("submit", "", &rb)
					a.wait(rb.ID, "waiting")
				} else {
					waiting := make(chan string, 1)
					wait := WithWaitReporter(ctx, func(reason string) error {
						if reason != "admission" {
							select {
							case waiting <- reason:
							default:
							}
						}
						return nil
					})
					go func() { done <- m.Rollback(wait, rescue, 2) }()
					select {
					case reason := <-waiting:
						if reason != "active interactive" {
							t.Fatal(reason)
						}
					case err := <-done:
						t.Fatal("did not wait", err)
					case <-ctx.Done():
						t.Fatal(ctx.Err())
					}
				}
				release()
				if err := <-switched; !errors.Is(err, d.removeErr) {
					t.Fatal("expected failed drain", err)
				}
				if caller == "queued" {
					j := a.wait(rb.ID, agent.Failed)
					if !strings.Contains(j.Result, "site reconcile") || a.call("status", "", nil).Status.BlockReason != "" {
						t.Fatal(j)
					}
				} else if err := <-done; err == nil || !strings.Contains(err.Error(), "site reconcile") {
					t.Fatal(err)
				}
				if finish != nil {
					r, e := finish()
					must(t, e)
					_, e = m.VerifyBackup(r.ID)
					must(t, e)
				}
				after, err := m.recorded(rescue)
				must(t, err)
				if after.Revision != 2 || after.Candidate.Open() {
					t.Fatal("refused rollback changed site")
				}
			})
		}
	}
}
