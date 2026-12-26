// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/site"
)

// releasedReceipt is what v0.4.1 reads, with its limit in the purge preview.
func releasedReceipt(t *testing.T, m SiteManager, id string) {
	t.Helper()
	raw := read(t, filepath.Join(m.host.backups(), id, "receipt.json"))
	var r struct {
		ID, ServerID, Scope, SHA256 string
		Size                        int64
		Completed                   any
		InventorySHA256             string `json:",omitempty"`
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	must(t, d.Decode(&r))
	if len(raw) > 1024 {
		t.Error("the receipt grows with the server:", len(raw))
	}
	// v0.4.1 cleans up a backup only when it holds these two files.
	files, e := os.ReadDir(filepath.Join(m.host.backups(), id))
	must(t, e)
	if len(files) != 2 {
		t.Error("extra files beside the archive:", files)
	}
}

func TestReceiptOfManySites(t *testing.T) {
	m, _ := backupFixture(t)
	ctx := t.Context()
	// Retired sites are part of the backup and not of its list.
	const active, retired = 210, 40
	var last, gone site.Site
	for i := range active + retired {
		s, e := m.Create(site.Spec{Domain: fmt.Sprintf("s%d.test", i), Type: "static", Health: "/"})
		must(t, e)
		if i < retired {
			must(t, m.Delete(ctx, s.Domain, Confirmation(s)))
			gone = s
		}
		last = s
	}
	r, e := m.Backup(ctx, "", "test")
	must(t, e)
	releasedReceipt(t, m, r.ID)
	var p PurgePreview
	p.ID = gone.ID
	root, e := filepath.EvalSymlinks(m.host.backups())
	must(t, e)
	if e = p.receipts(root); e != nil || len(p.History) != 1 {
		t.Error("purge preview:", p.History, e)
	}
	latest, e := m.environmentBackups(ctx)
	must(t, e)
	if at := latest[[2]string{r.ServerID, last.ID}]; !at.Equal(r.Completed) {
		t.Error("an active site shows no backup", at)
	}
	if _, listed := latest[[2]string{r.ServerID, gone.ID}]; listed || len(latest) != active+1 {
		t.Error(len(latest), listed)
	}
}

func TestBackupSitesList(t *testing.T) {
	m, _ := backupFixture(t)
	ctx := t.Context()
	s, e := m.Create(site.Spec{Domain: "one.test", Type: "static", Health: "/"})
	must(t, e)
	var sets []Receipt
	for range 3 {
		r, e := m.Backup(ctx, "", "test")
		must(t, e)
		sets = append(sets, r)
	}
	key := [2]string{s.ServerID, s.ID}
	shown := func(want Receipt) {
		t.Helper()
		latest, e := m.environmentBackups(ctx)
		must(t, e)
		if !latest[key].Equal(want.Completed) {
			t.Error("shows", latest[key], "instead of", want.Completed)
		}
	}
	shown(sets[2])
	// A list that belongs to another archive says nothing.
	newest := m.host.siteList(sets[2].ID)
	kept := read(t, newest)
	must(t, os.WriteFile(newest, read(t, m.host.siteList(sets[1].ID)), 0600))
	shown(sets[1])
	must(t, os.WriteFile(newest, bytes.ReplaceAll(kept, []byte(sets[2].SHA256), []byte(sets[1].SHA256)), 0600))
	shown(sets[1])
	must(t, os.WriteFile(newest, kept, 0600))
	shown(sets[2])
	// Neither does a backup whose file is damaged or gone.
	archive := filepath.Join(m.host.backups(), sets[2].ID, backup.Archive)
	whole := read(t, archive)
	must(t, os.Truncate(archive, sets[2].Size-1))
	shown(sets[1])
	must(t, os.Remove(archive))
	shown(sets[1])
	must(t, os.WriteFile(archive, whole, 0600))
	shown(sets[2])
	// The list goes with its backup, also after an older version cleaned up.
	plan, e := m.Prune(2, "")
	must(t, e)
	_, e = m.Prune(2, plan.Confirmation)
	must(t, e)
	must(t, os.RemoveAll(filepath.Join(m.host.backups(), sets[1].ID)))
	_, e = m.Backup(ctx, "", "test")
	must(t, e)
	left, e := os.ReadDir(filepath.Dir(newest))
	must(t, e)
	if len(left) != 2 {
		t.Error("lists without a backup remain:", left)
	}
	// A backup of one site needs no list.
	r, e := m.Backup(ctx, s.Domain, "test")
	must(t, e)
	if _, e = os.Lstat(m.host.siteList(r.ID)); !os.IsNotExist(e) {
		t.Error(e)
	}
}
