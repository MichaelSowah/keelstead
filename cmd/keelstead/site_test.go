// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/host"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/static"
)

func (s *testSites) AuthorizeOrigin(_ context.Context, domain, url string, test bool) (site.Origin, error) {
	return site.Origin{URL: url}, nil
}
func (s *testSites) AuthorizePrivate(_ context.Context, domain, url string, test bool) (site.Origin, error) {
	return site.Origin{URL: url, Address: "private"}, nil
}
func (s *testSites) PrepareRelease(_ context.Context, domain string, r host.DirectRelease) (p host.Prepared, err error) {
	if r.Kind != s.item.Type || r.Input == "" {
		return p, site.ErrConflict
	}
	s.release, p.Digest = r, "preview"
	if r.Folder != nil {
		p.Folder = *r.Folder
	}
	if r.Files != nil && *r.Files != "" || r.Kind == "proxy" && r.Files == nil && r.Folder != nil {
		p.Files, p.Served = "bundle", static.Served{Files: 2, Bytes: 1536}
	}
	return p, nil
}

type testSites struct {
	online      string
	release     host.DirectRelease
	item        site.Site
	databaseErr error
}

func (s *testSites) SiteDatabase(context.Context, string, string) (site.Database, error) {
	return site.Database{Name: "app", State: "complete"}, s.databaseErr
}
func (s *testSites) Lifecycle(ctx context.Context, domain, action string, expected int64) error {
	if domain != s.item.Domain || expected != s.item.Revision {
		return site.ErrMissing
	}
	return nil
}
func (s *testSites) Logs(ctx context.Context, domain string, tail int, follow bool, out io.Writer) error {
	if domain != s.item.Domain || tail != 4 || !follow {
		return site.ErrMissing
	}
	_, err := io.WriteString(out, "stream")
	return err
}

func (s *testSites) Activate(_ context.Context, domain, id, mode string, expected int64) error {
	if domain != s.item.Domain || id != s.item.Candidate.ID || expected != s.item.Revision {
		return site.ErrMissing
	}
	s.item.Active, s.item.Candidate = s.item.Candidate, site.Candidate{}
	s.item.Revision++
	s.item.Mode = mode
	return nil
}
func (s *testSites) Rollback(_ context.Context, domain string, expected int64) error {
	if domain != s.item.Domain || expected != 2 {
		return site.ErrMissing
	}
	return nil
}
func (s *testSites) Reconcile(context.Context) error { return nil }

func (s *testSites) Authorize(domain, repo string) error {
	s.item.Repository = repo
	return nil
}

func (s *testSites) DeployImage(_ context.Context, domain, image string, folder *string, expected int64) error {
	s.online = fmt.Sprint(domain, " ", image, " ", folder != nil, " ", expected)
	return s.databaseErr
}
func (s *testSites) LaunchFolder(ctx context.Context, domain, image string, folder *string, expected int64) (site.Candidate, error) {
	if err := s.item.Allows(image); err != nil {
		return site.Candidate{}, err
	}
	s.release = host.DirectRelease{Folder: folder}
	s.item.Candidate = site.Candidate{ID: "00000000-0000-4000-8000-000000000001", Image: image, Step: "ready", Port: 32768}
	if folder != nil {
		s.item.Candidate.Folder = *folder
	}
	return s.item.Candidate, nil
}
func (s *testSites) LaunchPrepared(_ context.Context, domain, id string, folder *string, expected int64) (site.Candidate, error) {
	if domain != s.item.Domain || expected != 3 || folder == nil || *folder != "public" {
		return site.Candidate{}, site.ErrMissing
	}
	return site.Candidate{ID: "files", Step: "ready", Image: "image", Folder: "public", Tree: site.Tree{Files: "digest", Origin: "github", Revision: id, Name: "acme/shop"}}, nil
}
func (s *testSites) ChangeFolder(_ context.Context, domain, folder string, expected int64) (p host.Prepared, err error) {
	if domain != s.item.Domain || expected != 3 {
		return p, site.ErrMissing
	}
	p.ID, p.Step, p.Folder, p.Site = "changed", "ready", folder, s.item
	switch s.item.Type {
	case "proxy":
		p.Digest, p.Files, p.Served = "origin", "bundle", static.Served{Files: 2, Bytes: 1536}
	case "static":
		p.Digest = "bundle"
	default:
		p.Image = "image"
	}
	return p, nil
}

func (s *testSites) Discard(domain, id string) error {
	if s.item.Candidate.ID != id {
		return site.ErrMissing
	}
	s.item.Candidate.Step = "discarded"
	return nil
}

func (s *testSites) Create(spec site.Spec) (site.Site, error) {
	s.item = site.Site{Spec: spec, ID: "test-id"}
	return s.item, nil
}
func (s *testSites) List() ([]site.Site, error) { return []site.Site{s.item}, nil }
func (s *testSites) Status(domain string) (site.Site, error) {
	if domain != s.item.Domain {
		return site.Site{}, site.ErrMissing
	}
	return s.item, nil
}
func (s *testSites) Preview(domain, image string, folder *string) (site.Plan, error) {
	if domain != s.item.Domain {
		return site.Plan{}, host.ErrPending
	}
	p := site.Plan{Site: s.item, Platform: "linux/amd64", Image: image}
	if folder != nil {
		p.Folder = *folder
	}
	return p, nil
}

func TestSiteCommands(t *testing.T) {
	image := "ghcr.io/example/app@sha256:" + strings.Repeat("a", 64)
	m := new(testSites)
	for _, tc := range []struct {
		args string
		code int
		want string
	}{
		{"create App.Example. --type=docker --port=8080 --health=/ready", 0, "Registered app.example"},
		{"list", 0, "app.example"},
		{"status app.example", 0, "Active deployment: none"},
		{"status missing.example", 1, "site not found"},
		{"deploy app.example --dry-run --image=" + image, 0, "Readiness: GET /ready"},
		{"deploy pending.example --image=" + image + " --dry-run", 3, "recovery pending"},
		{"deploy app.example --image=" + image, 2, "--dry-run"},
		{"deploy app.example --image=" + image + " --private", 1, "not authorized"},
		{"authorize app.example --repository=ghcr.io/example/app", 0, "Authorized"},
		{"deploy app.example --image=" + image + " --private --expected-revision=0", 0, "Private readiness passed"},
		{"status app.example", 0, "http://127.0.0.1:32768"},
		{"list", 0, "private-ready"},
		{"discard app.example --candidate=00000000-0000-4000-8000-000000000001", 0, "Discarded"},
		{"deploy app.example --image=" + image + " --private", 0, "Private readiness passed"},
		{"activate app.example --candidate=00000000-0000-4000-8000-000000000001 --public", 0, "revision 1"},
		{"status app.example", 0, "URL: https://app.example"},
		{"logs app.example --follow --tail=4", 0, "stream"},
		{"stop app.example --expected-revision=1", 0, "stop complete"},
		{"start app.example --expected-revision=1", 0, "start complete"},
		{"restart app.example --expected-revision=1", 0, "restart complete"},
		{"rollback app.example --expected-revision=2", 0, "revision 3"},
		{"reconcile", 0, "No pending"},
		{"create app.example --type=node --port=8080 --health=/health --database=postgresql", 0, "Database: app complete"},
		{"create a.test --type=static --spa", 0, "Registered"},
		{"deploy a.test --dir=dist --dry-run", 0, "Preview digest"},
		{"create b.test --type=proxy", 0, "Registered"},
		{"authorize b.test --upstream=https://example.org", 0, "Approved upstream"},
		{"authorize b.test --test-upstream=http://127.0.0.1:18082", 0, "Approved test upstream"},
		{"deploy b.test --upstream=https://example.org --private", 0, "Ready for activation"},
	} {
		var output bytes.Buffer
		code := siteCommand(strings.Fields(tc.args), &output, &output, m)
		if code != tc.code || !strings.Contains(output.String(), tc.want) {
			t.Errorf("%s: %d %s", tc.args, code, output.String())
		}
	}
}

func TestInvalidSitesRejectedBeforeHostAccess(t *testing.T) {
	for _, args := range []string{
		"authorize a.test --test-upstream=https://x.example --upstream=https://y.example", "authorize a.test --test-upstream=invalid",
		"create a.test --type=static --port=80", "create a.test --type=static --health=/", "create a.test --type=proxy --database=postgresql", "create a.test --type=proxy --spa", "deploy a.test --dir=dist --image=x --private", "authorize a.test --upstream=http://127.0.0.1:2019", "deploy a.test --dir=dist --upstream=https://example.com --private",
		"status", "status invalid", "restart app.example --expected-revision=0", "start app.example bad", "logs app.example --tail=-1", "logs app.example --tail=10001", "logs app.example --bad", "status app.example extra", "list --image=private-input",
		"create app.example --port=8080 --health=/", "create app.example --type=docker --health=/",
		"create app.example --type=docker --port=8080", "create app.example --type=other --port=8080 --health=/",
		"create app.example --type=node --port=8080", "create app.example --type=node --port=8080 --health=/ --spa",
		"create app.example --type=docker --port=0x50 --health=/",
		"create app.example --type=docker --port=80 --health=//private-input",
		"deploy app.example --dry-run --image=private-input", "deploy app.example --repo=private-input",
		"authorize app.example --repository=ghcr.io/app:tag", "discard app.example --candidate=private-input",
		"deploy app.example --private --dry-run", "deploy app.example --private --expected-revision=-1",
		"activate app.example --candidate=00000000-0000-4000-8000-000000000001",
		"activate app.example --local --public", "rollback app.example", "rollback app.example --expected-revision=1",
	} {
		var output bytes.Buffer
		if code := siteCommand(strings.Fields(args), &output, &output, nil); code != 2 || strings.Contains(output.String(), "private-input") {
			t.Errorf("%s: %d %s", args, code, output.String())
		}
	}
}

func TestProxyFilesOptions(t *testing.T) {
	m := new(testSites)
	run := func(args string) (int, string) {
		var output bytes.Buffer
		return siteCommand(strings.Fields(args), &output, &output, m), output.String()
	}
	if code, out := run("create b.test --type=proxy"); code != 0 {
		t.Fatal(out)
	}
	const deploy = "deploy b.test --upstream=https://example.org "
	const warning = "Anyone can download these files without signing in to the application."
	for _, tc := range []struct {
		options       string
		files, folder string // "-" leaves the choice to the active release.
		want          []string
	}{
		{"--dry-run --files=dist --root=web", "dist", "web", []string{"Files served first: 2 files, 1536 bytes from folder web", warning, "No changes"}},
		{"--private --files=dist", "dist", "-", []string{"Files served first: 2 files, 1536 bytes", warning, "Ready for activation"}},
		{"--private --files=dist --default-root", "dist", "", []string{warning}},
		{"--private --root=web", "-", "web", []string{warning}},
		{"--private --no-files", "", "-", []string{"Files served first: none"}},
		{"--private", "-", "-", []string{"Ready for activation"}},
	} {
		code, out := run(deploy + tc.options)
		if code != 0 {
			t.Fatal(tc.options, code, out)
		}
		for _, want := range tc.want {
			if !strings.Contains(out, want) {
				t.Errorf("%s: missing %q in %s", tc.options, want, out)
			}
		}
		if tc.files == "" && strings.Contains(out, warning) {
			t.Error("warned without files", out)
		}
		show := func(v *string) string {
			if v == nil {
				return "-"
			}
			return *v
		}
		if r := m.release; r.Kind != "proxy" || show(r.Files) != tc.files || show(r.Folder) != tc.folder {
			t.Error(tc.options, r.Kind, show(r.Files), show(r.Folder))
		}
	}
	for _, options := range []string{
		"--private --files=", "--private --files=a --no-files", "--private --files=a --files=b", "--private --no-files --root=web",
		"--private --no-files=false", "--private --root=web --default-root", "--private --root=",
	} {
		if code, out := run(deploy + options); code != 2 {
			t.Error(options, code, out)
		}
	}
	for _, args := range []string{"deploy a.test --dir=dist --files=x --private", "deploy a.test --dir=dist --no-files --private",
		"deploy a.test --image=ghcr.io/example/app@sha256:" + strings.Repeat("a", 64) + " --files=x --private"} {
		if code, out := run(args); code != 2 {
			t.Error(args, code, out)
		}
	}
}

func TestFolderOptions(t *testing.T) {
	m := new(testSites)
	run := func(args string) (int, string) {
		var output bytes.Buffer
		return siteCommand(strings.Fields(args), &output, &output, m), output.String()
	}
	want := func(args string, parts ...string) {
		t.Helper()
		code, out := run(args)
		if code != 0 {
			t.Fatal(args, code, out)
		}
		for _, part := range parts {
			if !strings.Contains(out, part) {
				t.Errorf("%s: missing %q in %s", args, part, out)
			}
		}
	}
	image := " --image=ghcr.io/example/app@sha256:" + strings.Repeat("a", 64)
	const project = "Visitors may be able to download project files"
	want("create a.test --type=php --port=8080 --health=/")
	want("authorize a.test --repository=ghcr.io/example/app")
	want("deploy a.test --dry-run --root=public"+image, "Folder: public", "Dry run only")
	want("deploy a.test --dry-run --root=."+image, "Folder: .", project)
	want("deploy a.test --dry-run --default-root"+image, "Folder: the image default")
	if _, out := run("deploy a.test --dry-run" + image); strings.Contains(out, "Folder:") {
		t.Error("showed a folder nobody chose", out)
	}
	want("deploy a.test --private --root=public"+image, "Folder: public", "Private readiness passed")
	if m.release.Folder == nil || *m.release.Folder != "public" {
		t.Error("lost the folder")
	}
	want("deploy a.test --private --default-root" + image)
	if m.release.Folder == nil || *m.release.Folder != "" {
		t.Error("lost the default")
	}
	want("deploy a.test --private" + image)
	if m.release.Folder != nil {
		t.Error("chose a folder")
	}
	want("root a.test . --private --expected-revision=3", "Candidate: changed", "Folder: .", project, "Routing unchanged")
	want("root a.test --default --private --expected-revision=3", "Folder: the image default")
	m.item.Active.Folder, m.item.Revision = "web", 3
	want("status a.test", "Active folder: web")

	want("create b.test --type=static")
	want("deploy b.test --private --dir=dist --root=dist/en", "Folder: dist/en", "Ready for activation")
	want("root b.test --private --default --expected-revision=3", "Folder: the whole bundle")
	want("create c.test --type=proxy")
	want("root c.test web --private --expected-revision=3", "Files served first: 2 files, 1536 bytes from folder web", "without signing in")
	for _, args := range []string{
		"root c.test", "root c.test web", "root c.test web --private", "root c.test web --expected-revision=3", "root c.test --private --expected-revision=3",
		"root c.test web --default --private --expected-revision=3", "root c.test web extra --private --expected-revision=3",
		"root c.test web --private --expected-revision=0", "root c.test --default=false --private --expected-revision=3",
		"deploy a.test --private --root=a --root=b" + image, "deploy a.test --private --root=a --default-root" + image,
		"deploy b.test --private --dir=dist --root=a --default-root", "deploy b.test --private --dir=dist --root=",
	} {
		if code, out := run(args); code != 2 {
			t.Error(args, code, out)
		}
	}
}

func TestNodeDatabaseRetryHint(t *testing.T) {
	m := &testSites{databaseErr: io.ErrClosedPipe}
	var output bytes.Buffer
	code := siteCommand(strings.Fields("create app.example --type=node --port=8080 --health=/health --database=postgresql"), &output, &output, m)
	if code != 1 || m.item.Type != "node" || !strings.Contains(output.String(), "Registered app.example") || !strings.Contains(output.String(), "Repeat the same command to finish its database") {
		t.Fatalf("%d: %s", code, output.String())
	}
}
