// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/site"
)

func TestBackupSchedule(t *testing.T) {
	m, _ := backupFixture(t)
	s, err := m.Create(site.Spec{Domain: "demo.test", Type: "static", Health: "/"})
	must(t, err)
	var calls []string
	timers := scheduler{dir: t.TempDir(), ctl: func(args ...string) error { calls = append(calls, strings.Join(args, " ")); return nil }}
	for _, invalid := range []string{"24:00", "00:60", "2:00", "02:00\n", ""} {
		if _, _, err = m.schedule(s.Domain, invalid, timers); err == nil {
			t.Fatal("accepted time", invalid)
		}
	}
	id, _, err := m.schedule(s.Domain, "02:20", timers)
	must(t, err)
	if id != s.ID || !bytes.Equal(read(t, filepath.Join(timers.dir, "keelstead-backup-"+id+".service")), serviceFile(s.ServerID, s.ID, false)) {
		t.Fatal("wrong service")
	}
	_, _, err = m.schedule(s.Domain, "03:00", timers)
	must(t, err)
	if !bytes.Equal(read(t, timers.timer(id)), timerFile("03:00")) {
		t.Fatal("timer not updated")
	}
	must(t, timers.disable(id))
	if !strings.HasPrefix(calls[len(calls)-1], "disable --now ") {
		t.Fatal(calls)
	}
	must(t, os.WriteFile(timers.timer(id), []byte("custom unit"), 0644))
	if _, _, err = m.schedule(s.Domain, "01:05", timers); err == nil {
		t.Fatal("overwrote custom timer")
	}
	if _, err = m.ScheduledBackup(t.Context(), uuid.NewString(), s.ID, "test"); err == nil {
		t.Fatal("wrong host")
	}
	r, err := m.ScheduledBackup(t.Context(), s.ServerID, s.ID, "test")
	must(t, err)
	if r.Scope != s.ID {
		t.Fatal("wrong scope")
	}
	must(t, m.Delete(t.Context(), s.Domain, Confirmation(s)))
	_, err = m.Create(s.Spec)
	must(t, err)
	if _, err = m.ScheduledBackup(t.Context(), s.ServerID, s.ID, "test"); err == nil {
		t.Fatal("followed reused domain")
	}
	_, err = m.VerifyBackup(r.ID)
	must(t, err)
	timers.ctl = func(...string) error { return errors.New("unavailable") }
	if _, _, err = m.schedule("", "00:00", timers); err == nil {
		t.Fatal("hidden failure")
	}
	timers.ctl = func(...string) error { return nil }
	hostID, _, err := m.schedule("", "00:00", timers)
	must(t, err)
	if hostID != s.ServerID {
		t.Fatal("wrong host schedule")
	}
	r, err = m.ScheduledBackup(t.Context(), hostID, "host", "test")
	must(t, err)
	if r.Scope != "host" {
		t.Fatal("wrong scope")
	}
}

// The daily text is on servers that exist already, so no byte of it may change.
func TestTimerFiles(t *testing.T) {
	const file = "[Unit]\nDescription=Keelstead %s backup\n\n[Timer]\nOnCalendar=%s\nPersistent=true\nAccuracySec=1s\n\n[Install]\nWantedBy=timers.target\n"
	for calendar, want := range map[string][2]string{
		"03:04":     {"daily", "*-*-* 03:04:00 UTC"},
		"*:05":      {"hourly", "*-*-* *:05:00 UTC"},
		"Sun 23:00": {"weekly", "Sun *-*-* 23:00:00 UTC"},
	} {
		got := timerFile(calendar)
		if string(got) != fmt.Sprintf(file, want[0], want[1]) {
			t.Errorf("%s: %s", calendar, got)
		}
		if back := timerCalendar(got); back != calendar {
			t.Errorf("%s came back as %q", calendar, back)
		}
		for name, edited := range map[string]string{
			"another line": string(got) + "\n",
			"local time":   strings.Replace(string(got), " UTC", "", 1),
			"other kind":   strings.Replace(string(got), want[0], "monthly", 1),
			"two times":    strings.Replace(string(got), "Persistent", "OnCalendar=*-*-* 01:00:00 UTC\nPersistent", 1),
			"seconds":      strings.Replace(string(got), ":00 UTC", ":30 UTC", 1),
		} {
			if back := timerCalendar([]byte(edited)); back != "" {
				t.Errorf("%s: recognized %s as %q", calendar, name, back)
			}
		}
	}
	if timerCalendar(fmt.Appendf(nil, file, "hourly", "*-*-* 03:04:00 UTC")) != "" {
		t.Error("a daily time under the wrong name")
	}
}
