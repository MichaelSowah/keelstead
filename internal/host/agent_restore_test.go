// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/site"
)

func TestAgentSiteImportKeepsHoldAndWaiter(t *testing.T) {
	m, d, o := processFixture(t)
	must(t, m.SetProcess(t.Context(), stageSource, worker()))
	r := queuedPromotion(previewPromotion(t, m, o))
	d.failStart = true
	a, stop := labAgent(t, m)
	a.call("submit", "", &r)
	a.wait(r.ID, agent.Switched)
	wait := agent.Request{ID: uuid.NewString(), Operation: "backup"}
	a.call("submit", "", &wait)
	a.wait(wait.ID, "queued")
	stop()
	d.failStart = false
	must(t, m.Reconcile(t.Context()))
	before := inventoryUUID(t, m)

	src, identity := backupFixture(t)
	_, err := src.Create(site.Spec{Type: "static", Domain: "separate.test", Health: "/"})
	must(t, err)
	receipt, _, data := openBackup(t, src, identity, "separate.test")
	path := filepath.Join(t.TempDir(), "separate.age")
	must(t, os.WriteFile(path, data, 0600))
	run := func(token string) (ImportPlan, error) {
		return m.RestoreSite(t.Context(), receipt.ID, path, "copy.test", token, bytes.NewReader(read(t, src.host.key())))
	}
	plan, err := run("")
	must(t, err)
	_, err = run(plan.Confirmation)
	must(t, err)
	if inventoryUUID(t, m) != before {
		t.Fatal("site import invalidated pending jobs")
	}

	a, _ = labAgent(t, m)
	if _, err := agent.Call(a.path, agent.Message{Version: agent.Version, Action: "ack-restored", ID: r.ID}); err == nil {
		t.Fatal("host restore override accepted for a site import")
	}
	if len(a.call("status", "", nil).Status.Holds) != 1 {
		t.Fatal("lost hold")
	}
	a.call("ack", r.ID, nil)
	got := a.wait(wait.ID, agent.Success)
	_, err = m.VerifyBackup(got.Result)
	must(t, err)

	// A previous build may have bound an outstanding hold to the import UUID.
	db, err := sql.Open("sqlite", m.host.database())
	must(t, err)
	defer db.Close()
	old := *a.call("get", r.ID, nil).Job
	must(t, db.QueryRow("SELECT id FROM jobs WHERE operation='site.restore'").Scan(&old.Inventory))
	must(t, m.CanAcknowledge(old))
	if m.Recover(old).State != agent.Switched {
		t.Fatal("lost legacy recovery binding")
	}
}

func TestAgentAcknowledgeAfterHostRestore(t *testing.T) {
	src, identity := backupFixture(t)
	_, err := src.Create(site.Spec{Type: "static", Domain: "saved.test", Health: "/"})
	must(t, err)
	receipt, _, data := openBackup(t, src, identity, "")
	// Only an older installation accepts a restore beside a queued job.
	target, _ := backupFixture(t)
	m, restore := target.withRestore(t, src, receipt.ID, data)
	a, stop := labAgent(t, m)
	a.call("pause", "", nil)
	r := agent.Request{ID: uuid.NewString(), Operation: "backup"}
	a.call("submit", "", &r)
	stale := agent.Request{ID: uuid.NewString(), Operation: "backup"}
	a.call("submit", "", &stale)
	stop()
	// Reproduce a crash after the running commit but before inventory intent.
	db, err := sql.Open("sqlite", filepath.Join(m.host.data, "queue.db"))
	must(t, err)
	_, err = db.Exec("UPDATE requests SET state='running' WHERE id=?", r.ID)
	must(t, err)
	must(t, db.Close())
	a, stop = labAgent(t, m)
	held := a.wait(r.ID, agent.Review)
	if m.CanAcknowledgeRestored(held) == nil {
		t.Fatal("allowed override before host restore")
	}
	stop()
	plan, err := restore("")
	must(t, err)
	_, err = restore(plan.Confirmation)
	must(t, err)
	a, _ = labAgent(t, m)
	if _, err = agent.Call(a.path, agent.Message{Version: agent.Version, Action: "ack", ID: r.ID}); err == nil {
		t.Fatal("ordinary ack crossed inventory boundary")
	}
	other := held
	other.Server = uuid.NewString()
	if m.CanAcknowledgeRestored(other) == nil {
		t.Fatal("accepted foreign host")
	}
	other = held
	other.Inventory = uuid.NewString()
	if m.CanAcknowledgeRestored(other) == nil {
		t.Fatal("accepted unrelated inventory")
	}
	a.call("ack-restored", r.ID, nil)
	if status := a.call("status", "", nil).Status; len(status.Holds) != 0 || !status.Paused {
		t.Fatal(status)
	}
	a.call("resume", "", nil)
	a.wait(stale.ID, agent.Failed)
	if h, e := m.BackupHistory(); e != nil || len(h) != 0 {
		t.Fatal("old backup ran after restore", h, e)
	}
}
