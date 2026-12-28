// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/routing"
	"github.com/keelstead/keelstead/internal/site"
)

const (
	oldMain = "store.test"
	newMain = "shop.test"
)

// moveLab is an online Laravel site with workers, a database and a further name.
func moveLab(t *testing.T) (*setupHost, *routeLab, site.Site) {
	t.Helper()
	return moveLabAt(t, 32)
}

func moveLabAt(t *testing.T, schema int) (*setupHost, *routeLab, site.Site) {
	t.Helper()
	h := setupHostLab(t, schema)
	short := nameWait
	nameWait = 0
	t.Cleanup(func() { nameWait = short })
	lab := &routeLab{testRoutes: h.router.(*testRoutes)}
	h.router = lab
	h.tools.points = nil // Names under .test are never looked up.
	f := laravelForm()
	f.Variables = append(f.Variables, management.SetupVariable{Name: site.AddressVariable, Value: "https://" + oldMain + ":8443"})
	if _, out := h.run(t, "11111111-1111-4111-8111-111111111111", "setup", f); out.State != agent.Success {
		t.Fatal(out)
	}
	s, err := h.recorded(oldMain)
	must(t, err)
	s = lab.done(t, h.SiteManager, s, management.AddNames, named("serve", newMain))
	return h, lab, s
}

func (h *setupHost) moved(t *testing.T, before site.Site, lab *routeLab) site.Site {
	t.Helper()
	s := byID(t, h.SiteManager, before.ID)
	if s.Domain != newMain || s.Revision != before.Revision+1 || s.Active.ID == before.Active.ID || s.Candidate.Open() || s.Config != before.Config+1 || s.Active.Config != s.Config ||
		len(s.Route.Names) != 1 || s.Route.Names[0] != (site.Name{Name: oldMain}) {
		t.Fatalf("%+v %+v", s, s.Route)
	}
	want := "https://" + newMain + ":8443"
	if h.saved(t, s)[site.AddressVariable].Value != want || envValue(t, h.docker.env, site.AddressVariable) != want {
		t.Fatal("address of the application")
	}
	if lab.file.Targets[newMain] == "" || lab.file.Targets[oldMain] != "" || len(h.docker.live) != 3 {
		t.Fatal(lab.file.Targets, h.docker.live)
	}
	return s
}

func (h *setupHost) notMoved(t *testing.T, before site.Site, lab *routeLab, file routing.Config) {
	t.Helper()
	s := byID(t, h.SiteManager, before.ID)
	if s.Candidate.Open() {
		t.Fatal("the new release is still there")
	}
	s.Candidate = before.Candidate // A finished attempt stays in the history.
	if !s.Equal(before) || !equal(file, lab.file) || h.saved(t, s)[site.AddressVariable].Value != "https://"+oldMain+":8443" || len(h.docker.live) != 3 {
		t.Fatalf("not the site from before: %+v %v", s, h.docker.live)
	}
}

func TestChangeMainName(t *testing.T) {
	h, lab, before := moveLab(t)
	in := named("", newMain)
	p, _, err := h.ManagementDeployment(t.Context(), before.ID, management.ChangeMainName, in)
	must(t, err)
	if !p.Restarts || !p.MovesAddress || !p.Reload || p.Staging || p.Names[0] != (management.NameReview{Name: newMain}) || !slices.Equal(management.Requires(p), []string{"password"}) {
		t.Fatalf("%+v", p)
	}
	loads := lab.reloads
	s := lab.done(t, h.SiteManager, before, management.ChangeMainName, in)
	h.moved(t, before, lab)
	if lab.reloads != loads+1 || !slices.Contains(lab.checked, oldMain) {
		t.Fatal(lab.reloads-loads, "reloads", lab.checked)
	}
	// Nothing is left, and the site works as any other.
	must(t, h.Reconcile(t.Context()))
	if lab.reloads != loads+1 {
		t.Fatal("a repair with nothing to do reloads")
	}
	must(t, h.Lifecycle(t.Context(), newMain, "restart", s.Revision))
	if v := envValue(t, h.docker.env, site.AddressVariable); v != "https://"+newMain+":8443" {
		t.Fatal(v)
	}
	// And back again.
	s = byID(t, h.SiteManager, s.ID)
	s = lab.done(t, h.SiteManager, s, management.ChangeMainName, named("", oldMain))
	if s.Domain != oldMain || h.saved(t, s)[site.AddressVariable].Value != "https://"+oldMain+":8443" {
		t.Fatal(s.Domain)
	}
}

func TestChangeMainNameReview(t *testing.T) {
	h, lab, s := moveLab(t)
	try := func(name string) string {
		t.Helper()
		p, _, err := h.ManagementDeployment(t.Context(), s.ID, management.ChangeMainName, named("", name))
		var code agent.Refusal
		if errors.As(err, &code) {
			return string(code)
		}
		must(t, err)
		return p.Names[0].Refused
	}
	lab.presented = map[string]string{newMain: "waiting"}
	if got := try(newMain); got != "certificate_waiting" {
		t.Error(got)
	}
	if _, out := lab.send(t, h.SiteManager, s, management.ChangeMainName, named("", newMain)); out.Info != "certificate_waiting" {
		t.Error(out)
	}
	lab.presented = nil
	for name, want := range map[string]string{oldMain: "invalid", "other.test": "not_found"} {
		if got := try(name); got != want {
			t.Error(name, got)
		}
	}
	_, err := h.ChangeSettings(oldMain, map[string]site.Setting{"A": {Value: "b"}})
	must(t, err)
	if got := try(newMain); got != "settings_pending" {
		t.Error(got)
	}
	must(t, h.Lifecycle(t.Context(), oldMain, "restart", s.Revision))
	must(t, h.Lifecycle(t.Context(), oldMain, "stop", s.Revision+1))
	if got := try(newMain); got != "site_stopped" {
		t.Error(got)
	}
	fresh, err := h.Create(site.Spec{Domain: "fresh.test", Type: "static", Health: "/"})
	must(t, err)
	fresh = lab.done(t, h.SiteManager, fresh, management.AddNames, named("serve", "www.fresh.test"))
	s = fresh
	if got := try("www.fresh.test"); got != "deployment_required" {
		t.Error(got)
	}
}

// An address that the developer chose stays.
func TestChangeMainNameKeepsOwnAddress(t *testing.T) {
	h, lab, s := moveLab(t)
	const own = "https://cdn.example.org"
	_, err := h.ChangeSettings(oldMain, map[string]site.Setting{site.AddressVariable: {Value: own}})
	must(t, err)
	must(t, h.Lifecycle(t.Context(), oldMain, "restart", s.Revision))
	s = byID(t, h.SiteManager, s.ID)
	if p, _, err := h.ManagementDeployment(t.Context(), s.ID, management.ChangeMainName, named("", newMain)); err != nil || p.MovesAddress {
		t.Fatal(p.MovesAddress, err)
	}
	after := lab.done(t, h.SiteManager, s, management.ChangeMainName, named("", newMain))
	if after.Config != s.Config || h.saved(t, after)[site.AddressVariable].Value != own || envValue(t, h.docker.env, site.AddressVariable) != own {
		t.Fatal("changed the developer's address")
	}
}

func TestChangeMainNameFails(t *testing.T) {
	h, lab, before := moveLab(t)
	file := lab.file
	lab.rules = errors.New("wrong answer")
	if _, out := lab.send(t, h.SiteManager, before, management.ChangeMainName, named("", newMain)); out != (agent.Result{State: agent.Failed, Info: inventory.MainNameFailed}) {
		t.Fatal(out)
	}
	h.notMoved(t, before, lab, file)
	lab.rules = nil
	lab.done(t, h.SiteManager, before, management.ChangeMainName, named("", newMain))
	h.moved(t, before, lab)
}

// The program can end at every write. Then either the old site is there with
// its old name, or the change is finished.
func TestChangeMainNameStops(t *testing.T) {
	for _, stop := range []string{"start", "workers", "before install", "after install", "before marker", "after marker", "before restore", "after restore"} {
		for _, repair := range []string{"agent", "reconcile"} {
			t.Run(stop+"/"+repair, func(t *testing.T) {
				h, lab, before := moveLab(t)
				file := lab.file
				lab.stop = stop
				die := func() error { panic(stopped{}) }
				finished := strings.Contains(stop, "marker") || stop == "workers"
				switch stop {
				case "start":
					h.docker.starting = die
				case "workers":
					h.docker.process = die // The workers of the new release.
				}
				if strings.Contains(stop, "marker") {
					// The second write of the same change takes the old marker away.
					lab.stop, lab.stopSecond = strings.Replace(stop, "marker", "install", 1), true
				} else if strings.Contains(stop, "restore") {
					lab.rules = errors.New("wrong answer")
				}
				j, out := lab.send(t, h.SiteManager, before, management.ChangeMainName, named("", newMain))
				if out.State != "stopped" {
					t.Fatal("missed the stop", out)
				}
				lab.stop, lab.rules, h.docker.starting, h.docker.process = "", nil, nil, nil
				// Turning the dashboard off must know the file.
				must(t, h.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
					items, err := db.Sites()
					must(t, err)
					base, err := routing.Render(items)
					must(t, err)
					pending, err := pendingManagementRoute(db)
					must(t, err)
					if !slices.ContainsFunc(append(pending, base), func(c routing.Config) bool { return equal(c, lab.file) }) {
						t.Error("unknown routes", lab.file.Targets)
					}
					return nil
				}))
				var found agent.Result
				if repair == "reconcile" {
					// The operator is faster than the agent. The first pass repairs the
					// routes, the second one removes the unused release.
					must(t, h.Reconcile(t.Context()))
					must(t, h.Reconcile(t.Context()))
					if found = h.Recover(j); found.State == agent.Review {
						found = agent.Result{State: agent.Failed, Info: inventory.MainNameFailed}
					}
				} else {
					found = h.Recover(j)
				}
				if finished {
					if found.State != agent.Success {
						t.Fatal(found)
					}
					h.moved(t, before, lab)
					return
				}
				if found != (agent.Result{State: agent.Failed, Info: inventory.MainNameFailed}) {
					t.Fatal(found)
				}
				h.notMoved(t, before, lab, file)
				lab.done(t, h.SiteManager, before, management.ChangeMainName, named("", newMain))
				h.moved(t, before, lab)
			})
		}
	}
}

// Static files and a proxy have no container. The same journal moves them.
func TestChangeMainNameOfFiles(t *testing.T) {
	for _, stop := range []string{"", "before install", "after install", "before marker", "after marker"} {
		t.Run(stop, func(t *testing.T) {
			m, lab, _ := newNamesLab(t)
			dir := t.TempDir()
			must(t, os.WriteFile(filepath.Join(dir, "index.html"), []byte("<h1>shop</h1>"), 0644))
			_, err := m.Create(site.Spec{Domain: "files.test", Type: "static", Health: "/"})
			must(t, err)
			c, err := m.Prepare(t.Context(), "files.test", "static", dir, 0, false)
			must(t, err)
			must(t, m.Activate(t.Context(), "files.test", c.ID, "local", 0))
			before, err := m.recorded("files.test")
			must(t, err)
			before = lab.done(t, m, before, management.AddNames, named("serve", "www.files.test"))
			file := lab.file
			lab.stop = stop
			if strings.Contains(stop, "marker") {
				lab.stop, lab.stopSecond = strings.Replace(stop, "marker", "install", 1), true
			}
			p, _, err := m.ManagementDeployment(t.Context(), before.ID, management.ChangeMainName, named("", "www.files.test"))
			must(t, err)
			if p.Restarts || p.MovesAddress {
				t.Fatalf("%+v", p)
			}
			j, out := lab.send(t, m, before, management.ChangeMainName, named("", "www.files.test"))
			lab.stop = ""
			if stop != "" {
				if out.State != "stopped" {
					t.Fatal(out)
				}
				out = m.Recover(j)
			}
			s := byID(t, m, before.ID)
			if stop == "" || strings.Contains(stop, "marker") {
				if out.State != agent.Success || s.Domain != "www.files.test" || s.Route.Names[0].Name != "files.test" || s.Revision != before.Revision+1 || lab.file.Targets["files.test"] != "" {
					t.Fatal(out, s.Domain, lab.file.Targets)
				}
				return
			}
			if out != (agent.Result{State: agent.Failed, Info: inventory.MainNameFailed}) || s.Domain != "files.test" || s.Revision != before.Revision || s.Candidate.Open() || !equal(file, lab.file) {
				t.Fatal(out, s.Domain)
			}
		})
	}
}
