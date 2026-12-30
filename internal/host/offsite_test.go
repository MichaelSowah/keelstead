// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestOffsiteSettings(t *testing.T) {
	m, id := backupFixture(t)
	timers := scheduler{dir: t.TempDir(), offsite: true, ctl: func(...string) error { return nil }}
	schedule := func() error { _, _, err := m.schedule("", "03:45", timers); return err }
	if schedule() == nil {
		t.Fatal("accepted missing destination")
	}
	path := filepath.Join(m.host.config, "offsite.json")
	must(t, os.WriteFile(path, []byte(`{"url":"https://example.invalid/storage","token":"synthetic-test"}`), 0600))
	must(t, os.Chmod(path, 0644))
	if schedule() == nil {
		t.Fatal("accepted public credentials")
	}
	must(t, os.Chmod(path, 0600))
	must(t, schedule())
	r, _, b := openBackup(t, m, id, "")
	unit := filepath.Join(timers.dir, "keelstead-backup-"+r.ServerID+".service")
	if bytes.Contains(b, []byte("synthetic-test")) || !bytes.Equal(read(t, unit), serviceFile(r.ServerID, "host", true)) {
		t.Fatal("unexpected backup data or service")
	}
	timers.offsite = false
	must(t, schedule())
	if !bytes.Equal(read(t, unit), serviceFile(r.ServerID, "host", false)) {
		t.Fatal("unexpected offsite mode")
	}
	must(t, os.WriteFile(unit, []byte("edited"), 0644))
	timers.offsite = true
	if schedule() == nil {
		t.Fatal("replaced unrelated service")
	}
}
