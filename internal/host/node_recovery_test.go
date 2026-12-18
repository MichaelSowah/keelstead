// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/site"
)

func nodeArchive(t *testing.T, scope string) (site.Site, string, string, []byte) {
	t.Helper()
	m, _, key := nodeHost(t)
	upgradeForNode(t, m, key)
	registerNode(t, m, workerDomain)
	startNode(t, m, workerDomain, "public")
	g, e := m.BindCI(workerDomain, "public", "node-ci")
	must(t, e)
	_, e = m.DeployCI(t.Context(), g, nextNodeImage, 1)
	must(t, e)
	src, e := m.recorded(workerDomain)
	must(t, e)
	r, b, data := openBackup(t, m, key, scope)
	if b.Format != 1 || b.Schema != 26 || b.Environments[0].Site != src || b.Environments[0].Revisions[0].Release.Runtime != node24 || b.Environments[0].Revisions[1].Release.Runtime != node26 {
		t.Fatal("lost runtime history")
	}
	path := filepath.Join(t.TempDir(), "node.tar")
	must(t, os.WriteFile(path, data, 0600))
	return src, r.ID, path, read(t, m.host.key())
}

func TestNodeBackupMetadata(t *testing.T) {
	_, id, path, _ := nodeArchive(t, workerDomain)
	plain := read(t, path)
	for name, edit := range map[string]func(*backup.Manifest){
		"older":  func(b *backup.Manifest) { b.Schema = 25 },
		"future": func(b *backup.Manifest) { b.Schema = 27 },
		"disguised": func(b *backup.Manifest) {
			e := &b.Environments[0]
			e.Site.Type = "docker"
			e.Site.Active.Runtime = ""
			for i := range e.Revisions {
				e.Revisions[i].Release.Runtime = ""
			}
		},
		"active":              func(b *backup.Manifest) { b.Environments[0].Site.Active.Runtime = node24 },
		"old runtime":         func(b *backup.Manifest) { b.Environments[0].Revisions[0].Release.Runtime = "Node.js v25.0.0" },
		"valid but different": func(b *backup.Manifest) { b.Environments[0].Revisions[0].Release.Runtime = node26 },
		"image":               func(b *backup.Manifest) { b.Environments[0].Revisions[0].Release.Image = stageRepo + ":latest" },
		"release":             func(b *backup.Manifest) { b.Environments[0].Revisions[0].Release.ReleaseID = "" },
	} {
		t.Run(name, func(t *testing.T) {
			data := editManifest(t, plain, edit)
			if _, e := backup.Verify(bytes.NewReader(data), id); e == nil {
				t.Fatal("edited manifest verified")
			}
		})
	}
}

func TestNodeSnapshotMismatch(t *testing.T) {
	_, id, path, key := nodeArchive(t, "")
	tmp := t.TempDir()
	b, _, e := backup.Unpack(t.Context(), bytes.NewReader(read(t, path)), id, tmp)
	must(t, e)
	snapshot := filepath.Join(tmp, "host", "inventory.db")
	db, e := sql.Open("sqlite", snapshot)
	must(t, e)
	_, e = db.Exec("UPDATE sites SET type='docker' WHERE type='node'")
	must(t, e)
	must(t, db.Close())
	store, e := inventory.Open(snapshot, true)
	must(t, e)
	defer store.Close()
	if err := checkSource(store, b, key); err == nil || !strings.Contains(err.Error(), "identity mismatch") {
		t.Fatal("inventory type mismatch", err)
	}
}

func TestNodeHostRecovery(t *testing.T) {
	ctx := t.Context()
	src, id, path, key := nodeArchive(t, "")
	for _, changed := range []bool{true, false} {
		m, d, targetKey := nodeHost(t)
		if _, err := m.Restore(ctx, id, path, "", bytes.NewReader(key)); err == nil || !strings.Contains(err.Error(), "not enabled") {
			t.Fatal("public restore gate", err)
		}
		restore := func(token string) (RestorePlan, error) {
			return m.restoreHost(ctx, id, path, token, bytes.NewReader(key), site.Spec.ValidateRuntime)
		}
		plan, e := restore("")
		must(t, e)
		checkInventoryVersion(t, m, 1)
		if changed {
			d.changed = nextNodeImage
		}
		_, e = restore(plan.Confirmation)
		if changed {
			if e == nil || !strings.Contains(e.Error(), "runtime") || d.removes != 1 {
				t.Fatal(e)
			}
			checkInventoryVersion(t, m, 1)
			continue
		}
		must(t, e)
		checkInventoryVersion(t, m, 26)
		domain := src.ID + ".restore.test"
		s, e := m.recorded(domain)
		must(t, e)
		saved, e := m.SuspendedProcesses(ctx, domain)
		must(t, e)
		if !s.Recovery || s.Mode != "local" || s.Active.Runtime != node26 || s.Active.ReleaseID != src.Active.ReleaseID || len(d.starts) != 0 || len(saved) != 2 || m.ResumeWorker(ctx, domain, "tasks") == nil {
			t.Fatal(s, saved)
		}
		openBackup(t, m, targetKey, "")
		must(t, m.Lifecycle(ctx, domain, "stop", s.Revision))
		p, e := m.Cutover(ctx, domain, "")
		must(t, e)
		d.changed = nextNodeImage
		if _, e = m.Cutover(ctx, domain, p.Confirmation); e == nil || !strings.Contains(e.Error(), "runtime") {
			t.Fatal(e)
		}
		s, e = m.recorded(domain)
		must(t, e)
		if !s.Recovery || !s.Stopped || s.Revision != src.Revision {
			t.Fatal("published mismatched release")
		}
		d.changed = ""
		p, e = m.Cutover(ctx, domain, "")
		must(t, e)
		_, e = m.Cutover(ctx, domain, p.Confirmation)
		must(t, e)
		if len(d.starts) != 0 {
			t.Fatal("automatic worker start")
		}
		must(t, m.ResumeWorker(ctx, workerDomain, "tasks"))
		must(t, m.SetProcess(ctx, workerDomain, schedulerProcess()))
		must(t, m.Rollback(ctx, workerDomain, 3))
		live, e := m.recorded(workerDomain)
		must(t, e)
		if live.Active.Image != sourceImage || live.Active.Runtime != node24 || live.Recovery || len(d.live) != 3 {
			t.Fatal(live)
		}
	}
}

func TestNodeImport(t *testing.T) {
	ctx := t.Context()
	src, id, path, key := nodeArchive(t, workerDomain)
	m, d, k := nodeHost(t)
	must(t, m.UpgradeWorkers(ctx))
	run := func(ctx context.Context, token string) (ImportPlan, error) {
		return m.restoreSite(ctx, id, path, "copy.test", token, bytes.NewReader(key), site.Spec.ValidateRuntime)
	}
	before := read(t, m.host.database())
	for _, token := range []string{"", "confirmation"} {
		if _, e := run(ctx, token); !errors.Is(e, inventory.ErrNodeSchema) || !strings.Contains(e.Error(), "keelstead inventory upgrade --to=26") {
			t.Fatal(e)
		}
	}
	if !bytes.Equal(before, read(t, m.host.database())) {
		t.Fatal("schema 25 changed")
	}
	upgradeForNode(t, m, k)
	if _, e := m.RestoreSite(ctx, id, path, "copy.test", "", bytes.NewReader(key)); e == nil || !strings.Contains(e.Error(), "not enabled") {
		t.Fatal("public import gate", e)
	}
	before = read(t, m.host.database())
	p, e := run(ctx, "")
	must(t, e)
	if _, e = run(ctx, "other"); e == nil {
		t.Fatal("accepted changed token")
	}
	interrupted, cancel := context.WithCancel(ctx)
	defer cancel()
	m.connect = func() (candidateEngine, error) { cancel(); return d, nil }
	if _, e = run(interrupted, p.Confirmation); !errors.Is(e, context.Canceled) {
		t.Fatal("missed interruption", e)
	}
	m.connect = func() (candidateEngine, error) { return d, nil }
	if !bytes.Equal(before, read(t, m.host.database())) {
		t.Fatal("interrupted import published inventory")
	}
	_, e = run(ctx, p.Confirmation)
	must(t, e)
	if _, e = run(ctx, p.Confirmation); e == nil {
		t.Fatal("confirmation replay")
	}
	s, e := m.recorded("copy.test")
	must(t, e)
	ps, e := m.SuspendedProcesses(ctx, s.Domain)
	must(t, e)
	if s.ID == src.ID || s.Type != "node" || !s.Recovery || s.Mode != "local" || s.Active.Image != src.Active.Image || s.Active.Runtime != node26 || len(d.starts)+len(ps)+len(workerRecords(t, m, s.Domain)) != 0 {
		t.Fatal(s)
	}
}

// The data commit precedes the regular private deployment journal. A bad
// image must leave the imported data private with no route or processes.
func TestNodeImportRuntimeMismatch(t *testing.T) {
	ctx := t.Context()
	src, id, path, key := nodeArchive(t, workerDomain)
	dst, d, k := nodeHost(t)
	upgradeForNode(t, dst, k)
	run := func(token string) (ImportPlan, error) {
		return dst.restoreSite(ctx, id, path, "copy.test", token, bytes.NewReader(key), site.Spec.ValidateRuntime)
	}
	plan, err := run("")
	must(t, err)
	d.changed = src.Active.Image
	if _, err = run(plan.Confirmation); err == nil || !strings.Contains(err.Error(), "runtime") {
		t.Fatal(err)
	}
	s, err := dst.recorded("copy.test")
	must(t, err)
	if !s.Recovery || s.Revision != 0 || s.Active.ID != "" || s.Candidate.Step != "failed" || len(d.starts) != 0 || d.removes != 1 || dst.router.(*testRoutes).reloads != 0 {
		t.Fatal("unsafe import", s)
	}
	if _, err = run(plan.Confirmation); err == nil {
		t.Fatal("duplicate imported data")
	}
}

func TestNodeRegistrationBackup(t *testing.T) {
	m, _, key := nodeHost(t)
	upgradeForNode(t, m, key)
	registerNode(t, m, stageSource)
	_, b, _ := openBackup(t, m, key, stageSource)
	if b.Environments[0].Site.Revision != 0 {
		t.Fatal("unexpected active deployment")
	}
}
