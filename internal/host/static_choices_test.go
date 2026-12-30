// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"slices"
	"testing"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

func showing(index string, spa bool, missing string) management.Selection {
	return management.Selection{Static: &management.StaticAnswers{Index: index, SPA: spa, NotFound: missing}}
}

// The same files answer in another way, as a new version.
func TestStaticChoices(t *testing.T) {
	x := newStaticCheckLab(t)
	s := x.setUp(t, "one.test", map[string]string{"index.html": "one", "home.html": "home", "404.html": "gone", "docs/a.html": "a"})
	current := func() management.StaticModel {
		t.Helper()
		page, err := x.ManagementSettings(t.Context(), s.ID)
		must(t, err)
		if page.Runtime.Static == nil || page.Runtime.Health == nil || page.Runtime.Port != nil {
			t.Fatalf("%+v", page.Runtime)
		}
		return *page.Runtime.Static
	}
	if m := current(); m.StaticAnswers != (management.StaticAnswers{Index: "index.html", NotFound: "404.html"}) || !slices.Equal(m.HTML, []string{"index.html", "404.html", "home.html"}) {
		t.Fatalf("%+v", m)
	}
	reloads := x.routes.reloads
	for i, want := range []struct {
		in      management.Selection
		missing string
	}{
		{showing("home.html", false, ""), site.NoMissingPage},
		{showing("index.html", true, ""), site.NoMissingPage}, // The page stays off for later.
		{showing("index.html", false, "404.html"), site.MissingPage},
		{showing("home.html", true, ""), ""},
	} {
		p, _, err := x.ManagementDeployment(t.Context(), s.ID, "runtime", want.in)
		must(t, err)
		if len(management.Requires(p)) != 0 || *p.Static != *want.in.Static || *p.CurrentStatic != current().StaticAnswers || p.Reload || p.Restarts || p.Next != nil || len(p.RemovesFiles) != 0 {
			t.Fatalf("%d: %+v", i, p)
		}
		before := s
		s = applyDeployment(t, x.SiteManager, s, "runtime", want.in)
		now, was := s.Active.Static, before.Active.Static
		if s.Revision != before.Revision+1 || s.Active.Digest != before.Active.Digest || now.Missing != want.missing || current().StaticAnswers != *want.in.Static ||
			now.Origin != was.Origin || now.Name != was.Name || now.Revision != was.Revision || now.Rule != was.Rule {
			t.Fatalf("%d: %+v", i, now)
		}
		must(t, x.checkFiles(t.Context(), s, s.Active))
	}
	if x.routes.reloads != reloads {
		t.Fatal("reloaded")
	}
	// A rollback returns the choices from before, and its review says so.
	back, _, err := x.ManagementRollback(t.Context(), s.ID)
	must(t, err)
	if back.CurrentCode.Files != back.TargetCode.Files || *back.CurrentStatic != current().StaticAnswers || *back.Static != (management.StaticAnswers{Index: "index.html", NotFound: "404.html"}) {
		t.Fatalf("%+v %+v", back.CurrentStatic, back.Static)
	}
	must(t, x.Rollback(t.Context(), "one.test", s.Revision))
	if m := current(); m.StaticAnswers != (management.StaticAnswers{Index: "index.html", NotFound: "404.html"}) {
		t.Fatalf("%+v", m)
	}
	if got := x.versions(t, s); len(got) != 6 || got[1] != "runtime zip ." || got[0] != "rollback zip ." {
		t.Fatal(got)
	}
}

// A version from the terminal keeps its folder and its rule, also one from
// before inventory 37.
func TestStaticChoicesFromTerminal(t *testing.T) {
	l := newStaticLab(t, 36)
	l.register("old.test", true)
	s := l.online("old.test", DirectRelease{Input: l.folder(map[string]string{"index.html": "top", "dist/index.html": "one", "dist/about.html": "about"}), Folder: ptr("dist")})
	if _, _, err := l.ManagementDeployment(l.Context(), s.ID, "runtime", showing("index.html", false, "")); refusedAs(err) != "static_upgrade" {
		t.Fatal(err)
	}
	r, _, _ := openBackup(t, l.SiteManager, l.key, "")
	a, stop := labAgent(t, l.SiteManager)
	a.call("pause", "", nil)
	stop()
	must(t, upgradeInventory(t, t.Context(), l.SiteManager, 37, r.ID))
	p, _, err := l.ManagementDeployment(l.Context(), s.ID, "runtime", showing("about.html", false, ""))
	must(t, err)
	if !p.Reload || !p.CurrentStatic.SPA {
		t.Fatalf("%+v", p)
	}
	s = applyDeployment(t, l.SiteManager, s, "runtime", showing("about.html", false, ""))
	if s.Active.Folder != "dist" || s.Active.Static != (site.Static{Rule: site.TerminalRule, Index: "about.html", Clean: true, Origin: "terminal"}) {
		t.Fatalf("%+v", s.Active)
	}
}

func TestStaticChoicesRefusals(t *testing.T) {
	x := newStaticCheckLab(t)
	s := x.setUp(t, "one.test", map[string]string{"index.html": "one", "my page.html": "x", "docs/a.html": "a"})
	ask := func(s site.Site, in management.Selection) string {
		_, _, err := x.ManagementDeployment(t.Context(), s.ID, "runtime", in)
		if err == nil {
			return ""
		}
		return refusedAs(err)
	}
	for name, v := range map[string]struct {
		in   management.Selection
		code string
	}{
		"nothing wrong":           {showing("index.html", true, ""), ""},
		"no such file":            {showing("home.html", false, ""), "static_index"},
		"a file in a folder":      {showing("docs/a.html", false, ""), "static_index"},
		"a name with a space":     {showing("my page.html", false, ""), "static_index"},
		"no such page":            {showing("index.html", false, "404.html"), "static_missing_page"},
		"a page and single page":  {showing("index.html", true, "404.html"), "static_missing_page"},
		"what a container has":    {management.Selection{Health: "/up"}, "invalid"},
		"both kinds of a setting": {management.Selection{Health: "/up", Static: showing("index.html", true, "").Static}, "invalid"},
	} {
		if got := ask(s, v.in); got != v.code {
			t.Errorf("%s: %q", name, got)
		}
	}
}

// If the switch fails, the site answers as before and nothing waits.
func TestStaticChoicesStopped(t *testing.T) {
	for _, killed := range []bool{false, true} {
		x := newStaticCheckLab(t)
		s := x.setUp(t, "one.test", viteProject)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		j, r := reviewDeployment(t, x.SiteManager, s, "runtime", showing("index.html", false, ""))
		x.routes.reject = func() {
			if killed {
				panic("killed")
			}
			cancel()
		}
		var out agent.Result
		func() {
			defer func() {
				if (recover() == "killed") != killed {
					t.Fatal("not as planned")
				}
			}()
			out = x.Execute(ctx, j, r, func() bool { return true })
		}()
		x.routes.reject = nil
		if killed {
			out = x.Recover(j)
		}
		now, err := x.recorded("one.test")
		must(t, err)
		if out.State != agent.Failed || now.Revision != 1 || now.Candidate.Open() || now.Active != s.Active {
			t.Fatalf("%v %+v", out, now)
		}
		if revision, _, err := x.ManagementRuntime(t.Context(), j.ID); err != nil || revision != 0 {
			t.Fatal(revision, err)
		}
		if s = applyDeployment(t, x.SiteManager, now, "runtime", showing("index.html", false, "")); s.Active.Static.SPA {
			t.Fatalf("%+v", s.Active)
		}
	}
}
