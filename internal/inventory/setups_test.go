// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"database/sql"
	"errors"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"syscall"
	"testing"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/inspect"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/testutil"
)

var setupTables = []string{"release_details", "private_sites", "address_changes", "planned_changes", "planned_stages"}

func setupFixture(t *testing.T, version int) (*Store, string, site.Site) {
	t.Helper()
	s, path, old := folderFixture(t, 28)
	if version >= SetupSchemaVersion {
		workerCheck(t, s.UpgradeSetupSchema(t.Context(), uuid.NewString()))
	}
	if version >= DatabasesSchemaVersion {
		workerCheck(t, s.UpgradeDatabasesSchema(t.Context(), uuid.NewString()))
	}
	if version >= ServingSchemaVersion {
		workerCheck(t, s.UpgradeServingSchema(t.Context(), uuid.NewString()))
	}
	if version >= RoutingSchemaVersion {
		workerCheck(t, s.UpgradeRoutingSchema(t.Context(), uuid.NewString()))
	}
	if version >= FilesSchemaVersion {
		workerCheck(t, s.UpgradeFilesSchema(t.Context(), uuid.NewString()))
	}
	if version >= CISchemaVersion {
		workerCheck(t, s.UpgradeCISchema(t.Context(), uuid.NewString()))
	}
	if version >= ProtectionSchemaVersion {
		workerCheck(t, s.UpgradeProtectionSchema(t.Context(), uuid.NewString()))
	}
	if version >= NodeFilesSchemaVersion {
		workerCheck(t, s.UpgradeNodeFilesSchema(t.Context(), uuid.NewString()))
	}
	if version >= StaticFilesSchemaVersion {
		workerCheck(t, s.UpgradeStaticFilesSchema(t.Context(), uuid.NewString()))
	}
	if version >= TypesSchemaVersion {
		workerCheck(t, s.UpgradeTypesSchema(t.Context(), uuid.NewString()))
	}
	if version >= AppsSchemaVersion {
		workerCheck(t, s.UpgradeAppsSchema(t.Context(), uuid.NewString()))
	}
	if version >= ServerSchemaVersion {
		workerCheck(t, s.UpgradeServerSchema(t.Context(), uuid.NewString()))
	}
	return s, path, old
}

func TestSetupUpgrade(t *testing.T) {
	s, path, old := setupFixture(t, 28)
	_, err := s.Register(old.ServerID, site.Spec{Type: "php", Domain: "shop.test", Health: "/up", Port: 8080})
	workerCheck(t, err)
	before := inventoryRows(t, s.db)
	archive := uuid.NewString()
	workerCheck(t, s.UpgradeSetupSchema(t.Context(), archive))
	checkNodeVersion(t, s.db, 29)
	after := inventoryRows(t, s.db)
	for name, rows := range before.tables {
		if name == "purge_audit" {
			if n := len(after.tables[name]); n != len(rows)+1 || !reflect.DeepEqual(rows, after.tables[name][:n-1]) {
				t.Fatal("audit history changed")
			}
			continue
		}
		if !reflect.DeepEqual(rows, after.tables[name]) {
			t.Fatal(name)
		}
	}
	for key, ddl := range before.objects {
		if after.objects[key] != ddl {
			t.Fatal(key)
		}
	}
	if len(after.tables) != len(before.tables)+len(setupTables) {
		t.Fatal("unexpected tables", len(after.tables)-len(before.tables))
	}
	for _, name := range setupTables {
		if rows, ok := after.tables[name]; !ok || len(rows) != 0 {
			t.Fatal("missing or backfilled", name)
		}
	}
	workerCheck(t, s.UpgradeSetupSchema(t.Context(), ""))
	if !reflect.DeepEqual(after, inventoryRows(t, s.db)) {
		t.Fatal("repeat changed inventory")
	}
	if err = s.UpgradeFolderSchema(t.Context(), archive); err == nil || !reflect.DeepEqual(after, inventoryRows(t, s.db)) {
		t.Fatal("implicit downgrade", err)
	}
	workerCheck(t, s.Close())
	db, err := Open(path, true)
	workerCheck(t, err)
	defer db.Close()
	_, err = retirementSchema(t.Context(), inspect.Queries(db.db), 29)
	workerCheck(t, err)
	t.Run("preview", func(t *testing.T) {
		testutil.RequireInspector(t)
		_, err := PreviewRetired(t.Context(), path, old.ID)
		workerCheck(t, err)
	})
}

func TestSetupUpgradeRefusals(t *testing.T) {
	for mode, q := range map[string]string{
		"wrong layout": "ALTER TABLE release_folders ADD COLUMN experimental TEXT",
		"foreign keys": "PRAGMA foreign_keys=OFF",
		"newer":        "PRAGMA user_version=32",
		"unfinished":   "UPDATE jobs SET finished_at=NULL",
		"old":          "",
		"no archive":   "",
	} {
		t.Run(mode, func(t *testing.T) {
			var s *Store
			archive := uuid.NewString()
			if mode == "old" {
				s, _, _ = folderFixture(t, 27)
			} else {
				s, _, _ = setupFixture(t, 28)
			}
			if mode == "no archive" {
				archive = ""
			}
			if q != "" {
				_, err := s.db.Exec(q)
				workerCheck(t, err)
			}
			before := inventoryRows(t, s.db)
			if err := s.UpgradeSetupSchema(t.Context(), archive); err == nil || !reflect.DeepEqual(before, inventoryRows(t, s.db)) {
				t.Fatal(err)
			}
		})
	}
	s, path, _ := setupFixture(t, 28)
	_, err := s.db.Exec("PRAGMA user_version=29")
	workerCheck(t, err)
	workerCheck(t, s.Close())
	if db, err := Open(path, false); err == nil {
		db.Close()
		t.Fatal("trusted the version number")
	}
}

func TestSetupUpgradeCrash(t *testing.T) {
	if path := os.Getenv("KS_TEST_SETUP_MIGRATION"); path != "" {
		db, err := Open(path, false)
		workerCheck(t, err)
		workerCheck(t, db.upgradeAdditive(t.Context(), SetupSchemaVersion, uuid.NewString(), func(_ *sql.Tx, phase string) error {
			if phase == os.Getenv("KS_TEST_SETUP_PHASE") {
				return killSelf()
			}
			return nil
		}))
		t.Fatal("missed kill")
	}
	for _, point := range []string{"schema", "before commit", "after commit"} {
		t.Run(point, func(t *testing.T) {
			s, path, _ := setupFixture(t, 28)
			before := inventoryRows(t, s.db)
			workerCheck(t, s.Close())
			cmd := exec.Command(os.Args[0], "-test.run=^TestSetupUpgradeCrash$")
			cmd.Env = append(os.Environ(), "KS_TEST_SETUP_MIGRATION="+path, "KS_TEST_SETUP_PHASE="+point)
			out, err := cmd.CombinedOutput()
			if err == nil || cmd.ProcessState.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
				t.Fatal(err, string(out))
			}
			db, err := Open(path, false)
			workerCheck(t, err)
			defer db.Close()
			if point == "after commit" {
				checkNodeVersion(t, db.db, 29)
				return
			}
			checkNodeVersion(t, db.db, 28)
			if !reflect.DeepEqual(before, inventoryRows(t, db.db)) {
				t.Fatal("partial upgrade")
			}
		})
	}
}

func approvedSite(t *testing.T, s *Store, server, domain string) site.Site {
	t.Helper()
	item, err := s.Register(server, site.Spec{Type: "php", Domain: domain, Health: "/up", Port: 8080})
	workerCheck(t, err)
	workerCheck(t, s.Authorize(item, "registry.test/shop"))
	item, err = s.Site(domain)
	workerCheck(t, err)
	return item
}

// A label and the standard database names belong to one release, so that a
// rollback runs exactly what ran before.
func TestReleaseDetails(t *testing.T) {
	image := "registry.test/shop@sha256:" + strings.Repeat("a", 64)
	for _, version := range []int{28, 29} {
		s, _, old := setupFixture(t, version)
		item := approvedSite(t, s, old.ServerID, "shop.test")
		before := inventoryRows(t, s.db)
		for _, bad := range []string{" 1.0", "a\u202eb", "1.0\n", strings.Repeat("a", 129)} {
			if _, err := s.BeginRelease(item, site.Release{Image: image, Label: bad}, 0); err == nil || !reflect.DeepEqual(before, inventoryRows(t, s.db)) {
				t.Fatal(bad, err)
			}
		}
		_, err := s.BeginRelease(item, site.Release{Image: image, Label: "1.0", Names: true}, 0)
		if version == 28 {
			if !errors.Is(err, site.SetupUpgrade) || !reflect.DeepEqual(before, inventoryRows(t, s.db)) {
				t.Fatal(err)
			}
			_, err = s.BeginRelease(item, site.Release{Image: image}, 0)
			workerCheck(t, err)
			continue
		}
		workerCheck(t, err)
		item, err = s.Site(item.Domain)
		workerCheck(t, err)
		if c := item.Candidate; c.Label != "1.0" || !c.Names {
			t.Fatal(c)
		}
	}
}

// Without a label or the standard names a release leaves no row, so sites
// that existed before the upgrade keep the variables they have.
func TestPlainReleaseHasNoDetails(t *testing.T) {
	s, _, old := setupFixture(t, 29)
	item := approvedSite(t, s, old.ServerID, "shop.test")
	_, err := s.BeginCandidate(item, "registry.test/shop@sha256:"+strings.Repeat("a", 64), "", 0)
	workerCheck(t, err)
	if rows := inventoryRows(t, s.db).tables["release_details"]; len(rows) != 0 {
		t.Fatal(rows)
	}
	item, err = s.Site(item.Domain)
	workerCheck(t, err)
	if item.Candidate.Label != "" || item.Candidate.Names || item.Private {
		t.Fatal(item)
	}
}

const privateName = "site-3f9a1c20.localhost"

// A private site gets its address and its mark together, or neither.
func TestRegisterPrivateSite(t *testing.T) {
	spec := site.Spec{Type: "php", Domain: privateName, Health: "/up", Port: 8080}
	s, _, old := setupFixture(t, 28)
	before := inventoryRows(t, s.db)
	if _, err := s.RegisterPrivate(old.ServerID, spec); !errors.Is(err, site.SetupUpgrade) || !reflect.DeepEqual(before, inventoryRows(t, s.db)) {
		t.Fatal(err)
	}
	s, _, old = setupFixture(t, 29)
	before = inventoryRows(t, s.db)
	if _, err := s.Register(old.ServerID, spec); err == nil || !reflect.DeepEqual(before, inventoryRows(t, s.db)) {
		t.Fatal("registered a preview address for everyone")
	}
	for _, name := range []string{"shop.test", "shop.example.com", "site-x.localhost"} {
		public := spec
		public.Domain = name
		if _, err := s.RegisterPrivate(old.ServerID, public); err == nil || !reflect.DeepEqual(before, inventoryRows(t, s.db)) {
			t.Fatal("made a private site at", name)
		}
	}
	item, err := s.RegisterPrivate(old.ServerID, spec)
	workerCheck(t, err)
	if !item.Private || item.EnvironmentName != "production" {
		t.Fatal(item)
	}
	before = inventoryRows(t, s.db)
	if _, err = s.RegisterPrivate(old.ServerID, spec); !errors.Is(err, site.ErrConflict) || !reflect.DeepEqual(before, inventoryRows(t, s.db)) {
		t.Fatal("reused an address", err)
	}
	workerCheck(t, s.CheckManagementNames())
	_, err = s.db.Exec("DELETE FROM private_sites")
	workerCheck(t, err)
	if s.CheckManagementNames() == nil {
		t.Fatal("accepted a preview address on an ordinary site")
	}
}

func TestPrivateSiteStaysPrivate(t *testing.T) {
	s, _, old := setupFixture(t, 29)
	item, err := s.RegisterPrivate(old.ServerID, site.Spec{Type: "php", Domain: privateName, Health: "/up", Port: 8080})
	workerCheck(t, err)
	item, err = s.Site(item.Domain)
	workerCheck(t, err)
	if !item.Private {
		t.Fatal("lost private flag")
	}
	items, err := s.Sites()
	workerCheck(t, err)
	for _, v := range items {
		if v.Private != (v.ID == item.ID) {
			t.Fatal(v.Domain)
		}
	}
	item.Candidate = site.Candidate{ID: uuid.NewString(), Step: "ready"}
	if _, err = s.BeginRoute(item, "public", "site.activate"); !errors.Is(err, site.ErrPrivate) {
		t.Fatal("published a private site", err)
	}
	item.Recovery, item.Revision, item.Mode, item.Stopped = true, 1, "local", true
	if _, err = s.CutoverTarget(item); !errors.Is(err, site.ErrPrivate) {
		t.Fatal("cut over a private site", err)
	}
}
