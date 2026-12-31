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
)

const startServer = `["node","server.js"]`

func nodeSpec(domain string) site.Spec {
	return site.Spec{Type: "node", Domain: domain, Health: "/", Port: 3000}
}

func TestNodeFilesUpgrade(t *testing.T) {
	s, path, old := setupFixture(t, 35)
	_, err := s.Register(old.ServerID, nodeSpec("before.test"))
	workerCheck(t, err)
	before36, err := s.Site("before.test")
	workerCheck(t, err)
	shop := earlierSite(t, s, old.ServerID, "shop.test")
	fillCI(t, s, shop, strings.Repeat("1", 64))
	shop, err = s.Site("shop.test")
	workerCheck(t, err)
	before := inventoryRows(t, s.db)
	archive := uuid.NewString()
	workerCheck(t, s.UpgradeNodeFilesSchema(t.Context(), archive))
	checkNodeVersion(t, s.db, 36)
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
	for key, ddl := range before.objects {
		if after.objects[key] != ddl {
			t.Fatal(key)
		}
	}
	if len(after.tables) != len(before.tables)+2 || len(after.tables["release_start"])+len(after.tables["node_clients"]) != 0 {
		t.Fatal("unexpected or filled tables")
	}
	workerCheck(t, s.UpgradeNodeFilesSchema(t.Context(), ""))
	if !reflect.DeepEqual(after, inventoryRows(t, s.db)) {
		t.Fatal("repeat changed inventory")
	}
	if err := s.UpgradeProtectionSchema(t.Context(), archive); err == nil {
		t.Fatal("implicit downgrade")
	}
	for _, want := range []site.Site{shop, before36} {
		if got, err := s.Site(want.Domain); err != nil || !got.Equal(want) {
			t.Fatal("a site changed", err)
		}
	}
	// Only a new Node.js site gets the new addresses. A copy does as its site.
	next, err := s.Register(old.ServerID, nodeSpec("next.test"))
	workerCheck(t, err)
	copied, err := s.RegisterStaging(next, "copy.next.test")
	workerCheck(t, err)
	oldCopy, err := s.RegisterStaging(before36, "copy.before.test")
	workerCheck(t, err)
	php, err := s.Register(old.ServerID, site.Spec{Type: "php", Domain: "php.test", Health: "/", Port: 8080})
	workerCheck(t, err)
	if !next.NodeClients || !copied.NodeClients || oldCopy.NodeClients || php.NodeClients {
		t.Fatal("wrong sites get the addresses for Node.js")
	}
	source := next
	source.NodeClients = false
	workerCheck(t, s.importClients(next, source))
	if got, err := s.Site("next.test"); err != nil || got.NodeClients {
		t.Fatal("a restored site changed its addresses", err)
	}
	workerCheck(t, s.Close())
	db, err := Open(path, true)
	workerCheck(t, err)
	defer db.Close()
	_, err = retirementSchema(t.Context(), inspect.Queries(db.db), 36)
	workerCheck(t, err)
}

func TestNodeFilesUpgradeRefusals(t *testing.T) {
	for mode, q := range map[string]string{
		"wrong layout": "ALTER TABLE visitor_names ADD COLUMN experimental TEXT",
		"foreign keys": "PRAGMA foreign_keys=OFF",
		"newer":        "PRAGMA user_version=37",
		"only number":  "PRAGMA user_version=36",
		"unfinished":   "UPDATE jobs SET finished_at=NULL",
		"old":          "PRAGMA user_version=34",
		"no archive":   "",
	} {
		t.Run(mode, func(t *testing.T) {
			s, _, _ := setupFixture(t, 35)
			archive := uuid.NewString()
			if q == "" {
				archive = ""
			} else {
				_, err := s.db.Exec(q)
				workerCheck(t, err)
			}
			before := inventoryRows(t, s.db)
			if err := s.UpgradeNodeFilesSchema(t.Context(), archive); err == nil || !reflect.DeepEqual(before, inventoryRows(t, s.db)) {
				t.Fatal(err)
			}
		})
	}
}

// An older inventory has no place for the names of a new Node.js site.
func TestOldInventoryRefusesNodeClients(t *testing.T) {
	s, _, old := setupFixture(t, 35)
	item, err := s.Register(old.ServerID, nodeSpec("node.test"))
	workerCheck(t, err)
	source := item
	workerCheck(t, s.importClients(item, source))
	source.NodeClients = true
	if err = s.importClients(item, source); !errors.Is(err, site.NodeUpgrade) || !strings.Contains(err.Error(), "--to=36 first") {
		t.Fatal(err)
	}
}

func TestNodeFilesUpgradeCrash(t *testing.T) {
	if path := os.Getenv("KS_TEST_NODE_FILES_MIGRATION"); path != "" {
		db, err := Open(path, false)
		workerCheck(t, err)
		workerCheck(t, db.upgradeAdditive(t.Context(), NodeFilesSchemaVersion, uuid.NewString(), func(_ *sql.Tx, phase string) error {
			if phase == os.Getenv("KS_TEST_NODE_FILES_PHASE") {
				return syscall.Kill(os.Getpid(), syscall.SIGKILL)
			}
			return nil
		}))
		t.Fatal("missed kill")
	}
	for _, point := range []string{"schema", "before commit", "after commit"} {
		t.Run(point, func(t *testing.T) {
			s, path, _ := setupFixture(t, 35)
			before := inventoryRows(t, s.db)
			workerCheck(t, s.Close())
			cmd := exec.Command(os.Args[0], "-test.run=^TestNodeFilesUpgradeCrash$")
			cmd.Env = append(os.Environ(), "KS_TEST_NODE_FILES_MIGRATION="+path, "KS_TEST_NODE_FILES_PHASE="+point)
			out, err := cmd.CombinedOutput()
			if err == nil || cmd.ProcessState.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
				t.Fatal(err, string(out))
			}
			db, err := Open(path, false)
			workerCheck(t, err)
			defer db.Close()
			if point == "after commit" {
				checkNodeVersion(t, db.db, 36)
				return
			}
			checkNodeVersion(t, db.db, 35)
			if !reflect.DeepEqual(before, inventoryRows(t, db.db)) {
				t.Fatal("partial upgrade")
			}
		})
	}
}

// Each type accepts exactly the versions from files that it can run.
func TestTreeByType(t *testing.T) {
	good := site.Tree{Files: strings.Repeat("a", 64), Folders: "[]", Origin: "zip", Start: startServer}
	with := func(f func(*site.Tree)) site.Tree { v := good; f(&v); return v }
	for name, c := range map[string]struct {
		kind, folder string
		tree         site.Tree
		want         error // nil for any error if bad is set.
		bad          bool
	}{
		"node":                 {"node", "", good, nil, false},
		"node in a folder":     {"node", "apps/api", good, nil, false},
		"node from CI":         {"node", "", with(func(t *site.Tree) { t.Origin = "ci" }), nil, false},
		"node from GitHub":     {"node", "", with(func(t *site.Tree) { t.Origin = "github" }), nil, true},
		"node without a start": {"node", "", with(func(t *site.Tree) { t.Start = "" }), site.StartRequired, true},
		"node with npm":        {"node", "", with(func(t *site.Tree) { t.Start = `["npm","start"]` }), site.StartPackage, true},
		"node with PHP":        {"node", "", with(func(t *site.Tree) { t.PHP = "{}" }), nil, true},
		"php":                  {"php", "public", with(func(t *site.Tree) { t.Start = "" }), nil, false},
		"php with a start":     {"php", "public", good, nil, true},
		"php without a folder": {"php", "", with(func(t *site.Tree) { t.Start = "" }), site.FilesType, true},
		"go":                   {"go", "", with(func(t *site.Tree) { t.Start = `["./api"]` }), nil, false},
		"go from GitHub":       {"go", "", with(func(t *site.Tree) { t.Start, t.Origin = `["./api"]`, "github" }), nil, true},
		"go without a start":   {"go", "", with(func(t *site.Tree) { t.Start = "" }), site.StartRequired, true},
		"python":               {"python", "", with(func(t *site.Tree) { t.Start = `["gunicorn","app:app"]` }), nil, false},
		"python from GitHub":   {"python", "", with(func(t *site.Tree) { t.Start, t.Origin = `["gunicorn","app:app"]`, "github" }), nil, false},
		"python with pip":      {"python", "", with(func(t *site.Tree) { t.Start = `["pip","install","x"]` }), nil, true},
		"python with PHP":      {"python", "", with(func(t *site.Tree) { t.Start, t.PHP = `["gunicorn","app:app"]`, "{}" }), nil, true},
		"docker":               {"docker", "", good, site.FilesType, true},
		"static":               {"static", "", good, site.FilesType, true},
	} {
		err := validTree(site.Site{Spec: site.Spec{Type: c.kind}}, site.Candidate{Folder: c.folder, Tree: c.tree})
		if (err != nil) != c.bad || c.want != nil && !errors.Is(err, c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestNodeVersionFromFiles(t *testing.T) {
	image := "registry.test/node@sha256:" + strings.Repeat("a", 64)
	begin := func(t *testing.T, schema int) (*Store, site.Site, site.Candidate, error) {
		s, _, old := setupFixture(t, schema)
		item, err := s.Register(old.ServerID, nodeSpec("node.test"))
		workerCheck(t, err)
		workerCheck(t, s.Authorize(item, "registry.test/node"))
		item, err = s.Site("node.test")
		workerCheck(t, err)
		c, err := s.beginCandidate(item, site.Release{Image: image, Tree: site.Tree{Files: treeA, Folders: "[]", Origin: "zip", Start: startServer}}, 0, "", "", "", nil)
		return s, item, c, err
	}
	if _, _, _, err := begin(t, 35); !errors.Is(err, site.NodeUpgrade) {
		t.Fatal("an older inventory took a Node.js build", err)
	}
	s, item, c, err := begin(t, 36)
	workerCheck(t, err)
	got, err := s.Site("node.test")
	if err != nil || got.Candidate.Tree.Start != startServer || got.Candidate.ID != c.ID {
		t.Fatal("the start command was not saved", got.Candidate.Tree, err)
	}
	records, err := s.BackupRecords(t.Context(), item)
	if err != nil || len(records["release_start"]) != 1 || records["release_start"][0]["command"] != startServer {
		t.Fatal("a backup lost the start command", records["release_start"], err)
	}
	// Its program listens where Keelstead asks, so nobody may set the address.
	running := got
	running.Active, running.Candidate = got.Candidate, site.Candidate{}
	for _, name := range []string{"PORT", "HOST", "HOSTNAME"} {
		if _, err = s.ChangeSettings(running, nil, map[string]site.Setting{name: {Value: "1"}}); !errors.Is(err, site.FilesSetting) {
			t.Fatal("saved", name, err)
		}
	}
	// A row that does not fit is an error and never a version without a command.
	for _, q := range []string{"UPDATE release_start SET command='[\"npm\",\"start\"]'", "DELETE FROM release_start"} {
		_, err = s.db.Exec(q)
		workerCheck(t, err)
		if _, err = s.Site("node.test"); err == nil {
			t.Fatal("accepted", q)
		}
	}
	if err = s.CanSaveFiles(item); err != nil {
		t.Fatal(err)
	}
	if err = takesFiles(item); !errors.Is(err, site.FilesType) {
		t.Fatal("a Node.js site took a repository", err)
	}
}
