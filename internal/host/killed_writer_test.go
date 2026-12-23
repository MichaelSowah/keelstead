// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"database/sql"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/site"
)

// killWriter leaves a real, unfinished inventory transaction on disk.
func killWriter(t *testing.T, m SiteManager) {
	t.Helper()
	c := exec.Command(os.Args[0], "-test.run=^TestKilledWriterChild$")
	c.Env = append(os.Environ(), "KEELSTEAD_KILLED_WRITER="+m.host.database())
	if out, err := c.CombinedOutput(); err == nil || c.ProcessState.ExitCode() != -1 {
		t.Fatalf("child survived: %v %s", err, out)
	}
	if j := read(t, m.host.database()+"-journal"); len(j) == 0 || j[0] == 0 {
		t.Fatal("expected a hot journal")
	}
}

func TestKilledWriterChild(t *testing.T) {
	path := os.Getenv("KEELSTEAD_KILLED_WRITER")
	if path == "" {
		t.Skip("runs only as a child")
	}
	db, err := sql.Open("sqlite", "file:"+path+"?mode=rw")
	must(t, err)
	db.SetMaxOpenConns(1)
	_, err = db.Exec("PRAGMA cache_size=2; BEGIN IMMEDIATE; CREATE TABLE interrupted(value BLOB); INSERT INTO interrupted VALUES(zeroblob(65536))")
	must(t, err)
	killCrashChild()
}

func killedWriterLab(t *testing.T) (SiteManager, site.Site, string) {
	l, o, _ := sandbox(t)
	_, err := l.initialize(o, testMount)
	must(t, err)
	m := SiteManager{host: l, supported: func() error { return nil }, services: func() []Check { return nil }}
	s, err := m.Create(site.Spec{Domain: "killed.test", Type: "static", Health: "/"})
	must(t, err)
	var id string
	must(t, m.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
		var e error
		id, e = db.InventoryID()
		return e
	}))
	return m, s, id
}

// The agent undoes the unfinished write before its next read, whichever
// program was killed and even when recovery could not get the writer lock.
func TestAgentReadsAfterKilledWriter(t *testing.T) {
	m, s, id := killedWriterLab(t)
	a := m.forAgent()
	target := func(m SiteManager) error { return m.ManagementTarget(t.Context(), s.ServerID, id, s.ID, s.Domain) }

	killWriter(t, m)
	guard, err := lock(m.host.data)
	must(t, err)
	job := agent.Job{ID: uuid.NewString(), Operation: "rollback"}
	job.Server, job.Inventory, job.Environment = s.ServerID, id, s.ID
	if r := a.Recover(job); r.State != agent.Review {
		t.Fatal(r)
	}
	// A busy writer still owns the inventory. The read ends within its limit.
	began := time.Now()
	if err = target(a); err == nil || time.Since(began) > 3*time.Second {
		t.Fatal("read passed a busy writer", err, time.Since(began))
	}
	must(t, guard.Close())
	must(t, target(a))
	if _, err = os.Lstat(m.host.database() + "-journal"); !os.IsNotExist(err) {
		t.Fatal("journal left", err)
	}

	// The writer dies while the agent keeps running, so no job is recovered.
	killWriter(t, m)
	must(t, target(a))
	must(t, target(m))
}

// Commands that only inspect keep the evidence for the operator.
func TestInspectionKeepsKilledWriter(t *testing.T) {
	m, s, id := killedWriterLab(t)
	killWriter(t, m)
	file, journal := read(t, m.host.database()), read(t, m.host.database()+"-journal")
	if err := m.ManagementTarget(t.Context(), s.ServerID, id, s.ID, s.Domain); !inventory.NeedsRollback(err) {
		t.Fatal(err)
	}
	if !bytes.Equal(file, read(t, m.host.database())) || !bytes.Equal(journal, read(t, m.host.database()+"-journal")) {
		t.Fatal("inspection changed the inventory")
	}
}

// The running service must use the same rule.
func TestServiceAfterKilledWriter(t *testing.T) {
	m, s, _ := killedWriterLab(t)
	a, _ := labAgent(t, m)
	killWriter(t, m)
	r := agent.Request{ID: uuid.NewString(), Operation: "backup", Domain: s.Domain, ExpectedRevision: s.Revision}
	if reply := a.call("submit", "", &r); reply.Error != "" && strings.Contains(reply.Error, "readonly") {
		t.Fatal(reply.Error)
	}
	if _, err := os.Lstat(m.host.database() + "-journal"); !os.IsNotExist(err) {
		t.Fatal("journal left", err)
	}
}
