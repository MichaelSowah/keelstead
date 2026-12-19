// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"fmt"
	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/inspect"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/testutil"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRetirementSchemaCoverage(t *testing.T) {
	s, _ := workerInventory(t, 1)
	_, e := s.db.Exec("UPDATE jobs SET step='complete',finished_at=CURRENT_TIMESTAMP")
	workerCheck(t, e)
	steps := []string{siteSchema, candidateSchema, routeSchema, powerSchema, presetSchema, settingsSchema, databaseSchema, archiveSchema, directSchema, ciSchema, environmentSchema, uploadSchema, memorySchema, migrationSchema, localImageSchema, cloneSchema, stagingSchema, promotionSchema, processSchema, schedulerSchema, restoreSchema, requestSchema}
	for v := 1; v <= 26; v++ {
		switch v {
		case 1:
		case 24:
			tx, err := s.db.Begin()
			workerCheck(t, err)
			workerCheck(t, upgradeRequests(tx, 23))
			workerCheck(t, tx.Commit())
		case 25:
			workerCheck(t, s.UpgradeWorkers())
		case 26:
			workerCheck(t, s.UpgradeNodeSchema(t.Context()))
		default:
			_, err := s.db.Exec(steps[v-2])
			workerCheck(t, err)
		}
		checkNodeVersion(t, s.db, v)
		tables, err := retirementSchema(t.Context(), inspect.Queries(s.db), v)
		if err != nil {
			t.Fatalf("schema %d: %v", v, err)
		}
		if strings.Contains(" "+strings.Join(tables, " ")+" ", " processes ") != (v >= 20 && v < 25) {
			t.Fatal(v, tables)
		}
	}
	for _, ref := range []string{"sites(id)", "environments(id)", "candidates(job_id)", "releases(id)", "jobs(id)", "worker_groups(id)", "jobs", "sites(id) ON DELETE CASCADE"} {
		t.Run(ref, func(t *testing.T) {
			tx, err := s.db.Begin()
			workerCheck(t, err)
			defer tx.Rollback()
			_, err = tx.Exec("CREATE TABLE surprise(x TEXT REFERENCES " + ref + ")")
			workerCheck(t, err)
			if _, err = retirementSchema(t.Context(), inspect.Queries(tx), 26); err == nil || !strings.Contains(err.Error(), "surprise") {
				t.Fatal(err)
			}
		})
	}
	_, err := s.db.Exec("ALTER TABLE secrets ADD COLUMN new_link TEXT REFERENCES sites(id)")
	workerCheck(t, err)
	if _, err = retirementSchema(t.Context(), inspect.Queries(s.db), 26); err == nil || !strings.Contains(err.Error(), "new_link") {
		t.Fatal(err)
	}
}

func retiredFixture(t *testing.T, version int) (*Store, string, site.Site) {
	t.Helper()
	s, old := workerInventory(t, min(24, version))
	_, err := s.db.Exec("UPDATE jobs SET step='complete',finished_at=CURRENT_TIMESTAMP WHERE operation='init'")
	workerCheck(t, err)
	if version >= 25 {
		workerCheck(t, s.UpgradeWorkers())
	}
	if version == 26 {
		workerCheck(t, s.UpgradeNodeSchema(t.Context()))
	}
	del, err := s.BeginRetirement(old)
	workerCheck(t, err)
	workerCheck(t, s.Archive(del))
	var seq int
	var name, path string
	workerCheck(t, s.db.QueryRow("pragma database_list").Scan(&seq, &name, &path))
	workerCheck(t, os.Chmod(filepath.Dir(path), 0700))
	workerCheck(t, os.Chmod(path, 0600))
	return s, path, old
}

func TestRetirementProcessShapes(t *testing.T) {
	testutil.RequireInspector(t)
	for _, v := range []int{18, 20, 22, 24, 25, 26} {
		t.Run(fmt.Sprint(v), func(t *testing.T) {
			s, path, old := retiredFixture(t, v)
			next, err := s.Register(old.ServerID, old.Spec)
			workerCheck(t, err)
			list, err := ListRetired(t.Context(), path)
			workerCheck(t, err)
			if len(list) != 1 || list[0].Replacement != next.ID {
				t.Fatal(list)
			}
			p, err := PreviewRetired(t.Context(), path, old.ID)
			workerCheck(t, err)
			got := strings.Join(p.Payload, " ")
			if v >= 20 && v <= 24 && !strings.Contains(got, "processes=") || v >= 25 && (!strings.Contains(got, "worker_groups=1") || !strings.Contains(got, "schedulers=1") || strings.Contains(got, " processes=")) {
				t.Fatal(got)
			}
			for _, id := range []string{old.Domain, next.ID, uuid.NewString(), strings.ToUpper(old.ID)} {
				if _, err := PreviewRetired(t.Context(), path, id); err == nil {
					t.Fatal(id)
				}
			}
		})
	}
}

func TestRetirementSharedHistory(t *testing.T) {
	testutil.RequireInspector(t)
	s, path, old := retiredFixture(t, 26)
	next, err := s.Register(old.ServerID, old.Spec)
	workerCheck(t, err)
	exec := func(q string, args ...any) { t.Helper(); _, err := s.db.Exec(q, args...); workerCheck(t, err) }
	a, b, r := uuid.NewString(), uuid.NewString(), uuid.NewString()
	exec("INSERT INTO releases(id,image,platform,image_id) VALUES(?,'x','linux/arm64','image')", r)
	for job, id := range map[string]string{a: old.ID, b: next.ID} {
		exec("INSERT INTO jobs(id,operation,target,step,finished_at) VALUES(?,'site.private',?,'ready',CURRENT_TIMESTAMP)", job, id)
		exec("INSERT INTO candidates(job_id,site_id,expected_revision,image,release_id) VALUES(?,?,0,'x',?)", job, id, r)
	}
	check := func(want string) {
		t.Helper()
		p, err := PreviewRetired(t.Context(), path, old.ID)
		workerCheck(t, err)
		if !strings.Contains(strings.Join(p.Blockers, " "), want+" "+next.ID) {
			t.Fatal(p.Blockers)
		}
	}
	check("shared release")
	exec("UPDATE candidates SET release_id=NULL WHERE job_id=?", b)
	exec("UPDATE environments SET application_id=?,name='staging',retired=0 WHERE id=?", old.ID, next.ID)
	check("dependent stage")
	exec("INSERT INTO clone_baselines(job_id,production_id,target,revision,deployment_id,release_id,digest,config) VALUES(?,?,?,1,?,?,?,0)", a, old.ID, next.Domain, a, r, strings.Repeat("0", 64))
	exec("UPDATE environments SET baseline_id=? WHERE id=?", a, next.ID)
	check("clone baseline")
	exec("INSERT INTO promotions VALUES(?,?,?,?,?,?,?,?)", b, a, old.ID, 1, a, "backup", "proof", "unchanged")
	check("promotion")
}

func TestRetirementUnownedAndPending(t *testing.T) {
	testutil.RequireInspector(t)
	s, path, old := retiredFixture(t, 26)
	id := uuid.NewString()
	exec := func(q string, args ...any) { t.Helper(); _, err := s.db.Exec(q, args...); workerCheck(t, err) }
	exec("INSERT INTO jobs(id,operation,target,step,finished_at) VALUES(?,'site.private',?,'discarded',CURRENT_TIMESTAMP)", id, old.ID)
	exec("INSERT INTO candidates(job_id,site_id,expected_revision,image) VALUES(?,?,0,'x')", id, old.ID)
	exec("INSERT INTO site_policies(site_id,repository,latest_job) VALUES(?,'repo',?) ON CONFLICT(site_id) DO UPDATE SET latest_job=excluded.latest_job", old.ID, id)
	check := func(want string) {
		t.Helper()
		p, err := PreviewRetired(t.Context(), path, old.ID)
		workerCheck(t, err)
		if want == "" && len(p.Blockers) > 0 || !strings.Contains(strings.Join(p.Blockers, " "), want) {
			t.Fatal(want, p.Blockers)
		}
	}
	check("")
	exec("UPDATE jobs SET step='ready' WHERE id=?", id)
	check("pending candidate")
	exec("UPDATE jobs SET step='failed' WHERE id=?", id)
	check("")
	exec("UPDATE schedulers SET draining=1 WHERE environment_id=?", old.ID)
	check("pending process drain")
	exec("INSERT INTO secrets VALUES(?,'staging','test',1,X'00',X'00')", old.ID)
	check("unexpected secret scope")
}
