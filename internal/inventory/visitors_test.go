// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"database/sql"
	"errors"
	"fmt"
	"testing"

	"github.com/keelstead/keelstead/internal/inspect"
	"github.com/keelstead/keelstead/internal/site"
)

// A name and its hash are saved and removed as one.
func TestVisitors(t *testing.T) {
	s, _, old := setupFixture(t, 35)
	key := hostKey(t, s)
	shop, other := earlierSite(t, s, old.ServerID, "shop.test"), earlierSite(t, s, old.ServerID, "other.test")
	in := func(commit bool, run func(*sql.Tx) error) error {
		t.Helper()
		tx, err := s.db.Begin()
		workerCheck(t, err)
		defer tx.Rollback()
		if err = run(tx); err == nil && commit {
			err = tx.Commit()
		}
		return err
	}
	save := func(item site.Site, name, hash string) error {
		return in(true, func(tx *sql.Tx) error { return SaveVisitor(tx, item, key, name, []byte(hash)) })
	}
	names := func(item site.Site) (out []string) {
		t.Helper()
		list, err := s.Visitors(item.ID)
		workerCheck(t, err)
		for _, v := range list {
			if v.Changed == "" {
				t.Error("no time", v)
			}
			out = append(out, v.Name)
		}
		return out
	}
	workerCheck(t, save(other, "n0", "x"))
	for i := range MaxVisitors {
		workerCheck(t, save(shop, fmt.Sprint("n", i), "first"))
	}
	if err := save(shop, "more", "x"); !errors.Is(err, ErrVisitorLimit) {
		t.Fatal("one too many", err)
	}
	// A new password for one of ten names is no eleventh name.
	workerCheck(t, save(shop, "n3", "second"))
	workerCheck(t, in(false, func(tx *sql.Tx) error { return SaveVisitor(tx, shop, key, "n4", []byte("lost")) }))
	for name, want := range map[string]string{"n3": "second", "n4": "first"} {
		if hash, err := s.Secret(key, VisitorScope(shop, name)); err != nil || string(hash) != want {
			t.Error(name, string(hash), err)
		}
	}
	workerCheck(t, in(true, func(tx *sql.Tx) error { return RemoveVisitor(tx, shop, "n0") }))
	if err := in(true, func(tx *sql.Tx) error { return RemoveVisitor(tx, shop, "n0") }); err == nil {
		t.Error("removed twice")
	}
	if got := names(shop); len(got) != MaxVisitors-1 || got[0] != "n1" || len(names(other)) != 1 {
		t.Error(got, names(other))
	}
	workerCheck(t, CheckVisitors(t.Context(), inspect.Queries(s.db), 35))

	older, _, first := setupFixture(t, 34)
	if list, err := older.Visitors(first.ID); err != nil || list != nil {
		t.Error(list, err)
	}
	tx, err := older.db.Begin()
	workerCheck(t, err)
	defer tx.Rollback()
	if err = SaveVisitor(tx, first, key, "a", []byte("x")); !errors.Is(err, ErrProtectionSchema) {
		t.Error(err)
	}
}

// Each half alone is refused where the inventory is checked, in a deletion, in
// an upgrade and before a backup of the server is restored.
func TestVisitorsWithoutTheirPassword(t *testing.T) {
	for name, q := range map[string]string{
		"no password":         "DELETE FROM secrets WHERE name='visitor/Client'",
		"no name":             "DELETE FROM visitor_names",
		"another name":        "UPDATE visitor_names SET name='client'",
		"another environment": "UPDATE secrets SET environment='staging' WHERE name='visitor/Client'",
	} {
		s, _, old := setupFixture(t, 35)
		shop := earlierSite(t, s, old.ServerID, "shop.test")
		fillProtection(t, s, shop, hostKey(t, s), "shop", 2001)
		check := func() []error {
			_, layout := retirementSchema(t.Context(), inspect.Queries(s.db), 35)
			return []error{CheckVisitors(t.Context(), inspect.Queries(s.db), 35), layout, s.CheckSnapshot()}
		}
		for _, err := range check() {
			workerCheck(t, err)
		}
		rows{t, s}.must(q)
		for i, err := range check() {
			if err == nil {
				t.Error("accepted", name, i)
			}
		}
	}
}
