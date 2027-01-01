// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestBackupSchedules(t *testing.T) {
	s, _, a := setupFixture(t, 35)
	b := earlierSite(t, s, a.ServerID, "other.test")
	for _, site := range []string{"", a.ID} {
		if got, err := s.BackupSchedule(site); err != nil || got != (BackupSchedule{}) {
			t.Fatal(got, err)
		}
	}
	server, err := s.SaveBackupSchedule("", "hourly", 7, "")
	workerCheck(t, err)
	first, err := s.SaveBackupSchedule(a.ID, "daily", 0, "")
	workerCheck(t, err)
	if server.ID == first.ID || !canonicalID(first.ID) || first.Keep != 0 {
		t.Fatal(server, first)
	}
	// A change keeps the ID, and with it the backups.
	changed, err := s.SaveBackupSchedule(a.ID, "weekly", 90, "")
	workerCheck(t, err)
	if changed != (BackupSchedule{first.ID, "weekly", 90, ""}) {
		t.Fatal(changed)
	}
	all, err := s.BackupSchedules()
	workerCheck(t, err)
	if !reflect.DeepEqual(all, map[string]BackupSchedule{"": server, a.ID: changed}) {
		t.Fatal(all)
	}
	// One that is made again owns nothing of the one before.
	workerCheck(t, s.RemoveBackupSchedule(a.ID))
	workerCheck(t, s.RemoveBackupSchedule(b.ID))
	again, err := s.SaveBackupSchedule(a.ID, "daily", 7, "")
	workerCheck(t, err)
	if again.ID == first.ID {
		t.Fatal("the old ID came back")
	}
	if left, err := s.BackupSchedule(""); err != nil || left != server {
		t.Fatal(left, err)
	}
	for _, bad := range []struct {
		site, kind string
		keep       int
	}{{a.ID, "monthly", 0}, {a.ID, "daily", 1}, {uuid.NewString(), "daily", 7}} {
		if _, err := s.SaveBackupSchedule(bad.site, bad.kind, bad.keep, ""); err == nil {
			t.Error("saved", bad)
		}
	}
}

func TestBackupSchedulesBefore35(t *testing.T) {
	s, _, a := before35(t)
	if got, err := s.BackupSchedule(a.ID); err != nil || got != (BackupSchedule{}) {
		t.Fatal(got, err)
	}
	if got, err := s.BackupSchedules(); err != nil || len(got) != 0 {
		t.Fatal(got, err)
	}
	workerCheck(t, s.RemoveBackupSchedule(a.ID))
	if _, err := s.SaveBackupSchedule(a.ID, "daily", 0, ""); err == nil || !strings.Contains(err.Error(), "--to=35") {
		t.Fatal(err)
	}
}

func TestNeededArchives(t *testing.T) {
	s, _, a := setupFixture(t, 35)
	x := strings.Repeat("a", 64)
	cover := func(archive, site, completed string) {
		t.Helper()
		rows{t, s}.must("INSERT INTO purge_coverage VALUES(?,'inventory',?,?,'job',?,1,1,?,?,?,zeroblob(32))", a.ServerID, archive, site, completed, x, x, x)
	}
	finish := func(id, site, archive string) {
		t.Helper()
		rows{t, s}.must("INSERT INTO purge_intents VALUES(?,?,'inventory',?,'job',?,nullif(?,''),?)", id, a.ServerID, site, strings.Repeat(id, 64), archive, archive == "")
	}
	// Go leaves zeros out of the fraction, so the text is not in order.
	cover("old", "gone", "2026-12-01T00:00:00.5Z")
	cover("older", "gone", "2026-12-01T00:00:00Z")
	cover("new", "gone", "2026-12-02T00:00:00Z")
	cover("new", "other", "2026-12-02T00:00:00Z")
	cover("old", "purged", "2026-12-01T00:00:00Z")
	cover("new", "purged", "2026-12-02T00:00:00Z")
	cover("proof", "purging", "2026-12-03T00:00:00Z")
	// A finished removal has no intent any more.
	rows{t, s}.must("INSERT INTO purge_audit VALUES(100,'2026-12-03T00:00:00Z',0,?,'inventory','1','purged','completed',NULL,'old',0,'complete')", a.ServerID)
	rows{t, s}.must("INSERT INTO purge_completions VALUES('1',?,'inventory','purged','2026-12-03T00:00:00Z',1)", a.ServerID)
	// Only the newest upgrade says how to go back.
	for n, archive := range []string{"before36", "before37"} {
		rows{t, s}.must("INSERT INTO purge_audit VALUES(?,'2026-12-04T00:00:00Z',0,?,'inventory',?,NULL,'upgrade',NULL,?,0,'recorded')", 101+n, a.ServerID, fmt.Sprint("u", n), archive)
	}
	finish("2", "purging", "proof")
	finish("3", "waived", "")
	got, err := s.NeededArchives()
	workerCheck(t, err)
	want := NeededArchives{Named: map[string]bool{"old": true, "proof": true, "before37": true}, OneOf: [][]string{{"new", "old", "older"}, {"new"}, {"proof"}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatal(fmt.Sprintf("%+v", got))
	}
}
