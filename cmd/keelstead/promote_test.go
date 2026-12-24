// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"io"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/host"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/static"
)

// A tested release without files takes them away from visitors.
func TestPromotionFiles(t *testing.T) {
	for _, tc := range []struct {
		name string
		plan host.PromotionPlan
		want string
	}{
		{"none", host.PromotionPlan{}, ""},
		{"kept", host.PromotionPlan{Target: site.Candidate{Files: "bundle", Folder: "web"}, Served: static.Served{Files: 2, Bytes: 10}},
			"Files served first: 2 files, 10 bytes from folder web\nAnyone can download these files without signing in to the application.\n"},
		{"removed", host.PromotionPlan{Removed: &management.Served{Files: 3, Bytes: 12}},
			"Files served first: none\nWarning: this removes 3 files, 12 bytes from production. The application answers those addresses instead and may return 404.\n"},
		{"uncounted", host.PromotionPlan{Removed: new(management.Served)},
			"Files served first: none\nWarning: this removes the uploaded files from production. The application answers those addresses instead and may return 404.\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			showPromotedFiles(&out, tc.plan)
			if out.String() != tc.want {
				t.Fatalf("%q", out.String())
			}
		})
	}
}

// The review names the promoted folder and where each migration was tested.
func TestPromotionFolder(t *testing.T) {
	plan := func(kind, current, next string) (p host.PromotionPlan) {
		p.Production.Type, p.Production.Active.Folder, p.Target.Folder = kind, current, next
		return p
	}
	for _, tc := range []struct {
		name string
		plan host.PromotionPlan
		want string
	}{
		{"unused", plan("docker", "", ""), ""},
		{"container", plan("node", "", "web"), "Folder: web\n"},
		{"static default", plan("static", "dist", ""), "Folder: the whole bundle\n"},
		{"project folder", plan("php", "public", "."), "Folder: .\nWarning: " + site.Spec{Type: "php"}.FolderWarning(".") + "\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			showPromotedFolder(&out, tc.plan)
			if out.String() != tc.want {
				t.Fatalf("%q", out.String())
			}
		})
	}
	var out bytes.Buffer
	printPlan(&out, inventory.MigrationPlan{Pending: []inventory.Migration{{Name: "one", Image: "app", Job: "job"}, {Name: "two", Image: "app", Folder: "web", Job: "job"}}})
	for _, want := range []string{"Pending: one image=app staging-job=job\n", "Pending: two image=app folder=web staging-job=job\n"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("missing %q in %q", want, out.String())
		}
	}
	out.Reset()
	printMigrations(&out, []inventory.Migration{{Job: "a", Name: "one", Image: "app"}, {Job: "b", Name: "two", Image: "app", Folder: "web"}})
	if want := "a one  db= config=0 image=app started= finished= review=\nb two  db= config=0 image=app folder=web started= finished= review=\n"; out.String() != want {
		t.Fatalf("%q", out.String())
	}
}

func TestPromotionUsage(t *testing.T) {
	args := []string{"stage.test", "live.test", "--baseline=" + uuid.NewString(), "--stage-revision=1"}
	confirm := "--confirm=" + strings.Repeat("a", 64)
	for _, invalid := range [][]string{
		{}, {"--check", confirm}, {"--check", "--schema=expand"}, {"--confirm=short"}, {"--check", "--commands-stdin"},
		{confirm, "--schema=contract"}, {confirm, "--schema=expand"}, {confirm, "--schema=unchanged", "--commands-stdin"},
		{confirm, "--schema=expand", "--commands-stdin"}, {"--check", "--stage-revision=0"},
	} {
		var errs bytes.Buffer
		if got := promoteCommand(append(args, invalid...), strings.NewReader("invalid-sensitive-input"), io.Discard, &errs, host.SiteManager{}); got != 2 || strings.Contains(errs.String(), "invalid-sensitive-input") {
			t.Fatalf("invalid request %q returned %d", invalid, got)
		}
	}
	for _, invalid := range [][]string{{}, {"live.test", "--review=job", "--outcome=applied"}, {"live.test", "--review=job", "--outcome=invalid", "--history-reviewed"}, {"live.test", "--compare=other.test", "--history-reviewed"}} {
		if got := migrationsCommand(invalid, io.Discard, io.Discard, host.SiteManager{}); got != 2 {
			t.Fatal(invalid, got)
		}
	}
}
