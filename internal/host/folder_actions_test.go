// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

// stagedFolder gives a registered container site an active staging copy.
func stagedFolder(t *testing.T, m SiteManager, prod site.Site) site.Site {
	t.Helper()
	ctx := t.Context()
	must(t, m.Authorize(prod.Domain, stageRepo))
	c, err := m.Launch(ctx, prod.Domain, sourceImage, 0)
	must(t, err)
	must(t, m.Activate(ctx, prod.Domain, c.ID, "local", 0))
	b, err := m.CloneBaseline(prod.Domain, stageTarget, 1, "")
	must(t, err)
	_, err = m.AllocateStaging(ctx, prod.Domain, stageTarget, b.ID)
	must(t, err)
	must(t, m.Authorize(stageTarget, stageRepo))
	c, err = m.LaunchStaging(ctx, prod.Domain, stageTarget, b.ID)
	must(t, err)
	must(t, m.Activate(ctx, stageTarget, c.ID, "local", 0))
	st, err := m.recorded(stageTarget)
	must(t, err)
	return st
}

type folderReviews struct {
	*testing.T
	SiteManager
}

func (l folderReviews) review(s site.Site, op string, in management.Selection) management.DeploymentPlan {
	l.Helper()
	p, _, err := l.ManagementDeployment(l.Context(), s.ID, op, in)
	must(l.T, err)
	return p
}
func (l folderReviews) refused(s site.Site, op string, in management.Selection, code agent.Refusal) {
	l.Helper()
	_, _, err := l.ManagementDeployment(l.Context(), s.ID, op, in)
	if !errors.Is(err, code) {
		l.Errorf("%s: expected %s, got %v", op, code, err)
	}
}

func folders(p management.DeploymentPlan) string {
	text := func(v *string) string {
		if v == nil {
			return "absent"
		}
		return *v
	}
	return text(p.CurrentFolder) + ">" + text(p.Folder)
}

func TestDashboardContainerFolder(t *testing.T) {
	ctx := t.Context()
	base, d := deploymentLabAt(t, 28)
	checked := &stageDocker{testDocker: d}
	base.connect = func() (candidateEngine, error) { return &processDocker{stageDocker: checked}, nil }
	m := folderReviews{t, base}
	digest := func(image string) string { return strings.TrimPrefix(image, stageRepo+"@") }
	prod, err := m.Create(site.Spec{Domain: stageSource, Type: "docker", Port: 8080, Health: "/"})
	must(t, err)
	must(t, m.Authorize(prod.Domain, stageRepo))

	// The first release can start in a folder.
	first := management.Selection{Digest: digest(sourceImage), Folder: choose("app")}
	if p := m.review(prod, "launch", first); folders(p) != ">app" {
		t.Fatal(folders(p))
	}
	m.refused(prod, "launch", management.Selection{Digest: digest(sourceImage), Folder: choose("/app")}, "invalid")
	prod = applyDeployment(t, base, prod, "launch", first)
	if prod.Candidate.Folder != "app" {
		t.Fatal(prod.Candidate)
	}
	if p := m.review(prod, "activate", management.Selection{Candidate: prod.Candidate.ID, Visibility: "local"}); folders(p) != ">app" || p.Reload {
		t.Fatal(folders(p), p.Reload)
	}
	prod = applyDeployment(t, base, prod, "activate", management.Selection{Candidate: prod.Candidate.ID, Visibility: "local"})

	// Production then changes by promotion only.
	next := management.Selection{Digest: digest(nextNodeImage)}
	if p := m.review(prod, "launch", next); folders(p) != "app>app" {
		t.Fatal(folders(p))
	}
	for _, folder := range []string{"web", ""} {
		m.refused(prod, "launch", management.Selection{Digest: next.Digest, Folder: &folder}, "folder_staging")
	}
	m.refused(prod, "stage-root", management.Selection{Folder: choose("web")}, "stale_plan")

	b, err := m.CloneBaseline(prod.Domain, stageTarget, 1, "")
	must(t, err)
	st, err := m.AllocateStaging(ctx, prod.Domain, stageTarget, b.ID)
	must(t, err)
	must(t, m.Authorize(st.Domain, stageRepo))
	st, err = m.recorded(st.Domain)
	must(t, err)
	web := management.Selection{Folder: choose("web")}
	m.refused(st, "stage-root", web, "deployment_required")
	m.refused(st, "stage-launch", first, "invalid")
	same := management.Selection{Digest: digest(sourceImage)}
	if p := m.review(st, "stage-launch", same); folders(p) != ">app" {
		t.Fatal("the first staging release repeats production", folders(p))
	}
	st = applyDeployment(t, base, st, "stage-launch", same)
	m.refused(st, "stage-root", web, "stage_candidate_pending")
	st = applyDeployment(t, base, st, "stage-activate", management.Selection{Candidate: st.Candidate.ID, Visibility: "local"})

	m.refused(st, "stage-root", management.Selection{Folder: choose("app")}, "folder_same")
	m.refused(st, "stage-root", management.Selection{Folder: choose("../app")}, "invalid")
	m.refused(st, "stage-root", management.Selection{}, "invalid")
	p := m.review(st, "stage-root", web)
	if folders(p) != "app>web" || p.Protected || p.Release != digest(sourceImage) || p.Reload || p.Served != nil {
		t.Fatal(p)
	}
	if other := m.review(st, "stage-root", management.Selection{Folder: choose("")}); other.Plan == p.Plan || folders(other) != "app>" {
		t.Fatal("the plan does not bind the folder", folders(other))
	}

	// The image is checked by the job. The active release stays.
	checked.folderErr = site.FolderMissing
	j, r := reviewDeployment(t, base, st, "stage-root", web)
	if out := m.Execute(ctx, j, r, func() bool { return true }); out != (agent.Result{State: agent.Failed, Info: "folder_missing"}) {
		t.Fatal(out)
	}
	checked.folderErr = nil
	st = applyDeployment(t, base, st, "stage-root", web)
	if c := st.Candidate; c.Folder != "web" || c.Image != sourceImage || st.Active.Folder != "app" || !c.Open() {
		t.Fatal(c)
	}
	st = applyDeployment(t, base, st, "stage-activate", management.Selection{Candidate: st.Candidate.ID, Visibility: "local"})
	if p := m.review(st, "stage-launch", next); folders(p) != "web>web" {
		t.Fatal(folders(p))
	}
	if p := m.review(st, "stage-launch", management.Selection{Digest: next.Digest, Folder: choose("")}); folders(p) != "web>" {
		t.Fatal(folders(p))
	}
	if p := m.review(prod, "stage-promote", management.Selection{}); folders(p) != "app>web" || p.Served != nil {
		t.Fatal(folders(p))
	}

	// A change from the command line in between makes the review stale.
	j, r = reviewDeployment(t, base, st, "stage-root", management.Selection{Folder: choose("public")})
	c, err := m.ChangeFolder(ctx, st.Domain, "other", st.Revision)
	must(t, err)
	must(t, m.Activate(ctx, st.Domain, c.ID, "local", st.Revision))
	if out := m.Execute(ctx, j, r, func() bool { t.Fatal("stale writer"); return true }); out.State != agent.Failed || out.Info != "stale_plan" {
		t.Fatal(out)
	}
}

func TestDashboardFolderSetting(t *testing.T) {
	base, d := deploymentLabAt(t, 28)
	base.connect = func() (candidateEngine, error) { return &stageDocker{testDocker: d, runtime: "test"}, nil }
	m := folderReviews{t, base}
	s, err := m.Create(site.Spec{Domain: stageSource, Type: "php", Port: 8080, Health: "/"})
	must(t, err)
	must(t, m.Authorize(s.Domain, stageRepo))
	c, err := m.LaunchFolder(t.Context(), s.Domain, sourceImage, choose("public"), 0)
	must(t, err)
	must(t, m.Activate(t.Context(), s.Domain, c.ID, "local", 0))
	value := "/app/web"
	for _, name := range []string{"SERVER_ROOT", "CADDY_SERVER_EXTRA_DIRECTIVES"} {
		m.refused(s, "env-set", management.Selection{Name: name, Kind: "setting", Mode: "add", Value: &value, Draft: "test"}, "folder_setting")
	}
}

func TestDashboardFolderNeedsUpgrade(t *testing.T) {
	base, prod, st := stagedStatic(t)
	m := folderReviews{t, base}
	m.refused(st, "stage-root", management.Selection{Folder: choose("web")}, "folder_upgrade")
	if p := m.review(prod, "stage-promote", management.Selection{}); folders(p) != "absent>absent" {
		t.Fatal(folders(p)) // Reviews on schema 27 stay as in v0.3.13.
	}
}

func TestDashboardStaticFolder(t *testing.T) {
	ctx := t.Context()
	base, _ := deploymentLabAt(t, 28)
	m := folderReviews{t, base}
	s, err := m.Create(site.Spec{Domain: stageSource, Type: "static", Health: "/"})
	must(t, err)
	c, err := m.Prepare(ctx, s.Domain, "static", folderBundle(t), 0, false)
	must(t, err)
	must(t, m.Activate(ctx, s.Domain, c.ID, "local", 0))
	b, err := m.CloneBaseline(s.Domain, stageTarget, 1, "")
	must(t, err)
	st, err := m.AllocateStaging(ctx, s.Domain, stageTarget, b.ID)
	must(t, err)
	must(t, m.Activate(ctx, st.Domain, st.Candidate.ID, "local", 0))
	st, err = m.recorded(st.Domain)
	must(t, err)
	s, err = m.recorded(s.Domain)
	must(t, err)
	m.refused(st, "stage-root", management.Selection{Folder: choose("missing")}, "folder_missing")
	m.refused(st, "stage-root", management.Selection{Folder: choose("empty")}, "folder_index")
	m.refused(st, "stage-root", management.Selection{Folder: choose(".")}, "folder_same")
	dist := management.Selection{Folder: choose("dist")}
	if p := m.review(st, "stage-root", dist); folders(p) != ">dist" || !p.Reload || p.Served != nil {
		t.Fatal(p)
	}
	st = applyDeployment(t, base, st, "stage-root", dist)
	if p := m.review(st, "stage-discard", management.Selection{Candidate: st.Candidate.ID}); folders(p) != ">dist" {
		t.Fatal(folders(p))
	}
	activate := management.Selection{Candidate: st.Candidate.ID, Visibility: "local"}
	if p := m.review(st, "stage-activate", activate); folders(p) != ">dist" || !p.Reload {
		t.Fatal(p)
	}
	st = applyDeployment(t, base, st, "stage-activate", activate)
	if p := m.review(st, "stage-root", management.Selection{Folder: choose("dist/en")}); p.Reload {
		t.Fatal("only the first folder reloads the web server")
	}
	if p := m.review(s, "stage-promote", management.Selection{}); folders(p) != ">dist" || !p.Reload {
		t.Fatal(p)
	}
	s = applyDeployment(t, base, s, "stage-promote", management.Selection{})
	if s.Active.Folder != "dist" {
		t.Fatal(s.Active)
	}
	r, _, err := m.ManagementRollback(ctx, s.ID)
	must(t, err)
	if !r.Eligible || folders(management.DeploymentPlan{CurrentFolder: r.CurrentFolder, Folder: r.TargetFolder}) != "dist>" || r.CurrentServed != nil {
		t.Fatal(r)
	}
}

func TestDashboardProxyFiles(t *testing.T) {
	ctx := t.Context()
	base, d := deploymentLabAt(t, 28)
	base.connect = func() (candidateEngine, error) { return &portLab{testDocker: d, ports: "32768 60999"}, nil }
	m := folderReviews{t, base}
	l := &fileLab{T: t, SiteManager: base}
	const name = "api.test"
	s, err := m.Create(site.Spec{Domain: name, Type: "proxy", Health: "/ready"})
	must(t, err)
	live, dir := l.upstream(name, false), assetBundle(t, "one")
	served := func(label string, v *management.Served, files int, bytes int64) {
		t.Helper()
		if files == 0 && v == nil || v != nil && *v == (management.Served{Files: files, Bytes: bytes}) {
			return
		}
		t.Errorf("%s: %+v", label, v)
	}
	l.deploy(name, live, nil, nil, 0)
	s, err = m.recorded(name)
	must(t, err)
	if p := m.review(s, "launch", management.Selection{Origin: live}); p.Served != nil || p.CurrentServed != nil || p.Reload {
		t.Fatal(p)
	}

	// Files prepared on the server show up before activation.
	c, err := m.PrepareRelease(ctx, name, DirectRelease{Kind: "proxy", Input: live, Files: &dir, Folder: choose("web"), Expected: 1})
	must(t, err)
	p := m.review(s, "activate", management.Selection{Candidate: c.ID, Visibility: "local"})
	served("candidate", p.Served, 2, 7)
	served("active", p.CurrentServed, 0, 0)
	if folders(p) != ">web" || !p.Reload {
		t.Fatal(p)
	}
	must(t, m.Activate(ctx, name, c.ID, "local", 1))
	s, err = m.recorded(name)
	must(t, err)
	// Another deployment keeps them, so its review shows them too.
	p = m.review(s, "launch", management.Selection{Origin: live})
	served("kept", p.Served, 2, 7)
	served("kept active", p.CurrentServed, 2, 7)
	if folders(p) != "web>web" || p.Reload {
		t.Fatal(p)
	}

	b, err := m.CloneBaseline(name, stageTarget, 2, "")
	must(t, err)
	st, err := m.AllocateStaging(ctx, name, stageTarget, b.ID)
	must(t, err)
	test := l.upstream(stageTarget, true)
	launch := management.Selection{Origin: test}
	p = m.review(st, "stage-launch", launch)
	served("first staging release", p.Served, 2, 7)
	if folders(p) != ">web" {
		t.Fatal(folders(p))
	}
	st = applyDeployment(t, base, st, "stage-launch", launch)
	st = applyDeployment(t, base, st, "stage-activate", management.Selection{Candidate: st.Candidate.ID, Visibility: "local"})
	m.refused(st, "stage-root", management.Selection{Folder: choose("admin")}, "folder_health")
	all := management.Selection{Folder: choose("web/img")}
	p = m.review(st, "stage-root", all)
	served("smaller folder", p.Served, 1, 4)
	st = applyDeployment(t, base, st, "stage-root", all)
	st = applyDeployment(t, base, st, "stage-activate", management.Selection{Candidate: st.Candidate.ID, Visibility: "local"})
	promote := management.Selection{Origin: live}
	p = m.review(s, "stage-promote", promote)
	served("promoted", p.Served, 1, 4)
	served("live", p.CurrentServed, 2, 7)
	if folders(p) != "web>web/img" {
		t.Fatal(folders(p))
	}

	// Staging without files removes them from production.
	l.deploy(stageTarget, test, choose(""), nil, 2)
	st, err = m.recorded(stageTarget)
	must(t, err)
	m.refused(st, "stage-root", all, "folder_files")
	p = m.review(s, "stage-promote", promote)
	served("removed", p.Served, 0, 0)
	served("still live", p.CurrentServed, 2, 7)
	plan, err := m.Promote(t.Context(), PromotionRequest{Stage: stageTarget, Production: s.Domain, Baseline: st.BaselineID, StageRevision: st.Revision, Upstream: live, Version: "test"}, io.Discard)
	must(t, err)
	served("removed by the command line", plan.Removed, 2, 7)
	s = applyDeployment(t, base, s, "stage-promote", promote)
	if s.Active.Files != "" {
		t.Fatal(s.Active)
	}
	r, _, err := m.ManagementRollback(ctx, s.ID)
	must(t, err)
	served("rollback", r.TargetServed, 2, 7)
	served("rollback current", r.CurrentServed, 0, 0)
	if r.TargetFolder == nil || *r.TargetFolder != "web" || !r.Eligible {
		t.Fatal(r)
	}
	// An unreadable manifest never hides that files are served.
	must(t, os.RemoveAll(m.host.publicRoot()+"/"+s.ID))
	if r, _, err = m.ManagementRollback(ctx, s.ID); err == nil && r.Eligible {
		t.Fatal("offered files which are gone")
	}
}

func TestManagementFolderReads(t *testing.T) {
	ctx := t.Context()
	base, d := deploymentLabAt(t, 28)
	base.connect = func() (candidateEngine, error) { return d, nil }
	m := folderReviews{t, base}
	field := func(v any, path string) string {
		t.Helper()
		data, err := json.Marshal(v)
		must(t, err)
		var fields map[string]json.RawMessage
		must(t, json.Unmarshal(data, &fields))
		return string(fields[path])
	}
	settings := func(s site.Site, want string) {
		t.Helper()
		v, err := m.ManagementSettings(ctx, s.ID)
		must(t, err)
		if got := field(v, "folder"); got != want {
			t.Errorf("settings %s, expected %s", got, want)
		}
	}
	prod, err := m.Create(site.Spec{Domain: stageSource, Type: "docker", Port: 8080, Health: "/"})
	must(t, err)
	settings(prod, `{"ready":true,"active":"","base":"","files":null}`)
	must(t, m.Authorize(prod.Domain, stageRepo))
	for i, folder := range []string{"", "web"} {
		c, err := m.LaunchFolder(ctx, prod.Domain, sourceImage, &folder, int64(i))
		must(t, err)
		status, err := m.ManagementCandidate(ctx, prod.ID)
		must(t, err)
		if field(status.Candidate, "folder") != `"`+folder+`"` || field(status.Candidate, "files") != "null" {
			t.Fatal(status.Candidate)
		}
		must(t, m.Activate(ctx, prod.Domain, c.ID, "local", int64(i)))
	}
	settings(prod, `{"ready":true,"active":"web","base":"/app","files":null}`)
	must(t, m.Rollback(ctx, prod.Domain, 2))
	list, err := m.ManagementReleases(ctx, prod.ID, 25)
	must(t, err)
	if len(list) != 3 || list[0].Folder != "" || list[1].Folder != "web" || list[2].Folder != "" {
		t.Fatal(list)
	}
	detail, err := m.ManagementRelease(ctx, prod.ID, 2)
	must(t, err)
	if field(detail, "folder") != `"web"` || field(detail, "files") != "null" {
		t.Fatal(field(detail, "folder"))
	}

	l := &fileLab{T: t, SiteManager: base}
	const name = "api.test"
	proxy, err := m.Create(site.Spec{Domain: name, Type: "proxy", Health: "/ready"})
	must(t, err)
	live, dir := l.upstream(name, false), assetBundle(t, "one")
	l.deploy(name, live, &dir, choose("web"), 0)
	settings(proxy, `{"ready":true,"active":"web","base":"","files":{"files":2,"bytes":7}}`)
	detail, err = m.ManagementRelease(ctx, proxy.ID, 1)
	must(t, err)
	if field(detail, "files") != `{"files":2,"bytes":7}` {
		t.Fatal(field(detail, "files"))
	}
	b, err := m.CloneBaseline(name, stageTarget, 1, "")
	must(t, err)
	st, err := m.AllocateStaging(ctx, name, stageTarget, b.ID)
	must(t, err)
	test := l.upstream(stageTarget, true)
	l.deploy(st.Domain, test, nil, nil, 0)
	_, err = m.ChangeFolder(ctx, st.Domain, "web/img", 1)
	must(t, err)
	facts, err := m.ManagementStaging(ctx, proxy.ID)
	must(t, err)
	release, candidate := facts.Facts.Release, facts.Facts.Candidate
	if release == nil || release.Folder != "web" || *release.Files != (management.Served{Files: 2, Bytes: 7}) || candidate == nil || candidate.Folder != "web/img" || *candidate.Files != (management.Served{Files: 1, Bytes: 4}) {
		t.Fatal(release, candidate)
	}
	must(t, os.RemoveAll(m.host.publicRoot()+"/"+proxy.ID))
	settings(proxy, `{"ready":true,"active":"web","base":"","files":{"files":0,"bytes":0}}`)
}
