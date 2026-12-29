// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"bytes"
	"reflect"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/testutil"
)

// The trash and the SFTP users of a site are steps like all others: numbered
// with them, started and verified in order, and read again after a cut.
func TestPurgeExtras(t *testing.T) {
	ctx := t.Context()
	s, path, old := setupFixture(t, 35)
	r := rows{t, s}
	shop := earlierSite(t, s, old.ServerID, "shop.test")
	fillProtection(t, s, shop, hostKey(t, s), "shop", 2001)
	del, err := s.BeginRetirement(shop)
	workerCheck(t, err)
	workerCheck(t, s.Archive(del))
	digest, err := s.PurgeDigest(ctx, shop.ID)
	workerCheck(t, err)
	hex := func(c string) string { return strings.Repeat(c, 64) }
	steps := []PurgeStep{{"uploads", hex("1")}, {"trash", hex("2")}, {"sftp_user", hex("3")}, {"sftp_user", hex("4")}, {"trash", hex("5")}, {"inventory", digest}}
	fresh := func() PurgeState {
		t.Helper()
		p, err := s.PurgeStatus(ctx, shop.ID)
		workerCheck(t, err)
		return p
	}
	start := func() PurgeState {
		t.Helper()
		p := fresh()
		p.ID, p.Waived, p.Steps, p.Count = uuid.NewString(), true, append([]PurgeStep(nil), steps...), len(steps)
		workerCheck(t, s.StartPurge(ctx, &p, hex("b")))
		return p
	}
	left := func() (n int) {
		t.Helper()
		workerCheck(t, s.db.QueryRow("SELECT (SELECT count(*) FROM purge_resources)+(SELECT count(*) FROM purge_extras)").Scan(&n))
		return n
	}

	// Given up before the first step, it leaves no record behind.
	p := start()
	if n := left(); n != len(steps) {
		t.Fatal("recorded", n)
	}
	workerCheck(t, s.AbandonPurge(ctx, p, func() error { return nil }))
	if n := left(); n != 0 {
		t.Fatal("left after giving up", n)
	}

	// From here on the state is read again before each step, as after a cut.
	id := start().ID
	if busy, _, err := s.PendingPurge(); err != nil || busy != shop.ID {
		t.Fatal(busy, err)
	}
	for i := range steps {
		p = fresh()
		if p.ID != id || p.Next != i || p.Started || !reflect.DeepEqual(p.Steps, steps) {
			t.Fatalf("step %d: %+v", i, p)
		}
		workerCheck(t, s.PurgeProgress(ctx, &p, "started"))
		if p = fresh(); p.Next != i || !p.Started {
			t.Fatalf("step %d was started: %+v", i, p)
		}
		if err = s.AbandonPurge(ctx, p, func() error { return nil }); err == nil {
			t.Fatal("given up after step", i)
		}
		if i == 1 {
			// The trash moved into a new folder, whose identity is known now.
			steps[4].Digest = hex("6")
			workerCheck(t, s.VerifyPurgeMove(ctx, &p, 4, steps[4]))
			continue
		}
		workerCheck(t, s.PurgeProgress(ctx, &p, "verified"))
	}
	if n := left(); n != 0 {
		t.Fatal("left after the end", n)
	}
	for _, table := range protectionTables {
		if countProtection(t, s.db, table, shop.ID) != 0 {
			t.Error("still there:", table)
		}
	}
	t.Run("audit", func(t *testing.T) {
		testutil.RequireInspector(t)
		var out bytes.Buffer
		workerCheck(t, ExportPurgeAudit(ctx, path, &out))
		if n := strings.Count(out.String(), `"Phase":"verified"`); n != len(steps) {
			t.Error(n, out.String())
		}
	})

	// The rules of the table are those of the older one.
	r.must("INSERT INTO purge_intents VALUES('p',(SELECT id FROM server),(SELECT id FROM jobs LIMIT 1),?,?,?,NULL,1)", uuid.NewString(), uuid.NewString(), hex("b"))
	add := func(id string, ordinal int, kind, digest, state string) error {
		return r.add("INSERT INTO purge_extras VALUES(?,?,?,?,?)", id, ordinal, kind, digest, state)
	}
	workerCheck(t, add("p", 0, "trash", hex("1"), "planned"))
	for name, err := range map[string]error{
		"another kind":      add("p", 1, "uploads", hex("2"), "planned"),
		"a short identity":  add("p", 1, "trash", "x", "planned"),
		"another state":     add("p", 1, "trash", hex("2"), "done"),
		"the same twice":    add("p", 1, "trash", hex("1"), "planned"),
		"one number twice":  add("p", 0, "sftp_user", hex("1"), "planned"),
		"a missing removal": add("x", 1, "trash", hex("2"), "planned"),
	} {
		if err == nil {
			t.Error("accepted", name)
		}
	}
}

// A step may never be passed over because it stands in the other table.
func TestPurgeExtrasKeepTheirOrder(t *testing.T) {
	ctx := t.Context()
	s, _, old := setupFixture(t, 35)
	shop := earlierSite(t, s, old.ServerID, "shop.test")
	del, err := s.BeginRetirement(shop)
	workerCheck(t, err)
	workerCheck(t, s.Archive(del))
	digest, err := s.PurgeDigest(ctx, shop.ID)
	workerCheck(t, err)
	p, err := s.PurgeStatus(ctx, shop.ID)
	workerCheck(t, err)
	p.ID, p.Waived, p.Count = uuid.NewString(), true, 2
	p.Steps = []PurgeStep{{"trash", strings.Repeat("1", 64)}, {"inventory", digest}}
	workerCheck(t, s.StartPurge(ctx, &p, strings.Repeat("b", 64)))
	early := p
	early.Next = 1
	for _, phase := range []string{"started", "verified"} {
		if err = s.PurgeProgress(ctx, &early, phase); err == nil {
			t.Fatal("the trash was passed over", phase)
		}
	}
	rows{t, s}.must("DELETE FROM purge_extras")
	if _, err = s.PurgeStatus(ctx, shop.ID); err == nil {
		t.Fatal("a missing step was not noticed")
	}
}
