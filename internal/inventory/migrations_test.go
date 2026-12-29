// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"bytes"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/vault"
)

func TestMigrationIdentity(t *testing.T) {
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	path := t.TempDir() + "/inventory"
	must(os.WriteFile(path, nil, 0600))
	db, err := Open(path, false)
	must(err)
	defer db.Close()
	must(createFirst(db, "ubuntu", "test", ""))
	h, err := db.Server()
	must(err)
	key := vault.Generate()
	a, err := db.Register(h.ID, site.Spec{Domain: "a.test", Type: "go", Port: 8080, Health: "/"})
	must(err)
	b, err := db.RegisterStaging(a, "b.test")
	must(err)
	const repo = "ghcr.io/example/app"
	image := repo + "@sha256:" + strings.Repeat("a", 64)
	args := []string{"tool", "private-fixture-arg"}
	passwords := map[string]bool{}
	roles := map[string]bool{}
	for _, s := range []site.Site{a, b} {
		must(db.Authorize(s, repo))
		s.Database, err = db.PlanDatabase(s, "app", key)
		must(err)
		retry, e := db.PlanDatabase(s, "app", key)
		must(e)
		if retry != s.Database {
			t.Fatal("changed database on retry")
		}
		for _, migration := range []bool{true, false} {
			role := s.Database.Role(migration)
			pw, e := db.Password(key, s, migration)
			must(e)
			if roles[role] || passwords[pw] || pw == "" {
				t.Fatal("shared role or password")
			}
			roles[role], passwords[pw] = true, true
			if s.EnvironmentName == "staging" {
				other := s
				other.EnvironmentName = "production"
				if _, e = db.Password(key, other, migration); e == nil {
					t.Fatal("wrong credential scope")
				}
			}
		}
		must(db.FinishDatabase(s))
		s, err = db.Site(s.Domain)
		must(err)
		begin := func(name string, argv []string) (string, error) {
			return db.BeginMigration(s, name, site.Candidate{Image: image}, s.Config, key, argv, false)
		}
		id, err := begin("first", args)
		must(err)
		must(db.FinishCommand(id, 0))
		if _, err = begin("first", args); !errors.Is(err, ErrApplied) {
			t.Fatal(err)
		}
		if _, err = begin("first", []string{"changed"}); err == nil || errors.Is(err, ErrApplied) {
			t.Fatal("missed conflict")
		}
		if _, err = db.BeginMigration(s, "first", site.Candidate{Image: repo + "@sha256:" + strings.Repeat("b", 64)}, s.Config, key, args, false); err == nil || errors.Is(err, ErrApplied) {
			t.Fatal("changed digest accepted")
		}
		id, err = begin("second", args)
		must(err)
		must(db.FinishCommand(id, -1))
		if _, err = begin("third", args); err == nil {
			t.Fatal("ignored uncertain outcome")
		}
		history, err := db.Migrations(s.ID)
		must(err)
		if len(history) != 2 || history[1].Step != "exit-0" || history[1].Image != image || history[0].Database != s.Database.ID {
			t.Fatal(history)
		}
		legacy, e := db.BeginCommand(s, true)
		must(e)
		must(db.FinishCommand(legacy, 0))
		if _, err = begin("legacy-review", args); err == nil {
			t.Fatal("legacy state treated as verified")
		}
		reviewed, e := db.BeginMigration(s, "new-reviewed", site.Candidate{Image: image}, s.Config, key, args, true)
		must(e)
		must(db.FinishCommand(reviewed, 23))
		if _, e = db.BeginMigration(s, "new-reviewed", site.Candidate{Image: image}, s.Config, key, args, true); e == nil {
			t.Fatal("replayed previous failure")
		}
	}
	// Rebuilding the environment references must retain completed migration
	// identities, encrypted database credentials and both sets of role grants.
	source, err := db.Register(h.ID, site.Spec{Domain: "static.test", Type: "static", Health: "/"})
	must(err)
	_, err = db.StageArtifact(source, site.Candidate{Digest: strings.Repeat("b", 64), IndexHash: strings.Repeat("c", 64)})
	must(err)
	source, err = db.Site(source.Domain)
	must(err)
	route, err := db.BeginRoute(source, "local", "site.activate")
	must(err)
	must(db.CommitRoute(route))
	must(db.FinishRoute(route.ID, true))
	source, err = db.Site(source.Domain)
	must(err)
	base, err := db.CloneBaseline(source, "copy.test", 1, "")
	must(err)
	before := map[string][]Migration{}
	for _, prior := range []site.Site{a, b} {
		before[prior.ID], err = db.Migrations(prior.ID)
		must(err)
	}
	_, err = db.AllocateStaging(source, base.Target, base.ID)
	must(err)
	for _, prior := range []site.Site{a, b} {
		current, e := db.Site(prior.Domain)
		must(e)
		history, e := db.Migrations(current.ID)
		must(e)
		if !slices.Equal(history, before[prior.ID]) || current.ApplicationID != a.ID {
			t.Fatal("lost migration or environment identity")
		}
		for _, migration := range []bool{true, false} {
			_, e = db.Password(key, current, migration)
			must(e)
		}
		if _, e = db.BeginMigration(current, "first", site.Candidate{Image: image}, current.Config, key, args, false); !errors.Is(e, ErrApplied) {
			t.Fatal("lost completed migration", e)
		}
	}
	var violations int
	must(db.db.QueryRow("SELECT count(*) FROM pragma_foreign_key_check").Scan(&violations))
	if violations != 0 {
		t.Fatal("foreign key mismatch")
	}
	data, err := os.ReadFile(path)
	must(err)
	if bytes.Contains(data, []byte(args[1])) {
		t.Fatal("persisted raw argument")
	}
}
