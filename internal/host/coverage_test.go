// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/testutil"
)

func TestPurgeCoverageAndRecovery(t *testing.T) {
	ctx := t.Context()
	m, _, key := nodeHost(t)
	upgradeForNode(t, m, key)
	registerNode(t, m, workerDomain)
	startNode(t, m, workerDomain, "public")
	old, err := m.Create(site.Spec{Domain: "gone.test", Health: "/", Type: "static"})
	must(t, err)
	must(t, m.Delete(ctx, old.Domain, Confirmation(old)))
	_, err = m.Create(old.Spec)
	must(t, err)
	previous, b, _ := openBackup(t, m, key, "")
	if b.Coverage != nil || b.Schema != 26 {
		t.Fatal("unexpected v26 record")
	}
	_, err = m.UpgradeInventoryTo(ctx, 27, previous.ID, nil, acceptUpgrade)
	must(t, err)
	r, b, data := openBackup(t, m, key, "")
	c := b.Coverage
	if b.Schema != 27 || c == nil || len(c.Targets) != 1 || c.Targets[0].Environment != old.ID || c.Targets[0].Incomplete {
		t.Fatal(c)
	}
	proof := archiveProof(&b, r, c.Targets[0], c.Digest())
	k := read(t, m.host.key())
	store, err := inventory.Open(m.host.database(), false)
	must(t, err)
	must(t, store.VerifyCoverage(ctx, k, proof))
	if store.VerifyCoverage(ctx, make([]byte, 32), proof) == nil {
		t.Fatal("wrong key accepted")
	}
	changed := proof
	changed.Size++
	if store.VerifyCoverage(ctx, k, changed) == nil {
		t.Fatal("substitution accepted")
	}
	changed.Archive = uuid.NewString()
	wrong := changed
	wrong.Inventory = uuid.NewString()
	if store.RecordCoverage(ctx, k, []inventory.CoverageProof{changed, wrong}) == nil || store.VerifyCoverage(ctx, k, changed) == nil {
		t.Fatal("partial proof published")
	}
	c.Targets[0].Retirement = uuid.NewString()
	if checkCoverageSource(store, b) == nil {
		t.Fatal("substituted retirement accepted")
	}
	must(t, store.Close())
	for _, edit := range []func(*backup.Manifest){
		func(m *backup.Manifest) { m.Schema = 26 },
		func(m *backup.Manifest) { m.Schema = 28 },
		func(m *backup.Manifest) { m.Environments[len(m.Environments)-1].Retired = false },
		func(m *backup.Manifest) { m.Environments[len(m.Environments)-1].Site.Domain = "other.test" },
	} {
		if _, err := backup.Verify(bytes.NewReader(editManifest(t, data, edit)), r.ID); err == nil {
			t.Fatal("edited manifest accepted")
		}
	}
	// A second snapshot contains the first archive's authenticated record.
	rr, _, plain := openBackup(t, m, key, "")
	dst, _, newKey := nodeHost(t)
	path := filepath.Join(t.TempDir(), "host.tar")
	must(t, os.WriteFile(path, plain, 0600))
	restore := func(token string) (RestorePlan, error) {
		return dst.Restore(ctx, rr.ID, path, token, bytes.NewReader(k))
	}
	plan, err := restore("")
	must(t, err)
	_, err = restore(plan.Confirmation)
	must(t, err)
	checkInventoryVersion(t, dst, 27)
	restored, err := inventory.Open(dst.host.database(), true)
	must(t, err)
	if restored.VerifyCoverage(ctx, k, proof) == nil {
		t.Fatal("foreign proof works after restore")
	}
	must(t, restored.Close())
	_, fresh, _ := openBackup(t, dst, newKey, "")
	if fresh.Coverage.Inventory == proof.Inventory || fresh.Coverage.Server == proof.Server {
		t.Fatal("old archive identity reused")
	}

	sr, sb, sdata := openBackup(t, m, key, workerDomain)
	if sb.Coverage != nil || sb.Schema != 27 {
		t.Fatal("single site proof")
	}
	other, _, identity := nodeHost(t)
	upgradeForNode(t, other, identity)
	must(t, os.WriteFile(path, sdata, 0600))
	importSite := func(token string) (ImportPlan, error) {
		return other.RestoreSite(ctx, sr.ID, path, "copy.test", token, bytes.NewReader(k))
	}
	ip, err := importSite("")
	must(t, err)
	_, err = importSite(ip.Confirmation)
	must(t, err)
	checkInventoryVersion(t, other, 26)
}

func TestPurgeCoveragePublicationFailure(t *testing.T) {
	ctx := t.Context()
	m, _, key := nodeHost(t)
	upgradeForNode(t, m, key)
	r, _, _ := openBackup(t, m, key, "")
	_, err := m.UpgradeInventoryTo(ctx, 27, r.ID, nil, acceptUpgrade)
	must(t, err)
	_, b, _ := openBackup(t, m, key, "")
	if b.Coverage == nil || len(b.Coverage.Targets) != 0 {
		t.Fatal(b.Coverage)
	}
	for _, name := range []string{"first.test", "second.test"} {
		s, err := m.Create(site.Spec{Domain: name, Health: "/", Type: "static"})
		must(t, err)
		must(t, m.Delete(ctx, s.Domain, Confirmation(s)))
	}
	db, err := sql.Open("sqlite", m.host.database())
	must(t, err)
	defer db.Close()

	// Simulate a receipt awaiting publication with one wrong retirement.
	// The ciphertext remains intact even when the proof transaction rolls back.
	r, b, _ = openBackup(t, m, key, "")
	b.Coverage.Targets[1].Retirement = uuid.NewString()
	if _, err = db.Exec("DELETE FROM purge_coverage"); err != nil {
		t.Fatal(err)
	}
	if err = m.host.recordArchiveCoverage(ctx, &b, r); err == nil {
		t.Fatal("accepted changed retirement")
	}
	_, err = m.VerifyBackup(r.ID)
	must(t, err)
	var n int
	must(t, db.QueryRow("SELECT count(*) FROM purge_coverage").Scan(&n))
	if n != 0 {
		t.Fatal("partial publication")
	}
}

func TestPurgeStaticCoverage(t *testing.T) {
	ctx := t.Context()
	m, key := backupFixture(t)
	upgradeForNode(t, m, key)
	r, _, _ := openBackup(t, m, key, "")
	_, err := m.UpgradeInventoryTo(ctx, 27, r.ID, nil, acceptUpgrade)
	must(t, err)
	sites := map[string]bool{}
	for _, domain := range []string{"committed.test", "discarded.test"} {
		s, err := m.Create(site.Spec{Type: "static", Domain: domain, Health: "/"})
		must(t, err)
		dir, err := filepath.EvalSymlinks(t.TempDir())
		must(t, err)
		must(t, os.WriteFile(dir+"/index.html", []byte(domain), 0600))
		c, err := m.Prepare(ctx, domain, "static", dir, 0, false)
		must(t, err)
		must(t, m.Activate(ctx, domain, c.ID, "local", 0))
		if domain == "discarded.test" {
			must(t, os.WriteFile(dir+"/index.html", []byte("discard"), 0600))
			c, err = m.Prepare(ctx, domain, "static", dir, 1, false)
			must(t, err)
			must(t, m.Discard(domain, c.ID))
		}
		s, err = m.recorded(domain)
		must(t, err)
		must(t, m.Delete(ctx, domain, Confirmation(s)))
		sites[s.ID] = domain == "discarded.test"
	}
	r, b, _ := openBackup(t, m, key, "")
	db, err := inventory.Open(m.host.database(), true)
	must(t, err)
	defer db.Close()
	for _, a := range b.Coverage.Targets {
		missing, ok := sites[a.Environment]
		if !ok || a.Incomplete != missing || len(a.Static) == 0 {
			t.Fatal(a)
		}
		err = db.VerifyCoverage(ctx, read(t, m.host.key()), archiveProof(&b, r, a, b.Coverage.Digest()))
		if (err != nil) != missing {
			t.Fatal(a, err)
		}
		delete(sites, a.Environment)
	}
	if len(sites) != 0 {
		t.Fatal("missing target")
	}
}

func TestPurgeQueuedCoverage(t *testing.T) {
	testutil.RequireInspector(t)
	ctx := t.Context()
	m, key := backupFixture(t)
	var err error
	m.host.data, err = filepath.EvalSymlinks(m.host.data)
	must(t, err)
	upgradeForNode(t, m, key)
	s, err := m.Create(site.Spec{Type: "static", Domain: "gone.test", Health: "/"})
	must(t, err)
	must(t, m.Delete(ctx, s.Domain, Confirmation(s)))
	a, stop := labAgent(t, m)
	defer stop()
	pre := a.success(agent.Request{Operation: "backup"})
	a.call("pause", "", nil)
	changed, err := m.UpgradeInventoryTo(ctx, 27, pre.Result, nil, acceptUpgrade)
	must(t, err)
	if !changed {
		t.Fatal("schema unchanged")
	}
	a.call("resume", "", nil)
	job := a.success(agent.Request{Operation: "backup"})
	r, err := m.VerifyBackup(job.Result)
	must(t, err)
	b, err := backup.Verify(bytes.NewReader(plaintext(t, m, key, r)), r.ID)
	must(t, err)
	db, err := inventory.Open(m.host.database(), true)
	must(t, err)
	defer db.Close()
	proof := archiveProof(&b, r, b.Coverage.Targets[0], b.Coverage.Digest())
	must(t, db.VerifyCoverage(ctx, read(t, m.host.key()), proof))
}
