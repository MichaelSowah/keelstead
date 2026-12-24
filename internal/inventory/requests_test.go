// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/site"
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
		must(createFirst(s, "ubuntu-24.04", "public", ""))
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

func TestRequestSchemaUpgrade(t *testing.T) {
	for _, v := range []int{22, 23} {
		t.Run(fmt.Sprint(v), func(t *testing.T) {
			check := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			path := filepath.Join(t.TempDir(), "inventory.db")
			check(os.WriteFile(path, nil, 0600))
			s, err := Open(path, false)
			check(err)
			defer s.Close()
			check(createFirst(s, "ubuntu-24.04", "recipient", ""))
			h, err := s.Server()
			check(err)
			item, err := s.Register(h.ID, site.Spec{Domain: "kept.test", Type: "docker", Port: 8080, Health: "/"})
			check(err)
			current, err := s.schemaVersion()
			check(err)
			tx, err := s.db.Begin()
			check(err)
			defer tx.Rollback()
			check(upgradeRecovery(tx, current))
			legacy := uuid.NewString()
			if v == 23 {
				_, err = tx.Exec(requestSchema)
				check(err)
				_, err = tx.Exec("INSERT INTO request_journal(id,operation,target,state,finished_at) VALUES(?,'backup',?,'succeeded',CURRENT_TIMESTAMP)", legacy, h.ID)
				check(err)
			}
			check(tx.Commit())
			current, err = s.schemaVersion()
			check(err)
			if current != v {
				t.Fatal(current)
			}
			id := uuid.NewString()
			check(s.BeginRequest(id, "backup", h.ID, [32]byte{42}))
			check(s.FinishRequest("succeeded", "receipt"))
			current, err = s.schemaVersion()
			check(err)
			got, err := s.Site(item.Domain)
			check(err)
			p, err := s.PriorRequest(id)
			check(err)
			if current != 24 || got.ID != item.ID || p.State != "succeeded" || len(p.Fingerprint) != 32 || p.Fingerprint[0] != 42 {
				t.Fatal(current, got.ID, p)
			}
			if v == 23 {
				older, err := s.PriorRequest(legacy)
				check(err)
				if older.State != "succeeded" || older.Fingerprint != nil {
					t.Fatal("legacy result changed")
				}
			}
		})
	}
}
