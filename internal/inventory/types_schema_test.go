// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"database/sql"
	"errors"
	"os"
	"os/exec"
	"reflect"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/inspect"
	"github.com/keelstead/keelstead/internal/site"
)

func pythonSpec(domain string) site.Spec {
	return site.Spec{Type: "python", Domain: domain, Health: "/", Port: 8000}
}

// typesFixture has a site of every type that schema 37 knows.
func typesFixture(t *testing.T) (*Store, string, site.Site) {
	t.Helper()
	s, path, old := setupFixture(t, 37)
	for _, spec := range []site.Spec{staticSpec("static.test"), nodeSpec("node.test"), {Type: "go", Domain: "go.test", Health: "/", Port: 8080},
		{Type: "proxy", Domain: "proxy.test", Health: "/"}, {Type: "docker", Domain: "docker.test", Health: "/", Port: 80}} {
		_, err := s.Register(old.ServerID, spec)
		workerCheck(t, err)
	}
	fillCI(t, s, earlierSite(t, s, old.ServerID, "shop.test"), strings.Repeat("1", 64))
	return s, path, old
}

func TestTypesUpgrade(t *testing.T) {
	s, path, old := typesFixture(t)
	sites, err := s.Sites()
	workerCheck(t, err)
	if _, err = s.Register(old.ServerID, pythonSpec("early.test")); !errors.Is(err, site.PythonUpgrade) || !strings.Contains(err.Error(), "--to=38 first") {
		t.Fatal(err)
	}
	before, archive := inventoryRows(t, s.db), uuid.NewString()
	workerCheck(t, s.UpgradeTypesSchema(t.Context(), archive))
	checkNodeVersion(t, s.db, 38)
	after := inventoryRows(t, s.db)
	for name, rows := range before.tables {
		got := after.tables[name]
		if name == "purge_audit" {
			got = got[:len(got)-1]
		}
		if !reflect.DeepEqual(rows, got) {
			t.Fatal(name)
		}
	}
	const table = "table/sites/sites"
	before.objects[table] = strings.Replace(before.objects[table], "'proxy','node')", "'proxy','node','python')", 1)
	for key, ddl := range before.objects {
		if after.objects[key] != ddl {
			t.Fatal(key, after.objects[key])
		}
	}
	if len(after.tables) != len(before.tables)+2 || len(after.tables["go_clients"])+len(after.tables["package_groups"]) != 0 {
		t.Fatal("unexpected or filled tables")
	}
	workerCheck(t, s.UpgradeTypesSchema(t.Context(), ""))
	if !reflect.DeepEqual(after, inventoryRows(t, s.db)) {
		t.Fatal("repeat changed inventory")
	}
	if err = s.UpgradeStaticFilesSchema(t.Context(), archive); err == nil {
		t.Fatal("implicit downgrade")
	}
	if got, e := s.Sites(); e != nil || !reflect.DeepEqual(sites, got) {
		t.Fatal("a site changed", e)
	}
	// The rebuild turned both settings of the connection back.
	if _, err = s.db.Exec("INSERT INTO go_clients VALUES('missing')"); err == nil {
		t.Fatal("foreign keys disabled")
	}
	var legacy bool
	workerCheck(t, s.db.QueryRow("PRAGMA legacy_alter_table").Scan(&legacy))
	if legacy {
		t.Fatal("legacy renames stayed on")
	}
	item, err := s.Register(old.ServerID, pythonSpec("python.test"))
	workerCheck(t, err)
	if copied, e := s.RegisterStaging(item, "copy.python.test"); e != nil || copied.Type != "python" {
		t.Fatal(copied.Type, e)
	}
	if _, err = s.db.Exec("INSERT INTO sites(id,server_id,domain,health,type,port) SELECT 'new',id,'new.test','/','ruby',8080 FROM server"); err == nil || !strings.Contains(err.Error(), "CHECK") {
		t.Fatal("unknown type", err)
	}
	workerCheck(t, s.Close())
	db, err := Open(path, true)
	workerCheck(t, err)
	defer db.Close()
	_, err = retirementSchema(t.Context(), inspect.Queries(db.db), 38)
	workerCheck(t, err)
}

func TestTypesUpgradeRefusals(t *testing.T) {
	for mode, q := range map[string]string{
		"wrong layout": "ALTER TABLE release_static ADD COLUMN experimental TEXT",
		"foreign keys": "PRAGMA foreign_keys=OFF; INSERT INTO node_clients VALUES('missing'); PRAGMA foreign_keys=ON",
		"newer":        "PRAGMA user_version=39",
		"only number":  "PRAGMA user_version=38",
		"unfinished":   "UPDATE jobs SET finished_at=NULL",
		"old":          "PRAGMA user_version=36",
		"no archive":   "",
	} {
		t.Run(mode, func(t *testing.T) {
			s, _, _ := setupFixture(t, 37)
			archive := uuid.NewString()
			if q == "" {
				archive = ""
			} else {
				_, err := s.db.Exec(q)
				workerCheck(t, err)
			}
			before := inventoryRows(t, s.db)
			if err := s.UpgradeTypesSchema(t.Context(), archive); err == nil || !reflect.DeepEqual(before, inventoryRows(t, s.db)) {
				t.Fatal(err)
			}
			if _, err := s.db.Exec("INSERT INTO node_clients VALUES('another')"); err == nil {
				t.Fatal("foreign keys stayed off")
			}
		})
	}
}

func TestTypesUpgradeCrash(t *testing.T) {
	if path := os.Getenv("KEELSTEAD_TEST_TYPES_DB"); path != "" {
		db, err := Open(path, false)
		workerCheck(t, err)
		workerCheck(t, db.upgradeAdditive(t.Context(), TypesSchemaVersion, uuid.NewString(), func(_ *sql.Tx, phase string) error {
			if phase == os.Getenv("KEELSTEAD_TEST_KILL") {
				return killSelf()
			}
			return nil
		}))
		t.Fatal("not killed")
	}
	for _, point := range []string{"schema", "before commit", "after commit"} {
		t.Run(point, func(t *testing.T) {
			s, path, _ := typesFixture(t)
			before := inventoryRows(t, s.db)
			workerCheck(t, s.Close())
			cmd := exec.Command(os.Args[0], "-test.run=^TestTypesUpgradeCrash$")
			cmd.Env = append(os.Environ(), "KEELSTEAD_TEST_TYPES_DB="+path, "KEELSTEAD_TEST_KILL="+point)
			out, err := cmd.CombinedOutput()
			if err == nil || cmd.ProcessState.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
				t.Fatal(err, string(out))
			}
			db, err := Open(path, false)
			workerCheck(t, err)
			defer db.Close()
			if point == "after commit" {
				checkNodeVersion(t, db.db, 38)
				return
			}
			checkNodeVersion(t, db.db, 37)
			if !reflect.DeepEqual(before, inventoryRows(t, db.db)) {
				t.Fatal("partial upgrade")
			}
			workerCheck(t, db.UpgradeTypesSchema(t.Context(), uuid.NewString()))
			checkNodeVersion(t, db.db, 38)
		})
	}
}

func setup38(t *testing.T) (*Store, site.Site) {
	t.Helper()
	s, _, old := setupFixture(t, 38)
	return s, old
}

// Only a Go site that begins with files gets the addresses for Go. Its staging
// copy and its restored copy do as it does.
func TestGoClients(t *testing.T) {
	s, old := setup38(t)
	spec := func(domain string) site.Spec { return site.Spec{Domain: domain, Type: "go", Port: 3000, Health: "/"} }
	register := func(domain string, files bool, groups []string) site.Site {
		s.request = uuid.NewString()
		_, err := s.db.Exec("INSERT INTO request_journal(id,operation,target,state) VALUES(?,'setup',?,'started')", s.request, domain)
		workerCheck(t, err)
		c := PlannedChange{SiteID: uuid.NewString(), Kind: "setup", Options: "{}", Digest: strings.Repeat("a", 64), Files: files, Groups: groups, Stages: []PlannedStage{{Name: "register"}}}
		workerCheck(t, s.RegisterSetup(old.ServerID, spec(domain), c))
		s.request = ""
		item, err := s.Site(domain)
		workerCheck(t, err)
		return item
	}
	files, image := register("files.test", true, nil), register("image.test", false, nil)
	if !files.GoClients || files.Clients() != site.GoClients || image.GoClients || image.Clients() != site.UsualClients {
		t.Fatal(files.GoClients, image.GoClients)
	}
	for _, item := range []site.Site{files, image} {
		if uses, err := s.UsesNames(item); err != nil || !uses {
			t.Error("the setup promised the names", uses, err)
		}
	}
	// A site without a version decides with its first one.
	empty, err := s.Register(old.ServerID, spec("empty.test"))
	workerCheck(t, err)
	if uses, err := s.UsesNames(empty); err != nil || uses || empty.GoClients {
		t.Fatal(uses, err)
	}
	workerCheck(t, s.TakeClients(&empty, site.Release{Image: "a"}))
	if empty.GoClients {
		t.Fatal("an image")
	}
	from := site.Release{Tree: site.Tree{Files: strings.Repeat("a", 64)}}
	workerCheck(t, s.TakeClients(&empty, from))
	if saved, err := s.Site("empty.test"); err != nil || !saved.GoClients || !empty.GoClients {
		t.Fatal(saved.GoClients, err)
	}
	if uses, err := s.UsesNames(empty); err != nil || !uses {
		t.Fatal(uses, err)
	}
	runs := image
	runs.Active.ID = "a"
	workerCheck(t, s.TakeClients(&runs, from))
	if runs.GoClients {
		t.Fatal("a site with a version changed its names")
	}
	workerCheck(t, s.importClients(image, files))
	if got, err := s.Site("image.test"); err != nil || !got.GoClients {
		t.Fatal(got.GoClients, err)
	}
}

func TestPackageGroups(t *testing.T) {
	s, old := setup38(t)
	item, err := s.Register(old.ServerID, site.Spec{Domain: "py.test", Type: "python", Port: 3000, Health: "/"})
	workerCheck(t, err)
	for _, want := range [][]string{nil, {"production", "s3"}, {"web"}, nil} {
		workerCheck(t, saveGroups(s.db, TypesSchemaVersion, item.ID, want))
		if got, err := s.PackageGroups(item.ID); err != nil || !slices.Equal(got, want) {
			t.Fatal(got, want, err)
		}
	}
	for _, bad := range [][]string{{""}, {"a", "a"}, {"-a"}, {"a b"}, {"a;b"}, {strings.Repeat("a", 65)}, slices.Repeat([]string{"a"}, 21)} {
		if saveGroups(s.db, TypesSchemaVersion, item.ID, bad) == nil {
			t.Error(bad)
		}
	}
	if err := saveGroups(s.db, 37, item.ID, []string{"a"}); !errors.Is(err, site.PythonUpgrade) {
		t.Error(err)
	}
	workerCheck(t, saveGroups(s.db, 37, item.ID, nil))
}
