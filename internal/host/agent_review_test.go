// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/agent"
)

func queuedPromotion(o PromotionRequest) agent.Request {
	return agent.Request{ID: uuid.NewString(), Operation: "promote", Domain: o.Production, ExpectedRevision: 1, Stage: o.Stage, StageRevision: o.StageRevision, Baseline: o.Baseline, Schema: o.Schema, Confirm: o.Confirm}
}

func TestAgentNoEffectRefusal(t *testing.T) {
	m, _, o := promotionFixture(t, "docker", "")
	a, _ := labAgent(t, m)
	bad := queuedPromotion(previewPromotion(t, m, o))
	bad.Confirm = strings.Repeat("0", 64)
	for _, r := range []agent.Request{bad, {ID: uuid.NewString(), Operation: "migrate", Domain: stageSource, ExpectedRevision: 1, BackupConfirmed: true, MigrationID: "no-db", Commands: [][]string{{"migrate"}}}} {
		a.call("submit", "", &r)
		a.wait(r.ID, agent.Failed)
		ev, e := m.JobJournal(r.ID)
		must(t, e)
		if len(ev.Jobs)+len(ev.Backups) != 0 || a.call("status", "", nil).Status.Paused {
			t.Fatal(ev)
		}
	}
	a.success(agent.Request{Operation: "backup"})
}

func TestAgentCommittedSwitch(t *testing.T) {
	for _, op := range []string{"deploy", "rollback", "promote"} {
		t.Run(op, func(t *testing.T) {
			m, d, o := processFixture(t)
			must(t, m.SetProcess(t.Context(), stageSource, worker()))
			r := queuedPromotion(previewPromotion(t, m, o))
			if op == "rollback" {
				_, e := m.Promote(t.Context(), previewPromotion(t, m, o), io.Discard)
				must(t, e)
				r = agent.Request{ID: uuid.NewString(), Operation: op, Domain: stageSource, ExpectedRevision: 2}
			} else if op == "deploy" {
				r = agent.Request{ID: uuid.NewString(), Operation: op, Domain: stageSource, ExpectedRevision: 1, Image: stageRepo + "@sha256:" + strings.Repeat("c", 64), Mode: "local"}
			}
			d.failStart = true
			a, stop := labAgent(t, m)
			a.call("submit", "", &r)
			j := a.wait(r.ID, agent.Switched)
			stop()
			live, e := m.recorded(stageSource)
			must(t, e)
			if live.Revision != r.ExpectedRevision+1 || !strings.Contains(j.Result, fmt.Sprintf("revision %d", live.Revision)) || m.Recover(j).State != agent.Switched {
				t.Fatal(j, live.Revision)
			}
			d.failStart = false
			must(t, m.Reconcile(t.Context()))
			if d.owners["worker"] != live.Active.ID {
				t.Fatal("worker not recovered")
			}
		})
	}
}

func TestAgentRejectsIneligibleRollback(t *testing.T) {
	m, _, _ := promotionFixture(t, "docker", "")
	c, e := m.Launch(t.Context(), stageSource, sourceImage, 1)
	must(t, e)
	must(t, m.Activate(t.Context(), stageSource, c.ID, "local", 1))
	if _, e = m.Bind(agent.Request{Operation: "rollback", Domain: stageSource, ExpectedRevision: 2}); e == nil {
		t.Fatal("no distinct release to roll back to")
	}
}

func TestAgentUnavailableInventory(t *testing.T) {
	m, _, _ := promotionFixture(t, "docker", "")
	a, stop := labAgent(t, m)
	a.call("pause", "", nil)
	ids := []string{uuid.NewString(), uuid.NewString(), uuid.NewString()}
	for _, id := range ids {
		a.call("submit", "", &agent.Request{Operation: "backup", ID: id})
	}
	path := m.host.database()
	must(t, os.Rename(path, path+".away"))
	a.call("resume", "", nil)
	for i := 0; i < 200; i++ {
		if a.call("status", "", nil).Status.BlockReason != "" {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	stop()
	a, _ = labAgent(t, m)
	status := a.call("status", "", nil).Status
	if status.BlockReason == "" || status.BlockedID != ids[0] || status.Queued != 3 {
		t.Fatal(status)
	}
	for _, id := range ids {
		if j := a.wait(id, "queued"); j.Started != "" {
			t.Fatal(j)
		}
	}
	must(t, os.Rename(path+".away", path))
	a.call("resume", "", nil)
	for _, id := range ids {
		a.wait(id, agent.Success)
	}
}
