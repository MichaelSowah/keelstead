// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"io"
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
