// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

// staged makes the staging copy of a site as the dashboard does.
func (x *staticCheckLab) staged(t *testing.T, prod site.Site) site.Site {
	t.Helper()
	in := management.Selection{StageDomain: "stage.test"}
	prod = applyDeployment(t, x.SiteManager, prod, "stage-prepare", in)
	facts, err := x.ManagementStaging(t.Context(), prod.ID)
	must(t, err)
	in.Baseline = facts.BaselineID
	applyDeployment(t, x.SiteManager, prod, "stage-create", in)
	st, err := x.recorded("stage.test")
	must(t, err)
	return st
}

func (x *staticCheckLab) opened(t *testing.T, st site.Site) site.Site {
	t.Helper()
	return applyDeployment(t, x.SiteManager, st, "stage-activate", management.Selection{Candidate: st.Candidate.ID, Visibility: "local"})
}

// Checked files go straight to the staging copy, and from there to production.
func TestTryStaticInStaging(t *testing.T) {
	x := newStaticCheckLab(t)
	ctx := t.Context()
	prod := x.setUp(t, "one.test", map[string]string{"index.html": "one", "home.html": "one", "404.html": "gone"})
	prod = applyDeployment(t, x.SiteManager, prod, "runtime", showing("home.html", false, ""))
	st := x.staged(t, prod)
	if !st.Candidate.Open() || st.Candidate.Digest != prod.Active.Digest {
		t.Fatalf("%+v", st)
	}

	// The version of production that waits there makes room.
	two := map[string]string{"dist/index.html": "two", "dist/home.html": "two", "dist/404.html": "gone", "readme.md": "not sent"}
	in := chosen(x.zipped(t, prod.ID, two))
	p, _, err := x.ManagementDeployment(ctx, st.ID, "stage-launch", in)
	must(t, err)
	if len(management.Requires(p)) != 0 || p.Project == nil || p.Static == nil || p.Static.Index != "home.html" || p.Static.NotFound != "" || p.CurrentStatic != nil || p.Folder == nil || *p.Folder != "dist" || len(p.RemovesFiles) != 0 {
		t.Fatalf("%+v", p)
	}
	st = applyDeployment(t, x.SiteManager, st, "stage-launch", in)
	if st.Revision != 0 || !st.Candidate.Open() || st.Candidate.Digest != p.Release || st.Candidate.Static.Missing != site.NoMissingPage {
		t.Fatalf("%+v", st.Candidate)
	}
	// Only one version waits at a time.
	if _, _, err = x.ManagementDeployment(ctx, st.ID, "stage-launch", in); refusedAs(err) != "candidate_pending" {
		t.Fatal(err)
	}
	st = x.opened(t, st)
	if x.published(t, st, "home.html") != "two" || x.published(t, st, "readme.md") != "" {
		t.Fatal("other files")
	}
	if now, err := x.recorded("one.test"); err != nil || now.Active != prod.Active || x.published(t, now, "home.html") != "one" {
		t.Fatalf("%+v %v", now, err)
	}

	// Another try, with another answer, and its other choices.
	in = chosen(x.zipped(t, prod.ID, map[string]string{"index.html": "three", "home.html": "three", "404.html": "gone"}))
	st = x.opened(t, applyDeployment(t, x.SiteManager, st, "stage-launch", in))
	st = applyDeployment(t, x.SiteManager, st, "stage-runtime", showing("index.html", true, ""))
	if st.Revision != 3 || !st.Active.Static.SPA || x.published(t, st, "index.html") != "three" {
		t.Fatalf("%+v", st)
	}
	p, _, err = x.ManagementDeployment(ctx, prod.ID, "stage-promote", management.Selection{})
	must(t, err)
	if p.CurrentStatic == nil || p.CurrentStatic.Index != "home.html" || p.Static == nil || *p.Static != (management.StaticAnswers{Index: "index.html", SPA: true}) {
		t.Fatalf("%+v %+v", p.CurrentStatic, p.Static)
	}
	j, r := reviewDeployment(t, x.SiteManager, prod, "stage-promote", management.Selection{})
	if out := x.Execute(ctx, j, r, func() bool { return true }); out.State != agent.Success || x.Recover(j) != out {
		t.Fatal(out)
	}
	now, err := x.recorded("one.test")
	must(t, err)
	if now.Revision != 3 || now.Active.Digest != st.Active.Digest || !now.Active.Static.SPA || now.Active.Static.Index != "index.html" || x.published(t, now, "index.html") != "three" {
		t.Fatalf("%+v", now)
	}
	if got := x.versions(t, now); got[0] != "promote zip ." {
		t.Fatal(got)
	}
}

func TestTryStaticInStagingRefusals(t *testing.T) {
	x := newStaticCheckLab(t)
	ctx := t.Context()
	prod := x.setUp(t, "one.test", twoPages("one"))
	st := x.staged(t, prod)
	c := x.zipped(t, prod.ID, twoPages("two"))
	refuse := func(id, op string, in management.Selection, want string) {
		t.Helper()
		if _, _, err := x.ManagementDeployment(ctx, id, op, in); refusedAs(err) != want {
			t.Errorf("%s: %v, want %s", op, err, want)
		}
	}
	refuse(prod.ID, "launch", chosen(c), "invalid")
	refuse(st.ID, "stage-launch", management.Selection{Prepared: c.ID}, "invalid")
	refuse(st.ID, "stage-launch", management.Selection{Digest: "sha256:" + strings.Repeat("a", 64)}, "invalid")
	other := chosen(c)
	other.Prepared = st.ID
	refuse(st.ID, "stage-launch", other, "prepared_changed")
	other = chosen(c)
	missing := "dist"
	other.Folder = &missing
	refuse(st.ID, "stage-launch", other, "folder_missing")

	// A stop after the old candidate went leaves a copy that takes the files.
	in := chosen(c)
	must(t, x.writeSite(st.Domain, func(db *inventory.Store, s site.Site) error { return db.DiscardArtifact(s) }))
	st = byID(t, x.SiteManager, st.ID)
	if st.Candidate.Open() {
		t.Fatalf("%+v", st.Candidate)
	}
	st = applyDeployment(t, x.SiteManager, st, "stage-launch", in)
	if !st.Candidate.Open() || st.Candidate.Digest == prod.Active.Digest {
		t.Fatalf("%+v", st.Candidate)
	}
}

// If the new files cannot be stored, the copy keeps the version it had.
func TestTryStaticInStagingFails(t *testing.T) {
	x := newStaticCheckLab(t)
	l := &staticLab{T: t, SiteManager: x.SiteManager, routes: x.routes}
	prod := x.setUp(t, "one.test", twoPages("one"))
	st := x.staged(t, prod)
	in := chosen(x.zipped(t, prod.ID, twoPages("two")))
	p, _, err := x.ManagementDeployment(t.Context(), st.ID, "stage-launch", in)
	must(t, err)
	j, r := reviewDeployment(t, x.SiteManager, st, "stage-launch", in)
	// A file where the folder of the new version belongs.
	must(t, os.WriteFile(x.host.publicRoot()+"/"+st.ID+"/"+p.Release, []byte("x"), 0600))
	must(t, os.Chmod(x.host.publicRoot()+"/"+st.ID, 0500))
	out := x.Execute(t.Context(), j, r, func() bool { return true })
	must(t, os.Chmod(x.host.publicRoot()+"/"+st.ID, 0755))
	if out.State != agent.Failed {
		t.Fatal(out)
	}
	st = byID(t, x.SiteManager, st.ID)
	if !st.Candidate.Open() || st.Candidate.Digest != prod.Active.Digest {
		t.Fatalf("%+v", st.Candidate)
	}
	st = x.opened(t, st)
	if names := l.names(st); !slices.Contains(names, prod.Active.Digest) || x.published(t, st, "index.html") != "one" {
		t.Fatal(names)
	}
}
