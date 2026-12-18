// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/site"
)

func nextDeploy(domain string) agent.Request {
	return agent.Request{ID: uuid.NewString(), Operation: "deploy", Domain: domain, ExpectedRevision: 1, Image: stageRepo + "@sha256:" + strings.Repeat("c", 64), Mode: "local"}
}

func beforeJob(t *testing.T, first, second agent.Job) {
	t.Helper()
	a, err := time.Parse(time.RFC3339Nano, first.Started)
	must(t, err)
	b, err := time.Parse(time.RFC3339Nano, second.Started)
	must(t, err)
	if b.Before(a) {
		t.Fatalf("%s started before older %s", second.Operation, first.Operation)
	}
}

func TestAgentBackupBeforeDeploy(t *testing.T) {
	for _, kind := range []string{"site", "host", "idle"} {
		t.Run(kind, func(t *testing.T) {
			m, _, _, key := stagingWithIdentity(t, "docker", "")
			a, stop := labAgent(t, m)
			var release func() (Receipt, error)
			if kind == "idle" {
				a.call("pause", "", nil)
			} else {
				other, e := m.Create(site.Spec{Domain: "other.test", Type: "static", Health: "/"})
				must(t, e)
				release = slowCapture(t, m, other.Domain, other.Domain)
			}
			b := agent.Request{ID: uuid.NewString(), Operation: "backup"}
			if kind != "host" {
				b.Domain, b.ExpectedRevision = stageSource, 1
			}
			d := nextDeploy(stageSource)
			a.call("submit", "", &b)
			a.call("submit", "", &d)
			if kind == "idle" {
				a.call("resume", "", nil)
			} else {
				a.wait(b.ID, "waiting")
				// Give the other executor a turn, then release before any assertions
				// so a failing test never leaves the agent waiting on our copy.
				time.Sleep(100 * time.Millisecond)
				state := a.call("get", d.ID, nil).Job.State
				_, err := release()
				must(t, err)
				if state != "queued" {
					t.Fatalf("deployment passed %s backup: %s", kind, state)
				}
			}
			saved := a.wait(b.ID, agent.Success)
			deployed := a.wait(d.ID, agent.Success)
			stop()
			beforeJob(t, saved, deployed)
			r, e := m.VerifyBackup(saved.Result)
			must(t, e)
			manifest, e := backup.Verify(bytes.NewReader(plaintext(t, m, key, r)), r.ID)
			must(t, e)
			for _, env := range manifest.Environments {
				if env.Site.Domain != stageSource {
					continue
				}
				if env.Site.Revision != 1 || env.Site.Active.Image != sourceImage {
					t.Fatal("backup contains later deployment")
				}
				return
			}
			t.Fatal("backup omitted original site")
		})
	}
}

func TestTimerWaitingForSlotDoesNotStopAgentChange(t *testing.T) {
	m, _, _ := promotionFixture(t, "docker", "")
	other, err := m.Create(site.Spec{Domain: "other.test", Type: "static", Health: "/"})
	must(t, err)
	finish := slowCapture(t, m, other.Domain, other.Domain)
	done := make(chan error, 1)
	go func() {
		_, err := m.ScheduledBackup(t.Context(), other.ServerID, "host", "test")
		done <- err
	}()
	ticketsAt(t, m.host.data, 2)
	a, _ := labAgent(t, m)
	a.success(nextDeploy(stageSource))
	_, err = finish()
	must(t, err)
	must(t, <-done)
}

func TestOrderPromotionBeforeStageChange(t *testing.T) {
	for _, kind := range []string{"agent", "direct"} {
		t.Run(kind, func(t *testing.T) {
			m, _, o := promotionFixture(t, "docker", "")
			o = previewPromotion(t, m, o)
			finish := slowCapture(t, m, stageSource, stageSource)
			deploy := nextDeploy(stageTarget)
			if kind == "agent" {
				a, _ := labAgent(t, m)
				p := queuedPromotion(o)
				a.call("submit", "", &p)
				a.call("submit", "", &deploy)
				time.Sleep(150 * time.Millisecond)
				state := a.call("get", deploy.ID, nil).Job.State
				_, err := finish()
				must(t, err)
				if state != "queued" {
					t.Fatal("stage change bypassed promotion", state)
				}
				beforeJob(t, a.wait(p.ID, agent.Success), a.wait(deploy.ID, agent.Success))
			} else {
				p, d := make(chan error, 1), make(chan error, 1)
				ctx := t.Context()
				go func() { _, err := m.Promote(ctx, o, io.Discard); p <- err }()
				ticketsAt(t, m.host.data, 2)
				go func() {
					c, err := m.Launch(ctx, stageTarget, deploy.Image, 1)
					if err == nil {
						err = m.Activate(ctx, stageTarget, c.ID, "local", 1)
					}
					d <- err
				}()
				ticketsAt(t, m.host.data, 3)
				_, err := finish()
				must(t, err)
				must(t, <-p)
				must(t, <-d)
			}
			prod, err := m.recorded(stageSource)
			must(t, err)
			stage, err := m.recorded(stageTarget)
			must(t, err)
			if prod.Revision != 2 || stage.Revision != 2 || stage.Active.Image != deploy.Image || prod.Active.Image == deploy.Image {
				t.Fatal("incorrect release order")
			}
		})
	}
}

func assertQueuedWait(t *testing.T, a agentLab, id string, parts ...string) {
	t.Helper()
	s := a.call("status", "", nil).Status
	j := a.call("get", id, nil).Job
	if s.Paused || s.BlockReason != "" || s.Queued != len(s.Waits) || j.State != "queued" {
		t.Fatalf("unexpected dispatch state %+v job %+v", s, j)
	}
	for _, w := range s.Waits {
		if w.ID != id {
			continue
		}
		if w.WaitReason != j.WaitReason {
			t.Fatalf("different wait reasons %+v %+v", w, j)
		}
		for _, part := range parts {
			if !strings.Contains(j.WaitReason, part) {
				t.Fatalf("missing %q in %q", part, j.WaitReason)
			}
		}
		return
	}
	t.Fatalf("missing queued request %s in %+v", id, s)
}

func TestAgentFullBackupBehindHold(t *testing.T) {
	for _, action := range []string{"ack", "cancel"} {
		t.Run(action, func(t *testing.T) {
			m, _, o := promotionFixture(t, "docker", "")
			setupRescue(t, m)
			a, _ := labAgent(t, m)
			// Fail the promotion safety backup to produce a real review hold.
			held := queuedPromotion(previewPromotion(t, m, o))
			must(t, os.WriteFile(m.host.backups(), []byte("occupied"), 0600))
			a.call("submit", "", &held)
			a.wait(held.ID, agent.Review)
			must(t, os.Remove(m.host.backups()))

			full := agent.Request{ID: uuid.NewString(), Operation: "backup"}
			deploy := nextDeploy(rescue)
			deploy.ExpectedRevision = 2
			a.call("submit", "", &full)
			a.call("submit", "", &deploy)
			check := func() {
				assertQueuedWait(t, a, full.ID, "review hold", "keelstead job ack "+held.ID, "keelstead job cancel "+full.ID)
				assertQueuedWait(t, a, deploy.ID, full.ID)
			}
			check()

			// Direct changes and an emergency rollback can still take the writer.
			change := nextDeploy(stageTarget)
			c, err := m.Launch(t.Context(), stageTarget, change.Image, 1)
			must(t, err)
			must(t, m.Activate(t.Context(), stageTarget, c.ID, "local", 1))
			a.success(agent.Request{Operation: "rollback", Domain: stageTarget, ExpectedRevision: 2})
			check()
			if action == "ack" {
				a.call("ack", held.ID, nil)
				saved := a.wait(full.ID, agent.Success)
				_, err = m.VerifyBackup(saved.Result)
				must(t, err)
			} else {
				a.call("cancel", full.ID, nil)
				a.wait(full.ID, agent.Cancelled)
				if len(a.call("status", "", nil).Status.Holds) != 1 {
					t.Fatal("cancelling backup released review hold")
				}
			}
			if j := a.wait(deploy.ID, agent.Success); j.WaitReason != "" {
				t.Fatal("stale reason", j)
			}
			if s := a.call("status", "", nil).Status; len(s.Waits) != 0 {
				t.Fatal("stale waits", s)
			}
		})
	}
}

func TestAgentReservedStageWait(t *testing.T) {
	m, _, o := promotionFixture(t, "docker", "")
	p := queuedPromotion(previewPromotion(t, m, o))
	release := slowCapture(t, m, stageTarget, stageTarget)
	a, _ := labAgent(t, m)
	a.call("submit", "", &p)
	assertQueuedWait(t, a, p.ID, "reserved", stageTarget)
	_, err := release()
	must(t, err)
	a.wait(p.ID, agent.Success)
}
