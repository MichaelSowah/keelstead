// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/keelstead/keelstead/internal/testutil"
)

func TestRetirementQueueReadOnly(t *testing.T) {
	testutil.RequireInspector(t)
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "queue.db")
	if _, _, err = InspectRetirement(t.Context(), path, "a"); err == nil {
		t.Fatal("accepted missing queue")
	}
	if _, err = os.Stat(path); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	q, err := open(path, make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer q.db.Close()
	_, err = q.db.Exec(`INSERT INTO requests(id,operation,actor,domain,version,revision,binding,priority,state,step,submitted,fingerprint)
 VALUES('job','promote','local-root','domain','old',1,'{"Environment":"b","StageID":"a"}',0,'review','done','t',X'00')`)
	if err != nil {
		t.Fatal(err)
	}
	for _, state := range []string{"review", "running", "succeeded"} {
		if _, err = q.db.Exec("UPDATE requests SET state=?", state); err != nil {
			t.Fatal(err)
		}
		before, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		n, b, err := InspectRetirement(t.Context(), path, "a")
		if err != nil || n != 1 || (len(b) == 0) != (state == "succeeded") {
			t.Fatal(n, b, err)
		}
		if after, e := os.ReadFile(path); e != nil || !bytes.Equal(before, after) {
			t.Fatal(e, "queue changed")
		}
	}
}

func TestRetirementQueueClassification(t *testing.T) {
	testutil.RequireInspector(t)
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "queue.db")
	q, err := open(path, make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer q.db.Close()
	if _, err = q.db.Exec(`INSERT INTO api_backups VALUES('operator',X'00','job',1,'server','inventory','target','site',2,X'00',0,'running')`); err != nil {
		t.Fatal(err)
	}
	if n, b, e := InspectRetirement(t.Context(), path, "target"); e != nil || n != 1 || len(b) != 1 {
		t.Fatal(n, b, e)
	}
	if _, err = q.db.Exec("CREATE TABLE queue_extra(job TEXT REFERENCES requests(id))"); err != nil {
		t.Fatal(err)
	}
	if _, _, err = InspectRetirement(t.Context(), path, "target"); err == nil {
		t.Fatal("ignored unclassified queue relationship")
	}
}
