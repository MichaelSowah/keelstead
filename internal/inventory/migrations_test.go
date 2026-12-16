// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"bytes"
	"errors"
	"os"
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
	must(db.Create("ubuntu", "test", ""))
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
	for _, s := range []site.Site{a, b} {
		must(db.Authorize(s, repo))
		s.Database, err = db.PlanDatabase(s, "app", key)
		must(err)
		must(db.FinishDatabase(s))
		s, err = db.Site(s.Domain)
		must(err)
		begin := func(name string, argv []string) (string, error) {
			return db.BeginMigration(s, name, image, s.Config, key, argv, false)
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
	}
	data, err := os.ReadFile(path)
	must(err)
	if bytes.Contains(data, []byte(args[1])) {
		t.Fatal("persisted raw argument")
	}
}
