// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"errors"
	"testing"

	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/site"
)

func TestArchiveAndReuse(t *testing.T) {
	l, o, _ := sandbox(t)
	_, err := l.initialize(o, testMount)
	must(t, err)
	m := SiteManager{host: l, supported: func() error { return nil }}
	spec := site.Spec{Domain: "reuse.test", Port: 8080, Type: "docker", Health: "/"}
	s, err := m.Create(spec)
	must(t, err)
	_, err = m.ChangeSettings(spec.Domain, map[string]site.Setting{"KEY": {Secret: true, Value: "retained"}})
	must(t, err)
	if m.Delete(t.Context(), s.Domain, Confirmation(s)) == nil {
		t.Fatal("accepted stale confirmation")
	}
	current, err := m.Status(s.Domain)
	must(t, err)
	must(t, m.writeSite(s.Domain, func(db *inventory.Store, s site.Site) error {
		_, err := db.BeginRetirement(s)
		return err
	}))
	if m.Reconcile(t.Context()) == nil {
		t.Fatal("replayed destructive operation")
	}
	must(t, m.Delete(t.Context(), s.Domain, Confirmation(current)))
	if _, err = m.Status(s.Domain); !errors.Is(err, site.ErrMissing) {
		t.Fatal(err)
	}
	next, err := m.Create(spec)
	must(t, err)
	if next.ID == s.ID || next.Config != 0 || m.Delete(t.Context(), next.Domain, Confirmation(current)) == nil {
		t.Fatal("old identity reused")
	}
	list, err := m.List()
	must(t, err)
	if len(list) != 1 || list[0].ID != next.ID {
		t.Fatal("incorrect archive visibility")
	}
	must(t, m.writeSite(next.Domain, func(db *inventory.Store, item site.Site) error {
		values, err := db.Settings(s.ID, current.Config, read(t, l.key()))
		if values["KEY"].Value != "retained" {
			t.Fatal("lost archived secret")
		}
		return err
	}))
}
