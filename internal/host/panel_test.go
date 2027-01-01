// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/netip"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/routing"
	"github.com/keelstead/keelstead/internal/site"
)

// panelRoutes plays Caddy for the public address, with the state in memory. What
// the real one does is tested in internal/routing.
type panelRoutes struct {
	*routeLab
	state          routing.Panel
	status         string
	end            time.Time
	silent, broken bool
	panelReloads   int
}

func (r *panelRoutes) PublicPanel() routing.Panel { return r.state }

func (r *panelRoutes) OpenPanel(_ context.Context, _ routing.Config, domain string) error {
	if r.broken {
		return errors.New("Caddy refused the file")
	}
	r.state = routing.Panel{Domain: domain, Pending: true}
	r.panelReloads++
	return nil
}

func (r *panelRoutes) KeepPanel(domain string) error {
	r.state = routing.Panel{Domain: domain}
	return nil
}

func (r *panelRoutes) SuspendPanel() error {
	r.state.Pending = r.state.Domain != ""
	return nil
}

func (r *panelRoutes) ClosePanel(context.Context, routing.Config, string, ...routing.Config) error {
	if r.state == (routing.Panel{}) {
		return nil
	}
	if r.broken {
		return errors.New("Caddy does not run")
	}
	r.state = routing.Panel{}
	r.panelReloads++
	return nil
}

func (r *panelRoutes) PanelCertificate(context.Context, string) routing.Certificate {
	return routing.Certificate{Status: r.status, NotAfter: r.end}
}

func (r *panelRoutes) ProbePanel(context.Context, string) error {
	if r.silent {
		return errors.New("no answer")
	}
	return nil
}

const panelDomain = "panel.example.com"

// newPanelLab has an agent's queue with one session at the public address and one
// of the tunnel.
func newPanelLab(t *testing.T) (SiteManager, *panelRoutes, site.Site, *sql.DB) {
	t.Helper()
	m, _, s := newRouteLabAt(t, inventory.ServerSchemaVersion)
	r := &panelRoutes{routeLab: m.router.(*routeLab), status: "issued", end: time.Now().Add(80 * 24 * time.Hour)}
	m.router = r
	m.tools.points = func(_ context.Context, name string) (string, error) { return "here", nil }
	slow, answer, pause := panelCertificateWait, panelAnswerWait, panelPause
	panelCertificateWait, panelAnswerWait, panelPause = 50*time.Millisecond, 50*time.Millisecond, time.Millisecond
	t.Cleanup(func() { panelCertificateWait, panelAnswerWait, panelPause = slow, answer, pause })
	_, stop := labAgent(t, m)
	stop()
	db, err := sql.Open("sqlite", filepath.Join(m.host.data, "queue.db"))
	must(t, err)
	t.Cleanup(func() { db.Close() })
	return m, r, s, db
}

func signIn(t *testing.T, db *sql.DB) {
	t.Helper()
	_, err := db.Exec("DELETE FROM sessions")
	must(t, err)
	for _, panel := range []string{"", panelDomain} {
		_, err = db.Exec("INSERT INTO sessions(digest,account,issued,seen,panel) VALUES(randomblob(32),'x',unixepoch(),unixepoch(),?)", panel)
		must(t, err)
	}
}

func sessionsLeft(t *testing.T, db *sql.DB) (public, tunnel int) {
	t.Helper()
	must(t, db.QueryRow("SELECT count(*) FILTER(WHERE panel<>''),count(*) FILTER(WHERE panel='') FROM sessions").Scan(&public, &tunnel))
	return
}

func savedPanel(t *testing.T, m SiteManager) (p inventory.Panel) {
	t.Helper()
	must(t, m.inventoryContext(t.Context(), false, func(db *inventory.Store, _ inventory.Server) (err error) {
		p, err = db.Panel(t.Context())
		return err
	}))
	return p
}

func TestPanelOnAndOff(t *testing.T) {
	m, r, _, db := newPanelLab(t)
	var steps []string
	before := r.reloads
	must(t, m.OpenPanel(t.Context(), " Panel.Example.com ", func(step string) { steps = append(steps, step) }))
	if !slices.Equal(steps, []string{management.PanelPoints, management.PanelCertificate, management.PanelAnswers}) {
		t.Error(steps)
	}
	if m.PublicHost() != panelDomain || savedPanel(t, m).Domain != panelDomain || r.panelReloads != 1 || r.reloads != before {
		t.Fatal(m.PublicHost(), savedPanel(t, m), r.panelReloads, r.reloads)
	}
	page, err := m.ManagementPanel(t.Context())
	must(t, err)
	if !page.On || page.Domain != panelDomain || page.ExpiresAt != r.end.UTC().Format(time.RFC3339) || !page.Previews || page.Networks == nil {
		t.Errorf("%+v", page)
	}
	if err := m.OpenPanel(t.Context(), "other.example.com", func(string) {}); !errors.Is(err, agent.Refusal("panel_on")) || m.PublicHost() != "" && m.PublicHost() != panelDomain {
		t.Error(err, m.PublicHost())
	}

	signIn(t, db)
	must(t, m.ClosePanel(t.Context()))
	if public, tunnel := sessionsLeft(t, db); public != 0 || tunnel != 1 {
		t.Error("sessions after turning off", public, tunnel)
	}
	if m.PublicHost() != "" || savedPanel(t, m).Domain != "" || r.panelReloads != 2 {
		t.Error(m.PublicHost(), savedPanel(t, m), r.panelReloads)
	}
	// Turning off twice changes nothing, and the name is free again.
	must(t, m.ClosePanel(t.Context()))
	if r.panelReloads != 2 {
		t.Error("another reload")
	}
	must(t, m.OpenPanel(t.Context(), panelDomain, func(string) {}))
}

// Each step that fails names itself, and the state before comes back.
func TestPanelStepsThatFail(t *testing.T) {
	m, r, s, _ := newPanelLab(t)
	db, err := sql.Open("sqlite", m.host.database())
	must(t, err)
	defer db.Close()
	taken := func() {
		_, err := db.Exec("INSERT INTO site_names(site_id,name,serves,enabled) VALUES(?,'taken.example.com',0,1)", s.ID)
		must(t, err)
	}
	here := m.tools.points
	points := func(answer string, err error) func(context.Context, string) (string, error) {
		return func(context.Context, string) (string, error) { return answer, err }
	}
	for _, x := range []struct {
		name, domain, step, code string
		cause                    func()
	}{
		{"no name", "localhost", "", "invalid", func() {}},
		{"an address", "192.0.2.1", "", "invalid", func() {}},
		{"a private name", "site-0a1b2c3d.localhost", "", "invalid", func() {}},
		{"a site has it", "taken.example.com", management.PanelPoints, "domain_taken", taken},
		{"no entry", panelDomain, management.PanelPoints, "dns_missing", func() { m.tools.points = points("missing", nil) }},
		{"another server", panelDomain, management.PanelPoints, "dns_elsewhere", func() { m.tools.points = points("elsewhere", nil) }},
		{"DNS is down", panelDomain, management.PanelPoints, "dns_unavailable", func() { m.tools.points = points("", errors.New("timeout")) }},
		{"no certificate", panelDomain, management.PanelCertificate, "certificate_failed", func() { r.status = "pending" }},
		{"a wrong certificate", panelDomain, management.PanelCertificate, "certificate_failed", func() { r.status = "invalid" }},
		{"no answer", panelDomain, management.PanelAnswers, "panel_silent", func() { r.silent = true }},
		{"Caddy refuses", panelDomain, management.PanelCertificate, "", func() { r.broken = true }},
	} {
		t.Run(x.name, func(t *testing.T) {
			m.tools.points, r.status, r.silent, r.broken = here, "issued", false, false
			x.cause()
			last := ""
			err := m.OpenPanel(t.Context(), x.domain, func(step string) { last = step })
			if err == nil || x.code != "" && !errors.Is(err, agent.Refusal(x.code)) {
				t.Fatal(err)
			}
			if last != x.step {
				t.Error("stopped at", last)
			}
			_, err = db.Exec("DELETE FROM site_names WHERE name='taken.example.com'")
			must(t, err)
			if m.PublicHost() != "" || savedPanel(t, m).Domain != "" || r.state != (routing.Panel{}) {
				t.Error("something stays", m.PublicHost(), savedPanel(t, m), r.state)
			}
		})
	}
}

// A site and the dashboard can never have one name, whoever comes first.
func TestPanelAndSiteNames(t *testing.T) {
	m, _, _, _ := newPanelLab(t)
	must(t, m.inventoryContext(t.Context(), true, func(db *inventory.Store, _ inventory.Server) error {
		if err := db.OpenPanel(t.Context(), "shop.test"); !errors.Is(err, site.ErrConflict) {
			t.Error("the name of a site", err)
		}
		return nil
	}))
	must(t, m.OpenPanel(t.Context(), panelDomain, func(string) {}))
	must(t, m.inventoryContext(t.Context(), false, func(db *inventory.Store, _ inventory.Server) error {
		for name, want := range map[string]bool{panelDomain: true, "site-0a1b2c3d." + panelDomain: true, "www." + panelDomain: false, "example.com": false} {
			if taken, err := db.DomainTaken(t.Context(), name); err != nil || taken != want {
				t.Error(name, taken, err)
			}
		}
		return nil
	}))
}

// The agent or the whole server stops between two steps. The address answers
// nobody meanwhile, and the next writer takes it away.
func TestPanelAfterInterruption(t *testing.T) {
	m, r, _, db := newPanelLab(t)
	for name, left := range map[string]routing.Panel{
		"before the last step": {Domain: panelDomain, Pending: true},
		"before Caddy":         {},
	} {
		must(t, m.inventoryContext(t.Context(), true, func(db *inventory.Store, _ inventory.Server) error { return db.OpenPanel(t.Context(), panelDomain) }))
		r.state = left
		signIn(t, db)
		if m.PublicHost() != "" {
			t.Error(name, "open already")
		}
		must(t, m.inventoryContext(t.Context(), true, func(*inventory.Store, inventory.Server) error { return nil }))
		if public, tunnel := sessionsLeft(t, db); r.state != (routing.Panel{}) || savedPanel(t, m).Domain != "" || public != 0 || tunnel != 1 {
			t.Error(name, r.state, savedPanel(t, m), public, tunnel)
		}
	}
	// A restored inventory can have an address that this server does not.
	must(t, m.OpenPanel(t.Context(), panelDomain, func(string) {}))
	r.state = routing.Panel{Domain: "older.example.com"}
	must(t, m.inventoryContext(t.Context(), true, func(*inventory.Store, inventory.Server) error { return nil }))
	if r.state != (routing.Panel{}) || savedPanel(t, m).Domain != "" {
		t.Error("another address stays", r.state, savedPanel(t, m))
	}
}

// Caddy does not run. The address is closed for everybody all the same, other
// work goes on, and the lines go as soon as Caddy is back.
func TestPanelOffWithoutCaddy(t *testing.T) {
	m, r, _, db := newPanelLab(t)
	must(t, m.OpenPanel(t.Context(), panelDomain, func(string) {}))
	signIn(t, db)
	r.broken = true
	if err := m.ClosePanel(t.Context()); err == nil {
		t.Error("says it is done")
	}
	if public, _ := sessionsLeft(t, db); m.PublicHost() != "" || public != 0 {
		t.Error("still open", m.PublicHost(), public)
	}
	must(t, m.inventoryContext(t.Context(), true, func(*inventory.Store, inventory.Server) error { return nil }))
	r.broken = false
	ctx, cancel := context.WithCancel(t.Context())
	tick := make(chan time.Time)
	go func() { tick <- time.Time{}; cancel() }()
	m.keepPanel(ctx, tick)
	if r.state != (routing.Panel{}) || savedPanel(t, m).Domain != "" {
		t.Error("the lines stay", r.state, savedPanel(t, m))
	}
}

func TestPanelLeads(t *testing.T) {
	list := func(text ...string) (out []netip.Addr) {
		for _, x := range text {
			out = append(out, netip.MustParseAddr(x))
		}
		return
	}
	cloudflare := []netip.Prefix{netip.MustParsePrefix("104.16.0.0/13")}
	public, nat := list("192.0.2.10", "2001:db8::10"), list("10.0.0.5", "fe80::1")
	for _, x := range []struct {
		found, own []netip.Addr
		want       string
	}{
		{nil, public, "missing"},
		{list("192.0.2.10"), public, "here"},
		{list("192.0.2.10", "2001:db8::10"), public, "here"},
		{list("192.0.2.11"), public, "elsewhere"},
		{list("104.16.1.1"), public, "here"},
		{list("104.16.1.1", "192.0.2.11"), public, "elsewhere"},
		{list("192.0.2.10"), nat, "here"},
		{list("10.0.0.7"), nat, "elsewhere"},
		{list("127.0.0.1"), nat, "elsewhere"},
	} {
		if got := panelLeads(x.found, x.own, cloudflare); got != x.want {
			t.Error(x.found, x.own, got)
		}
	}
}

// The password in front is sealed, and only the agent gets its hash back.
func TestPanelProtection(t *testing.T) {
	m, _, _, _ := newPanelLab(t)
	if err := m.SavePanel(t.Context(), "team", nil, nil); err == nil {
		t.Error("basic authentication without a password")
	}
	must(t, m.SavePanel(t.Context(), "team", []byte("a hash"), []string{"192.0.2.0/24"}))
	must(t, m.SavePanel(t.Context(), "crew", nil, []string{"192.0.2.0/24"}))
	g, err := m.PanelGuard(t.Context())
	must(t, err)
	if g.Domain != "" || g.User != "crew" || string(g.Hash) != "a hash" || !slices.Equal(g.Networks, []string{"192.0.2.0/24"}) || len(g.Cloudflare) == 0 {
		t.Errorf("%+v", g)
	}
	page, err := m.ManagementPanel(t.Context())
	must(t, err)
	if page.On || !page.Basic || page.User != "crew" || page.Domain != "" {
		t.Errorf("%+v", page)
	}
	must(t, m.SavePanel(t.Context(), "", nil, nil))
	if g, err = m.PanelGuard(t.Context()); err != nil || g.User != "" || g.Hash != nil || len(g.Networks) != 0 {
		t.Errorf("%+v %v", g, err)
	}
}

type askedNetworks struct{ times *int }

func (a askedNetworks) RoundTrip(*http.Request) (*http.Response, error) {
	*a.times++
	return nil, errors.New("no answer")
}

// The list of Cloudflare is compared while only the dashboard needs it, and the
// alert about certificates covers its address.
func TestPanelCareAfterwards(t *testing.T) {
	w := newWatched(t)
	liveSite(t, w.SiteManager, "shop.test")
	r := &panelRoutes{routeLab: &routeLab{testRoutes: w.router.(*testRoutes)}, status: "issued", end: w.time.Add(60 * 24 * time.Hour)}
	w.watch.m.router = r
	w.watch.m.tools.points = func(context.Context, string) (string, error) { return "here", nil }
	w.services("email")
	m := w.watch.m
	must(t, m.compareCloudflare(t.Context()))
	_, stop := labAgent(t, m)
	stop()
	must(t, m.OpenPanel(t.Context(), panelDomain, func(string) {}))
	asked := 0
	m.tools.cloudflare = askedNetworks{&asked}
	if err := m.compareCloudflare(t.Context()); err == nil || asked == 0 {
		t.Error("nobody asked for the networks", err)
	}
	f, err := m.alertFacts(t.Context())
	must(t, err)
	w.watch.m.router = &certifiedRoutes{r.routeLab, "expiring", w.time.Add(13 * 24 * time.Hour)}
	got := w.watch.m.certificateFindings(t.Context(), f, w.time)
	if len(got) != 1 || got[0].State != agent.Bad || got[0].Name != panelDomain || got[0].Site != "" {
		t.Fatal(got)
	}
	_, where := alertSentence(agent.Notice{Event: agent.EventCertificate, Name: panelDomain, Value: float64(w.time.Unix())}, func(time.Time) string { return "" })
	if where != "Security → Panel access" {
		t.Error(where)
	}
}
