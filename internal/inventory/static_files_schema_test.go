// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"database/sql"
	"errors"
	"maps"
	"os"
	"os/exec"
	"reflect"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/site"
)

func staticSpec(domain string) site.Spec {
	return site.Spec{Type: "static", Domain: domain, Health: "/", SPA: true}
}

var (
	digestA, digestB = strings.Repeat("a", 64), strings.Repeat("b", 64)
	// A version as v0.5.1 records it.
	earlierFiles = site.Candidate{Digest: digestA, IndexHash: digestB}
	uploaded     = site.Static{Rule: site.UploadRule, Index: "home.html", Missing: site.MissingPage, Clean: true, Origin: "zip", Name: "site.zip", Folder: "dist"}
)

// putOnline stages a version and publishes it on the local address.
func putOnline(t *testing.T, s *Store, item site.Site, c site.Candidate) site.Site {
	t.Helper()
	_, err := s.StageArtifact(item, c)
	workerCheck(t, err)
	item, err = s.Site(item.Domain)
	workerCheck(t, err)
	p, err := s.BeginRoute(item, "local", "site.activate")
	workerCheck(t, err)
	workerCheck(t, s.CommitRoute(p))
	workerCheck(t, s.FinishRoute(p.ID, true))
	item, err = s.Site(item.Domain)
	workerCheck(t, err)
	return item
}

func TestStaticFilesUpgrade(t *testing.T) {
	s, _, old := setupFixture(t, 36)
	online, err := s.Register(old.ServerID, staticSpec("before.test"))
	workerCheck(t, err)
	online = putOnline(t, s, online, earlierFiles)
	shop := earlierSite(t, s, old.ServerID, "shop.test")
	fillCI(t, s, shop, strings.Repeat("1", 64))
	shop, err = s.Site("shop.test")
	workerCheck(t, err)
	before := inventoryRows(t, s.db)
	archive := uuid.NewString()
	workerCheck(t, s.UpgradeStaticFilesSchema(t.Context(), archive))
	checkNodeVersion(t, s.db, 37)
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
	if len(after.tables) != len(before.tables)+2 || len(after.tables["release_static"])+len(after.tables["removed_files"]) != 0 {
		t.Fatal("unexpected or filled tables")
	}
	workerCheck(t, s.UpgradeStaticFilesSchema(t.Context(), ""))
	if !reflect.DeepEqual(after, inventoryRows(t, s.db)) {
		t.Fatal("repeat changed inventory")
	}
	if err := s.UpgradeProtectionSchema(t.Context(), archive); err == nil {
		t.Fatal("implicit downgrade")
	}
	for _, want := range []site.Site{shop, online} {
		if got, err := s.Site(want.Domain); err != nil || !got.Equal(want) {
			t.Fatal("a site changed", err)
		}
	}
}

func TestStaticFilesUpgradeRefusals(t *testing.T) {
	for mode, q := range map[string]string{
		"wrong layout": "ALTER TABLE visitor_names ADD COLUMN experimental TEXT",
		"foreign keys": "PRAGMA foreign_keys=OFF",
		"newer":        "PRAGMA user_version=38",
		"only number":  "PRAGMA user_version=37",
		"unfinished":   "UPDATE jobs SET finished_at=NULL",
		"old":          "PRAGMA user_version=35",
		"no archive":   "",
	} {
		t.Run(mode, func(t *testing.T) {
			s, _, _ := setupFixture(t, 36)
			archive := uuid.NewString()
			if q == "" {
				archive = ""
			} else {
				_, err := s.db.Exec(q)
				workerCheck(t, err)
			}
			before := inventoryRows(t, s.db)
			if err := s.UpgradeStaticFilesSchema(t.Context(), archive); err == nil || !reflect.DeepEqual(before, inventoryRows(t, s.db)) {
				t.Fatal(err)
			}
		})
	}
}

func TestStaticFilesUpgradeCrash(t *testing.T) {
	if path := os.Getenv("KS_TEST_STATIC_FILES_MIGRATION"); path != "" {
		db, err := Open(path, false)
		workerCheck(t, err)
		workerCheck(t, db.upgradeAdditive(t.Context(), StaticFilesSchemaVersion, uuid.NewString(), func(_ *sql.Tx, phase string) error {
			if phase == os.Getenv("KS_TEST_STATIC_FILES_PHASE") {
				return syscall.Kill(os.Getpid(), syscall.SIGKILL)
			}
			return nil
		}))
		t.Fatal("missed kill")
	}
	for _, point := range []string{"schema", "before commit", "after commit"} {
		t.Run(point, func(t *testing.T) {
			s, path, _ := setupFixture(t, 36)
			before := inventoryRows(t, s.db)
			workerCheck(t, s.Close())
			cmd := exec.Command(os.Args[0], "-test.run=^TestStaticFilesUpgradeCrash$")
			cmd.Env = append(os.Environ(), "KS_TEST_STATIC_FILES_MIGRATION="+path, "KS_TEST_STATIC_FILES_PHASE="+point)
			out, err := cmd.CombinedOutput()
			if err == nil || cmd.ProcessState.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
				t.Fatal(err, string(out))
			}
			db, err := Open(path, false)
			workerCheck(t, err)
			defer db.Close()
			if point == "after commit" {
				checkNodeVersion(t, db.db, 37)
				return
			}
			checkNodeVersion(t, db.db, 36)
			if !reflect.DeepEqual(before, inventoryRows(t, db.db)) {
				t.Fatal("partial upgrade")
			}
		})
	}
}

func retire(s *Store, item site.Site) error {
	p, err := s.BeginRetirement(item)
	if err != nil {
		return err
	}
	return s.Archive(p)
}

// Every version has its own choices, and a rollback brings the earlier ones back.
func TestStaticVersions(t *testing.T) {
	s, path, old := setupFixture(t, 37)
	item, err := s.Register(old.ServerID, staticSpec("static.test"))
	workerCheck(t, err)
	item = putOnline(t, s, item, earlierFiles)
	if item.Chosen || item.Active.Static.Chosen() || !item.SinglePage(item.Active) {
		t.Fatal("a version without choices got some", item)
	}
	next := earlierFiles
	next.Static = uploaded
	item = putOnline(t, s, item, next)
	if !item.Chosen || item.Active.Static != uploaded || item.SinglePage(item.Active) || !item.SPA {
		t.Fatal(item.Active.Static)
	}
	records, err := s.BackupRecords(t.Context(), item)
	if err != nil || len(records["release_static"]) != 1 || records["release_static"][0]["index_file"] != "home.html" {
		t.Fatal("a backup lost the choices", records["release_static"], err)
	}
	first, _, err := s.Deployment(item, 1)
	workerCheck(t, err)
	item = putOnline(t, s, item, first)
	if !item.Chosen || item.Active.Static.Chosen() || !item.SinglePage(item.Active) {
		t.Fatal("a rollback kept the later choices", item.Active.Static)
	}
	item, err = s.Site(item.Domain)
	workerCheck(t, err)
	// Two index files of one folder are two facts, also for a retired site.
	workerCheck(t, retire(s, item))
	p, err := PreviewRetired(t.Context(), path, item.ID)
	workerCheck(t, err)
	if keys := slices.Sorted(maps.Keys(p.Static[digestA])); !slices.Equal(keys, []string{"", "?home.html"}) {
		t.Fatal(keys)
	}
	if folder, name := IndexPlace("de?home.html"); folder != "de" || name != "home.html" {
		t.Fatal(folder, name)
	}
	if folder, name := IndexPlace("de"); folder != "de" || name != "index.html" {
		t.Fatal(folder, name)
	}
}

func TestStaticVersionRefusals(t *testing.T) {
	begin := func(schema int, kind string) (*Store, site.Site) {
		s, _, old := setupFixture(t, schema)
		spec := staticSpec("static.test")
		if spec.Type = kind; kind != "static" {
			spec.SPA = false
		}
		item, err := s.Register(old.ServerID, spec)
		workerCheck(t, err)
		return s, item
	}
	with := func(f func(*site.Candidate)) site.Candidate {
		c := earlierFiles
		c.Static = uploaded
		f(&c)
		return c
	}
	s, item := begin(36, "static")
	before := inventoryRows(t, s.db)
	for _, err := range []error{s.CheckFolder(item, with(func(*site.Candidate) {})), func() error {
		_, err := s.StageArtifact(item, with(func(*site.Candidate) {}))
		return err
	}(), s.RecordRemoved(item, digestA)} {
		if !errors.Is(err, site.StaticUpgrade) || !strings.Contains(err.Error(), "--to=37 first") {
			t.Fatal("an older inventory took choices", err)
		}
	}
	if !reflect.DeepEqual(before, inventoryRows(t, s.db)) {
		t.Fatal("a refusal changed the inventory")
	}
	s, item = begin(37, "static")
	before = inventoryRows(t, s.db)
	for name, c := range map[string]struct {
		c    site.Candidate
		want error
	}{
		"folder":     {with(func(c *site.Candidate) { c.Folder = "dist" }), site.StaticFolder},
		"index":      {with(func(c *site.Candidate) { c.Static.Index = "a/b.html" }), site.StaticIndex},
		"both pages": {with(func(c *site.Candidate) { c.Static.SPA = true }), nil},
		"rule":       {with(func(c *site.Candidate) { c.Static.Rule = "" }), nil},
	} {
		if _, err := s.StageArtifact(item, c.c); err == nil || c.want != nil && !errors.Is(err, c.want) {
			t.Error(name, err)
		}
	}
	if !reflect.DeepEqual(before, inventoryRows(t, s.db)) {
		t.Fatal("a refusal changed the inventory")
	}
	// A row that does not fit is an error, never a version without choices.
	putOnline(t, s, item, with(func(*site.Candidate) {}))
	for _, q := range []string{"UPDATE release_static SET rule='upload-9'", "UPDATE release_static SET index_file='a/b.html'"} {
		_, err := s.db.Exec(q)
		workerCheck(t, err)
		if _, err = s.Site(item.Domain); err == nil {
			t.Fatal("accepted", q)
		}
	}
	s, item = begin(37, "proxy")
	if err := s.CheckFolder(item, with(func(*site.Candidate) {})); err == nil {
		t.Fatal("a proxy took choices")
	}
}

func TestPrivateStaticSite(t *testing.T) {
	const preview = "site-0a43bd69.localhost"
	s, _, old := setupFixture(t, 37)
	item, err := s.RegisterPrivate(old.ServerID, staticSpec(preview))
	workerCheck(t, err)
	if got, err := s.Site(preview); err != nil || !got.Private || got.ID != item.ID {
		t.Fatal(got, err)
	}
	if _, err = s.RegisterPrivate(old.ServerID, site.Spec{Type: "proxy", Domain: "site-0a43bd70.localhost", Health: "/"}); !errors.Is(err, site.OriginUpgrade) {
		t.Fatal("a private proxy", err)
	}
	s, _, old = setupFixture(t, 36)
	if _, err = s.RegisterPrivate(old.ServerID, staticSpec(preview)); !errors.Is(err, site.StaticUpgrade) {
		t.Fatal(err)
	}
}

// Only what no version needs can be recorded as removed, and files that come
// back are there again.
func TestRemovedFiles(t *testing.T) {
	s, path, old := setupFixture(t, 37)
	item, err := s.Register(old.ServerID, staticSpec("static.test"))
	workerCheck(t, err)
	version := func(digest string) site.Candidate {
		return site.Candidate{Digest: digest, IndexHash: digestB, Static: uploaded}
	}
	c, d := strings.Repeat("c", 64), strings.Repeat("d", 64)
	item = putOnline(t, s, item, version(digestA))
	item = putOnline(t, s, item, version(c))
	_, err = s.StageArtifact(item, version(d))
	workerCheck(t, err)
	for _, digest := range []string{c, d, digestB, "x"} { // Online, waiting, unknown, invalid.
		if err = s.RecordRemoved(item, digest); err == nil {
			t.Error("removed", digest)
		}
	}
	workerCheck(t, s.RecordRemoved(item, digestA))
	workerCheck(t, s.RecordRemoved(item, digestA))
	removed := func() []string {
		list, err := s.RemovedFiles(t.Context(), item)
		workerCheck(t, err)
		return list
	}
	if got := removed(); !slices.Equal(got, []string{digestA}) {
		t.Fatal(got)
	}
	if list, err := s.RecordedFiles(t.Context(), item); err != nil || !slices.Equal(slices.Sorted(slices.Values(list)), []string{c, d}) {
		t.Fatal(list, err)
	}
	records, err := s.BackupRecords(t.Context(), item)
	if err != nil || len(records["removed_files"]) != 1 {
		t.Fatal(records["removed_files"], err)
	}
	item, err = s.Site(item.Domain)
	workerCheck(t, err)
	workerCheck(t, s.DiscardArtifact(item))
	workerCheck(t, retire(s, item))
	p, err := PreviewRetired(t.Context(), path, item.ID)
	workerCheck(t, err)
	if _, found := p.Static[digestA]; found || len(p.Static) != 2 {
		t.Fatal("a retired site expects removed files", p.Static)
	}
	other, err := s.Register(old.ServerID, staticSpec("other.test"))
	workerCheck(t, err)
	other = putOnline(t, s, other, version(digestA))
	other = putOnline(t, s, other, version(c))
	item = other
	workerCheck(t, s.RecordRemoved(other, digestA))
	putOnline(t, s, other, version(digestA))
	if got := removed(); len(got) != 0 {
		t.Fatal("files that came back still count as removed", got)
	}
}
