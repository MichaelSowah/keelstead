// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"errors"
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
		if _, err = m.schedule(s.Domain, invalid, timers); err == nil {
			t.Fatal("accepted time", invalid)
		}
	}
	id, err := m.schedule(s.Domain, "02:20", timers)
	must(t, err)
	if id != s.ID || !bytes.Equal(read(t, filepath.Join(timers.dir, "keelstead-backup-"+id+".service")), serviceFile(s.ServerID, s.ID, false)) {
		t.Fatal("wrong service")
	}
	_, err = m.schedule(s.Domain, "03:00", timers)
	must(t, err)
	if !bytes.Equal(read(t, timers.timer(id)), timerFile("03:00")) {
		t.Fatal("timer not updated")
	}
	must(t, timers.disable(id))
	if !strings.HasPrefix(calls[len(calls)-1], "disable --now ") {
		t.Fatal(calls)
	}
	must(t, os.WriteFile(timers.timer(id), []byte("custom unit"), 0644))
	if _, err = m.schedule(s.Domain, "01:05", timers); err == nil {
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
	if _, err = m.schedule("", "00:00", timers); err == nil {
		t.Fatal("hidden failure")
	}
	timers.ctl = func(...string) error { return nil }
	hostID, err := m.schedule("", "00:00", timers)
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
