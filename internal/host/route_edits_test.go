// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/keelstead/keelstead/internal/certificate"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/routing"
	"github.com/keelstead/keelstead/internal/site"
)

// routeLab stops the program at one step. A panic runs nothing that comes
// after, but frees the locks and leaves open transactions unwritten, as the end
// of a process does.
type routeLab struct {
	*testRoutes
	stop string
	// stopSecond lets the first of two such steps pass.
	stopSecond bool
	names      map[string]error
	rules      error
	checked    []string
	// Files of imported certificates, and what Caddy presents for a name when it
	// is not a good certificate.
	files     map[string]string
	presented map[string]string
	// stored are the names with an automatic certificate in Caddy's storage. It
	// fetches one while it runs a file that automates the name, unless noACME is
	// set. early lists names that lost their imported one before that.
	stored map[string]bool
	noACME bool
	early  []string
	// watch sees every file that Caddy runs, and shown replaces what it presents.
	watch func(routing.Config)
	// protected are the files of protected sites, and loaded what Caddy read of
	// them. A login has its name and hash.
	protected, loaded map[string]string
	secrets           map[string]int
	open              error
	shown             map[string]routing.Certificate
}

type stopped struct{}

func (r *routeLab) at(step string) {
	if r.stop != step {
		return
	}
	if r.stopSecond {
		r.stopSecond = false
		return
	}
	panic(stopped{})
}

func (r *routeLab) Install(ctx context.Context, from, to routing.Config, recovering bool) error {
	r.at("before install")
	if err := r.readable(to); err != nil {
		return errors.Join(routing.ErrUntouched, err)
	}
	for _, name := range r.imported(r.file) {
		if !slices.Contains(r.imported(to), name) && !r.stored[name] && strings.Contains(string(to.File), "https://"+name) {
			r.early = append(r.early, name)
		}
	}
	loads := r.reloads
	err := r.testRoutes.Install(ctx, from, to, recovering)
	if r.reloads != loads {
		r.loaded = maps.Clone(r.protected)
	}
	if r.watch != nil && err == nil {
		r.watch(r.file)
	}
	r.at("after install")
	return err
}

func (r *routeLab) Restore(ctx context.Context, from, to routing.Config, s site.Site) error {
	r.at("before restore")
	if err := r.readable(to); err != nil {
		return err
	}
	err := r.testRoutes.Restore(ctx, from, to, s)
	if err == nil {
		r.loaded = maps.Clone(r.protected)
	}
	r.at("after restore")
	return err
}

func (r *routeLab) VerifyName(_ context.Context, _ site.Site, name string) error {
	r.checked = append(r.checked, name)
	return r.names[name]
}

func (r *routeLab) VerifyRules(context.Context, site.Site) error { return r.rules }

func (r *routeLab) WriteCertificate(id string, p *certificate.Pair) error {
	r.at("before key")
	if r.files == nil {
		r.files = map[string]string{}
	}
	r.files[id] = p.Fingerprint
	r.at("after key")
	return nil
}

// readable fails like the check of Caddy, which reads the files of all sites.
func (r *routeLab) readable(c routing.Config) error {
	for _, m := range certificateLine.FindAllSubmatch(c.File, -1) {
		if r.files[string(m[1])] == "" {
			return errors.New("Caddy cannot read a certificate")
		}
	}
	for _, m := range protectedLine.FindAllSubmatch(c.File, -1) {
		if r.protected[string(m[1])] == "" {
			return errors.New("Caddy cannot read who may enter")
		}
	}
	return nil
}

var certificateLine = regexp.MustCompile(`tls "[^"]*/([0-9a-f-]+)[.]crt"`)

var protectedLine = regexp.MustCompile(`import /etc/caddy/keelstead/[.]protection/([0-9a-f-]+[.]names|cloudflare)`)

func (r *routeLab) WriteProtection(p routing.Protection, changed bool) (reload bool, err error) {
	r.at("before protection")
	if r.protected == nil {
		r.protected, r.secrets = map[string]string{}, map[string]int{}
	}
	if changed || r.secrets[p.SiteID] == 0 {
		r.secrets[p.SiteID]++
	}
	write := func(name, text string) {
		reload = reload || r.protected[name] != text
		r.protected[name] = text
	}
	if len(p.Networks) > 0 {
		write("cloudflare", fmt.Sprint(p.Networks))
	}
	if len(p.Logins) > 0 {
		var text string
		for _, v := range p.Logins {
			text += v.Name + "=" + string(v.Hash) + " "
		}
		write(p.SiteID+".names", text)
	}
	r.at("after protection")
	return reload, nil
}

func (r *routeLab) SweepProtection(used map[string]bool) error {
	maps.DeleteFunc(r.protected, func(name, _ string) bool {
		id, _, _ := strings.Cut(name, ".")
		return name != "cloudflare" && !used[id]
	})
	return nil
}

func (r *routeLab) TryProtected(ctx context.Context, to routing.Config, p routing.Protection) error {
	return nil
}

func (r *routeLab) VerifyProtection(context.Context, site.Site) error { return r.open }

func (r *routeLab) Reload(context.Context) error {
	r.at("before reload")
	r.reloads++
	r.loaded = maps.Clone(r.protected)
	r.at("after reload")
	return nil
}

func (r *routeLab) RepairCertificate(id string, p *certificate.Pair) error {
	r.at("before repair")
	if r.files == nil {
		r.files = map[string]string{}
	}
	r.files[id] = p.Fingerprint
	return nil
}

func (r *routeLab) SweepCertificates(used map[string]bool) error {
	r.at("before sweep")
	maps.DeleteFunc(r.files, func(id, _ string) bool { return !used[id] })
	return nil
}

// blocks are the parts of a file with a certificate line and their names.
var blockHead = regexp.MustCompile(`(?m)^(https://.*) \{$`)

func (r *routeLab) imported(c routing.Config) (names []string) {
	for name, block := range siteBlocks(c) {
		if certificateLine.MatchString(block) {
			names = append(names, name)
		}
	}
	return names
}

// siteBlocks returns the block of every name in a file.
func siteBlocks(c routing.Config) map[string]string {
	out := map[string]string{}
	text := string(c.File)
	for _, at := range blockHead.FindAllStringSubmatchIndex(text, -1) {
		block, _, _ := strings.Cut(text[at[1]:], "\n}\n")
		for _, address := range strings.Split(text[at[2]:at[3]], ", ") {
			out[strings.TrimSuffix(strings.TrimPrefix(address, "https://"), ":8443")] = block
		}
	}
	return out
}

func (r *routeLab) StoredCertificate(_ site.Site, name string) bool {
	found := r.stored[name]
	block := siteBlocks(r.file)[name]
	imported, automated := certificateLine.MatchString(block), strings.Contains(block, "force_automate")
	if imported && automated {
		r.at("while waiting")
	}
	if !r.noACME && (!imported || automated) {
		if r.stored == nil {
			r.stored = map[string]bool{}
		}
		r.stored[name] = true // There at the next look.
	}
	return found
}

func (r *routeLab) NameCertificate(_ context.Context, s site.Site, name string) routing.Certificate {
	r.at("last check")
	if c, ok := r.shown[name]; ok {
		return c
	}
	c := routing.Certificate{Status: cmp.Or(r.presented[name], "issued"), Issuer: "local", NotAfter: time.Date(2027, 3, 14, 0, 0, 0, 0, time.UTC)}
	if imported, ok := s.Route.Certificate(name); ok {
		c.Issuer, c.Fingerprint = "other", imported.Fingerprint
	}
	return c
}

func liveSite(t *testing.T, m SiteManager, domain string) site.Site {
	t.Helper()
	ctx := t.Context()
	_, err := m.Create(site.Spec{Domain: domain, Type: "docker", Health: "/up", Port: 8080})
	must(t, err)
	must(t, m.Authorize(domain, stageRepo))
	c, err := m.Launch(ctx, domain, sourceImage, 0)
	must(t, err)
	must(t, m.Activate(ctx, domain, c.ID, "local", 0))
	s, err := m.recorded(domain)
	must(t, err)
	return s
}

func newRouteLab(t *testing.T) (SiteManager, *routeLab, site.Site) {
	t.Helper()
	return newRouteLabAt(t, 32)
}

func newRouteLabAt(t *testing.T, schema int) (SiteManager, *routeLab, site.Site) {
	t.Helper()
	m, d := deploymentLabAt(t, schema)
	process := &processDocker{stageDocker: &stageDocker{testDocker: d}, owners: map[string]string{}}
	m.connect = func() (candidateEngine, error) { return process, nil }
	long := nameWait
	nameWait = 500 * time.Millisecond
	t.Cleanup(func() { nameWait = long })
	lab := &routeLab{testRoutes: m.router.(*testRoutes)}
	m.router = lab
	return m, lab, liveSite(t, m, "shop.test")
}

func (r *routeLab) apply(t *testing.T, m SiteManager, domain string, edit routeEdit) (waiting []string, err error) {
	t.Helper()
	defer func() {
		if p := recover(); p != nil {
			if _, ok := p.(stopped); !ok {
				panic(p)
			}
			err = errors.New("stopped")
		}
	}()
	err = m.writeSite(domain, func(db *inventory.Store, s site.Site) error {
		var e error
		waiting, e = m.applyRoute(t.Context(), db, s, edit)
		return e
	})
	return waiting, err
}

func shopRoute() *site.Route {
	return &site.Route{Names: []site.Name{{Name: "www.shop.test", Serves: true}, {Name: "old.shop.test"}}, Code: 302,
		Rules: &site.Routing{Format: 1, Redirects: []site.Redirect{{From: "/a", To: "/b", Code: 301}}}}
}

func TestApplyRoute(t *testing.T) {
	m, lab, s := newRouteLab(t)
	near := liveSite(t, m, "near.test")
	loads := lab.reloads
	waiting, err := lab.apply(t, m, s.Domain, routeEdit{operation: "site.routing", route: shopRoute()})
	must(t, err)
	if len(waiting) != 0 || lab.reloads != loads+1 || strings.Join(lab.checked, " ") != "www.shop.test old.shop.test" {
		t.Fatal(waiting, lab.reloads-loads, lab.checked)
	}
	s, err = m.recorded(s.Domain)
	must(t, err)
	if !reflect.DeepEqual(s.Route, shopRoute().Clean()) {
		t.Fatalf("%+v", s.Route)
	}
	if other, err := m.recorded(near.Domain); err != nil || !other.Equal(near) {
		t.Fatal("changed another site", err)
	}
	// The saved route renders the same file, so nothing later sees a difference.
	must(t, m.Reconcile(t.Context()))
	if lab.reloads != loads+1 {
		t.Fatal("a repair with nothing to do reloads")
	}
	// A deployment and a rollback keep the route and need no reload.
	c, err := m.Launch(t.Context(), s.Domain, strings.Replace(sourceImage, sourceImage[len(sourceImage)-4:], "abcd", 1), 1)
	must(t, err)
	must(t, m.Activate(t.Context(), s.Domain, c.ID, "local", 1))
	must(t, m.Rollback(t.Context(), s.Domain, 2))
	after, err := m.recorded(s.Domain)
	must(t, err)
	if lab.reloads != loads+1 || !reflect.DeepEqual(after.Route, s.Route) || after.Revision != 3 {
		t.Fatal("reloads", lab.reloads-loads, after.Revision)
	}
	// Taking everything away gives the first file back.
	_, err = lab.apply(t, m, s.Domain, routeEdit{operation: "site.routing"})
	must(t, err)
	if s, err = m.recorded(s.Domain); err != nil || s.Route != nil || strings.Contains(string(lab.file.File), "www.shop.test") {
		t.Fatal(s.Route, err)
	}
}

func TestApplyRouteRefusals(t *testing.T) {
	m, lab, s := newRouteLab(t)
	near := liveSite(t, m, "near.test")
	before := lab.file
	for name, route := range map[string]*site.Route{
		"main name of another site": {Names: []site.Name{{Name: near.Domain}}, Code: 301},
		"health path":               {Rules: &site.Routing{Format: 1, Rewrites: []site.Rewrite{{From: "/up", To: "/x"}}}},
		"public name":               {Names: []site.Name{{Name: "shop.example.org"}}, Code: 301},
	} {
		if _, err := lab.apply(t, m, s.Domain, routeEdit{operation: "site.routing", route: route}); err == nil || !equal(before, lab.file) {
			t.Error("accepted: "+name, err)
		}
		must(t, m.withInventory(false, func(db *inventory.Store, _ inventory.Server) error { return requireSettled(db) }))
	}
}

// Whatever fails, the old route is back and the draft can be tried again.
func TestApplyRouteFailures(t *testing.T) {
	m, lab, s := newRouteLab(t)
	before := lab.file
	wrong := errors.New("wrong answer")
	for name, fail := range map[string]func(){
		"main name":    func() { lab.reject = func() {}; lab.down = true },
		"redirect":     func() { lab.rules = wrong },
		"further name": func() { lab.names = map[string]error{"www.shop.test": wrong} },
	} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			defer cancel()
			lab.rules, lab.names, lab.reject, lab.down = nil, nil, nil, false
			fail()
			if name == "main name" {
				short, stop := context.WithCancel(ctx)
				lab.reject, ctx = stop, short
			}
			err := m.writeSite(s.Domain, func(db *inventory.Store, item site.Site) error {
				_, e := m.applyRoute(ctx, db, item, routeEdit{operation: "site.routing", route: shopRoute()})
				return e
			})
			if err == nil {
				t.Fatal("accepted")
			}
			after, e := m.recorded(s.Domain)
			must(t, e)
			if !equal(before, lab.file) || !after.Equal(s) {
				t.Fatal("a failed change left something", err)
			}
		})
	}
	lab.rules, lab.names, lab.reject, lab.down = nil, map[string]error{"www.shop.test": routing.ErrCertificate}, nil, false
	waiting, err := lab.apply(t, m, s.Domain, routeEdit{operation: "site.routing", route: shopRoute()})
	must(t, err)
	if len(waiting) != 1 || waiting[0] != "www.shop.test" {
		t.Fatal("a name without a certificate stays and waits", waiting)
	}
}

// The program can end at any moment. A repair then brings back the route that
// is recorded, and the next change works.
func TestApplyRouteStops(t *testing.T) {
	m, lab, s := newRouteLab(t)
	before := lab.file
	for _, stop := range []string{"begin", "before install", "after install", "commit", "before restore", "after restore"} {
		t.Run(stop, func(t *testing.T) {
			lab.stop, lab.rules = stop, nil
			edit := routeEdit{operation: "site.routing", route: shopRoute()}
			switch stop {
			case "begin":
				edit.begin = func(*sql.Tx, string) error { panic(stopped{}) }
			case "commit":
				edit.commit = func(*sql.Tx) error { panic(stopped{}) }
			case "before restore", "after restore":
				lab.rules = errors.New("wrong answer")
			}
			if _, err := lab.apply(t, m, s.Domain, edit); err == nil {
				t.Fatal("missed the stop")
			}
			lab.stop, lab.rules = "", nil
			if stop != "begin" {
				if err := m.writeSite(s.Domain, func(*inventory.Store, site.Site) error { return nil }); err == nil {
					t.Fatal("another change starts beside an open one")
				}
			}
			must(t, m.Reconcile(t.Context()))
			must(t, m.Reconcile(t.Context()))
			after, err := m.recorded(s.Domain)
			must(t, err)
			if !equal(before, lab.file) || !after.Equal(s) {
				t.Fatal("the repair left something")
			}
		})
	}
	_, err := lab.apply(t, m, s.Domain, routeEdit{operation: "site.routing", route: shopRoute()})
	must(t, err)
}

// Turning the dashboard off must know the file of an open change.
func TestDisableDuringRouteEdit(t *testing.T) {
	m, lab, s := newRouteLab(t)
	lab.stop = "after install"
	if _, err := lab.apply(t, m, s.Domain, routeEdit{operation: "site.routing", route: shopRoute()}); err == nil {
		t.Fatal("missed the stop")
	}
	must(t, m.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
		pending, err := pendingManagementRoute(db)
		if err != nil {
			return err
		}
		if len(pending) != 1 || !equal(pending[0], lab.file) {
			t.Error("does not know the file")
		}
		return nil
	}))
}
