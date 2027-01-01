// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

func (l *proxyLab) form(domain, url string) *management.Setup {
	access := "public"
	if site.PreviewHost(domain) {
		access = "private"
	}
	return &management.Setup{Type: "proxy", Access: access, Domain: domain, Upstream: url, Health: "/"}
}

func (l *proxyLab) setup(id, op string, form *management.Setup, between func()) (management.DeploymentPlan, agent.Result) {
	l.t.Helper()
	in := management.Selection{Draft: uuid.NewString(), Setup: form}
	if op == "setup" {
		form.Environment = id
	}
	p, b, err := l.ManagementDeployment(l.t.Context(), id, op, in)
	must(l.t, err)
	if !slices.Contains(management.Requires(p), "password") {
		l.t.Fatal("a proxy without the password")
	}
	r := agent.Request{ID: uuid.NewString(), Operation: op, Domain: p.Domain, ExpectedRevision: p.Revision, PlanDigest: p.Plan, Selection: &in}
	j := agent.Job{ID: r.ID, Domain: p.Domain, Binding: b, Operation: op, ExpectedRevision: p.Revision}
	j.Action = "signed"
	if between != nil {
		between()
	}
	return p, l.Execute(l.t.Context(), j, r, func() bool { return true })
}

func TestProxySetup(t *testing.T) {
	l := newProxyLab(t)
	id, yes, no := uuid.NewString(), true, false
	p, out := l.setup(id, "setup", l.form("shop.example.org", " http://LOCALHOST:3000"), nil)
	if out.State != agent.Success || strings.Join(p.Stages, " ") != "register check online" || p.Type != "proxy" || !p.Exposes || p.Repository != "" || p.Memory != 0 {
		t.Fatalf("%+v %+v", out, p)
	}
	if v := p.Proxy.Next; p.Proxy.Current != nil || v != (management.ProxyTarget{Upstream: "http://localhost:3000", Address: "127.0.0.1:3000", Health: "/", KeepHost: true, Local: true}) {
		t.Fatal(v)
	}
	s := l.site("shop.example.org")
	if s.ID != id || s.Revision != 1 || s.Mode != "public" || s.Active.Host != site.SendsVisitor || s.Follows || l.last.Host != s.Domain {
		t.Fatalf("%+v", s)
	}

	// A public service, followed, with the name of the visitor.
	form := l.form("api.example.org", "https://example.com")
	form.Follow, form.KeepHost = true, &yes
	if _, out = l.setup(uuid.NewString(), "setup", form, nil); out.State != agent.Success {
		t.Fatal(out)
	}
	if s = l.site("api.example.org"); !s.Follows || s.Active.Host != site.SendsVisitor {
		t.Fatalf("%+v", s)
	}

	// Only me for now, and then for everybody.
	form = l.form(previewName, "http://10.0.0.5:3000")
	form.KeepHost = &no
	if p, out = l.setup(uuid.NewString(), "setup", form, nil); out.State != agent.Success || p.Exposes {
		t.Fatal(out)
	}
	if s = l.site(previewName); !s.Private || s.Mode != "local" || s.Active.Host != site.SendsUpstream {
		t.Fatalf("%+v", s)
	}
	in := management.Selection{Address: "nas.example.org"}
	p, _, err := l.ManagementDeployment(t.Context(), s.ID, "publish", in)
	must(t, err)
	if !p.Exposes || !slices.Contains(management.Requires(p), "password") {
		t.Fatal("a private service goes public without the password")
	}
	j, r := reviewDeployment(t, l.SiteManager, s, "publish", in)
	if out = l.Execute(t.Context(), j, r, func() bool { return true }); out.State != agent.Success {
		t.Fatal(out)
	}
	if s = l.site("nas.example.org"); s.Private || s.Mode != "public" || s.Active.Origin.Address != "10.0.0.5:3000" || s.Active.Host != site.SendsUpstream {
		t.Fatalf("%+v", s)
	}
}

// DNS gives the addresses of one name in any order.
func TestProxySetupKeepsTheShownAddress(t *testing.T) {
	l := newProxyLab(t)
	const one, two, three = "93.184.216.34", "93.184.216.35", "93.184.216.36"
	look := func(answers ...string) string {
		t.Helper()
		l.names["example.com"] = answers
		got, err := l.CheckUpstream(t.Context(), management.UpstreamInput{Upstream: "https://example.com"})
		must(t, err)
		return got.Address
	}
	if a, b := look(one, two), look(two, one); a != b {
		t.Fatalf("the form shows %s and then %s", a, b)
	}

	// The form sends the address that it showed, whatever DNS says first now,
	// and the job keeps to it.
	for domain, shown := range map[string]string{"a.example.org": one, "b.example.org": two} {
		form := l.form(domain, "https://example.com")
		form.Shown = shown + ":443"
		l.names["example.com"] = []string{three, two, one}
		p, out := l.setup(uuid.NewString(), "setup", form, func() { l.names["example.com"] = []string{one, two, three} })
		if out.State != agent.Success || p.Address != form.Shown || l.site(domain).Active.Origin.Address != form.Shown {
			t.Fatal(domain, out, p.Address, l.site(domain).Active.Origin)
		}
	}

	// It is not replaced by another one when DNS has left it.
	form := l.form("c.example.org", "https://example.com")
	form.Shown, form.Environment = three+":443", uuid.NewString()
	l.names["example.com"] = []string{one, two}
	_, _, err := l.ManagementDeployment(t.Context(), form.Environment, "setup", management.Selection{Draft: uuid.NewString(), Setup: form})
	if !errors.Is(err, agent.Refusal(site.OriginAddress)) || site.RefusedField(err) != "upstream" {
		t.Fatal(err, site.RefusedField(err))
	}

	// A later try may take another one, and its review says which.
	id, form := uuid.NewString(), l.form("d.example.org", "https://example.com")
	form.Health, form.Shown = "/missing", two+":443"
	if _, out := l.setup(id, "setup", form, nil); out.State != agent.Failed || out.Info != "upstream_status" {
		t.Fatal(out)
	}
	l.names["example.com"] = []string{three, one}
	p, out := l.setup(id, "setup-continue", &management.Setup{Health: "/up"}, func() { l.names["example.com"] = []string{one, three} })
	if out.State != agent.Success || p.Address != one+":443" || l.site("d.example.org").Active.Origin.Address != p.Address {
		t.Fatal(out, p.Address)
	}
}

func TestProxySetupRefusals(t *testing.T) {
	l := newProxyLab(t)
	review := func(form *management.Setup, code site.OriginError, field string) {
		t.Helper()
		form.Environment = uuid.NewString()
		_, _, err := l.ManagementDeployment(t.Context(), form.Environment, "setup", management.Selection{Draft: uuid.NewString(), Setup: form})
		if !errors.Is(err, agent.Refusal(code)) || site.RefusedField(err) != field {
			t.Errorf("%s: %v in %q", form.Upstream, err, site.RefusedField(err))
		}
	}
	review(l.form("a.example.org", "http://169.254.169.254"), site.OriginForbidden, "upstream")
	review(l.form("a.example.org", "https://a.example.org"), site.OriginDNS, "upstream")
	follow := l.form("a.example.org", "http://10.0.0.5")
	follow.Follow = true
	review(follow, site.OriginFollow, "")
	if len(l.dialed) != 0 {
		t.Fatal("connected to", l.dialed)
	}

	// The service has to answer before the site goes online. Then the operator
	// corrects the health path.
	id, form := uuid.NewString(), l.form("a.example.org", "https://example.com")
	form.Health, form.Follow = "/missing", true
	if _, out := l.setup(id, "setup", form, nil); out.State != agent.Failed || out.Info != "upstream_status" {
		t.Fatal(out)
	}
	if s := l.site("a.example.org"); s.Revision != 0 || s.Candidate.Open() {
		t.Fatalf("%+v", s)
	}
	l.names["example.com"] = []string{"93.184.216.35"} // It moved meanwhile.
	p, out := l.setup(id, "setup-continue", &management.Setup{Health: "/up"}, nil)
	if out.State != agent.Success || p.Address != "93.184.216.35:443" || p.Proxy.Next.Health != "/up" {
		t.Fatal(out, p.Proxy)
	}
	if s := l.site("a.example.org"); s.Revision != 1 || s.Health != "/up" || s.Active.Origin.Address != "93.184.216.35:443" || !s.Follows {
		t.Fatalf("%+v", s)
	}

	// DNS says something else after the review.
	dialed := len(l.dialed)
	_, out = l.setup(uuid.NewString(), "setup", l.form("b.example.org", "https://example.com"), func() { l.names["example.com"] = []string{"10.0.0.1"} })
	if out.State != agent.Failed || out.Info != "stale_plan" || len(l.dialed) != dialed {
		t.Fatal(out)
	}
	if _, err := l.recorded("b.example.org"); !errors.Is(err, site.ErrMissing) {
		t.Fatal(err)
	}

	// An inventory from before knows none of it.
	old, _ := deploymentLabAt(t, inventory.AppsSchemaVersion-1)
	form = l.form("a.example.org", "https://example.com")
	form.Environment = uuid.NewString()
	if _, _, err := old.ManagementDeployment(t.Context(), form.Environment, "setup", management.Selection{Draft: uuid.NewString(), Setup: form}); !errors.Is(err, agent.Refusal(site.OriginUpgrade)) {
		t.Fatal(err)
	}
}
