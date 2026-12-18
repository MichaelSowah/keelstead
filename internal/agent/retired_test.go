// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestRetirementQueueReadOnly(t *testing.T) {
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
