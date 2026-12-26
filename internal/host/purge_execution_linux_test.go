// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/postgres"
	"github.com/keelstead/keelstead/internal/site"
	"golang.org/x/sys/unix"
)

func TestPurgeDatabaseExecution(t *testing.T) {
	requireBackupLab(t)
	crashChild(t, 65532)
	ctx := t.Context()
	x, key := purgeLab(t)
	x.readers.uploadUID = 65532
	m := x.manager
	s, err := m.Create(site.Spec{Type: "docker", Domain: "db.test", Health: "/", Port: 8080})
	must(t, err)
	must(t, m.EnableUploads(s.Domain))
	dir := filepath.Join(m.host.sites, s.ID, s.ID, "uploads")
	must(t, os.WriteFile(dir+"/retired.txt", []byte("payload"), 0600))
	must(t, os.Chown(dir+"/retired.txt", 65532, 65532))
	before := read(t, postgres.HBAPath)
	d, err := m.CreateDatabase(ctx, s.Domain, site.DatabaseChoice{Name: "orders"})
	must(t, err)
	s, err = m.recorded(s.Domain)
	must(t, err)
	must(t, m.Delete(ctx, s.Domain, Confirmation(s)))
	r, _, _ := openBackup(t, m, key, "")
	if _, err = x.check(ctx, s.ID, r.ID); err == nil || !strings.Contains(err.Error(), "waive") {
		t.Fatal("accepted proof for database", err)
	}
	other, err := m.Create(site.Spec{Type: "docker", Domain: "neighbor.test", Health: "/", Port: 8080})
	must(t, err)
	for _, at := range []string{"before:isolate", "after:isolate", "before:drop retired database", "after:drop retired database", "before:drop disabled role", "after:drop disabled role", "before:remove exact managed HBA", "after:remove exact managed HBA", "after:verify PostgreSQL reload", "after:remove held entry"} {
		p, e := x.check(ctx, s.ID, "waive")
		must(t, e)
		t.Log(at)
		killAt(t, x, s.ID, p, at)
		if at == "after:drop retired database" {
			// Provisioning a neighbor replaces pg_hba.conf by rename.
			original := read(t, postgres.HBAPath)
			_, err = m.CreateDatabase(ctx, other.Domain, site.DatabaseChoice{Name: "neighbor"})
			must(t, err)
			updated := string(read(t, postgres.HBAPath))
			prefix, ok := strings.CutSuffix(updated, string(original))
			if !ok || prefix == "" {
				t.Fatal("expected a new managed HBA block")
			}
			before = append([]byte(prefix), before...)
		}
		if _, e = x.confirm(ctx, s.ID, p.Token, nilSafe(t)); e == nil {
			t.Fatal("replayed confirmation")
		}
	}
	p, err := x.check(ctx, s.ID, "waive")
	must(t, err)
	_, err = x.confirm(ctx, s.ID, p.Token, approvePurge)
	must(t, err)
	if got, e := postgres.InspectRemoval(ctx, d); e != nil || got != (postgres.RetiredObjects{}) {
		t.Fatal(got, e)
	}
	if string(read(t, postgres.HBAPath)) != string(before) {
		t.Fatal("other HBA settings changed")
	}
	if _, err = os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("uploads remain")
	}
	status, err := m.PurgeStatus(ctx, s.ID)
	must(t, err)
	if status.Finished == "" {
		t.Fatal(status)
	}

}

// Linux refuses cross-device isolation. Never copy and remove on EXDEV.
func TestPurgeCrossDevice(t *testing.T) {
	requireBackupLab(t)
	src := t.TempDir()
	dest, e := os.MkdirTemp("/dev/shm", "ks-purge-")
	must(t, e)
	defer os.Remove(dest)
	a, e := os.Open(src)
	must(t, e)
	defer a.Close()
	b, e := os.Open(dest)
	must(t, e)
	defer b.Close()
	ai, e := identify(a)
	must(t, e)
	bi, e := identify(b)
	must(t, e)
	if ai.Dev == bi.Dev {
		t.Skip("no second filesystem")
	}
	must(t, os.Mkdir(src+"/retired", 0700))
	if e = renameAtNew(descriptor(a), "retired", descriptor(b), "held"); !errors.Is(e, unix.EXDEV) {
		t.Fatal(e)
	}
	_, e = os.Stat(src + "/retired")
	must(t, e)
	if _, e = os.Stat(dest + "/held"); !os.IsNotExist(e) {
		t.Fatal(e)
	}
}
