// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

// chosen is what Deploy update sends for the first public folder of a check.
func chosen(c management.FileCheck) management.Selection {
	return management.Selection{Prepared: c.ID, Folder: &c.Public[0].Path, SPA: &c.Public[0].SPA}
}

// deploy sends another version of a static site and puts it online.
func (x *staticCheckLab) deploy(t *testing.T, s site.Site, files map[string]string) site.Site {
	t.Helper()
	applyDeployment(t, x.SiteManager, s, "update", chosen(x.zipped(t, s.ID, files)))
	s, err := x.recorded(s.Domain)
	must(t, err)
	return s
}

// steps are the stages of an update as its page shows them.
func (x *staticCheckLab) steps(t *testing.T, j agent.Job, in management.Selection, out agent.Result) string {
	t.Helper()
	list, next, _, err := x.ManagementUpdate(t.Context(), j.ID, in, out.State, out.Info)
	must(t, err)
	var text []string
	for _, v := range list {
		text = append(text, strings.TrimSuffix(v.ID+"="+v.State+":"+v.Code, ":"))
	}
	return strings.TrimSpace(strings.Join(text, " ") + " " + next)
}

func (x *staticCheckLab) versions(t *testing.T, s site.Site) (list []string) {
	t.Helper()
	rows, err := x.ManagementReleases(t.Context(), s.ID, 50)
	must(t, err)
	for _, r := range rows {
		text := r.Action
		if r.Code != nil {
			text += " " + r.Code.Origin + " " + r.Code.Folder
		}
		if r.Kept != nil && !*r.Kept {
			text += " gone"
		}
		list = append(list, text)
	}
	return
}

func TestStaticUpdate(t *testing.T) {
	x := newStaticCheckLab(t)
	s := x.setUp(t, "one.test", viteProject)
	reloads := x.routes.reloads
	c := x.zipped(t, s.ID, map[string]string{"build/index.html": "two", "build/404.html": "gone", "build/about.html": "about", "docs/index.html": "docs"})
	if len(c.Public) != 2 {
		t.Fatalf("%+v", c.Public)
	}
	in := chosen(c)
	in.Backup = true
	p, _, err := x.ManagementDeployment(t.Context(), s.ID, "update", in)
	must(t, err)
	if len(management.Requires(p)) != 0 || p.Release != c.Public[0].Digest || p.Reload || *p.CurrentStatic != (management.StaticAnswers{Index: "index.html", SPA: true}) || *p.Static != (management.StaticAnswers{Index: "index.html", NotFound: "404.html"}) ||
		*p.Folder != "build" || p.CurrentCode.Folder != "dist" || p.TargetCode.Folder != "build" || p.Project == nil || len(p.RemovesFiles) != 0 {
		t.Fatalf("%+v", p)
	}
	backups := x.archives(t)
	j, r := reviewDeployment(t, x.SiteManager, s, "update", in)
	out := x.Execute(t.Context(), j, r, func() bool { return true })
	if out.State != agent.Success || x.steps(t, j, in, out) != "backup=done download=done test=done switch=done" || x.Recover(j) != out {
		t.Fatal(out, x.steps(t, j, in, out))
	}
	first := s
	if s, err = x.recorded("one.test"); err != nil || s.Revision != 2 || s.Active.Static.SPA || s.Active.Static.Missing != site.MissingPage || x.published(t, s, "about.html") != "about" || x.routes.reloads != reloads {
		t.Fatalf("%+v %v", s.Active, err)
	}
	if x.archives(t) != backups+1 {
		t.Fatal("no backup")
	}

	// A rollback gives back the files and the choices.
	must(t, x.Rollback(t.Context(), "one.test", 2))
	if s, err = x.recorded("one.test"); err != nil || s.Active.Digest != first.Active.Digest || s.Active.Static != first.Active.Static || x.routes.reloads != reloads {
		t.Fatalf("%+v %v", s.Active, err)
	}
	if got := x.versions(t, s); !slices.Equal(got, []string{"rollback zip dist", "deploy zip build", "deploy zip dist"}) {
		t.Fatal(got)
	}
}

// The page sends a name with every version. It stays with these files, as for
// the sites that run a program.
func TestStaticVersionNames(t *testing.T) {
	x := newStaticCheckLab(t)
	s := x.setUp(t, "one.test", viteProject)
	names := func() (list []string) {
		t.Helper()
		rows, err := x.ManagementReleases(t.Context(), s.ID, 50)
		must(t, err)
		for _, r := range rows {
			list = append(list, r.Label)
		}
		return
	}
	in := chosen(x.zipped(t, s.ID, map[string]string{"index.html": "two", "home.html": "home"}))
	in.Label = "Spring menu"
	s = applyDeployment(t, x.SiteManager, s, "update", in)
	s = applyDeployment(t, x.SiteManager, s, "runtime", showing("home.html", false, ""))
	if got := names(); !slices.Equal(got, []string{"Spring menu", "Spring menu", ""}) {
		t.Fatal(got)
	}
	in = chosen(x.zipped(t, s.ID, map[string]string{"index.html": "three"}))
	in.Label = "Summer menu"
	p, _, err := x.ManagementDeployment(t.Context(), s.ID, "update", in)
	must(t, err)
	if len(p.RemovesFiles) != 1 || p.RemovesFiles[0].Revision != 1 {
		t.Fatalf("%+v", p.RemovesFiles)
	}
	s = applyDeployment(t, x.SiteManager, s, "update", in)
	must(t, x.Rollback(t.Context(), "one.test", s.Revision))
	if got := names(); !slices.Equal(got, []string{"Spring menu", "Summer menu", "Spring menu", "Spring menu", ""}) {
		t.Fatal(got)
	}
	for _, bad := range []string{" x", "two\nlines", strings.Repeat("x", 129)} {
		in.Label = bad
		if _, _, err := x.ManagementDeployment(t.Context(), s.ID, "update", in); refusedAs(err) != "invalid" {
			t.Fatalf("%q: %v", bad, err)
		}
	}
}

func TestStaticUpdateRefusals(t *testing.T) {
	x := newStaticCheckLab(t)
	s := x.setUp(t, "one.test", viteProject)
	other := x.setUp(t, "other.test", viteProject)
	c := x.zipped(t, s.ID, map[string]string{"index.html": "two"})
	ask := func(s site.Site, change func(*management.Selection)) string {
		in := chosen(c)
		change(&in)
		_, _, err := x.ManagementDeployment(t.Context(), s.ID, "update", in)
		if err == nil {
			return ""
		}
		return refusedAs(err)
	}
	wrong := "dist"
	for name, v := range map[string]struct {
		change func(*management.Selection)
		code   string
	}{
		"nothing wrong":   {func(*management.Selection) {}, ""},
		"another folder":  {func(in *management.Selection) { in.Folder = &wrong }, "folder_missing"},
		"no folder":       {func(in *management.Selection) { in.Folder, in.SPA = nil, nil }, "invalid"},
		"another check":   {func(in *management.Selection) { in.Prepared = uuid.NewString() }, "prepared_changed"},
		"an image":        {func(in *management.Selection) { *in = management.Selection{Digest: updateDigest} }, "invalid"},
		"a health path":   {func(in *management.Selection) { in.Health = "/up" }, "invalid"},
		"a migration":     {func(in *management.Selection) { in.Migrate, in.Backup = true, true }, "invalid"},
		"a left out step": {func(in *management.Selection) { in.Omit = []int{0} }, "invalid"},
	} {
		if got := ask(s, v.change); got != v.code {
			t.Errorf("%s: %q", name, got)
		}
	}
	if got := ask(other, func(*management.Selection) {}); got != "prepared_changed" {
		t.Error("files of another site", got)
	}

	// Another version waits.
	dir, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	must(t, os.WriteFile(filepath.Join(dir, "index.html"), []byte("three"), 0644))
	waiting, err := x.PrepareRelease(t.Context(), "one.test", DirectRelease{Kind: "static", Input: dir, Expected: 1})
	must(t, err)
	if got := ask(s, func(*management.Selection) {}); got != "candidate_pending" {
		t.Error("a waiting version", got)
	}
	must(t, x.Discard("one.test", waiting.ID))

	// The review is old as soon as something else goes online.
	j, r := reviewDeployment(t, x.SiteManager, s, "update", chosen(c))
	x.deploy(t, s, map[string]string{"index.html": "four"})
	if out := x.Execute(t.Context(), j, r, func() bool { return true }); out != (agent.Result{State: agent.Failed, Info: "stale_plan"}) {
		t.Fatal(out)
	}
}

// The process can end while an update copies its files or switches to them.
func TestStaticUpdateStopped(t *testing.T) {
	x := newStaticCheckLab(t)
	s := x.setUp(t, "one.test", viteProject)
	in := chosen(x.zipped(t, s.ID, map[string]string{"index.html": "two"}))
	j, r := reviewDeployment(t, x.SiteManager, s, "update", in)
	x.routes.reject = func() { panic("killed") }
	func() {
		defer func() {
			if recover() != "killed" {
				t.Fatal("not killed")
			}
		}()
		x.Execute(t.Context(), j, r, func() bool { return true })
	}()
	x.routes.reject = nil
	out := x.Recover(j)
	if out.State != agent.Failed || x.steps(t, j, in, out) != "backup=skipped download=done test=done switch=failed:"+out.Info+" continue" {
		t.Fatal(out, x.steps(t, j, in, out))
	}
	s, err := x.recorded("one.test")
	must(t, err)
	if s.Revision != 1 || !s.Candidate.Open() || x.published(t, s, "assets/a.js") != "x" {
		t.Fatalf("%+v", s)
	}
	// The page offers to put the prepared version online.
	applyDeployment(t, x.SiteManager, s, "activate", management.Selection{Candidate: s.Candidate.ID, Visibility: s.Mode})
	if s, err = x.recorded("one.test"); err != nil || s.Revision != 2 || x.published(t, s, "index.html") != "two" {
		t.Fatalf("%+v %v", s, err)
	}
}

// Another repository or folder for a static site needs only the password, and
// the site itself stays as it is.
func TestStaticSource(t *testing.T) {
	x := newStaticCheckLab(t)
	s := x.setUp(t, "one.test", viteProject)
	for _, source := range []site.Source{{Repository: "acme/site", Branch: "gh-pages"}, {Repository: "acme/site", Branch: "main", Folder: "docs"}} {
		in := management.Selection{Source: &source}
		p, _, err := x.ManagementDeployment(t.Context(), s.ID, management.SaveSource, in)
		must(t, err)
		if !slices.Equal(management.Requires(p), []string{"password"}) || *p.Source != source {
			t.Fatalf("%+v", p)
		}
		if now := applyDeployment(t, x.SiteManager, s, management.SaveSource, in); now.Active != s.Active || now.Revision != s.Revision {
			t.Fatalf("%+v", now)
		}
		page, err := x.ManagementFiles(t.Context(), s.ID)
		must(t, err)
		if page.Source.Repository != source.Repository || page.Source.Branch != source.Branch || page.Source.Folder != source.Folder {
			t.Fatalf("%+v", page.Source)
		}
	}
}
