// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"filippo.io/age"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/testutil"
)

func upgradeSetups(t *testing.T, m SiteManager, key age.Identity) {
	t.Helper()
	upgradeFolders(t, m, key)
	r, _, _ := openBackup(t, m, key, "")
	_, err := m.UpgradeInventoryTo(t.Context(), 29, r.ID, nil, acceptUpgrade)
	must(t, err)
}

func setupLab(t *testing.T, kind, runtime string) (SiteManager, *stageDocker, age.Identity) {
	t.Helper()
	testutil.RequireInspector(t)
	m, d, _, key := stagingWithIdentity(t, kind, runtime)
	var err error
	m.host.data, err = filepath.EvalSymlinks(m.host.data)
	must(t, err)
	m.host.sites, err = filepath.EvalSymlinks(m.host.sites)
	must(t, err)
	return m, d, key
}

func TestSetupInventoryUpgrade(t *testing.T) {
	ctx := t.Context()
	m, _, key := setupLab(t, "docker", "")
	upgradeForNode(t, m, key)
	r, _, _ := openBackup(t, m, key, "")
	_, err := m.UpgradeInventoryTo(ctx, 27, r.ID, nil, acceptUpgrade)
	must(t, err)
	r, _, _ = openBackup(t, m, key, "")
	if _, err = m.UpgradeInventoryTo(ctx, 29, r.ID, nil, acceptUpgrade); err == nil || !strings.Contains(err.Error(), "--to=28") {
		t.Fatal("skipped schema 28", err)
	}
	_, err = m.UpgradeInventoryTo(ctx, 28, r.ID, nil, acceptUpgrade)
	must(t, err)
	if changed, e := m.UpgradeInventoryTo(ctx, 29, r.ID, nil, acceptUpgrade); changed || e == nil {
		t.Fatal("accepted a backup from before the last upgrade")
	}
	r, _, _ = openBackup(t, m, key, "")
	changed, err := m.UpgradeInventoryTo(ctx, 29, r.ID, nil, acceptUpgrade)
	must(t, err)
	if !changed {
		t.Fatal("not upgraded")
	}
	checkInventoryVersion(t, m, 29)
	before := read(t, m.host.database())
	if changed, err = m.UpgradeInventoryTo(ctx, 29, "", nil, nil); err != nil || changed || !bytes.Equal(before, read(t, m.host.database())) {
		t.Fatal(changed, err)
	}
	if _, err = m.UpgradeInventoryTo(ctx, 28, r.ID, nil, acceptUpgrade); err == nil || !strings.Contains(err.Error(), "downgrade") {
		t.Fatal(err)
	}
	var out bytes.Buffer
	must(t, m.RecoverInventory(ctx, &out))
	if !strings.Contains(out.String(), "Schema 29 unchanged") {
		t.Fatal(out.String())
	}
	for _, scope := range []string{"", stageSource} {
		openBackup(t, m, key, scope)
	}
}

const frankenRuntime = "FrankenPHP v1.0.0 PHP 8.5.1 extensions Core,json,pdo_pgsql"

const privateName = "site-3f9a1c20.localhost"

// markPrivate records a site that was never put online.
func markPrivate(t *testing.T, m SiteManager, id string) {
	t.Helper()
	db, err := sql.Open("sqlite", m.host.database())
	must(t, err)
	defer db.Close()
	_, err = db.Exec("INSERT INTO private_sites VALUES(?)", id)
	must(t, err)
	_, err = db.Exec("UPDATE sites SET domain=? WHERE id=?", privateName, id)
	must(t, err)
}

// A label and the standard names stay with later releases and copies until a
// review changes them. A private site is private wherever it is restored.
func TestReleaseChoicesSurvive(t *testing.T) {
	ctx := t.Context()
	m, d, key := setupLab(t, "php", frankenRuntime)
	upgradeSetups(t, m, key)
	next := stageRepo + "@sha256:" + strings.Repeat("b", 64)
	must(t, m.updateSite(ctx, stageSource, false, func(db *inventory.Store, s site.Site) error {
		_, err := m.launchPrivate(ctx, db, s, site.Release{Image: next, Label: "1.4", Names: true}, 1, "")
		return err
	}))
	s, err := m.recorded(stageSource)
	must(t, err)
	must(t, m.Activate(ctx, stageSource, s.Candidate.ID, "local", 1))
	check := func(m SiteManager, domain, label string, names bool) site.Site {
		t.Helper()
		s, err := m.recorded(domain)
		must(t, err)
		if s.Active.Label != label || s.Active.Names != names {
			t.Fatal(s.Active)
		}
		return s
	}
	check(m, stageSource, "1.4", true)
	// Restart keeps both. A new release keeps the names, not the label.
	must(t, m.Lifecycle(ctx, stageSource, "restart", 2))
	check(m, stageSource, "1.4", true)
	c, err := m.Launch(ctx, stageSource, stageRepo+"@sha256:"+strings.Repeat("c", 64), 3)
	must(t, err)
	must(t, m.Activate(ctx, stageSource, c.ID, "local", 3))
	check(m, stageSource, "", true)
	// Rollback runs exactly what ran before.
	must(t, m.Rollback(ctx, stageSource, 4))
	s = check(m, stageSource, "1.4", true)
	history, err := m.ManagementReleases(ctx, s.ID, 25)
	must(t, err)
	var labels []string
	for _, r := range history {
		labels = append(labels, r.Label)
	}
	if !slices.Equal(labels, []string{"1.4", "", "1.4", "1.4", ""}) {
		t.Fatal(labels)
	}

	markPrivate(t, m, s.ID)
	r, _, data := openBackup(t, m, key, "")
	target, run := restoreFixture(t, m, r.ID, data)
	plan, err := run("")
	must(t, err)
	_, err = run(plan.Confirmation)
	must(t, err)
	copied, err := target.recorded(privateName)
	must(t, err)
	if !copied.Private || copied.Mode != "local" || copied.Active.Label != "1.4" || !copied.Active.Names {
		t.Fatal(copied)
	}

	// One site onto another server: refused before any change without the
	// upgrade, private with it.
	one, _, data := openBackup(t, m, key, privateName)
	path := filepath.Join(t.TempDir(), "site.tar")
	must(t, os.WriteFile(path, data, 0600))
	other, _ := backupFixture(t)
	other.connect, other.services = m.connect, func() []Check { return nil }
	const address = "site-00c0ffee.localhost"
	domain := "copy.test"
	add := func(confirm string) (ImportPlan, error) {
		return other.RestoreSite(ctx, one.ID, path, domain, confirm, bytes.NewReader(read(t, m.host.key())))
	}
	before, creates := read(t, other.host.database()), d.creates
	if _, err = add(""); err == nil || !strings.Contains(err.Error(), "restore it to an unused address such as site-") {
		t.Fatal("restored a private site to an ordinary name", err)
	}
	domain = address
	if _, err = add(""); !errors.Is(err, site.SetupUpgrade) || !bytes.Equal(before, read(t, other.host.database())) || creates != d.creates {
		t.Fatal(err)
	}
	other, otherKey := backupFixture(t)
	other.connect, other.services = m.connect, func() []Check { return nil }
	other.host.data, err = filepath.EvalSymlinks(other.host.data)
	must(t, err)
	upgradeSetups(t, other, otherKey)
	imported, err := add("")
	must(t, err)
	_, err = add(imported.Confirmation)
	must(t, err)
	s = check(other, address, "1.4", true)
	if !s.Private || s.Mode != "local" {
		t.Fatal(s)
	}
	must(t, other.Lifecycle(ctx, address, "stop", s.Revision))
	if _, err = other.Cutover(ctx, address, ""); !errors.Is(err, site.ErrPrivate) {
		t.Fatal("published a private site", err)
	}
}

// A deleted private site must be gone from the dashboard's listener too.
func TestPurgeSeesPrivateRoute(t *testing.T) {
	etc, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	must(t, os.MkdirAll(filepath.Join(etc, "caddy"), 0755))
	p := PurgePreview{}
	p.ID, p.Domain = "11111111-1111-4111-8111-111111111111", privateName
	for text, routed := range map[string]bool{"https://" + privateName + ":9443 {\n}\n": true, "https://site-00000000.localhost:9443 {\n}\n": false} {
		must(t, os.WriteFile(filepath.Join(etc, "caddy", "Caddyfile"), []byte(text), 0644))
		if err = p.routes(etc); (err != nil) != routed || routed && err.Error() != "hostname still routed" {
			t.Fatal(text, err)
		}
	}
}
