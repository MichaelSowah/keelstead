// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"context"
	"errors"
	"maps"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/routing"
	"github.com/keelstead/keelstead/internal/site"
)

const (
	publicName = "shop.example.org"
	privateURL = "https://" + privateName + ":9443"
)

// hookRoutes runs a hook around each step of a switch.
type hookRoutes struct {
	router
	installed, verified func() error
	// The last step takes the temporary address away.
	closing, closed func() error
}

func (r *hookRoutes) Restore(ctx context.Context, from, to routing.Config, s site.Site) error {
	last := from.Targets[privateName] != "" && to.Targets[privateName] == ""
	if f := r.closing; last && f != nil {
		r.closing = nil
		if err := f(); err != nil {
			return err
		}
	}
	err := r.router.Restore(ctx, from, to, s)
	if f := r.closed; last && err == nil && f != nil {
		r.closed = nil
		return f()
	}
	return err
}

func (r *hookRoutes) Install(ctx context.Context, from, to routing.Config, recovering bool) error {
	err := r.router.Install(ctx, from, to, recovering)
	if f := r.installed; err == nil && f != nil && !recovering {
		r.installed = nil
		return f()
	}
	return err
}
func (r *hookRoutes) Verify(ctx context.Context, s site.Site) error {
	if f := r.verified; f != nil && !s.Private {
		r.verified = nil
		return f()
	}
	return r.router.Verify(ctx, s)
}

func (r *hookRoutes) served(t *testing.T) string {
	t.Helper()
	inner, ok := r.router.(*testRoutes)
	if !ok {
		t.Fatalf("%T", r.router)
	}
	return strings.Join(slices.Sorted(maps.Keys(inner.file.Targets)), " ")
}

// privateLaravel makes a private site with workers and a backup schedule.
func privateLaravel(t *testing.T) (*setupHost, *hookRoutes, site.Site) {
	t.Helper()
	return privateSite(t, laravelForm())
}

func privateSite(t *testing.T, form *management.Setup) (*setupHost, *hookRoutes, site.Site) {
	t.Helper()
	return privateSiteAt(t, 29, form)
}

func privateSiteAt(t *testing.T, schema int, form *management.Setup) (*setupHost, *hookRoutes, site.Site) {
	t.Helper()
	h := setupHostLab(t, schema)
	routes := &hookRoutes{router: h.router}
	h.router = routes
	h.tools.points = func(context.Context, string) (string, error) { return "here", nil }
	form.Access, form.Domain = "private", privateName
	id := uuid.NewString()
	if _, out := h.run(t, id, "setup", form); out.State != agent.Success {
		t.Fatal(out)
	}
	s, e := h.recorded(privateName)
	must(t, e)
	return h, routes, s
}

func (h *setupHost) publish(t *testing.T, s site.Site, name string) (agent.Job, agent.Result) {
	t.Helper()
	return h.publishIn(t.Context(), t, s, name)
}

func (h *setupHost) publishIn(ctx context.Context, t *testing.T, s site.Site, name string) (agent.Job, agent.Result) {
	t.Helper()
	j, r := reviewDeployment(t, h.SiteManager, s, "publish", management.Selection{Address: name})
	return j, h.Execute(ctx, j, r, func() bool { return true })
}

func (h *setupHost) stillPrivate(t *testing.T, before site.Site, routes *hookRoutes) {
	t.Helper()
	s, e := h.recorded(privateName)
	must(t, e)
	if !s.Private || s.Recovery != before.Recovery || s.ID != before.ID || s.Revision != before.Revision || s.Config != before.Config || s.Active.ID != before.Active.ID || s.Mode != "local" || s.Candidate.Open() || s.Stopped {
		t.Fatalf("not the private site from before: %+v", s)
	}
	if file := routes.served(t); !strings.Contains(file, privateName) || strings.Contains(file, publicName) {
		t.Fatal("wrong route", file)
	}
	if v := h.saved(t, s)["APP_URL"].Value; v != privateURL {
		t.Fatal("saved address", v)
	}
	if _, e = h.recorded(publicName); !errors.Is(e, site.ErrMissing) {
		t.Fatal("both names exist", e)
	}
	if name, e := h.ManagementPreview(t.Context(), s.ID); e != nil || name != privateName {
		t.Fatal("preview closed", name, e)
	}
}

// A name for this computer answers on the port of local sites.
func siteURL(name string) string {
	if strings.HasSuffix(name, ".test") {
		return "https://" + name + ":8443"
	}
	return "https://" + name
}

func (h *setupHost) nowPublic(t *testing.T, before site.Site, routes *hookRoutes, name, mode string) site.Site {
	t.Helper()
	s, e := h.recorded(name)
	must(t, e)
	if s.Private || s.Recovery || s.ID != before.ID || s.ApplicationID != before.ApplicationID || s.Revision != before.Revision+1 || s.Mode != mode || s.Stopped || s.Candidate.Open() || s.Active.Image != before.Active.Image || s.Active.Folder != before.Active.Folder || s.Active.Label != before.Active.Label || s.Active.ID == before.Active.ID {
		t.Fatalf("%+v", s)
	}
	if s.Config != before.Config+1 || s.Active.Config != s.Config {
		t.Fatal("settings left behind", s.Config, s.Active.Config)
	}
	if v := h.saved(t, s)["APP_URL"].Value; v != siteURL(name) || envValue(t, h.docker.env, "APP_URL") != v {
		t.Fatal("application address", v)
	}
	if file := routes.served(t); strings.Contains(file, privateName) || !strings.Contains(file, name) {
		t.Fatal("wrong route", file)
	}
	if _, e = h.recorded(privateName); !errors.Is(e, site.ErrMissing) {
		t.Fatal("both names exist", e)
	}
	if _, e = h.ManagementPreview(t.Context(), s.ID); e == nil {
		t.Fatal("preview still opens")
	}
	return s
}

func (h *setupHost) saved(t *testing.T, s site.Site) (all map[string]site.Setting) {
	t.Helper()
	must(t, h.withInventory(false, func(db *inventory.Store, _ inventory.Server) (e error) {
		all, e = db.Settings(s, s.Config, read(t, h.host.key()))
		return
	}))
	return
}

func TestPutOnline(t *testing.T) {
	for name, mode := range map[string]string{publicName: "public", "online.test": "local"} {
		t.Run(name, func(t *testing.T) {
			h, routes, before := privateLaravel(t)
			timer := filepath.Join(h.units, "keelstead-backup-"+before.ID+".timer")
			schedule := read(t, timer)
			p, _, e := h.ManagementDeployment(t.Context(), before.ID, "publish", management.Selection{Address: name})
			must(t, e)
			if p.NewDomain != name || p.Domain != privateName || p.DNS != "here" || p.Visibility != mode || p.Revision != 1 || p.Release != updateDigest || p.Workers != 2 || !p.Scheduler || p.Publish {
				t.Fatalf("%+v", p)
			}
			j, out := h.publish(t, before, name)
			if out != (agent.Result{State: agent.Success, Info: "complete"}) || h.Recover(j) != out {
				t.Fatal(out, h.Recover(j))
			}
			s := h.nowPublic(t, before, routes, name, mode)
			if h.docker.last.Private || h.docker.last.Domain != name || h.docker.last.Isolated() {
				t.Fatal("started as a private site")
			}
			// Everything that belongs to the site stays with it.
			workers := 0
			for _, p := range workerRecords(t, h.SiteManager, name) {
				workers += map[bool]int{true: 1}[p.Enabled]
			}
			if workers != 3 || len(h.docker.live) != 3 {
				t.Fatal("workers", workers, h.docker.live)
			}
			if string(schedule) != string(read(t, timer)) {
				t.Fatal("schedule changed")
			}
			if h.docker.migrations != 1 || h.pg.provisions != 1 {
				t.Fatal("touched the database")
			}
			releases, e := h.ManagementReleases(t.Context(), s.ID, 5)
			must(t, e)
			if len(releases) != 2 || releases[0].Action != "publish" || releases[1].Action != "deploy" {
				t.Fatal(releases)
			}
			// Jobs from before keep their old name and still open.
			var target management.Target
			must(t, h.withInventory(false, func(db *inventory.Store, v inventory.Server) (e error) {
				target = management.Target{Server: v.ID, Environment: s.ID}
				target.Inventory, e = db.InventoryID()
				return
			}))
			for domain, want := range map[string]bool{privateName: true, name: true, "other.test": false, "site-00000000.localhost": false} {
				target.Domain = domain
				active, e := h.ManagementActive(t.Context(), []management.Target{target})
				must(t, e)
				if active[0] != want || (h.ManagementTarget(t.Context(), target.Server, target.Inventory, s.ID, domain) == nil) != want {
					t.Fatal(domain, active)
				}
			}
			// Later changes and repairs treat it as any other site.
			must(t, h.Reconcile(t.Context()))
			must(t, h.Lifecycle(t.Context(), name, "restart", 2))
			if envValue(t, h.docker.env, "APP_URL") != siteURL(name) {
				t.Fatal("restarted with the old address")
			}
			s, e = h.recorded(name)
			must(t, e)
			if _, _, e = h.ManagementDeployment(t.Context(), s.ID, "publish", management.Selection{Address: "again.example.org"}); e == nil {
				t.Fatal("moved a public site")
			}
		})
	}
}

// The preview serves the running release until HTTPS works on the domain, and
// comes through a refused certificate without a gap.
func TestPutOnlineKeepsPreview(t *testing.T) {
	for _, works := range []bool{true, false} {
		t.Run(map[bool]string{true: "works", false: "fails"}[works], func(t *testing.T) {
			h, routes, before := privateLaravel(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			inner := routes.router.(*testRoutes)
			target, removed, asked := inner.file.Targets[privateName], h.docker.removes, false
			open := func(when string) {
				t.Helper()
				if inner.file.Targets[privateName] != target || !strings.Contains(string(inner.file.File), publicName) {
					t.Error(when, "routes", inner.file.Targets)
				}
				if h.docker.removes != removed {
					t.Error(when, "stopped the private release")
				}
			}
			routes.verified = func() error {
				asked = true
				open("during the check")
				if name, e := h.ManagementPreview(t.Context(), before.ID); e != nil || name != privateName {
					t.Error("preview refused during the check", name, e)
				}
				if works {
					return nil
				}
				cancel()
				return errors.New("no certificate")
			}
			saved := false
			routes.closing = func() error {
				saved = true
				open("before it closes")
				if s, e := h.recorded(publicName); e != nil || s.Private {
					t.Error("closed before the change was saved", e)
				}
				return nil
			}
			_, out := h.publishIn(ctx, t, before, publicName)
			if !asked || saved != works {
				t.Fatal("wrong order", asked, saved)
			}
			if works {
				if out.State != agent.Success {
					t.Fatal(out)
				}
				h.nowPublic(t, before, routes, publicName, "public")
				return
			}
			if out != (agent.Result{State: agent.Failed, Info: "https_failed"}) {
				t.Fatal(out)
			}
			h.stillPrivate(t, before, routes)
		})
	}
}

// Turning the dashboard off recognizes the file at every step of the switch.
func TestPutOnlinePendingRoutes(t *testing.T) {
	die := func() error { panic("killed") }
	for name, arm := range map[string]func(*hookRoutes){
		"installed": func(r *hookRoutes) { r.installed = die },
		"closing":   func(r *hookRoutes) { r.closing = die },
		"closed":    func(r *hookRoutes) { r.closed = die },
	} {
		t.Run(name, func(t *testing.T) {
			h, routes, before := privateLaravel(t)
			arm(routes)
			j, r := reviewDeployment(t, h.SiteManager, before, "publish", management.Selection{Address: publicName})
			func() {
				defer func() {
					if recover() != "killed" {
						t.Fatal("not killed")
					}
				}()
				h.Execute(t.Context(), j, r, func() bool { return true })
			}()
			must(t, h.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
				items, e := db.Sites()
				must(t, e)
				base, e := routing.Render(items)
				must(t, e)
				pending, e := pendingManagementRoute(db)
				must(t, e)
				file := routes.router.(*testRoutes).file
				if !slices.ContainsFunc(append(pending, base), func(c routing.Config) bool { return equal(c, file) }) {
					t.Error("unknown routes", file.Targets)
				}
				return nil
			}))
		})
	}
}

// An address the developer chose is not Keelstead's to change.
func TestPutOnlineKeepsOwnAddress(t *testing.T) {
	// The second is the preview of another site.
	for _, own := range []string{"https://cdn.example.org", "https://site-aaaaaaaa.localhost:9443"} {
		t.Run(own, func(t *testing.T) { putOnlineWith(t, own) })
	}
}

// Only a site on its way online starts with another address than it saved.
func TestOrdinarySiteKeepsAddress(t *testing.T) {
	h := setupHostLab(t, 29)
	f := laravelForm()
	f.Variables = append(f.Variables, management.SetupVariable{Name: "APP_URL", Value: privateURL})
	if _, out := h.run(t, uuid.NewString(), "setup", f); out.State != agent.Success {
		t.Fatal(out)
	}
	check := func() {
		t.Helper()
		s, e := h.recorded(f.Domain)
		must(t, e)
		if saved, live := h.saved(t, s)["APP_URL"].Value, envValue(t, h.docker.env, "APP_URL"); saved != privateURL || live != privateURL {
			t.Fatal(saved, live)
		}
	}
	check()
	must(t, h.Lifecycle(t.Context(), f.Domain, "restart", 1))
	check()
}

func putOnlineWith(t *testing.T, own string) {
	h, _, s := privateLaravel(t)
	_, e := h.ChangeSettings(privateName, map[string]site.Setting{"APP_URL": {Value: own}})
	must(t, e)
	in := management.Selection{Address: publicName}
	if _, _, e = h.ManagementDeployment(t.Context(), s.ID, "publish", in); !errors.Is(e, agent.Refusal("settings_pending")) {
		t.Fatal(e)
	}
	c, e := h.Launch(t.Context(), privateName, s.Active.Image, 1)
	must(t, e)
	if _, _, e = h.ManagementDeployment(t.Context(), s.ID, "publish", in); !errors.Is(e, agent.Refusal("candidate_pending")) {
		t.Fatal(e)
	}
	must(t, h.Activate(t.Context(), privateName, c.ID, "local", 1))
	s, e = h.recorded(privateName)
	must(t, e)
	if _, out := h.publish(t, s, publicName); out.State != agent.Success {
		t.Fatal(out)
	}
	after, e := h.recorded(publicName)
	must(t, e)
	if after.Config != s.Config || after.Active.Config != s.Config || envValue(t, h.docker.env, "APP_URL") != own || h.saved(t, after)["APP_URL"].Value != own {
		t.Fatal("changed the developer's address")
	}
}

func TestPutOnlineRefusals(t *testing.T) {
	h, routes, s := privateLaravel(t)
	other := onlineSite(t, h.SiteManager, "taken.test")
	dns := "here"
	h.tools.points = func(context.Context, string) (string, error) {
		if dns == "" {
			return "", errors.New("no answer")
		}
		return dns, nil
	}
	try := func(id, name string) error {
		_, _, e := h.ManagementDeployment(t.Context(), id, "publish", management.Selection{Address: name})
		return e
	}
	for name, want := range map[string]string{
		"": "invalid", "Shop.example.org": "invalid", "shop.internal": "invalid", "site-00000000.localhost": "invalid", privateName: "invalid", "ks-3f9a1c20.localhost": "invalid", "a_b.example.org": "invalid",
		"taken.test": "domain_taken",
	} {
		if e := try(s.ID, name); !errors.Is(e, agent.Refusal(want)) {
			t.Error(name, e)
		}
	}
	if e := try(other.ID, publicName); !errors.Is(e, agent.Refusal("invalid")) {
		t.Error("moved a public site", e)
	}
	dns = ""
	if e := try(s.ID, publicName); !errors.Is(e, agent.Refusal("dns_unavailable")) {
		t.Error(e)
	}
	// A name on another address may be a proxy. A name that does not exist
	// cannot work, now or when the job starts.
	dns = "elsewhere"
	in := management.Selection{Address: publicName}
	p, _, e := h.ManagementDeployment(t.Context(), s.ID, "publish", in)
	must(t, e)
	if p.DNS != "elsewhere" {
		t.Fatal(p.DNS)
	}
	dns = "missing"
	p, _, e = h.ManagementDeployment(t.Context(), s.ID, "publish", in)
	must(t, e)
	if p.DNS != "missing" {
		t.Fatal(p.DNS)
	}
	creates := h.docker.creates
	if _, out := h.publish(t, s, publicName); out != (agent.Result{State: agent.Failed, Info: "dns_missing"}) {
		t.Fatal(out)
	}
	dns = "here"
	j, r := reviewDeployment(t, h.SiteManager, s, "publish", in)
	dns = "elsewhere"
	if out := h.Execute(t.Context(), j, r, func() bool { t.Fatal("started"); return true }); out != (agent.Result{State: agent.Failed, Info: "stale_plan"}) {
		t.Fatal(out)
	}
	// Another site can take the name while the job waits.
	dns = "here"
	j, r = reviewDeployment(t, h.SiteManager, s, "publish", in)
	_, e = h.Create(site.Spec{Domain: publicName, Type: "static", Health: "/"})
	must(t, e)
	if out := h.Execute(t.Context(), j, r, func() bool { t.Fatal("started"); return true }); out != (agent.Result{State: agent.Failed, Info: "domain_taken"}) {
		t.Fatal(out)
	}
	if h.docker.creates != creates {
		t.Fatal("started a container")
	}
	if name, e := h.ManagementPreview(t.Context(), s.ID); e != nil || name != privateName || !strings.Contains(routes.served(t), privateName) {
		t.Fatal(name, e)
	}
	must(t, h.Lifecycle(t.Context(), privateName, "stop", 1))
	if e := try(s.ID, "free.example.org"); !errors.Is(e, agent.Refusal("site_stopped")) {
		t.Fatal(e)
	}
}

// Whatever stops the change, the private site keeps running as before and
// the next attempt succeeds.
func TestPutOnlineFailures(t *testing.T) {
	broken := errors.New("broken")
	for name, c := range map[string]struct {
		arm  func(*setupHost, *hookRoutes)
		code string
	}{
		"image": {func(h *setupHost, _ *hookRoutes) {
			h.docker.local = nil
			h.docker.pull = func() error { return engine.ErrImagePull }
		}, "image_pull_failed"},
		"start":  {func(h *setupHost, _ *hookRoutes) { h.docker.startErr = broken }, "publish_failed"},
		"reload": {func(_ *setupHost, r *hookRoutes) { r.installed = func() error { return broken } }, "https_failed"},
		"https":  {nil, "https_failed"},
	} {
		t.Run(name, func(t *testing.T) {
			h, routes, before := privateLaravel(t)
			live := len(h.docker.live)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if c.arm != nil {
				c.arm(h, routes)
			} else {
				// End the wait for a certificate at once.
				routes.verified = func() error { cancel(); return broken }
			}
			j, out := h.publishIn(ctx, t, before, publicName)
			if out != (agent.Result{State: agent.Failed, Info: c.code}) || h.Recover(j) != out {
				t.Fatal(out)
			}
			h.docker.startErr, h.docker.pull = nil, nil
			h.stillPrivate(t, before, routes)
			if len(h.docker.live) != live {
				t.Fatal("workers not returned", h.docker.live)
			}
			if _, out = h.publish(t, before, publicName); out.State != agent.Success {
				t.Fatal(out)
			}
			h.nowPublic(t, before, routes, publicName, "public")
		})
	}
}

// The agent dies at any step. The site is then either still private or fully
// online.
func TestPutOnlineCrash(t *testing.T) {
	die := func() error { panic("killed") }
	for name, c := range map[string]struct {
		arm    func(*setupHost, *hookRoutes)
		online bool
	}{
		"start":     {func(h *setupHost, _ *hookRoutes) { h.docker.starting = die }, false},
		"installed": {func(_ *setupHost, r *hookRoutes) { r.installed = die }, false},
		"verify":    {func(_ *setupHost, r *hookRoutes) { r.verified = die }, false},
		"closing":   {func(_ *setupHost, r *hookRoutes) { r.closing = die }, true},
		"closed":    {func(_ *setupHost, r *hookRoutes) { r.closed = die }, true},
		"workers":   {func(h *setupHost, _ *hookRoutes) { h.docker.process = die }, true},
	} {
		t.Run(name, func(t *testing.T) {
			h, routes, before := privateLaravel(t)
			c.arm(h, routes)
			j, r := reviewDeployment(t, h.SiteManager, before, "publish", management.Selection{Address: publicName})
			func() {
				defer func() {
					if recover() != "killed" {
						t.Fatal("not killed")
					}
				}()
				h.Execute(t.Context(), j, r, func() bool { return true })
			}()
			h.docker.starting, h.docker.process, routes.installed, routes.verified = nil, nil, nil, nil
			routes.closing, routes.closed = nil, nil
			out := h.Recover(j)
			if h.Recover(j) != out {
				t.Fatal("recovered twice")
			}
			if c.online {
				if out != (agent.Result{State: agent.Success, Info: "complete"}) {
					t.Fatal(out)
				}
				h.nowPublic(t, before, routes, publicName, "public")
				if len(h.docker.live) != 3 {
					t.Fatal("workers", h.docker.live)
				}
				return
			}
			if out != (agent.Result{State: agent.Failed, Info: "publish_failed"}) {
				t.Fatal(out)
			}
			h.stillPrivate(t, before, routes)
			if _, out = h.publish(t, before, publicName); out.State != agent.Success {
				t.Fatal(out)
			}
		})
	}
}

// A recovered private site has no public name to return to. It gets its first
// one here, and its saved workers can then be started again.
func TestPutRestoredSiteOnline(t *testing.T) {
	form := laravelForm()
	form.Database, form.Migrate = false, false
	h, _, before := privateSite(t, form)
	r, _, data := openBackup(t, h.SiteManager, h.key, "")
	target, run := restoreFixture(t, h.SiteManager, r.ID, data)
	plan, e := run("")
	must(t, e)
	_, e = run(plan.Confirmation)
	must(t, e)
	routes := &hookRoutes{router: target.router}
	target.router = routes
	target.tools = h.tools
	clear(h.docker.live)
	copied := &setupHost{SiteManager: target, docker: h.docker, pg: h.pg, units: h.units}
	s, e := target.recorded(privateName)
	must(t, e)
	if !s.Private || !s.Recovery {
		t.Fatal(s)
	}
	// The recovered copy is private until this finishes.
	routes.installed = func() error { return errors.New("broken") }
	if _, out := copied.publish(t, s, publicName); out.State != agent.Failed || out.Info != "https_failed" {
		t.Fatal(out)
	}
	copied.stillPrivate(t, s, routes)
	if _, out := copied.publish(t, s, publicName); out.State != agent.Success {
		t.Fatal(out)
	}
	live := copied.nowPublic(t, s, routes, publicName, "public")
	if live.ID != before.ID || h.docker.last.Isolated() || len(h.docker.live) != 0 {
		t.Fatal("wrong policy", h.docker.live)
	}
	if envValue(t, h.docker.env, "MAIL_PASSWORD") != setupPassword {
		t.Fatal("still runs with filtered settings")
	}
	env, e := target.ManagementEnvironment(t.Context(), live.ID)
	must(t, e)
	if env.Recovery == nil || env.Recovery.Private || len(env.Recovery.Suspended) != 2 {
		t.Fatalf("%+v", env.Recovery)
	}
	must(t, target.ResumeWorker(t.Context(), publicName, "default"))
	if len(h.docker.live) != 2 {
		t.Fatal(h.docker.live)
	}
}

// A copy gets its own temporary address, while the application's saved one is
// still that of the original. Both came from Keelstead.
func TestPutCopiedSiteOnline(t *testing.T) {
	const address, other = "site-00c0ffee.localhost", "https://site-aaaaaaaa.localhost:9443"
	for name, own := range map[string]string{"supplied": "", "chosen": other} {
		t.Run(name, func(t *testing.T) {
			form := laravelForm()
			form.Database, form.Migrate = false, false
			if own != "" {
				form.Variables = append(form.Variables, management.SetupVariable{Name: "APP_URL", Value: own})
			}
			h, _, _ := privateSite(t, form)
			r, _, data := openBackup(t, h.SiteManager, h.key, privateName)
			path := filepath.Join(t.TempDir(), "site.tar")
			must(t, os.WriteFile(path, data, 0600))
			target, _ := newServer(t)
			var e error
			target.host.data, e = filepath.EvalSymlinks(target.host.data)
			must(t, e)
			target.connect, target.services, target.tools = h.connect, func() []Check { return nil }, h.tools
			plan, e := target.RestoreSite(t.Context(), r.ID, path, address, "", bytes.NewReader(read(t, h.host.key())))
			must(t, e)
			_, e = target.RestoreSite(t.Context(), r.ID, path, address, plan.Confirmation, bytes.NewReader(read(t, h.host.key())))
			must(t, e)
			copied := &setupHost{SiteManager: target, docker: h.docker, pg: h.pg, units: h.units}
			s, e := target.recorded(address)
			must(t, e)
			saved, after := privateURL, "https://"+publicName
			if own != "" {
				saved, after = own, own
			}
			if !s.Private || !s.Recovery || copied.saved(t, s)["APP_URL"].Value != saved || envValue(t, h.docker.env, "APP_URL") != "https://"+address+":9443" {
				t.Fatal(s, copied.saved(t, s)["APP_URL"])
			}
			if _, out := copied.publish(t, s, publicName); out.State != agent.Success {
				t.Fatal(out)
			}
			s, e = target.recorded(publicName)
			must(t, e)
			if v := copied.saved(t, s)["APP_URL"].Value; v != after || envValue(t, h.docker.env, "APP_URL") != after {
				t.Fatal(v, envValue(t, h.docker.env, "APP_URL"))
			}
		})
	}
}

func TestDomainPointsHere(t *testing.T) {
	addr := func(list ...string) (out []netip.Addr) {
		for _, v := range list {
			out = append(out, netip.MustParseAddr(v))
		}
		return
	}
	own := addr("127.0.0.1", "203.0.113.7", "10.0.0.4", "2001:db8::7", "fe80::1")
	for _, c := range []struct {
		found []netip.Addr
		want  string
	}{
		{nil, "missing"},
		{addr("203.0.113.7"), "here"},
		{addr("::ffff:203.0.113.7", "2001:db8::7"), "here"},
		{addr("198.51.100.1"), "elsewhere"},
		// One wrong record already sends some visitors elsewhere.
		{addr("203.0.113.7", "198.51.100.1"), "elsewhere"},
		{addr("203.0.113.7", "2001:db8::99"), "elsewhere"},
		{addr("127.0.0.1"), "elsewhere"},
	} {
		if got := pointsTo(c.found, own); got != c.want {
			t.Error(c.found, got)
		}
	}
}
