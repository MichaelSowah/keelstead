// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/google/uuid"
)

// A process exit bypasses deferred rollbacks. Both the job and binding must
// survive or neither may survive. A second dispatch may never reuse the ID.
func TestRequestJournalCrash(t *testing.T) {
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	if path := os.Getenv("KS_JOURNAL_FIXTURE"); path != "" {
		s, err := Open(path, false)
		must(err)
		must(s.BeginRequest(os.Getenv("KS_REQUEST"), "promote", "test", [32]byte{1}))
		tx, err := s.db.Begin()
		must(err)
		_, err = tx.Exec("INSERT INTO jobs(id,operation,target,step) VALUES('example','site.migrate','test','running')")
		must(err)
		must(s.linkJob(tx, "example"))
		if os.Getenv("KS_COMMIT") == "after" {
			must(tx.Commit())
		}
		os.Exit(44)
	}
	for want, phase := range []string{"before", "after"} {
		path := filepath.Join(t.TempDir(), "inventory.db")
		must(os.WriteFile(path, nil, 0600))
		s, err := Open(path, false)
		must(err)
		must(s.Create("ubuntu-24.04", "public", ""))
		must(s.Close())
		id := uuid.NewString()
		cmd := exec.Command(os.Args[0], "-test.run=^TestRequestJournalCrash$")
		cmd.Env = append(os.Environ(), "KS_JOURNAL_FIXTURE="+path, "KS_REQUEST="+id, "KS_COMMIT="+phase)
		b, err := cmd.CombinedOutput()
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 44 {
			t.Fatalf("%v %s", err, b)
		}
		s, err = Open(path, false)
		must(err)
		var n, linked int
		must(s.db.QueryRow("SELECT count(*),count(CASE WHEN request_id=? THEN 1 END) FROM jobs WHERE id='example'", id).Scan(&n, &linked))
		if n != want || linked != want || s.BeginRequest(id, "promote", "test", [32]byte{1}) == nil {
			t.Fatal(phase, n, linked)
		}
		must(s.Close())
	}
}
