// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/site"
)

func TestManagementReusedDomain(t *testing.T) {
	ctx := t.Context()
	l, o, _ := sandbox(t)
	_, err := l.initialize(o, testMount)
	must(t, err)
	m := SiteManager{host: l, supported: func() error { return nil }, services: func() []Check { return nil }}
	spec := site.Spec{Domain: "reuse.test", Type: "static", Health: "/"}
	s, err := m.Create(spec)
	must(t, err)
	var inv string
	must(t, m.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
		var e error
		inv, e = db.InventoryID()
		return e
	}))
	target := func() error { return m.ManagementTarget(ctx, s.ServerID, inv, s.ID, s.Domain) }
	must(t, target())
	if !errors.Is(m.ManagementTarget(ctx, s.ServerID, uuid.NewString(), s.ID, s.Domain), site.ErrMissing) {
		t.Fatal("inventory mismatch")
	}
	for i, scope := range []string{s.ID, "host", uuid.NewString()} {
		r := Receipt{ID: uuid.NewString(), Scope: scope, ServerID: s.ServerID, Completed: time.Unix(100+int64(i), 0)}
		dir := filepath.Join(l.backups(), r.ID)
		must(t, os.MkdirAll(dir, 0700))
		raw, err := json.Marshal(r)
		must(t, err)
		must(t, os.WriteFile(filepath.Join(dir, "receipt.json"), raw, 0600))
	}
	env, err := m.ManagementEnvironment(ctx, s.ID)
	must(t, err)
	if env.LastBackupAt == nil || *env.LastBackupAt != "1970-01-01T00:01:40Z" || env.State != "registered" || env.Workers == nil || env.SchedulerState != "disabled" {
		t.Fatal(env)
	}
	must(t, m.Delete(ctx, s.Domain, Confirmation(s)))
	replacement, err := m.Create(spec)
	must(t, err)
	if s.ID == replacement.ID || !errors.Is(target(), site.ErrMissing) {
		t.Fatal("retired identity accepted")
	}
	if _, err = m.ManagementEnvironment(ctx, s.ID); !errors.Is(err, site.ErrMissing) {
		t.Fatal(err)
	}
	env, err = m.ManagementEnvironment(ctx, replacement.ID)
	must(t, err)
	if env.LastBackupAt != nil {
		t.Fatal("inherited old backup")
	}
	list, err := m.ManagementList(ctx, "", 26)
	must(t, err)
	if len(list) != 1 || list[0] != env.Summary {
		t.Fatal(list)
	}
	list, err = m.ManagementList(ctx, replacement.ID, 26)
	must(t, err)
	if len(list) != 0 {
		t.Fatal(list)
	}
}

func TestManagementWorkerProjection(t *testing.T) {
	ctx := t.Context()
	m, d := replicaFixture(t)
	must(t, m.SetProcess(ctx, stageSource, groupRequest("imports", 2)))
	must(t, m.SetProcess(ctx, stageSource, schedulerProcess()))
	d.restarting = "imports/1"
	list, err := m.ManagementList(ctx, "", 26)
	must(t, err)
	for _, s := range list {
		if s.Domain != stageSource {
			continue
		}
		env, err := m.ManagementEnvironment(ctx, s.ID)
		must(t, err)
		if env.Summary != s || len(env.Workers) != 1 || env.Workers[0].Group != "imports" || env.Workers[0].Desired != 2 || env.Workers[0].Running != 1 || env.SchedulerState != "running" {
			t.Fatal(env)
		}
		return
	}
	t.Fatal("missing production")
}
