// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/vault"
)

func TestMigrationReconciliation(t *testing.T) {
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	path := t.TempDir() + "/state"
	must(os.WriteFile(path, nil, 0600))
	db, err := Open(path, false)
	must(err)
	defer db.Close()
	must(createFirst(db, "ubuntu", "test", ""))
	h, err := db.Server()
	must(err)
	key := vault.Generate()
	const repo = "ghcr.io/example/app"
	image := repo + "@sha256:" + strings.Repeat("b", 64)
	setup := func(s site.Site, e error) site.Site {
		must(e)
		must(db.Authorize(s, repo))
		s.Database, e = db.PlanDatabase(s, "app", key)
		must(e)
		must(db.FinishDatabase(s))
		s, e = db.Site(s.Domain)
		must(e)
		s.Active = site.Candidate{Image: image, Config: s.Config}
		return s
	}
	prod := setup(db.Register(h.ID, site.Spec{Type: "php", Domain: "live.test", Health: "/", Port: 8080}))
	stage := setup(db.RegisterStaging(prod, "stage.test"))
	args := []string{"app", "migrate", "one"}
	begin := func(s site.Site, id string, argv []string) string {
		job, e := db.BeginMigration(s, id, site.Candidate{Image: image}, s.Config, key, argv, false)
		must(e)
		return job
	}
	job := begin(stage, "one", args)
	if db.ReviewMigration(stage, job, "applied") == nil {
		t.Fatal("reviewed running command")
	}
	must(db.FinishCommand(job, 0))
	if db.ReviewMigration(stage, job, "not-applied") == nil {
		t.Fatal("overrode success")
	}
	p, err := db.ReconcileMigrations(prod, stage)
	must(err)
	if len(p.Pending) != 1 || p.MatchCommands(key, nil) == nil || p.MatchCommands(key, [][]string{{"different"}}) == nil {
		t.Fatal("invalid pending batch")
	}
	must(p.MatchCommands(key, [][]string{args}))
	prodJob := begin(prod, "one", args)
	must(db.FinishCommand(prodJob, -1))
	if _, err = db.ReconcileMigrations(prod, stage); err == nil {
		t.Fatal("uncertain production accepted")
	}
	if db.ReviewMigration(stage, prodJob, "applied") == nil {
		t.Fatal("wrong target")
	}
	must(db.ReviewMigration(prod, prodJob, "applied"))
	must(db.ReviewMigration(prod, prodJob, "applied"))
	if db.ReviewMigration(prod, prodJob, "not-applied") == nil {
		t.Fatal("changed decision")
	}
	if _, err = db.BeginMigration(prod, "one", site.Candidate{Image: image}, prod.Config, key, args, false); !errors.Is(err, ErrApplied) {
		t.Fatal(err)
	}
	p, err = db.ReconcileMigrations(prod, stage)
	must(err)
	if len(p.Pending) != 0 || len(p.Applied) != 1 || p.Production[0].Step != "uncertain" {
		t.Fatal("lost evidence")
	}
	legacy, err := db.BeginCommand(prod, true)
	must(err)
	must(db.FinishCommand(legacy, 0))
	if _, err = db.ReconcileMigrations(prod, stage); err == nil || db.ReviewMigration(prod, legacy, "applied") == nil {
		t.Fatal("legacy trusted")
	}
	must(db.ReviewMigration(prod, legacy, "historical"))
	fail := begin(prod, "bad", args)
	must(db.FinishCommand(fail, 5))
	must(db.ReviewMigration(prod, fail, "not-applied"))
	if _, err = db.BeginMigration(prod, "bad", site.Candidate{Image: image}, prod.Config, key, args, true); err == nil {
		t.Fatal("reused ID")
	}
	args2 := []string{"app", "migrate", "two"}
	must(db.FinishCommand(begin(stage, "two", args2), 0))
	must(db.FinishCommand(begin(stage, "three", args), 0))
	p, err = db.ReconcileMigrations(prod, stage)
	must(err)
	must(p.MatchCommands(key, [][]string{args2, args}))
	if p.MatchCommands(key, [][]string{args, args2}) == nil {
		t.Fatal("batch reordered")
	}
	stage.Active.Config++
	if _, err = db.ReconcileMigrations(prod, stage); err == nil {
		t.Fatal("stale settings")
	}
	stage.Active.Config--
	must(db.FinishCommand(begin(prod, "three", args), 0))
	if _, err = db.ReconcileMigrations(prod, stage); err == nil {
		t.Fatal("out of order")
	}
	must(db.FinishCommand(begin(prod, "two", args), 0))
	if _, err = db.ReconcileMigrations(prod, stage); err == nil || !strings.Contains(err.Error(), "conflicting") {
		t.Fatal("missed fingerprint conflict", err)
	}
}
