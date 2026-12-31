// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"crypto/x509"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"filippo.io/age"
	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

// proxyLab answers for every public and private address with one server of its
// own. Its certificate fits example.com and nothing else.
type proxyLab struct {
	SiteManager
	t      *testing.T
	id     age.Identity // Reads its backups.
	ports  *portLab
	names  map[string][]string // What DNS says. No entry means no answer.
	dialed []string
	status atomic.Int32
	owner  string // The program on every port of this server.
	last   http.Request
}

func newProxyLab(t *testing.T) *proxyLab {
	t.Helper()
	m, d, id := deploymentLabKey(t, inventory.AppsSchemaVersion)
	l := &proxyLab{t: t, id: id, ports: &portLab{testDocker: d, ports: "32768 60999"}, owner: "node",
		names: map[string][]string{"example.com": {"93.184.216.34"}, "nas.home.arpa": {"10.0.0.5"}}}
	l.status.Store(200)
	answer := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		l.last = *r
		if strings.HasPrefix(r.URL.Path, "/missing") {
			w.WriteHeader(404)
			return
		}
		w.WriteHeader(int(l.status.Load()))
	})
	secure, plain := httptest.NewTLSServer(answer), httptest.NewServer(answer)
	t.Cleanup(secure.Close)
	t.Cleanup(plain.Close)
	roots := x509.NewCertPool()
	roots.AddCert(secure.Certificate())
	m.connect = func() (candidateEngine, error) { return l.ports, nil }
	m.tools.lookup = func(_ context.Context, name string) (out []netip.Addr, err error) {
		list, ok := l.names[strings.TrimSuffix(name, ".")]
		if !ok {
			return nil, &net.DNSError{Err: "timeout", Name: name, IsTimeout: true}
		}
		for _, ip := range list {
			out = append(out, netip.MustParseAddr(ip))
		}
		return out, nil
	}
	m.tools.points = pointsHere
	m.tools.reaches = ownPorts{
		addresses: func() ([]netip.Addr, error) { return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil },
		listeners: func(uint16) ([]string, error) { return []string{l.owner}, nil },
	}
	m.tools.upstream = site.Prober{Roots: roots, Dial: func(ctx context.Context, network, address string) (net.Conn, error) {
		l.dialed = append(l.dialed, address)
		to := plain
		if strings.HasSuffix(address, ":443") {
			to = secure
		}
		return (&net.Dialer{}).DialContext(ctx, network, to.Listener.Addr().String())
	}}
	l.SiteManager = m
	return l
}

// online puts a proxy online the way the terminal does.
func (l *proxyLab) online(domain, url string) site.Site {
	l.t.Helper()
	_, err := l.Create(site.Spec{Domain: domain, Type: "proxy", Health: "/"})
	must(l.t, err)
	_, err = l.AuthorizePrivate(l.t.Context(), domain, url, false)
	must(l.t, err)
	c, err := l.Prepare(l.t.Context(), domain, "proxy", url, 0, false)
	must(l.t, err)
	must(l.t, l.Activate(l.t.Context(), domain, c.ID, "public", 0))
	return l.site(domain)
}

func (l *proxyLab) site(domain string) site.Site {
	l.t.Helper()
	s, err := l.recorded(domain)
	must(l.t, err)
	return s
}

func (l *proxyLab) review(s site.Site, in management.ProxyChange) (management.DeploymentPlan, error) {
	p, _, err := l.ManagementDeployment(l.t.Context(), s.ID, "runtime", management.Selection{Proxy: &in})
	return p, err
}

func (l *proxyLab) change(s site.Site, in management.ProxyChange) site.Site {
	l.t.Helper()
	return applyDeployment(l.t, l.SiteManager, s, "runtime", management.Selection{Proxy: &in})
}

func (l *proxyLab) refused(s site.Site, in management.ProxyChange, code site.OriginError, field string) {
	l.t.Helper()
	before := len(l.dialed)
	_, err := l.review(s, in)
	if !errors.Is(err, agent.Refusal(code)) || site.RefusedField(err) != field {
		l.t.Errorf("%+v: %v in %q, not %s in %q", in, err, site.RefusedField(err), code, field)
	}
	if len(l.dialed) != before {
		l.t.Errorf("%+v: connected to %s before the refusal", in, l.dialed[before:])
	}
}

func TestProxySettings(t *testing.T) {
	l := newProxyLab(t)
	s := l.online("shop.example.org", "https://example.com")
	if s.Active.Host != site.SendsUpstream || l.last.Host != "example.com" {
		t.Fatal(s.Active, l.last.Host)
	}
	yes, no := true, false

	// Nothing about it asks DNS while the destination stays.
	l.names = nil
	s = l.change(s, management.ProxyChange{Health: "/ready"})
	if s.Revision != 2 || s.Health != "/ready" || s.Active.Host != site.SendsUpstream || l.last.URL.Path != "/ready" {
		t.Fatal(s)
	}
	s = l.change(s, management.ProxyChange{KeepHost: &yes})
	if s.Revision != 3 || s.Active.Host != site.SendsVisitor || l.last.Host != s.Domain {
		t.Fatal(s.Active, l.last.Host)
	}

	// Another address of the same service, chosen from what DNS says.
	l.names = map[string][]string{"example.com": {"93.184.216.35", "93.184.216.36"}}
	l.refused(s, management.ProxyChange{Address: "93.184.216.37"}, site.OriginAddress, "address")
	l.refused(s, management.ProxyChange{Address: "93.184.216.36:8443"}, site.OriginAddress, "address")
	s = l.change(s, management.ProxyChange{Address: "93.184.216.36"})
	if s.Active.Origin.Address != "93.184.216.36:443" || s.Active.Host != site.SendsVisitor || s.Active.Label != "New address 93.184.216.36:443" {
		t.Fatal(s.Active)
	}

	// Following changes no version, and to stop needs no password.
	p, err := l.review(s, management.ProxyChange{Follow: &yes})
	must(t, err)
	if p.Proxy.Version || !p.Proxy.Next.Follow || p.Proxy.Current.Follow || !slices.Contains(management.Requires(p), "password") {
		t.Fatal(p.Proxy)
	}
	at := s.Revision
	s = l.follow(s, true)
	if !s.Follows || s.Revision != at {
		t.Fatal(s)
	}
	p, err = l.review(s, management.ProxyChange{Follow: &no})
	must(t, err)
	if len(management.Requires(p)) != 0 {
		t.Fatal(management.Requires(p))
	}
	settings, err := l.ManagementSettings(t.Context(), s.ID)
	must(t, err)
	if v := settings.Runtime.Proxy; v == nil || !v.Follow || !v.CanFollow || !v.KeepHost || v.Host != "example.com" || v.Previous != "93.184.216.34:443" || v.ChangedAt == "" || v.Local || v.Private {
		t.Fatal(settings.Runtime.Proxy)
	}

	// A private destination ends it, and says so in the review.
	l.names["nas.home.arpa"] = []string{"10.0.0.5"}
	l.refused(s, management.ProxyChange{Upstream: "http://nas.home.arpa", Follow: &yes}, site.OriginFollow, "")
	p, err = l.review(s, management.ProxyChange{Upstream: "HTTP://NAS.home.arpa:3000 "})
	must(t, err)
	if !p.Exposes || !p.Proxy.Next.Private || p.Proxy.Next.Follow || p.Proxy.Next.Upstream != "http://nas.home.arpa:3000" || p.Address != "10.0.0.5:3000" {
		t.Fatal(p.Exposes, p.Proxy.Next)
	}
	s = l.change(s, management.ProxyChange{Upstream: "http://nas.home.arpa:3000", Address: "10.0.0.5:3000", Label: "Own server"})
	if s.Active.Label != "Own server" || s.Follows || s.Active.Origin.Address != "10.0.0.5:3000" || s.Active.Host != site.SendsVisitor {
		t.Fatal(s)
	}
	if _, err = l.review(s, management.ProxyChange{Upstream: "http://nas.home.arpa:3000"}); !errors.Is(err, agent.Refusal("same_release")) {
		t.Fatal(err)
	}
}

// follow changes only the switch, which leaves no version in the journal.
func (l *proxyLab) follow(s site.Site, on bool) site.Site {
	l.t.Helper()
	j, r := reviewDeployment(l.t, l.SiteManager, s, "runtime", management.Selection{Proxy: &management.ProxyChange{Follow: &on}})
	if out := l.Execute(l.t.Context(), j, r, func() bool { return true }); out.State != agent.Success {
		l.t.Fatal(out)
	}
	return l.site(s.Domain)
}

func TestProxyRefusals(t *testing.T) {
	l := newProxyLab(t)
	s := l.online("shop.example.org", "https://example.com")
	l.names["good.test"] = []string{"93.184.216.40"}
	l.names["metadata.test"] = []string{"169.254.169.254"}
	l.names["here.test"] = []string{"127.0.0.1"}
	l.names["both.test"] = []string{"93.184.216.34", "10.0.0.5"}
	l.names["one-bad.test"] = []string{"93.184.216.34", "169.254.169.254"}
	l.names["six.test"] = []string{"2606:4700::1111"}
	l.names["empty.test"] = []string{}
	l.names["docker.test"] = []string{"172.17.0.3"}
	for url, code := range map[string]site.OriginError{
		"http://good.test":               site.OriginInsecure,
		"https://metadata.test":          site.OriginForbidden,
		"http://169.254.169.254":         site.OriginForbidden,
		"http://here.test:3000":          site.OriginForbidden,
		"https://one-bad.test":           site.OriginForbidden,
		"http://docker.test:3000":        site.OriginForbidden,
		"http://127.0.0.1:5432":          site.OriginForbidden,
		"http://localhost:2019":          site.OriginForbidden,
		"http://2130706433:3000":         site.OriginInvalid,
		"http://0x7f.0.0.1:3000":         site.OriginInvalid,
		"http://[::ffff:127.0.0.1]:3000": site.OriginIPv6,
		"https://both.test":              site.OriginMixed,
		"https://six.test":               site.OriginIPv6,
		"https://empty.test":             site.OriginUnknown,
		"https://silent.test":            site.OriginDNS,
		"https://good.test/path":         site.OriginInvalid,
		"https://me:pw@good.test":        site.OriginInvalid,
		"http://127.0.0.1:40000":         site.OriginTemporary,
	} {
		l.refused(s, management.ProxyChange{Upstream: url}, code, "upstream")
	}
	l.owner = "sshd"
	l.refused(s, management.ProxyChange{Upstream: "http://127.0.0.1:3000"}, site.OriginForbidden, "upstream")
	l.owner = "node"

	// What goes wrong at the switch leaves the version and the approval alone.
	fails := func(in management.ProxyChange, info string, between func()) {
		t.Helper()
		j, r := reviewDeployment(t, l.SiteManager, s, "runtime", management.Selection{Proxy: &in})
		between()
		out := l.Execute(t.Context(), j, r, func() bool { return true })
		if out.State != agent.Failed || out.Info != info {
			t.Fatalf("%+v: %+v", in, out)
		}
		now := l.site(s.Domain)
		if now.Revision != s.Revision || now.Candidate.Open() || now.Active.Origin != s.Active.Origin {
			t.Fatal(now)
		}
		must(t, l.withInventory(false, func(db *inventory.Store, _ inventory.Server) error { return db.Approves(now, now.Active) }))
	}
	fails(management.ProxyChange{Upstream: "https://good.test"}, "upstream_certificate", func() {})
	fails(management.ProxyChange{Health: "/missing"}, "upstream_status", func() {})
	l.names["example.com"] = []string{"93.184.216.35"}
	fails(management.ProxyChange{Address: "93.184.216.35"}, "upstream_status", func() { l.status.Store(503) })
	l.status.Store(200)
	// DNS that answers differently the second time.
	dialed := len(l.dialed)
	fails(management.ProxyChange{Address: "93.184.216.35"}, "upstream_forbidden", func() { l.names["example.com"] = []string{"127.0.0.1"} })
	l.names["example.com"] = []string{"93.184.216.35"}
	fails(management.ProxyChange{Address: "93.184.216.35"}, "upstream_address", func() { l.names["example.com"] = []string{"93.184.216.36"} })
	fails(management.ProxyChange{Upstream: "https://good.test"}, "stale_plan", func() { l.names["good.test"] = []string{"93.184.216.41"} })
	fails(management.ProxyChange{Upstream: "http://127.0.0.1:3000"}, "upstream_forbidden", func() { l.owner = "postgres" })
	if len(l.dialed) != dialed {
		t.Fatal("connected to", l.dialed[dialed:])
	}
}

func TestProxyRollback(t *testing.T) {
	l := newProxyLab(t)
	s := l.online("shop.example.org", "https://example.com")
	yes := true
	s = l.change(s, management.ProxyChange{Upstream: "http://10.0.0.5:3000", Health: "/ready", KeepHost: &yes})

	plan := func() management.RollbackPlan {
		t.Helper()
		p, _, err := l.ManagementRollback(t.Context(), s.ID)
		must(t, err)
		return p
	}
	back := func(want string) {
		t.Helper()
		p, b, err := l.ManagementRollback(t.Context(), s.ID)
		must(t, err)
		if !p.Eligible || p.Address != want {
			t.Fatal(p)
		}
		r := agent.Request{ID: uuid.NewString(), Operation: "rollback", Domain: s.Domain, ExpectedRevision: s.Revision, Publish: p.Publish, PlanDigest: p.Digest}
		j := agent.Job{ID: r.ID, Operation: r.Operation, Domain: r.Domain, Binding: b}
		if out := l.Execute(t.Context(), j, r, func() bool { return true }); out.State != agent.Success {
			t.Fatal(out)
		}
		s = l.site(s.Domain)
		if s.Active.Origin.Address != want {
			t.Fatal(s.Active)
		}
	}
	back("93.184.216.34:443")
	if s.Health != "/" || s.Active.Host != site.SendsUpstream {
		t.Fatal(s.Health, s.Active)
	}
	if p := plan(); !p.Publish {
		t.Fatal("a private service without a password", p)
	}
	back("10.0.0.5:3000")
	if s.Health != "/ready" || s.Active.Host != site.SendsVisitor {
		t.Fatal(s.Health, s.Active)
	}

	// The pinned address stays approved, also if DNS says something else now.
	l.names["example.com"] = []string{"93.184.216.35"}
	back("93.184.216.34:443")
	s = l.change(s, management.ProxyChange{Upstream: "http://10.0.0.5:3000"})
	delete(l.names, "example.com")
	back("93.184.216.34:443")

	// Who follows gets an address of today.
	l.names["example.com"] = []string{"93.184.216.34"}
	s = l.follow(s, true)
	s = l.change(s, management.ProxyChange{Upstream: "http://10.0.0.5:3000"})
	l.names["example.com"] = []string{"93.184.216.36", "93.184.216.35"}
	back("93.184.216.35:443")
	if !s.Follows {
		t.Fatal("the choice is gone")
	}
	s = l.change(s, management.ProxyChange{Upstream: "http://10.0.0.5:3000"})
	l.names["example.com"] = []string{"93.184.216.35", "127.0.0.1"}
	if p := plan(); p.Eligible || p.Refusal != "upstream_forbidden" {
		t.Fatal(p)
	}
	l.names["example.com"] = []string{"10.0.0.9"}
	if p := plan(); p.Eligible || p.Refusal != "upstream_network" {
		t.Fatal("a rollback to an address nobody approved", p)
	}
}
