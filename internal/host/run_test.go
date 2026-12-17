// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/routing"
	"github.com/keelstead/keelstead/internal/site"
)

func TestCommandJournal(t *testing.T) {
	l, o, _ := sandbox(t)
	_, err := l.initialize(o, testMount)
	must(t, err)
	d := &testDocker{}
	m := SiteManager{host: l, supported: func() error { return nil }, connect: func() (candidateEngine, error) { return d, nil }}
	s, err := m.Create(site.Spec{Domain: "cmd.test", Type: "docker", Port: 8080, Health: "/"})
	must(t, err)
	const repo = "ghcr.io/example/app"
	must(t, m.Authorize(s.Domain, repo))
	opts := RunOptions{Image: repo + "@sha256:" + strings.Repeat("a", 64), Args: []string{"fixture", "private-argument"}}
	var out bytes.Buffer
	ctx := t.Context()
	code, err := m.Run(ctx, s.Domain, opts, &out)
	must(t, err)
	if code != 17 || d.removes != 1 || bytes.Contains(read(t, l.database()), []byte("private-argument")) {
		t.Fatal("incorrect exit or argument handling")
	}
	opts.Migration = true
	opts.MigrationID = "test"
	if _, err = m.Run(ctx, s.Domain, opts, &out); err == nil {
		t.Fatal("missing backup confirmation")
	}
	opts.BackupConfirmed = true
	if _, err = m.Run(ctx, s.Domain, opts, &out); err == nil {
		t.Fatal("no migration database")
	}
	must(t, m.writeSite(s.Domain, func(db *inventory.Store, s site.Site) error { _, err := db.BeginCommand(s, true); return err }))
	disableDuringRepair(t, m, []byte(routing.Bootstrap), 0)
	d.commandErr = errors.New("still running")
	for range 2 {
		if m.Reconcile(ctx) == nil || d.removes != 1 {
			t.Fatal("removed running migration")
		}
	}
	d.commandErr = nil
	d.commandCode = -1
	if err = m.Reconcile(ctx); err == nil || !strings.Contains(err.Error(), "uncertain") {
		t.Fatal("failed to surface interrupted command")
	}
	must(t, m.Reconcile(ctx))
	if d.pulls != 1 || d.removes != 2 {
		t.Fatal("replayed migration")
	}
	must(t, m.writeSite(s.Domain, func(db *inventory.Store, s site.Site) error { _, err := db.BeginCommand(s, true); return err }))
	d.commandCode = 23
	d.removeErr = errors.New("lost connection")
	if m.Reconcile(ctx) == nil {
		t.Fatal("missed cleanup failure")
	}
	d.commandCode = -1
	d.removeErr = nil
	if err = m.Reconcile(ctx); err == nil || !strings.Contains(err.Error(), "status 23") {
		t.Fatal("lost durable exit", err)
	}
	must(t, m.Reconcile(ctx))
}
