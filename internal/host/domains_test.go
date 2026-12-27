// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"context"
	"crypto/x509"
	"database/sql"
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/certificate"
	"github.com/keelstead/keelstead/internal/certificate/certtest"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/routing"
	"github.com/keelstead/keelstead/internal/site"
)

func newNamesLab(t *testing.T) (SiteManager, *routeLab, site.Site) {
	t.Helper()
	m, lab, s := newRouteLab(t)
	m.tools.points = func(_ context.Context, name string) (string, error) {
		switch {
		case strings.HasPrefix(name, "nodns."):
			return "missing", nil
		case strings.HasPrefix(name, "broken."):
			return "", errors.New("timeout")
		case strings.HasPrefix(name, "proxied."):
			return "elsewhere", nil
		}
		return "here", nil
	}
	return m, lab, s
}

func named(mode string, names ...string) management.Selection {
	return management.Selection{Names: names, Mode: mode}
}

// send reviews and executes one change, as the agent does. It stops where the
// lab says.
func (r *routeLab) send(t *testing.T, m SiteManager, s site.Site, op string, in management.Selection) (j agent.Job, out agent.Result) {
	t.Helper()
	j, req := reviewDeployment(t, m, s, op, in)
	defer func() {
		if p := recover(); p != nil {
			if _, ok := p.(stopped); !ok {
				panic(p)
			}
			out = agent.Result{State: "stopped"}
		}
	}()
	return j, m.Execute(t.Context(), j, req, func() bool { return true })
}

func (r *routeLab) done(t *testing.T, m SiteManager, s site.Site, op string, in management.Selection) site.Site {
	t.Helper()
	j, out := r.send(t, m, s, op, in)
	if out != (agent.Result{State: agent.Success, Info: "complete"}) || m.Recover(j) != out {
		t.Fatalf("%s: %+v %+v", op, out, m.Recover(j))
	}
	return byID(t, m, s.ID)
}

func byID(t *testing.T, m SiteManager, id string) (s site.Site) {
	t.Helper()
	must(t, m.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
		if err := requireSettled(db); err != nil {
			return err
		}
		items, err := db.Sites()
		for _, item := range items {
			if item.ID == id {
				s = item
			}
		}
		return err
	}))
	return s
}

func entered(t *testing.T, names ...string) management.Selection {
	t.Helper()
	c := certtest.Leaf(t, nil, names...)
	return management.Selection{All: true, Certificate: &certificate.Input{Key: c.Key(t), Certificate: c.PEM()}}
}

func TestAddEditAndRemoveNames(t *testing.T) {
	m, lab, s := newNamesLab(t)
	// The routing settings of the site stay as they are through every change.
	loads, settings := lab.reloads, s.Route.Rules
	s = lab.done(t, m, s, management.AddNames, named("redirect", "www.shop.test", "old.shop.test"))
	want := &site.Route{Code: 301, Rules: settings, Names: []site.Name{{Name: "old.shop.test"}, {Name: "www.shop.test"}}}
	if !reflect.DeepEqual(s.Route, want) || lab.reloads != loads+1 {
		t.Fatalf("%+v, %d reloads", s.Route, lab.reloads-loads)
	}
	s = lab.done(t, m, s, management.EditNames, named("serve", "www.shop.test"))
	if !s.Route.Names[1].Serves || s.Route.Names[0].Serves {
		t.Fatalf("%+v", s.Route)
	}
	// A removed name is free at once, and another site can have it.
	near := liveSite(t, m, "near.test")
	if p, _, err := m.ManagementDeployment(t.Context(), near.ID, management.AddNames, named("serve", "old.shop.test")); err != nil || p.Names[0].Refused != "domain_taken" {
		t.Fatal(p.Names, err)
	}
	s = lab.done(t, m, s, management.RemoveNames, named("", "old.shop.test"))
	near = lab.done(t, m, near, management.AddNames, named("serve", "old.shop.test"))
	if len(s.Route.Names) != 1 || near.Route.Names[0].Name != "old.shop.test" {
		t.Fatal(s.Route, near.Route)
	}
	s = lab.done(t, m, s, management.RemoveNames, named("", "www.shop.test"))
	if settings == nil || !reflect.DeepEqual(s.Route, &site.Route{Rules: settings}) {
		t.Fatalf("%+v", s.Route)
	}
}

func TestNamesReview(t *testing.T) {
	m, lab, s := newNamesLab(t)
	liveSite(t, m, "near.test")
	s = lab.done(t, m, s, management.AddNames, named("serve", "www.shop.test"))
	add := func(names ...string) (management.DeploymentPlan, error) {
		p, _, err := m.ManagementDeployment(t.Context(), s.ID, management.AddNames, named("redirect", names...))
		return p, err
	}
	p, err := add("a.shop.test", "proxied.shop.test", "nodns.shop.test", "broken.shop.test", "www.shop.test", "shop.test", "near.test", "shop.example.org")
	must(t, err)
	want := []management.NameReview{{Name: "a.shop.test", DNS: "here"}, {Name: "proxied.shop.test", DNS: "elsewhere"}, {Name: "nodns.shop.test", DNS: "missing", Refused: "dns_missing"},
		{Name: "broken.shop.test", DNS: "unknown", Refused: "dns_unavailable"}, {Name: "www.shop.test", Refused: "name_taken"}, {Name: "shop.test", Refused: "name_taken"},
		{Name: "near.test", Refused: "domain_taken"}, {Name: "shop.example.org", Refused: "invalid"}}
	if !reflect.DeepEqual(p.Names, want) || !p.Reload || p.Restarts {
		t.Fatalf("%+v", p)
	}
	// The queue checks again. A refused name changes nothing.
	for name, code := range map[string]string{"nodns.shop.test": "dns_missing", "near.test": "domain_taken"} {
		if _, out := lab.send(t, m, s, management.AddNames, named("serve", name)); out != (agent.Result{State: agent.Failed, Info: code}) {
			t.Fatal(name, out)
		}
	}
	// A plan is for exactly these names, this mode and this state.
	j, r := reviewDeployment(t, m, s, management.AddNames, named("serve", "a.shop.test"))
	r.Selection.Mode = "redirect"
	if out := m.Execute(t.Context(), j, r, func() bool { return true }); out.Info != "stale_plan" {
		t.Fatal(out)
	}
	j, r = reviewDeployment(t, m, s, management.AddNames, named("serve", "a.shop.test"))
	s = lab.done(t, m, s, management.AddNames, named("serve", "b.shop.test"))
	if out := m.Execute(t.Context(), j, r, func() bool { return true }); out.Info != "stale_plan" {
		t.Fatal(out)
	}
	for op, names := range map[string][]string{management.EditNames: {"near.test"}, management.RemoveNames: {"c.shop.test"}} {
		if p, _, err := m.ManagementDeployment(t.Context(), s.ID, op, named("serve", names...)); err != nil || p.Names[0].Refused != "not_found" {
			t.Error(op, p.Names, err)
		}
	}
	if p, _, err := m.ManagementDeployment(t.Context(), s.ID, management.RemoveNames, named("", "shop.test")); err != nil || p.Names[0].Refused != "invalid" {
		t.Error("removes the main name", p.Names, err)
	}
	many := make([]string, 19)
	for i := range many {
		many[i] = "n" + string(rune('a'+i)) + ".shop.test"
	}
	if _, err = add(many...); !errors.Is(err, agent.Refusal("domain_limit")) {
		t.Fatal(err)
	}
	_, err = add(many[:18]...)
	must(t, err)
}

// Before the upgrade every action names the way out.
func TestNamesNeedTheUpgrade(t *testing.T) {
	m, _ := deploymentLabAt(t, 30)
	s := liveSite(t, m, "shop.test")
	for op, in := range map[string]management.Selection{
		management.AddNames: named("serve", "www.shop.test"), management.ChangeMainName: named("", "www.shop.test"),
		management.AutomaticCertificate: {All: true}, management.InstallCertificate: entered(t, "shop.test"),
	} {
		if _, _, err := m.ManagementDeployment(t.Context(), s.ID, op, in); !errors.Is(err, agent.Refusal("needs_32")) {
			t.Error(op, err)
		}
	}
}

func TestInstallCertificate(t *testing.T) {
	m, lab, s := newNamesLab(t)
	s = lab.done(t, m, s, management.AddNames, named("serve", "www.shop.test"))
	first := entered(t, "shop.test", "*.shop.test")
	p, _, err := m.ManagementDeployment(t.Context(), s.ID, management.InstallCertificate, first)
	must(t, err)
	c := p.Certificate
	if c == nil || !slices.Equal(c.Covered, []string{"shop.test", "www.shop.test"}) || len(c.Missing) != 0 || c.Trusted || c.Issuer == "" || len(c.Fingerprint) != 64 || p.Requires != nil || !slices.Equal(management.Requires(p), []string{"password"}) {
		t.Fatalf("%+v", p)
	}
	loads := lab.reloads
	s = lab.done(t, m, s, management.InstallCertificate, first)
	old := s.Route.Certificates[0]
	if len(s.Route.Certificates) != 1 || old.Fingerprint != c.Fingerprint || len(old.Names) != 2 || lab.reloads != loads+1 || lab.files[old.ID] != c.Fingerprint || len(lab.files) != 1 {
		t.Fatalf("%+v %v", s.Route, lab.files)
	}
	// Replace is the same form. The old key goes when the new one answers.
	s = lab.done(t, m, s, management.InstallCertificate, entered(t, "shop.test", "www.shop.test"))
	if s.Route.Certificates[0].ID == old.ID || len(s.Route.Certificates) != 1 || len(lab.files) != 1 || lab.files[old.ID] != "" {
		t.Fatalf("%+v %v", s.Route, lab.files)
	}
	// One for a single name leaves the other name with its own.
	one := entered(t, "www.shop.test")
	one.All, one.Names = false, []string{"www.shop.test"}
	s = lab.done(t, m, s, management.InstallCertificate, one)
	if len(s.Route.Certificates) != 2 || len(lab.files) != 2 {
		t.Fatalf("%+v %v", s.Route, lab.files)
	}
	p, _, err = m.ManagementDeployment(t.Context(), s.ID, management.AutomaticCertificate, management.Selection{All: true})
	must(t, err)
	if len(p.Names) != 2 || !p.KeyInBackups || p.Names[0].DNS != "here" {
		t.Fatalf("%+v", p)
	}
	s = lab.done(t, m, s, management.AutomaticCertificate, management.Selection{All: true})
	if len(s.Route.Certificates) != 0 || len(lab.files) != 0 || m.keys(t) != 0 {
		t.Fatalf("%+v %v", s.Route, lab.files)
	}
	// A removed name takes its certificate along.
	s = lab.done(t, m, s, management.InstallCertificate, one)
	s = lab.done(t, m, s, management.RemoveNames, named("", "www.shop.test"))
	if len(s.Route.Names) != 0 || len(s.Route.Certificates) != 0 || len(lab.files) != 0 || m.keys(t) != 0 {
		t.Fatalf("%+v %v", s.Route, lab.files)
	}
}

// "Needs attention" reads the list and opens no site, so the end of an own
// certificate has to be there. Automatic ones renew themselves.
func TestListCertificateEnd(t *testing.T) {
	m, lab, s := newNamesLab(t)
	s = lab.done(t, m, s, management.AddNames, named("serve", "www.shop.test"))
	ends := func(want string) {
		t.Helper()
		list, err := m.ManagementList(t.Context(), "", 25)
		must(t, err)
		if len(list) != 1 || list[0].CertificateExpiresAt != want {
			t.Fatalf("%+v, want %q", list, want)
		}
	}
	ends("")
	install := func(name string, days int) string {
		t.Helper()
		c := certtest.Make(t, nil, nil, func(c *x509.Certificate) {
			c.DNSNames, c.NotAfter = []string{name}, c.NotBefore.AddDate(0, 0, days)
		})
		s = lab.done(t, m, s, management.InstallCertificate, management.Selection{Names: []string{name}, Certificate: &certificate.Input{Key: c.Key(t), Certificate: c.PEM()}})
		return c.NotAfter.UTC().Format(time.RFC3339)
	}
	later := install("www.shop.test", 60)
	ends(later)
	first := install("shop.test", 20)
	ends(first)
	// The replaced one no longer counts.
	install("shop.test", 80)
	ends(later)
	s = lab.done(t, m, s, management.AutomaticCertificate, management.Selection{All: true})
	ends("")
}

// keys counts the saved private keys.
func (m SiteManager) keys(t *testing.T) (n int) {
	t.Helper()
	must(t, m.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
		all, err := db.LoadedCertificates()
		if err != nil {
			return err
		}
		n = len(all)
		return nil
	}))
	return n
}

func TestCertificateRefusals(t *testing.T) {
	m, lab, s := newNamesLab(t)
	s = lab.done(t, m, s, management.AddNames, named("serve", "www.shop.test"))
	liveSite(t, m, "near.test")
	good, other := entered(t, "shop.test", "www.shop.test"), entered(t, "shop.test")
	past := certtest.Make(t, nil, nil, func(c *x509.Certificate) {
		c.DNSNames = []string{"shop.test", "www.shop.test"}
		c.NotBefore, c.NotAfter = time.Now().Add(-48*time.Hour), time.Now().Add(-24*time.Hour)
	})
	mixed := entered(t, "shop.test", "www.shop.test")
	mixed.Certificate.Key = other.Certificate.Key
	for name, c := range map[string]struct {
		in          management.Selection
		code, field string
	}{
		"another key":    {mixed, "key_mismatch", "key"},
		"in the past":    {management.Selection{All: true, Certificate: &certificate.Input{Key: past.Key(t), Certificate: past.PEM()}}, "expired", "certificate"},
		"no certificate": {management.Selection{All: true, Certificate: &certificate.Input{Key: []byte("a"), Certificate: []byte("b")}}, "invalid", "key"},
		"another site":   {entered(t, "shop.test", "www.shop.test", "near.test"), "covers_other_site", "certificate"},
		"the dashboard":  {entered(t, "shop.test", "www.shop.test", "keelstead.localhost"), "covers_other_site", "certificate"},
		"agent restart":  {management.Selection{All: true}, "draft_expired", ""},
		"unknown name":   {management.Selection{Names: []string{"near.test"}, Certificate: good.Certificate}, "not_found", ""},
	} {
		_, _, err := m.ManagementDeployment(t.Context(), s.ID, management.InstallCertificate, c.in)
		var code agent.Refusal
		if !errors.As(err, &code) || string(code) != c.code || site.RefusedField(err) != c.field {
			t.Errorf("%s: %v %q", name, err, site.RefusedField(err))
		}
	}
	// The review shows what is missing, and nobody can send it.
	p, _, err := m.ManagementDeployment(t.Context(), s.ID, management.InstallCertificate, other)
	must(t, err)
	if !slices.Equal(p.Certificate.Missing, []string{"www.shop.test"}) || management.Refused(p) != "not_covered" {
		t.Fatalf("%+v", p.Certificate)
	}
	if _, out := lab.send(t, m, s, management.InstallCertificate, other); out.Info != "not_covered" || m.keys(t) != 0 {
		t.Fatal(out)
	}
	// The key is gone when the agent started again after the acceptance.
	j, r := reviewDeployment(t, m, s, management.InstallCertificate, good)
	r.Selection.Certificate = nil
	if out := m.Execute(t.Context(), j, r, func() bool { return true }); out != (agent.Result{State: agent.Failed, Info: "draft_expired"}) {
		t.Fatal(out)
	}
	// Another certificate than the reviewed one.
	j, r = reviewDeployment(t, m, s, management.InstallCertificate, good)
	r.Selection.Certificate = entered(t, "shop.test", "www.shop.test").Certificate
	if out := m.Execute(t.Context(), j, r, func() bool { return true }); out.Info != "stale_plan" {
		t.Fatal(out)
	}
	if after := byID(t, m, s.ID); !after.Equal(s) || len(lab.files) != 0 {
		t.Fatal("a refusal changed something")
	}
}

// When the new certificate does not answer, the old one is back with its key.
func TestCertificateFailures(t *testing.T) {
	m, lab, s := newNamesLab(t)
	s = lab.done(t, m, s, management.AddNames, named("serve", "www.shop.test"))
	s = lab.done(t, m, s, management.InstallCertificate, entered(t, "*.shop.test", "shop.test"))
	file, files := lab.file, len(lab.files)
	lab.names = map[string]error{"www.shop.test": routing.ErrCertificate}
	for op, in := range map[string]management.Selection{management.InstallCertificate: entered(t, "shop.test", "www.shop.test"), management.AutomaticCertificate: {All: true}} {
		_, out := lab.send(t, m, s, op, in)
		if out != (agent.Result{State: agent.Failed, Info: "https_failed"}) {
			t.Fatal(op, out)
		}
		if after := byID(t, m, s.ID); !after.Equal(s) || !equal(file, lab.file) || len(lab.files) != files || m.keys(t) != 1 {
			t.Fatal(op, "changed something")
		}
	}
	// A further name may wait, and the change stays.
	if _, out := lab.send(t, m, s, management.AddNames, named("redirect", "old.shop.test")); out.State != agent.Success {
		t.Fatal(out)
	}
}

// The program can end at every write of an import.
func TestCertificateStops(t *testing.T) {
	for _, stop := range []string{"before key", "after key", "before install", "after install", "before sweep", "before restore", "after restore"} {
		t.Run(stop, func(t *testing.T) {
			m, lab, s := newNamesLab(t)
			s = lab.done(t, m, s, management.InstallCertificate, entered(t, "shop.test"))
			file := lab.file
			lab.stop = stop
			if strings.Contains(stop, "restore") {
				lab.rules = errors.New("wrong answer")
			}
			next := entered(t, "shop.test")
			j, out := lab.send(t, m, s, management.InstallCertificate, next)
			if out.State != "stopped" {
				t.Fatal("missed the stop", out)
			}
			lab.stop, lab.rules = "", nil
			found := m.Recover(j)
			after := byID(t, m, s.ID)
			if stop == "before sweep" {
				if found.State != agent.Success || after.Equal(s) {
					t.Fatal("lost a finished change", found)
				}
			} else if found != (agent.Result{State: agent.Failed, Info: "https_failed"}) || !after.Equal(s) || !equal(file, lab.file) {
				t.Fatal("neither the old nor the new state", found)
			}
			if len(lab.files) != 1 || lab.files[after.Route.Certificates[0].ID] != after.Route.Certificates[0].Fingerprint || m.keys(t) != 1 {
				t.Fatal("keys left behind", lab.files)
			}
			lab.done(t, m, after, management.InstallCertificate, next)
		})
	}
}

// Nothing that this server writes shows the key, apart from the file for Caddy.
func TestKeyIsNowhere(t *testing.T) {
	m, lab, s := newNamesLab(t)
	in := entered(t, "shop.test")
	key := in.Certificate.Key
	secret := bytes.Split(key, []byte("\n"))[1]
	p, b, err := m.ManagementDeployment(t.Context(), s.ID, management.InstallCertificate, in)
	must(t, err)
	j, out := lab.send(t, m, s, management.InstallCertificate, in)
	if out.State != agent.Success {
		t.Fatal(out)
	}
	rec, err := m.JobJournal(j.ID)
	must(t, err)
	domains, err := m.ManagementDomains(t.Context(), s.ID)
	must(t, err)
	answers, err := json.Marshal([]any{p, b, j, out, rec, domains, in, byID(t, m, s.ID)})
	must(t, err)
	if bytes.Contains(answers, secret) {
		t.Fatal("an answer shows the key")
	}
	root := filepath.Dir(m.host.database())
	seen := 0
	must(t, filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		seen++
		data, err := os.ReadFile(path)
		if bytes.Contains(data, secret) {
			t.Error("the key is readable in", path)
		}
		return err
	}))
	if seen == 0 {
		t.Fatal("searched nothing")
	}
	// A wrong key is not repeated in the reason.
	in.Certificate.Certificate = certtest.Leaf(t, nil, "shop.test").PEM()
	if _, _, err = m.ManagementDeployment(t.Context(), s.ID, management.InstallCertificate, in); err == nil || strings.Contains(err.Error(), string(secret)) {
		t.Fatal(err)
	}
}

func TestManagementDomainNames(t *testing.T) {
	m, lab, s := newNamesLab(t)
	s = lab.done(t, m, s, management.AddNames, named("serve", "www.shop.test"))
	s = lab.done(t, m, s, management.AddNames, named("redirect", "old.shop.test"))
	one := entered(t, "www.shop.test")
	one.All, one.Names = false, []string{"www.shop.test"}
	s = lab.done(t, m, s, management.InstallCertificate, one)
	lab.presented = map[string]string{"www.shop.test": "renew_by_hand", "old.shop.test": "waiting"}
	rows, err := m.ManagementDomains(t.Context(), s.ID)
	must(t, err)
	var got []string
	for _, d := range rows {
		got = append(got, strings.Join([]string{d.Domain, d.Name, map[bool]string{true: "main"}[d.Main], d.Mode, d.Source, d.Issuer, d.Status}, " "))
	}
	want := []string{"shop.test shop.test main serve automatic local issued", "old.shop.test old.shop.test  redirect automatic local waiting", "www.shop.test www.shop.test  serve imported Example Authority renew_by_hand"}
	if !slices.Equal(got, want) || rows[2].Fingerprint != s.Route.Certificates[0].Fingerprint || rows[2].ExpiresAt == nil {
		t.Fatalf("%q", got)
	}
}

// Two sites want one name at the same moment. Both saw a good review.
func TestTwoSitesWantOneName(t *testing.T) {
	m, lab, s := newNamesLab(t)
	near := liveSite(t, m, "near.test")
	in := named("serve", "www.shop.test")
	results := make(chan agent.Result, 2)
	for _, owner := range []site.Site{s, near} {
		j, r := reviewDeployment(t, m, owner, management.AddNames, in)
		go func() { results <- m.Execute(context.Background(), j, r, func() bool { return true }) }()
	}
	first, second := <-results, <-results
	if first.State != agent.Success {
		first, second = second, first
	}
	if first.State != agent.Success || second != (agent.Result{State: agent.Failed, Info: "domain_taken"}) {
		t.Fatal(first, second)
	}
	if a, b := byID(t, m, s.ID), byID(t, m, near.ID); len(a.Route.Names)+len(b.Route.Names) != 1 || lab.file.Targets["www.shop.test"] != "" && lab.reloads == 0 {
		t.Fatal(a.Route, b.Route)
	}
}

// A wildcard also fits the site next door. That one must keep its automatic
// certificate, now and when it comes later.
func TestWildcardBesideAnotherSite(t *testing.T) {
	m, lab, s := newNamesLab(t)
	liveSite(t, m, "blog.shop.test")
	own := func(name string) bool {
		_, block, _ := strings.Cut(string(lab.file.File), "\nhttps://"+name+":8443 {")
		block, _, _ = strings.Cut(block, "\n}")
		return strings.Contains(block, "force_automate")
	}
	if own("blog.shop.test") {
		t.Fatal("wrong test")
	}
	s = lab.done(t, m, s, management.InstallCertificate, entered(t, "shop.test", "*.shop.test"))
	liveSite(t, m, "later.shop.test")
	for _, name := range []string{"blog.shop.test", "later.shop.test"} {
		if !own(name) {
			t.Errorf("%s can get the certificate of another site:\n%s", name, lab.file.File)
		}
	}
	lab.done(t, m, s, management.AutomaticCertificate, management.Selection{All: true})
	if bytes.Contains(lab.file.File, []byte("force_automate")) {
		t.Error("kept without need")
	}
}

// The folder with the files for Caddy is lost, or comes from an older snapshot
// of the disk. Without it Caddy accepts no change of any site.
func TestCertificateFilesComeBack(t *testing.T) {
	for _, repair := range []string{"reconcile", "agent"} {
		t.Run(repair, func(t *testing.T) {
			m, lab, s := newNamesLab(t)
			near := liveSite(t, m, "near.test")
			near = lab.done(t, m, near, management.InstallCertificate, entered(t, "near.test"))
			s = lab.done(t, m, s, management.InstallCertificate, entered(t, "shop.test"))
			before, want := lab.file, maps.Clone(lab.files)
			// A change is open too, so the repair itself needs Caddy.
			lab.stop = "after install"
			j, out := lab.send(t, m, s, management.AddNames, named("serve", "www.shop.test"))
			if out.State != "stopped" || len(want) != 2 {
				t.Fatal(out, want)
			}
			lab.stop, lab.files = "", map[string]string{near.Route.Certificates[0].ID: "another", "leftover": "old"}
			if repair == "reconcile" {
				must(t, m.Reconcile(t.Context()))
			} else if out := m.Recover(j); out != (agent.Result{State: agent.Failed, Info: "https_failed"}) {
				t.Fatal(out)
			}
			if !maps.Equal(lab.files, want) || !equal(lab.file, before) {
				t.Fatal(lab.files, want)
			}
		})
	}
	// Without an open change too.
	m, lab, s := newNamesLab(t)
	lab.done(t, m, s, management.InstallCertificate, entered(t, "shop.test"))
	want := maps.Clone(lab.files)
	lab.files = nil
	must(t, m.Reconcile(t.Context()))
	if !maps.Equal(lab.files, want) {
		t.Fatal(lab.files)
	}
}

// A stop or an unreadable key in the middle of that repair harms no other site.
func TestCertificateRepairStops(t *testing.T) {
	m, lab, s := newNamesLab(t)
	near := liveSite(t, m, "near.test")
	near = lab.done(t, m, near, management.InstallCertificate, entered(t, "near.test"))
	s = lab.done(t, m, s, management.InstallCertificate, entered(t, "shop.test"))
	want := maps.Clone(lab.files)
	lab.files, lab.stop, lab.stopSecond = nil, "before repair", true
	func() {
		defer func() { recover() }()
		_ = m.Reconcile(t.Context())
		t.Error("missed the stop")
	}()
	if lab.stop = ""; len(lab.files) != 1 {
		t.Fatal(lab.files)
	}
	must(t, m.Reconcile(t.Context()))
	if !maps.Equal(lab.files, want) {
		t.Fatal(lab.files)
	}
	db, err := sql.Open("sqlite", m.host.database())
	must(t, err)
	_, err = db.Exec("UPDATE secrets SET ciphertext=zeroblob(40) WHERE name=?", "certificate/"+near.Route.Certificates[0].ID)
	must(t, errors.Join(err, db.Close()))
	lab.files = nil
	if err := m.Reconcile(t.Context()); err == nil {
		t.Fatal("hid the damaged key")
	}
	if id := s.Route.Certificates[0].ID; len(lab.files) != 1 || lab.files[id] != want[id] {
		t.Fatal(lab.files)
	}
}
