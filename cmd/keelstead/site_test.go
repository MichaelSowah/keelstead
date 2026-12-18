// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"context"
	"io"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/host"
	"github.com/keelstead/keelstead/internal/site"
)

func (s *testSites) AuthorizeOrigin(_ context.Context, domain, url string, test bool) (site.Origin, error) {
	return site.Origin{URL: url}, nil
}
func (s *testSites) Prepare(_ context.Context, domain, kind, input string, _ int64, _ bool) (site.Candidate, error) {
	if kind != s.item.Type || input == "" {
		return site.Candidate{}, site.ErrConflict
	}
	return site.Candidate{Digest: "preview"}, nil
}

type testSites struct {
	item        site.Site
	databaseErr error
}

func (s *testSites) Database(context.Context, string, string, bool) (site.Database, error) {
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

func (s *testSites) Launch(ctx context.Context, domain, image string, expected int64) (site.Candidate, error) {
	if err := s.item.Allows(image); err != nil {
		return site.Candidate{}, err
	}
	s.item.Candidate = site.Candidate{ID: "00000000-0000-4000-8000-000000000001", Image: image, Step: "ready", Port: 32768}
	return s.item.Candidate, nil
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
func (s *testSites) Preview(domain, image string) (site.Plan, error) {
	if domain != s.item.Domain {
		return site.Plan{}, host.ErrPending
	}
	return site.Plan{Site: s.item, Platform: "linux/amd64", Image: image}, nil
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

func TestNodeDatabaseRetryHint(t *testing.T) {
	m := &testSites{databaseErr: io.ErrClosedPipe}
	var output bytes.Buffer
	code := siteCommand(strings.Fields("create app.example --type=node --port=8080 --health=/health --database=postgresql"), &output, &output, m)
	if code != 1 || m.item.Type != "node" || !strings.Contains(output.String(), "Registered app.example") || !strings.Contains(output.String(), "keelstead database create app.example app") {
		t.Fatalf("%d: %s", code, output.String())
	}
}
