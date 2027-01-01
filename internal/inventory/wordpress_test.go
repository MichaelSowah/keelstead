// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/wordpress"
)

func TestWordPressRecords(t *testing.T) {
	s, _, old := appsFixture(t)
	w := site.WordPress{Mode: wordpress.Standard, Network: true, Updates: true, Administrator: "ama"}
	save := func(id, kind string, w site.WordPress) error {
		tx, err := s.db.Begin()
		workerCheck(t, err)
		defer tx.Rollback()
		var v int
		workerCheck(t, tx.QueryRow("PRAGMA user_version").Scan(&v))
		if err = saveWordPress(tx, v, id, kind, w); err != nil {
			return err
		}
		return tx.Commit()
	}
	created, err := s.Register(old.ServerID, site.Spec{Domain: "blog.test", Type: "php", Health: "/", Port: 8080})
	workerCheck(t, err)
	if err = save(created.ID, "php", w); !errors.Is(err, site.AppsUpgrade) {
		t.Fatal("recorded in an older inventory")
	}
	if err = save(created.ID, "php", site.WordPress{}); err != nil {
		t.Fatal("an ordinary site needs the new inventory", err)
	}
	workerCheck(t, s.UpgradeAppsSchema(t.Context(), uuid.NewString()))
	if err = save(created.ID, "python", w); err == nil {
		t.Fatal("recorded for another type")
	}
	workerCheck(t, save(created.ID, "php", w))
	item, err := s.Site("blog.test")
	if err != nil || item.WordPress != w {
		t.Fatalf("%+v %v", item.WordPress, err)
	}
	if other, err := s.Site("python.test"); err != nil || other.WordPress.Mode != "" {
		t.Fatalf("%+v %v", other.WordPress, err)
	}
	// Its database gives the site itself the rights for its tables.
	d, err := s.CreateDatabase(item, site.DatabaseChoice{Name: "blog", Engine: site.MySQL}, hostKey(t, s))
	workerCheck(t, err)
	if !d.Tables {
		t.Fatal("reserved without the rights of WordPress")
	}
	if item, err = s.Site("blog.test"); err != nil || !item.Database.Tables {
		t.Fatalf("%+v %v", item.Database, err)
	}
	// A restored site gets what its backup says, also when that is nothing.
	next := site.WordPress{Mode: wordpress.Managed, Administrator: "kofi"}
	for _, want := range []site.WordPress{next, {}, w} {
		workerCheck(t, s.ImportWordPress(item, want))
		if got, err := s.Site("blog.test"); err != nil || got.WordPress != want {
			t.Fatalf("%+v %v", got.WordPress, err)
		}
	}
	// Nobody else can write a record that Keelstead would not.
	if _, err = s.db.Exec("UPDATE wordpress SET administrator='--exec' WHERE site_id=?", item.ID); err == nil {
		if _, err = s.Site("blog.test"); err == nil {
			t.Fatal("read a name that a command takes for an option")
		}
	}
}
