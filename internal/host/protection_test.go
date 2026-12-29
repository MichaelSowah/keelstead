// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"net/netip"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

func newProtectionLab(t *testing.T) (SiteManager, *draftLab, site.Site) {
	t.Helper()
	m, lab, s := newDraftLabAt(t, 35)
	m.tools.lookup = func(_ context.Context, name string) ([]netip.Addr, error) {
		if name == "shop.test" {
			return []netip.Addr{netip.MustParseAddr("104.16.1.1")}, nil
		}
		return nil, errors.New("no answer")
	}
	return m, lab, s
}

func protection(t *testing.T, m SiteManager, id string) management.ProtectionState {
	t.Helper()
	out, err := m.ManagementProtection(t.Context(), id)
	must(t, err)
	return out
}

func siteLogin(name, password string) management.VisitorLogin {
	return management.VisitorLogin{Name: name, Hash: []byte(password)}
}

// traffic is a change of the first screen on top of what is saved.
func traffic(now management.ProtectionState, change func(*management.Traffic), logins ...management.VisitorLogin) management.Selection {
	t := now.Saved
	change(&t)
	return management.Selection{Protection: &management.Protection{State: now.State, Traffic: &t}, Logins: logins}
}

func rules(now management.ProtectionState, list ...management.AccessRule) management.Selection {
	return management.Selection{Protection: &management.Protection{State: now.State, Rules: &list}}
}

func (r *draftLab) entering(s site.Site) string { return r.loaded[s.ID+".names"] }

func review(t *testing.T, m SiteManager, s site.Site, in management.Selection) (management.DeploymentPlan, error) {
	t.Helper()
	p, _, err := m.ManagementDeployment(t.Context(), s.ID, management.SaveProtection, in)
	return p, err
}

func TestProtection(t *testing.T) {
	m, lab, s := newProtectionLab(t)
	now := protection(t, m, s.ID)
	if now.Saved.Basic || !now.HTTPS || now.Private || len(now.Domains) != 1 || !now.Domains[0].Proxied || len(now.Bots) != 5 {
		t.Fatalf("%+v", now)
	}
	// Turning it on needs a name, and a new name needs the password.
	on := func(t *management.Traffic) { t.Basic, t.Names, t.Paths = true, []string{"ann"}, []string{"/webhooks/"} }
	var wrong *management.RoutingError
	if _, err := review(t, m, s, traffic(now, on)); !errors.As(err, &wrong) || wrong.Code != "password_missing" {
		t.Fatal(err)
	}
	if _, err := review(t, m, s, traffic(now, func(t *management.Traffic) { t.Basic = true })); !errors.As(err, &wrong) || wrong.Code != "names_required" {
		t.Fatal(err)
	}
	in := traffic(now, on, siteLogin("ann", "one"))
	loads := lab.reloads
	p, err := review(t, m, s, in)
	must(t, err)
	if lab.tried != 1 || lab.reloads != loads || !slices.Equal(management.Requires(p), []string{"password"}) || strings.Contains(strings.Join(append(p.Lines, p.Changes...), "\n"), "one") {
		t.Fatalf("%d %+v", lab.tried, p)
	}
	s = applyDeployment(t, m, s, management.SaveProtection, in)
	now = protection(t, m, s.ID)
	if lab.reloads != loads+1 || lab.entering(s) != "ann=one " || lab.secrets[s.ID] != 1 || !now.Saved.Basic || !slices.Equal(now.Saved.Names, []string{"ann"}) || now.Changed["ann"] == "" {
		t.Fatalf("%d %q %+v", lab.reloads-loads, lab.entering(s), now)
	}
	if err = m.Reconcile(t.Context()); err != nil || lab.reloads != loads+1 {
		t.Fatal("a repair with nothing to do reloads", err)
	}

	// Another password changes no line of the Caddyfile and is loaded anyway.
	file := lab.file
	s = applyDeployment(t, m, s, management.SaveProtection, traffic(now, func(*management.Traffic) {}, siteLogin("ann", "two")))
	if !equal(file, lab.file) || lab.reloads != loads+2 || lab.entering(s) != "ann=two " || lab.secrets[s.ID] != 2 {
		t.Fatal(lab.reloads-loads, lab.entering(s), lab.secrets)
	}
	// The page that read the first password is too old now.
	if _, err = review(t, m, s, traffic(now, func(t *management.Traffic) { t.Filter = true })); !errors.Is(err, agent.Refusal("stale_plan")) {
		t.Fatal(err)
	}
	// Tighter needs only a confirmation.
	now = protection(t, m, s.ID)
	p, err = review(t, m, s, traffic(now, func(t *management.Traffic) { t.Filter = true }))
	if err != nil || len(management.Requires(p)) != 0 {
		t.Fatal(p.Loosens, err)
	}
	p, err = review(t, m, s, rules(now, management.AccessRule{Type: "Network", Match: "198.51.100.0/24", Action: "Deny"}))
	if err != nil || len(management.Requires(p)) != 0 || len(p.Changes) != 1 {
		t.Fatal(p.Loosens, p.Changes, err)
	}
	p, err = review(t, m, s, rules(now, management.AccessRule{Type: "IP address", Match: "198.51.100.7", Action: "Allow"}))
	if err != nil || len(management.Requires(p)) != 1 {
		t.Fatal(p.Loosens, err)
	}
	// A name that comes back gets a new password.
	s = applyDeployment(t, m, s, management.SaveProtection, traffic(now, func(t *management.Traffic) { t.Names = []string{"bob"} }, siteLogin("bob", "three")))
	now = protection(t, m, s.ID)
	if _, err = review(t, m, s, traffic(now, func(t *management.Traffic) { t.Names = []string{"ann", "bob"} })); !errors.As(err, &wrong) || wrong.Code != "password_missing" {
		t.Fatal(err)
	}
	if lab.entering(s) != "bob=three " {
		t.Fatal(lab.entering(s))
	}
	// The last name cannot go while the site asks for one.
	if _, err = review(t, m, s, traffic(now, func(t *management.Traffic) { t.Names = nil })); !errors.As(err, &wrong) || wrong.Code != "names_required" {
		t.Fatal(err)
	}
	s = applyDeployment(t, m, s, management.SaveProtection, traffic(now, func(t *management.Traffic) { t.Basic, t.Names, t.Paths = false, nil, nil }))
	if lab.protected[s.ID+".names"] != "" || strings.Contains(string(lab.file.File), "keelstead-login") {
		t.Fatal("something is left", lab.protected)
	}
	// Without a name, the version that asks for one cannot come back.
	versions := lab.state(t, m, s.ID).History
	if _, err = m.PreviewRoutingRevert(s.Domain, versions[1].Number); !errors.As(err, &wrong) || wrong.Code != "names_required" || !strings.Contains(err.Error(), "another version") {
		t.Fatal(err)
	}
}

// Cloudflare only warns about every name that does not lead there.
func TestCloudflareOnlyReview(t *testing.T) {
	m, lab, s := newProtectionLab(t)
	_, err := lab.apply(t, m, s.Domain, routeEdit{operation: "site.names", route: &site.Route{Code: 301, Names: []site.Name{{Name: "www.shop.test", Serves: true}}}})
	must(t, err)
	p, err := review(t, m, s, traffic(protection(t, m, s.ID), func(t *management.Traffic) { t.Cloudflare = true }))
	must(t, err)
	if len(p.NotProxied) != 1 || p.NotProxied[0].Name != "www.shop.test" || !p.NotProxied[0].Unknown || len(p.Loosens) != 0 {
		t.Fatalf("%+v", p.NotProxied)
	}
}

// The draft of the Routing tab gets the new rules too. Otherwise it would undo
// them.
func TestProtectionKeepsDraft(t *testing.T) {
	m, lab, s := newProtectionLab(t)
	state := lab.state(t, m, s.ID)
	want := state.Document
	want.Keep, want.Access = 7, true
	_, err := save(t, m, s.ID, 0, want)
	must(t, err)
	s = applyDeployment(t, m, s, management.SaveProtection, traffic(protection(t, m, s.ID), func(t *management.Traffic) { t.Filter = true }))
	after := lab.state(t, m, s.ID)
	if !after.Document.BotFilter || after.Draft.Document == nil || !after.Draft.Document.BotFilter || after.Draft.Document.Keep != 7 || len(after.Draft.Changes) != 1 {
		t.Fatalf("%+v", after.Draft)
	}
}

// Whatever fails and wherever the agent ends, the old password is back.
func TestProtectionStops(t *testing.T) {
	broken := errors.New("everybody can enter")
	for _, stop := range []string{"", "before protection", "after protection", "before reload", "after reload", "before restore", "after restore"} {
		t.Run("stop "+stop, func(t *testing.T) {
			m, lab, s := newProtectionLab(t)
			s = applyDeployment(t, m, s, management.SaveProtection, traffic(protection(t, m, s.ID), func(t *management.Traffic) { t.Basic, t.Names = true, []string{"ann"} }, siteLogin("ann", "one")))
			file, files := lab.file, maps.Clone(lab.protected)
			in := traffic(protection(t, m, s.ID), func(t *management.Traffic) { t.Names = []string{"ann", "bob"} }, siteLogin("bob", "two"))
			j, r := reviewDeployment(t, m, s, management.SaveProtection, in)
			lab.stop = stop
			if stop == "" || strings.Contains(stop, "restore") {
				short, stopNow := context.WithTimeout(t.Context(), 3*time.Second)
				defer stopNow()
				lab.open = broken
				out, cut := func() (out agent.Result, cut bool) {
					defer func() {
						if p := recover(); p != nil {
							cut = true
						}
					}()
					return m.Execute(short, j, r, func() bool { return true }), false
				}()
				if cut != (stop != "") || !cut && (out.State != agent.Failed || out.Info != "route_failed") {
					t.Fatal(cut, out)
				}
			} else if _, cut := lab.run(t, m, j, r); !cut {
				t.Fatal("missed the stop")
			}
			lab.stop, lab.open = "", nil
			if out := m.Recover(j); out.State != agent.Failed || out.Info != "route_failed" {
				t.Fatalf("%+v", out)
			}
			must(t, m.Reconcile(t.Context()))
			if !equal(file, lab.file) || !maps.Equal(files, lab.protected) || lab.entering(s) != "ann=one " {
				t.Fatal(lab.protected, lab.entering(s))
			}
			if now := protection(t, m, s.ID); !slices.Equal(now.Saved.Names, []string{"ann"}) {
				t.Fatal(now.Saved)
			}
			applyDeployment(t, m, s, management.SaveProtection, in)
			if lab.entering(s) != "ann=one bob=two " {
				t.Fatal(lab.entering(s))
			}
		})
	}
}

// Lost files come back from the inventory, and Caddy reads them.
func TestProtectionRepaired(t *testing.T) {
	m, lab, s := newProtectionLab(t)
	s = applyDeployment(t, m, s, management.SaveProtection, traffic(protection(t, m, s.ID), func(t *management.Traffic) { t.Basic, t.Names, t.Cloudflare = true, []string{"ann"}, true }, siteLogin("ann", "one")))
	files := maps.Clone(lab.protected)
	clear(lab.protected)
	loads := lab.reloads
	must(t, m.Reconcile(t.Context()))
	if !maps.Equal(files, lab.protected) || lab.reloads != loads+1 || lab.entering(s) != "ann=one " {
		t.Fatal(lab.protected, lab.reloads-loads)
	}
	// A new version of the site keeps them, also when they were just lost.
	clear(lab.protected)
	c, err := m.Launch(t.Context(), s.Domain, strings.Replace(sourceImage, sourceImage[len(sourceImage)-4:], "abcd", 1), 1)
	must(t, err)
	must(t, m.Activate(t.Context(), s.Domain, c.ID, "local", 1))
	if !maps.Equal(files, lab.protected) {
		t.Fatal(lab.protected)
	}
	s, err = m.recorded(s.Domain)
	must(t, err)
	must(t, m.retire(t.Context(), s.Domain, Confirmation(s), false))
	if lab.protected[s.ID+".names"] != "" {
		t.Fatal("the hashes of a deleted site stay", lab.protected)
	}
}

// A staging copy asks for the same names, and no rule on addresses comes along.
func TestProtectionOfCopies(t *testing.T) {
	m, d, _ := deploymentLabKey(t, 35)
	process := &processDocker{stageDocker: &stageDocker{testDocker: d}, owners: map[string]string{}}
	m.connect = func() (candidateEngine, error) { return process, nil }
	lab := &draftLab{routeLab: &routeLab{testRoutes: m.router.(*testRoutes)}}
	m.router = lab
	m.tools.lookup = func(context.Context, string) ([]netip.Addr, error) { return nil, errors.New("no answer") }
	s := liveSite(t, m, stageSource)
	s = applyDeployment(t, m, s, management.SaveProtection, traffic(protection(t, m, s.ID), func(t *management.Traffic) {
		t.Basic, t.Names, t.Cloudflare, t.Filter, t.Exceptions = true, []string{"ann"}, true, true, []string{"203.0.113.7"}
	}, siteLogin("ann", "one")))
	b, err := m.CloneBaseline(s.Domain, stageTarget, 1, "")
	must(t, err)
	stage, err := m.AllocateStaging(t.Context(), s.Domain, stageTarget, b.ID)
	must(t, err)
	now := protection(t, m, stage.ID)
	if v := now.Saved; !now.Staging || !v.Basic || !v.Filter || v.Cloudflare || len(v.Exceptions) != 0 || !slices.Equal(v.Names, []string{"ann"}) {
		t.Fatalf("%+v", now)
	}
	key := read(t, m.host.key())
	must(t, m.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
		logins, err := db.VisitorLogins(stage, key)
		if err == nil && (len(logins) != 1 || string(logins[0].Hash) != "one") {
			err = errors.New("the copy has another password")
		}
		return err
	}))
	for _, in := range []management.Selection{
		traffic(now, func(t *management.Traffic) { t.Cloudflare = true }),
		rules(now, management.AccessRule{Type: "IP address", Match: "198.51.100.7", Action: "Deny"}),
	} {
		if _, err = review(t, m, stage, in); !errors.Is(err, agent.Refusal("invalid")) {
			t.Error(err)
		}
	}
	// Each has its own names from now on.
	applyDeployment(t, m, stage, management.SaveProtection, traffic(now, func(t *management.Traffic) { t.Basic, t.Names = false, nil }))
	if v := protection(t, m, s.ID).Saved; !v.Basic || len(v.Names) != 1 {
		t.Fatal("production changed", v)
	}
}

type answers map[string]string

func (a answers) RoundTrip(r *http.Request) (*http.Response, error) {
	text, ok := a[r.URL.String()]
	if !ok {
		return nil, errors.New("no answer")
	}
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(text)), Request: r}, nil
}

func useNetworks(t *testing.T, m SiteManager) (management.DeploymentPlan, agent.Result, error) {
	t.Helper()
	p, b, err := m.ManagementDeployment(t.Context(), "", management.AcceptCloudflare, management.Selection{})
	if err != nil {
		return p, agent.Result{}, err
	}
	r := agent.Request{ID: uuid.NewString(), Operation: p.Action, Domain: "ks-" + b.Server + ".localhost", PlanDigest: p.Plan, Selection: &management.Selection{}}
	return p, m.Execute(t.Context(), agent.Job{ID: r.ID, Domain: r.Domain, Binding: b, Operation: p.Action}, r, func() bool { return true }), nil
}

func TestCloudflareNetworks(t *testing.T) {
	m, lab, s := newProtectionLab(t)
	list := answers{}
	m.tools.cloudflare = list
	ctx := t.Context()
	state := func() management.CloudflareState {
		t.Helper()
		out, err := m.ManagementCloudflare(ctx)
		must(t, err)
		return out
	}
	// Without a site that needs the list, nobody is asked.
	must(t, m.compareCloudflare(ctx))
	s = applyDeployment(t, m, s, management.SaveProtection, traffic(protection(t, m, s.ID), func(t *management.Traffic) { t.Cloudflare = true }))
	if err := m.compareCloudflare(ctx); err == nil || state().CheckedAt != "" {
		t.Fatal("a missing answer counts", err)
	}
	var v4, v6 []string
	for _, network := range site.ShippedCloudflare() {
		if network.Addr().Is4() {
			v4 = append(v4, network.String())
		} else {
			v6 = append(v6, network.String())
		}
	}
	list[cloudflareLists[0]] = strings.Join(v4, "\n") + "\n"
	for _, wrong := range []string{"", "<html>", "0.0.0.0/0\n", "2400::/8\n", "2400:cb00::/32\n2400:cb00::/32\n"} {
		list[cloudflareLists[1]] = wrong
		if err := m.compareCloudflare(ctx); err == nil {
			t.Errorf("accepted %q", wrong)
		}
	}
	list[cloudflareLists[1]] = strings.Join(v6, "\n")
	must(t, m.compareCloudflare(ctx))
	if got := state(); got.Changed || got.CheckedAt == "" || !slices.Equal(got.Sites, []string{"shop.test"}) {
		t.Fatalf("the same list: %+v", got)
	}
	if _, _, err := useNetworks(t, m); !errors.Is(err, agent.Refusal("cloudflare_current")) {
		t.Fatal(err)
	}
	list[cloudflareLists[0]] = strings.Join(append(v4[1:], "192.0.2.0/24"), "\n")
	must(t, m.compareCloudflare(ctx))
	if state().Changed {
		t.Fatal("asked again within a day")
	}
	must(t, m.savePublished(publishedNetworks{time.Now().Add(-25 * time.Hour), networkTexts(site.ShippedCloudflare())}))
	must(t, m.compareCloudflare(ctx))
	if got := state(); !got.Changed || !slices.Equal(got.Added, []string{"192.0.2.0/24"}) || !slices.Equal(got.Removed, v4[:1]) || strings.Contains(lab.loaded["cloudflare"], "192.0.2.0/24") {
		t.Fatalf("%+v", got)
	}
	// A list that does not work leaves the old one.
	before := lab.loaded["cloudflare"]
	lab.rules, lab.open = nil, errors.New("open")
	short, stop := context.WithTimeout(ctx, 2*time.Second)
	defer stop()
	if err := m.inventoryContext(short, true, func(db *inventory.Store, _ inventory.Server) error { return m.acceptCloudflare(short, db) }); err == nil || lab.loaded["cloudflare"] != before {
		t.Fatal("a failed list stays", err)
	}
	lab.open = nil
	p, out, err := useNetworks(t, m)
	must(t, err)
	if out.State != agent.Success || !slices.Equal(management.Requires(p), []string{"password"}) || !strings.Contains(lab.loaded["cloudflare"], "192.0.2.0/24") || state().Changed {
		t.Fatal(out, p.Requires, lab.loaded)
	}
}

func TestPublishedNetworksDamaged(t *testing.T) {
	m, _, _ := newProtectionLab(t)
	must(t, os.WriteFile(m.host.published(), []byte("{"), 0600))
	if got, err := m.ManagementCloudflare(t.Context()); err != nil || got.Changed {
		t.Fatal(got, err)
	}
	data, err := json.Marshal(publishedNetworks{time.Now(), []string{"0.0.0.0/0"}})
	must(t, err)
	must(t, os.WriteFile(m.host.published(), data, 0600))
	if got, err := m.ManagementCloudflare(t.Context()); err != nil || got.Changed || len(got.Added) != 0 {
		t.Fatal("a wide network", got, err)
	}
}
