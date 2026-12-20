// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/host"
	"github.com/keelstead/keelstead/internal/inventory"
)

type previewFixture struct {
	calls int
	site  inventory.RetiredSite
	block bool
}

func (f *previewFixture) Retired(context.Context) ([]inventory.RetiredSite, error) {
	f.calls++
	return []inventory.RetiredSite{f.site}, nil
}
func (f *previewFixture) PreviewPurge(_ context.Context, id string) (host.PurgePreview, error) {
	f.calls++
	var p host.PurgePreview
	p.RetiredSite = f.site
	if id != p.ID {
		panic("wrong target")
	}
	if f.block {
		p.Blockers = []string{"shared release " + p.Replacement}
	}
	return p, nil
}

func TestInspectorCommandsRequireRoot(t *testing.T) {
	const id = "ef78408d-0596-4820-95cd-4653092ed8bc"
	for _, args := range [][]string{
		{"site", "retired"},
		{"site", "purge", id, "--check"},
		{"site", "purge", id, "--status"},
		{"site", "purge", id, "--confirm=invalid"},
		{"site", "purge", id, "--abandon"},
		{"inventory", "recover"},
	} {
		var out, errs bytes.Buffer
		want := "keelstead " + strings.Join(args[:2], " ") + " must run as root\n"
		if code := runAs(1000, args, &out, &errs); code != 1 || out.Len() != 0 || errs.String() != want {
			t.Errorf("%v: code %d, stdout %q, stderr %q", args, code, out.String(), errs.String())
		}
	}
}

func TestPurgeAuditRequiresRoot(t *testing.T) {
	var out, errs bytes.Buffer
	code := runAs(1000, []string{"audit", "export", "--purge"}, &out, &errs)
	if code != 1 || out.Len() != 0 || errs.String() != "keelstead audit export --purge must run as root\n" {
		t.Fatalf("code %d, stdout %q, stderr %q", code, out.String(), errs.String())
	}
}

func TestRetirementCommands(t *testing.T) {
	id := "ef78408d-0596-4820-95cd-4653092ed8bc"
	f := &previewFixture{site: inventory.RetiredSite{ID: id, Domain: "retired.test", Replacement: "cdfeaaa8-e53a-4592-80b1-2a3d13f820db"}}
	run := func(code int, args ...string) string {
		t.Helper()
		var b bytes.Buffer
		if got := retiredCommand(args, &b, &b, f); got != code {
			t.Fatal(args, got, b.String())
		}
		return b.String()
	}
	for _, args := range [][]string{{"retired", id}, {"purge"}, {"purge", "*"}, {"purge", "retired.test"}, {"purge", strings.ToUpper(id)}, {"purge", id, "--check", "--waive-backup"}, {"purge", id, "--confirm=x"}, {"purge", id, "--status"}, {"purge", id, "--yes"}} {
		run(2, args...)
	}
	if f.calls != 0 {
		t.Fatal("inspected malformed request")
	}
	if s := run(0, "retired"); !strings.Contains(s, id) || !strings.Contains(s, f.site.Replacement) {
		t.Fatal(s)
	}
	result := run(0, "purge", id)
	if result != run(0, "purge", id, "--check") || !strings.Contains(result, "Read-only") || !strings.Contains(result, "coverage unproven") || strings.Contains(result, "--confirm") {
		t.Fatal(result)
	}
	f.block = true
	if s := run(1, "purge", id); !strings.Contains(s, "Blocked: shared release") {
		t.Fatal(s)
	}
}
