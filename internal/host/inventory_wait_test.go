// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/keelstead/keelstead/internal/testutil"
)

// Management may be on during an upgrade. Its programs then write to the queue at
// any moment, also when the command begins and while somebody confirms it.
func TestUpgradeWaitsForWrite(t *testing.T) {
	testutil.RequireInspector(t)
	ctx := t.Context()
	m, _, key := nodeHost(t)
	var err error
	m.host.data, err = filepath.EvalSymlinks(m.host.data)
	must(t, err)
	upgradeForNode(t, m, key)
	registerNode(t, m, workerDomain)
	a, stop := labAgent(t, m)
	a.call("pause", "", nil)
	r, _, _ := openBackup(t, m, key, "")
	stop() // An agent that runs would settle a write that was cut off.
	queue := filepath.Join(m.host.data, "queue.db")

	// A write that was cut off stays. Nobody removes it for the operator.
	before, saved := read(t, m.host.database()), read(t, queue)
	must(t, os.WriteFile(queue+"-journal", []byte("cut off"), 0600))
	begun := time.Now()
	changed, err := m.UpgradeInventoryTo(ctx, 27, r.ID, nil, func(Receipt) error {
		return errors.New("asked although the queue was not settled")
	})
	if err == nil || err.Error() != "queue.db: database sidecar present; retry after work settles" || changed {
		t.Fatal(changed, err)
	}
	if took := time.Since(begun); took < 5*time.Second || took > 15*time.Second {
		t.Fatal("waited", took)
	}
	if !bytes.Equal(before, read(t, m.host.database())) || !bytes.Equal(saved, read(t, queue)) || string(read(t, queue+"-journal")) != "cut off" {
		t.Fatal("a refused upgrade changed something")
	}
	must(t, os.Remove(queue+"-journal"))

	// write begins to write to a database and takes it back a moment later.
	write := func(path, begin, change string) (ended func()) {
		db, err := sql.Open("sqlite", path)
		must(t, err)
		db.SetMaxOpenConns(1)
		_, err = db.Exec(begin)
		must(t, err)
		_, err = db.Exec(change)
		must(t, err)
		if _, err = os.Lstat(path + "-journal"); path == queue && err != nil {
			t.Fatal("the test does not write", err)
		}
		end := make(chan error, 1)
		go func() {
			time.Sleep(400 * time.Millisecond)
			_, err := db.Exec("ROLLBACK")
			end <- errors.Join(err, db.Close())
		}()
		return func() { t.Helper(); must(t, <-end) }
	}
	const resume = "UPDATE control SET paused=0"
	first := write(queue, "BEGIN IMMEDIATE", resume)
	other := write(m.host.database(), "BEGIN EXCLUSIVE", "SELECT 1")
	var second func()
	changed, err = m.UpgradeInventoryTo(ctx, 27, r.ID, nil, func(got Receipt) error {
		if got.ID != r.ID {
			return errors.New("another backup")
		}
		second = write(queue, "BEGIN IMMEDIATE", resume)
		return nil
	})
	first()
	other()
	if second != nil {
		second()
	}
	if err != nil || !changed {
		t.Fatal(changed, err)
	}
	checkInventoryVersion(t, m, 27)
}
