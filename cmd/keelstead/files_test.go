// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/host"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

type fakeFiles struct {
	in   management.CheckInput
	from host.FileSource
	body string
	name string
	page management.SiteFiles
	fail error
}

var checkSample = management.FileCheck{ID: "one", State: "ready", Source: "git", PHP: "8.5", Files: 3, Bytes: 12, Commit: &management.Commit{ID: strings.Repeat("a", 40), ShortID: "aaaaaaa", Message: "Fix\x1b[31m", Author: "Ada"},
	Packages: &management.Packages{State: "installed", Count: 87}, Migrations: []string{"database/migrations/1.php"}, Notices: []management.CheckNotice{{Code: "left_out", Items: []string{".env"}, Total: 1}}}

func (f *fakeFiles) SiteID(string) (string, error) { return "id", nil }
func (f *fakeFiles) CheckFiles(_ context.Context, _ string, in management.CheckInput, report func(management.FileCheck)) (management.FileCheck, error) {
	f.in = in
	for range 2 {
		report(management.FileCheck{Steps: []management.CheckStep{{ID: "get", State: "running"}}})
	}
	return checkSample, f.fail
}
func (f *fakeFiles) PrepareArchive(_ context.Context, _ string, from host.FileSource, body io.Reader, in management.CheckInput, name string, _ func(management.FileCheck)) (management.FileCheck, error) {
	data, err := io.ReadAll(body)
	f.from, f.body, f.in, f.name = from, string(data), in, name
	return checkSample, errors.Join(err, f.fail)
}
func (f *fakeFiles) ManagementFiles(context.Context, string) (management.SiteFiles, error) {
	return f.page, nil
}

func TestFilesCommand(t *testing.T) {
	f := &fakeFiles{}
	run := func(want int, args []string, parts ...string) string {
		t.Helper()
		var out, errs bytes.Buffer
		if code := filesCommand(args, &out, &errs, f); code != want {
			t.Fatal(args, code, errs.String())
		}
		text := out.String() + errs.String()
		for _, part := range parts {
			if !strings.Contains(text, part) {
				t.Errorf("%q: no %q in %q", args, part, text)
			}
		}
		if strings.Contains(text, "\x1b") {
			t.Errorf("%q writes a control character of a commit", args)
		}
		return text
	}
	const domain = "shop.example.com"
	commit := strings.Repeat("a", 40)
	text := run(0, []string{"prepare", domain, "--commit=" + commit, "--php=8.5", "--keep=storage", "--writable=bootstrap/cache"}, "Getting the files", "commit aaaaaaa", "installed by Composer: 87", "database/migrations/1.php", ".env", "Nothing is online yet")
	if strings.Count(text, "Getting") != 1 || f.in.Commit != commit || f.in.PHP != "8.5" || len(f.in.Writable) != 2 || f.in.Writable[0].Kind != "kept" || f.in.Source != "git" {
		t.Fatalf("%+v %s", f.in, text)
	}
	file := filepath.Join(t.TempDir(), "shop.zip")
	if err := os.WriteFile(file, []byte("abc"), 0600); err != nil {
		t.Fatal(err)
	}
	run(0, []string{"prepare", domain, "--zip=" + file})
	if f.body != "abc" || f.name != "shop.zip" || f.from != (host.FileSource{Origin: "zip", Size: 3, SHA256: "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"}) || f.in.Writable != nil {
		t.Fatalf("%+v", f)
	}
	f.fail = &management.CheckRefusal{Code: "rate_limited", Text: "GitHub refuses", Until: "2026-12-28T14:20:00Z"}
	run(1, []string{"prepare", domain}, "GitHub refuses, again at 2026-12-28T14:20:00Z", "The site is unchanged")
	f.fail = context.Canceled
	run(1, []string{"prepare", domain}, "Stopped")
	f.fail = nil
	if run(0, []string{"prepare", domain, "--online", "--php=8.6"}); f.in.Source != "online" || f.in.PHP != "8.6" {
		t.Fatalf("%+v", f.in)
	}

	if run(0, []string{"prepare", domain, "--zip=" + file, "--node=26", "--start=node dist/main.js"}); f.in.Node != "26" || f.in.Start != "node dist/main.js" {
		t.Fatalf("%+v", f.in)
	}

	run(0, []string{"list", domain}, "ZIP files", "No checked files wait")
	failed := management.FileCheck{ID: "two", State: "failed", File: "a.zip", Refusal: &management.CheckRefusal{Code: "archive_refused", Reason: "unsafe_name", Entry: "../a"}}
	f.page = management.SiteFiles{Source: site.Source{Repository: "acme/shop", Branch: "main"}, Checks: []management.FileCheck{checkSample, failed}}
	run(0, []string{"list", domain}, "acme/shop, branch main", "one", "ready", "failed", "commit aaaaaaa")
	run(0, []string{"show", domain, "two"}, "archive_refused unsafe_name", `"../a"`)
	f.page.Checks[1].Refusal = &management.CheckRefusal{Code: "package_harmful", Host: "repo.example.com", Package: "acme/x", Version: "1.0.0", Reason: "it steals", Output: "one\n\x1b[31mtwo\n"}
	run(0, []string{"show", domain, "two"}, "package_harmful it steals", `Host: "repo.example.com"`, `Package: "acme/x 1.0.0"`, "Composer wrote:", `"\x1b[31mtwo"`)
	f.page.Checks[1].Refusal = &management.CheckRefusal{Code: "wrong_platform", Found: 1, Packages: []management.BuildPackage{{Name: "sharp", Systems: []string{"macos", "windows"}}}}
	run(0, []string{"show", domain, "two"}, "wrong_platform", "sharp macos, windows")
	f.page.Checks[1] = management.FileCheck{ID: "two", State: "ready", File: "a.zip", Node: "26", Command: "node dist/main.js", Packages: &management.Packages{State: "none"}}
	if text := run(0, []string{"show", domain, "two"}, "Node.js: 26", "Start command: node dist/main.js"); strings.Contains(text, "PHP") {
		t.Error(text)
	}
	run(1, []string{"show", domain, "three"}, "No such check")
	f.page = management.SiteFiles{Reason: "files_upgrade", Upgrade: "keelstead inventory upgrade --to=33"}
	run(1, []string{"list", domain}, "Run this first: keelstead inventory upgrade --to=33")
	for _, args := range [][]string{{}, {"list"}, {"list", domain, "x"}, {"show", domain}, {"prepare", domain, "x"}, {"prepare", domain, "--commit=main"}, {"prepare", domain, "--zip=a", "--commit=" + commit},
		{"prepare", domain, "--online", "--commit=" + commit}, {"prepare", domain, "--online", "--zip=a"}, {"prepare", domain, "--online", "--keep=a"},
		{"prepare", domain, "--keep=vendor"}, {"prepare", domain, "--keep=a", "--keep=a/b"}, {"remove", domain}} {
		run(2, args, "keelstead site files prepare DOMAIN")
	}
}

func TestDeployPreparedFiles(t *testing.T) {
	const id = "00000000-0000-4000-8000-000000000009"
	m := &testSites{item: site.Site{Spec: site.Spec{Domain: "shop.test", Type: "php"}}}
	run := func(want int, args ...string) string {
		t.Helper()
		var out, errs bytes.Buffer
		if got := siteCommand(append([]string{"deploy", "shop.test"}, args...), &out, &errs, m); got != want {
			t.Fatal(args, got, out.String(), errs.String())
		}
		return out.String()
	}
	out := run(0, "--prepared="+id, "--private", "--expected-revision=3", "--root=public")
	if !strings.HasPrefix(out, "No backup is made, and no migration or data command runs. Commands that create files do run.\n") {
		t.Fatal(out)
	}
	for _, want := range []string{"Candidate: files", "Prepared files: digest", "Commit: " + id + " of acme/shop", "No public route created."} {
		if !strings.Contains(out, want) {
			t.Fatal(out)
		}
	}
	run(2, "--prepared="+id, "--dry-run")
	run(2, "--prepared=one", "--private")
	run(2, "--prepared="+id, "--private", "--image=x")
	run(2, "--prepared="+id, "--private", "--dir=/srv")
	run(1, "--prepared="+id, "--private")

	// The commands that create files ran at the start of the version.
	m.item.Candidate = site.Candidate{ID: id, Step: "ready", Tree: site.Tree{Files: "digest"}}
	for _, files := range []bool{true, false} {
		var text, errs bytes.Buffer
		if got := siteCommand([]string{"activate", "shop.test", "--candidate=" + id, "--local"}, &text, &errs, m); got != 0 || strings.HasPrefix(text.String(), "No backup is made, and no migration or data command runs.\n") != files {
			t.Fatal(got, text.String(), errs.String())
		}
		m.item.Candidate, m.item.Revision = site.Candidate{ID: id, Step: "ready"}, 0
	}
}
