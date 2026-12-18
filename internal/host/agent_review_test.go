// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/routing"
	"github.com/keelstead/keelstead/internal/site"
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
			_, err := m.Create(site.Spec{Type: "static", Domain: "other.test", Health: "/"})
			must(t, err)
			d.failStart = true
			a, stop := labAgent(t, m)
			a.call("submit", "", &r)
			j := a.wait(r.ID, agent.Switched)
			st := a.call("status", "", nil).Status
			if len(st.Holds) != 1 || st.Holds[0].Domain != stageSource {
				t.Fatal(st)
			}
			b := agent.Request{ID: uuid.NewString(), Operation: "backup", Domain: stageSource, ExpectedRevision: r.ExpectedRevision + 1}
			a.call("submit", "", &b)
			a.success(agent.Request{Operation: "backup", Domain: "other.test"})
			a.wait(b.ID, "queued")
			a.call("cancel", b.ID, nil)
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

func inventoryUUID(t *testing.T, m SiteManager) string {
	t.Helper()
	var id string
	must(t, m.withInventory(false, func(db *inventory.Store, h inventory.Server) error {
		var e error
		id, e = db.InventoryID()
		return e
	}))
	must(t, uuid.Validate(id))
	return id
}

func TestAgentRecreatedQueue(t *testing.T) {
	m, _, o := promotionFixture(t, "docker", "")
	before := inventoryUUID(t, m)
	r := queuedPromotion(previewPromotion(t, m, o))
	a, stop := labAgent(t, m)
	a.call("submit", "", &r)
	j := a.wait(r.ID, agent.Success)
	stop()
	path := m.host.database()
	raw := read(t, path)
	must(t, os.Rename(path, path+".saved"))
	must(t, os.WriteFile(path, raw, 0600))
	if inventoryUUID(t, m) != before {
		t.Fatal("file copy changed inventory identity")
	}
	must(t, os.Remove(filepath.Join(m.host.data, "queue.db")))
	a, _ = labAgent(t, m)
	changed := r
	changed.Confirm = strings.Repeat("0", 64)
	if _, err := agent.Call(a.path, agent.Message{Version: agent.Version, Action: "submit", Input: &changed}); err == nil {
		t.Fatal("accepted conflicting request")
	}
	got := a.call("submit", "", &r).Job
	if got.State != j.State || got.Result != j.Result || got.ID != j.ID {
		t.Fatal(got)
	}
	a.wait(r.ID, agent.Success)
	s := a.call("status", "", nil).Status
	if s.Paused || len(s.Holds) > 0 || s.Queued != 0 {
		t.Fatal(s)
	}
	ev, e := m.JobJournal(j.ID)
	must(t, e)
	if len(ev.Backups) != 1 || len(ev.Jobs) != 3 || ev.Jobs[0].Operation != "site.promote.intent" {
		t.Fatal(ev)
	}
}

type refuseInstall struct{ router }

func (x refuseInstall) Install(context.Context, routing.Config, routing.Config, bool) error {
	return errors.New("activation rejected")
}

func TestAgentDiscardFailedActivation(t *testing.T) {
	m, _, _ := promotionFixture(t, "docker", "")
	router := m.router
	m.router = refuseInstall{router}
	a, stop := labAgent(t, m)
	r := agent.Request{ID: uuid.NewString(), Operation: "deploy", Domain: stageSource, Mode: "local", ExpectedRevision: 1, Image: stageRepo + "@sha256:" + strings.Repeat("c", 64)}
	a.call("submit", "", &r)
	a.wait(r.ID, agent.Failed)
	stop()
	s, e := m.recorded(stageSource)
	must(t, e)
	if !s.Candidate.Open() {
		t.Fatal("expected pending candidate")
	}
	m.router = router
	a, _ = labAgent(t, m)
	reject := agent.Request{ID: uuid.NewString(), Operation: "discard", Domain: stageSource, ExpectedRevision: 1, CandidateID: s.Active.ID}
	if _, e := agent.Call(a.path, agent.Message{Version: agent.Version, Action: "submit", Input: &reject}); e == nil {
		t.Fatal("discarded active deployment")
	}
	reject.CandidateID = s.Candidate.ID
	j := a.success(reject)
	ev, e := m.JobJournal(j.ID)
	must(t, e)
	if len(ev.Jobs) != 1 || ev.Jobs[0].Operation != "site.discard" {
		t.Fatal(ev)
	}
	a.success(r)
	a.success(agent.Request{Operation: "rollback", Domain: stageSource, ExpectedRevision: 2})
}

func TestAgentUnavailableService(t *testing.T) {
	m, _, _ := promotionFixture(t, "docker", "")
	var unavailable atomic.Bool
	m.services = func() []Check {
		if unavailable.Load() {
			return []Check{{"Docker", errors.New("offline")}}
		}
		return nil
	}
	a, _ := labAgent(t, m)
	r := agent.Request{ID: uuid.NewString(), Operation: "deploy", Domain: stageSource, Mode: "local", ExpectedRevision: 1, Image: stageRepo + "@sha256:" + strings.Repeat("c", 64)}
	unavailable.Store(true)
	a.call("submit", "", &r)
	for i := 0; i < 200; i++ {
		if a.call("status", "", nil).Status.BlockedID == r.ID {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if st := a.call("status", "", nil).Status; st.BlockedID != r.ID || st.Queued != 1 {
		t.Fatal(st)
	}
	if _, err := m.JobJournal(r.ID); err == nil {
		t.Fatal("created intent during outage")
	}
	unavailable.Store(false)
	a.call("resume", "", nil)
	a.wait(r.ID, agent.Success)
}
