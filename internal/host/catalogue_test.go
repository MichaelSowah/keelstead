// SPDX-License-Identifier: AGPL-3.0-only
package host

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/site"
)

func TestCatalogueEvidence(t *testing.T) {
	m, _ := backupFixture(t)
	ctx := t.Context()
	a, e := m.Create(site.Spec{Domain: "points.test", Type: "static", Health: "/"})
	must(t, e)
	capacity, e := m.ManagementBackupCapacity(ctx)
	must(t, e)
	if !capacity.Shared || capacity.BackupReserve < 1<<30 {
		t.Fatal(capacity)
	}
	var last Receipt
	for _, domain := range []string{"", a.Domain, a.Domain, a.Domain} {
		last, e = m.Backup(ctx, domain, "test")
		must(t, e)
	}
	_, e = m.CheckBackup(last.ID)
	must(t, e)
	// A failed domain-only attempt is never assigned to today's site.
	_, e = m.track("manual", a.Domain, func() (Receipt, error) { return Receipt{}, errors.New("fixture") })
	if e == nil {
		t.Fatal("attempt")
	}
	rows, _, dest, e := m.ManagementCatalogue(ctx, a.ID, 0)
	must(t, e)
	if len(rows) != 7 || dest != "missing" {
		t.Fatal(rows, dest)
	}
	found := false
	for _, r := range rows {
		if r.Scope != a.ID {
			t.Fatal("foreign row")
		}
		if r.ID == last.ID && r.Check == "passed" && r.CheckedAt != "" {
			found = true
		}
	}
	if !found {
		t.Fatal("missing verification")
	}
	host, _, _, e := m.ManagementCatalogue(ctx, "", 0)
	must(t, e)
	if len(host) != 3 || host[0].Scope != "unassigned" {
		t.Fatal(host)
	}
	cli, e := m.Prune(2, "")
	must(t, e)
	keep, _, _, e := m.ManagementCatalogue(ctx, "", 2)
	must(t, e)
	if len(keep) != 1 || len(cli.Remove) != 1 || cli.Remove[0].ID != keep[0].ID {
		t.Fatal(keep, cli)
	}
	if len(removalCandidates([]Receipt{{ID: "a"}, {ID: "b"}, {ID: "c"}}, 2, "c")) != 0 {
		t.Fatal("purge pin")
	}
	if _, _, _, e = m.ManagementCatalogue(ctx, uuid.NewString(), 0); !errors.Is(e, site.ErrMissing) {
		t.Fatal(e)
	}
	dir := filepath.Join(m.host.backups(), last.ID)
	must(t, os.Remove(filepath.Join(dir, backup.Archive)))
	rows, _, _, e = m.ManagementCatalogue(ctx, a.ID, 0)
	must(t, e)
	found = false
	for _, r := range rows {
		if r.ID == last.ID && r.State == "damaged" {
			found = true
		}
	}
	if !found {
		t.Fatal("missing archive hidden")
	}
	if _, _, _, e = m.ManagementCatalogue(ctx, "", 2); e == nil {
		t.Fatal("retention accepted broken pair")
	}
	receipt := filepath.Join(dir, "receipt.json")
	must(t, os.Remove(receipt))
	must(t, os.Symlink(m.host.key(), receipt))
	rows, _, _, e = m.ManagementCatalogue(ctx, "", 0)
	must(t, e)
	found = false
	for _, r := range rows {
		if r.ID == last.ID && r.State == "invalid" && r.Scope == "unassigned" {
			found = true
		}
	}
	if !found {
		t.Fatal("untrusted scope")
	}
	stopped, cancel := context.WithCancel(ctx)
	cancel()
	if _, _, _, e = m.ManagementCatalogue(stopped, "", 0); e == nil {
		t.Fatal("timeout")
	}
}
func TestCatalogueBounds(t *testing.T) {
	dir := t.TempDir()
	must(t, os.Chmod(dir, 0700))
	path := filepath.Join(dir, "entry")
	must(t, os.WriteFile(path, make([]byte, metadataLimit), 0600))
	b := metadataBudget(metadataLimit)
	_, e := b.read(path)
	must(t, e)
	if _, e = b.read(path); !errors.Is(e, errCatalogue) {
		t.Fatal("aggregate")
	}
	b = catalogueBudget
	must(t, os.Truncate(path, metadataLimit+1))
	if _, e = b.read(path); !errors.Is(e, errCatalogue) {
		t.Fatal("entry")
	}
	_, e = catalogueDir(dir, 1)
	must(t, e)
	if _, e = catalogueDir(dir, 0); !errors.Is(e, errCatalogue) {
		t.Fatal("overflow")
	}
}

func TestCatalogueMeasurement(t *testing.T) {
	if os.Getenv("KS_MEASURE_HISTORY") != "1" {
		t.Skip("large history lab only")
	}
	m, _ := backupFixture(t)
	_, e := m.Create(site.Spec{Domain: "points.test", Type: "static", Health: "/"})
	must(t, e)
	sample, e := m.Backup(t.Context(), "", "test")
	must(t, e)
	dir := m.host.attempts()
	files, e := os.ReadDir(dir)
	must(t, e)
	var bytes int
	at := time.Now().UTC()
	for i := len(files); i < catalogueEntries; i++ {
		a := Attempt{ID: uuid.NewString(), Scope: "host", State: "complete", Kind: "manual", Started: at, Finished: at, Archive: sample.ID}
		b, e := json.Marshal(a)
		must(t, e)
		must(t, os.WriteFile(filepath.Join(dir, a.ID+".json"), b, 0600))
		bytes += len(b)
	}
	for range 3 {
		start := time.Now()
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		items, _, _, e := m.ManagementCatalogue(ctx, "", 0)
		cancel()
		must(t, e)
		if len(items) != catalogueEntries+1 {
			t.Fatal(len(items))
		}
		t.Logf("%d entries, %d added metadata bytes, archive %d bytes, read %v", len(items), bytes, sample.Size, time.Since(start))
	}
}
