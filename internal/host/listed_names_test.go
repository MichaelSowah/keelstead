// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"crypto/x509"
	"reflect"
	"slices"
	"testing"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/certificate"
	"github.com/keelstead/keelstead/internal/certificate/certtest"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/routing"
	"github.com/keelstead/keelstead/internal/site"
)

func only(in management.Selection, names ...string) management.Selection {
	in.All, in.Names = false, names
	return in
}

func (m SiteManager) reviewed(t *testing.T, s site.Site, op string, in management.Selection) management.DeploymentPlan {
	t.Helper()
	p, _, err := m.ManagementDeployment(t.Context(), s.ID, op, in)
	must(t, err)
	return p
}

// Caddy offers a loaded certificate for every name it lists, whatever the block
// of that name says. So nobody can leave such a name out.
func TestCertificateTakesAllItsNames(t *testing.T) {
	m, lab, s := newNamesLab(t)
	s = lab.done(t, m, s, management.AddNames, named("serve", "www.shop.test", "a.shop.test"))
	in := only(entered(t, "shop.test", "www.shop.test", "*.shop.test"), "shop.test")
	p := m.reviewed(t, s, management.InstallCertificate, in)
	both := []string{"shop.test", "www.shop.test"}
	if !slices.Equal(p.Certificate.Covered, both) || len(p.Certificate.Missing) != 0 || !reflect.DeepEqual(p.Names, []management.NameReview{{Name: "shop.test"}, {Name: "www.shop.test"}}) {
		t.Fatalf("the review hides a name: %+v %+v", p.Names, p.Certificate)
	}
	// It must also answer under the name that nobody chose.
	lab.names = map[string]error{"www.shop.test": routing.ErrCertificate}
	if _, out := lab.send(t, m, s, management.InstallCertificate, in); out != (agent.Result{State: agent.Failed, Info: "https_failed"}) {
		t.Fatal(out)
	}
	lab.names = nil
	s = lab.done(t, m, s, management.InstallCertificate, in)
	// A name that only the wildcard fits keeps its automatic certificate.
	if c := s.Route.Certificates; len(c) != 1 || !slices.Equal(c[0].Names, both) {
		t.Fatalf("%+v", c)
	}
}

// Going back for one name is impossible while the certificate stays for another.
func TestAutomaticWithAStayingCertificate(t *testing.T) {
	m, lab, s := newNamesLab(t)
	s = lab.done(t, m, s, management.AddNames, named("serve", "www.shop.test", "a.shop.test", "b.shop.test"))
	s = lab.done(t, m, s, management.InstallCertificate, only(entered(t, "shop.test", "www.shop.test", "*.shop.test"), "shop.test", "a.shop.test"))
	p := m.reviewed(t, s, management.AutomaticCertificate, named("", "www.shop.test"))
	if len(p.Names) != 1 || p.Names[0].Refused != "still_listed" || !slices.Equal(p.Together, []string{"a.shop.test", "shop.test"}) || management.Refused(p) != "still_listed" {
		t.Fatalf("%+v", p.Names)
	}
	if _, out := lab.send(t, m, s, management.AutomaticCertificate, named("", "www.shop.test")); out != (agent.Result{State: agent.Failed, Info: "still_listed"}) {
		t.Fatal(out)
	}
	if after := byID(t, m, s.ID); !after.Equal(s) {
		t.Fatal("changed something")
	}
	// The name that only the wildcard fits can go alone, and the rest together.
	s = lab.done(t, m, s, management.AutomaticCertificate, named("", "a.shop.test"))
	if c := s.Route.Certificates; len(c) != 1 || !slices.Equal(c[0].Names, []string{"shop.test", "www.shop.test"}) {
		t.Fatalf("%+v", c)
	}
	s = lab.done(t, m, s, management.AutomaticCertificate, named("", "shop.test", "www.shop.test"))
	if len(s.Route.Certificates) != 0 || m.keys(t) != 0 {
		t.Fatalf("%+v", s.Route.Certificates)
	}
}

// One certificate can hold back a second one. The answer names all of them.
func TestAutomaticNamesEveryCertificate(t *testing.T) {
	m, lab, s := newNamesLab(t)
	s = lab.done(t, m, s, management.AddNames, named("serve", "www.shop.test", "a.shop.test"))
	s = lab.done(t, m, s, management.InstallCertificate, entered(t, "shop.test", "www.shop.test", "a.shop.test"))
	s = lab.done(t, m, s, management.InstallCertificate, only(entered(t, "www.shop.test"), "www.shop.test"))
	if len(s.Route.Certificates) != 2 {
		t.Fatalf("%+v", s.Route.Certificates)
	}
	p := m.reviewed(t, s, management.AutomaticCertificate, named("", "www.shop.test"))
	if p.Names[0].Refused != "still_listed" || !slices.Equal(p.Together, []string{"a.shop.test", "shop.test"}) {
		t.Fatalf("%+v", p.Names)
	}
	lab.done(t, m, s, management.AutomaticCertificate, management.Selection{All: true})
}

// A name that comes later gets the certificate that already lists it.
func TestAddNameThatACertificateLists(t *testing.T) {
	m, lab, s := newNamesLab(t)
	s = lab.done(t, m, s, management.InstallCertificate, entered(t, "shop.test", "www.shop.test", "*.shop.test"))
	add := named("serve", "www.shop.test", "a.shop.test")
	p := m.reviewed(t, s, management.AddNames, add)
	if p.Names[0].Source != "imported" || p.Names[1].Source != "" {
		t.Fatalf("%+v", p.Names)
	}
	lab.names = map[string]error{"www.shop.test": routing.ErrCertificate}
	if _, out := lab.send(t, m, s, management.AddNames, add); out != (agent.Result{State: agent.Failed, Info: "https_failed"}) {
		t.Fatal(out)
	}
	lab.names = nil
	s = lab.done(t, m, s, management.AddNames, add)
	if c := s.Route.Certificates; len(c) != 1 || !slices.Equal(c[0].Names, []string{"shop.test", "www.shop.test"}) {
		t.Fatalf("%+v", c)
	}
}

// Caddy also reads the common name, and browsers do not. No name of the site may
// end up with a certificate that browsers refuse.
func TestNameThatOnlyTheCommonNameLists(t *testing.T) {
	m, lab, s := newNamesLab(t)
	c := certtest.Make(t, nil, nil, func(c *x509.Certificate) {
		c.DNSNames, c.ExtKeyUsage = []string{"shop.test"}, []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}
		c.Subject.CommonName = "www.shop.test"
	})
	in := management.Selection{Names: []string{"shop.test"}, Certificate: &certificate.Input{Key: c.Key(t), Certificate: c.PEM()}}
	before := s
	s = lab.done(t, m, s, management.InstallCertificate, in)
	if p := m.reviewed(t, s, management.AddNames, named("serve", "www.shop.test")); p.Names[0].Refused != "not_covered" {
		t.Fatalf("%+v", p.Names)
	}
	lab.done(t, m, s, management.AutomaticCertificate, management.Selection{All: true})
	s = lab.done(t, m, before, management.AddNames, named("serve", "www.shop.test"))
	if p := m.reviewed(t, s, management.InstallCertificate, in); management.Refused(p) != "not_covered" || !slices.Equal(p.Certificate.Missing, []string{"www.shop.test"}) {
		t.Fatalf("%+v", p.Certificate)
	}
}
