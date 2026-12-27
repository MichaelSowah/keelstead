// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/routing"
	"github.com/keelstead/keelstead/internal/site"
)

// importedShop has one imported certificate for two names, beside a site that
// its wildcard fits too.
func importedShop(t *testing.T) (SiteManager, *routeLab, site.Site) {
	t.Helper()
	m, lab, s := newNamesLab(t)
	long := certificateWait
	certificateWait = 5 * time.Second
	t.Cleanup(func() { certificateWait = long })
	liveSite(t, m, "blog.shop.test")
	s = lab.done(t, m, s, management.AddNames, named("serve", "www.shop.test"))
	s = lab.done(t, m, s, management.InstallCertificate, entered(t, "shop.test", "*.shop.test"))
	if len(s.Route.Certificates) != 1 || len(s.Route.Certificates[0].Names) != 2 {
		t.Fatalf("%+v", s.Route)
	}
	return m, lab, s
}

var automatic = management.Selection{All: true}

// Caddy fetches the automatic certificate while it still serves the imported
// one. A second reload switches.
func TestAutomaticArrivesFirst(t *testing.T) {
	m, lab, s := importedShop(t)
	if p := m.reviewed(t, s, management.AutomaticCertificate, automatic); !p.Reload || p.Reloads != 2 {
		t.Fatalf("%+v", p)
	}
	loads := lab.reloads
	between := false
	lab.watch = func(c routing.Config) {
		blocks := siteBlocks(c)
		if len(lab.imported(c)) != 2 {
			return
		}
		between = true
		for _, name := range []string{"shop.test", "www.shop.test"} {
			if !strings.Contains(blocks[name], "tls force_automate {\n        issuer internal\n    }\n") {
				t.Error("nobody asks for the certificate of", name)
			}
		}
		// The certificate is still loaded, so the site next door needs this.
		if !strings.Contains(blocks["blog.shop.test"], "force_automate") {
			t.Error("the wildcard takes over another site")
		}
		if len(lab.files) != 1 || m.keys(t) != 1 {
			t.Error("the key is gone too early")
		}
	}
	s = lab.done(t, m, s, management.AutomaticCertificate, automatic)
	if !between || lab.reloads != loads+2 || len(lab.early) != 0 {
		t.Fatal(between, lab.reloads-loads, lab.early)
	}
	if len(s.Route.Certificates) != 0 || len(lab.files) != 0 || m.keys(t) != 0 || strings.Contains(string(lab.file.File), "force_automate") {
		t.Fatalf("%+v\n%s", s.Route, lab.file.File)
	}
}

// With valid ones in Caddy's storage there is nothing to wait for.
func TestAutomaticIsAlreadyThere(t *testing.T) {
	m, lab, s := importedShop(t)
	lab.stored = map[string]bool{"shop.test": true, "www.shop.test": true}
	if p := m.reviewed(t, s, management.AutomaticCertificate, automatic); !p.Reload || p.Reloads != 0 {
		t.Fatalf("%+v", p)
	}
	loads := lab.reloads
	s = lab.done(t, m, s, management.AutomaticCertificate, automatic)
	if lab.reloads != loads+1 || len(s.Route.Certificates) != 0 || len(lab.files) != 0 {
		t.Fatal(lab.reloads-loads, s.Route)
	}
}

// A name whose certificate is there does not make up for one that is not.
func TestAutomaticNeverArrives(t *testing.T) {
	m, lab, s := importedShop(t)
	certificateWait = 800 * time.Millisecond
	lab.noACME, lab.stored = true, map[string]bool{"shop.test": true}
	file, files := lab.file, len(lab.files)
	_, out := lab.send(t, m, s, management.AutomaticCertificate, automatic)
	if out != (agent.Result{State: agent.Failed, Info: "https_failed"}) || len(lab.early) != 0 {
		t.Fatal(out, lab.early)
	}
	if after := byID(t, m, s.ID); !after.Equal(s) || !equal(file, lab.file) || len(lab.files) != files || m.keys(t) != 1 {
		t.Fatal("changed something")
	}
	lab.noACME = false
	lab.done(t, m, s, management.AutomaticCertificate, automatic)
}

// Caddy still presents the imported certificate after the switch. Then the key
// stays, and the imported state returns.
func TestAutomaticDoesNotAnswer(t *testing.T) {
	for name, wrong := range map[string]routing.Certificate{
		"still the imported one": {Status: "issued", Fingerprint: "same"},
		"none":                   {Status: "waiting"},
	} {
		t.Run(name, func(t *testing.T) {
			m, lab, s := importedShop(t)
			if wrong.Fingerprint != "" {
				wrong.Fingerprint = s.Route.Certificates[0].Fingerprint
			}
			lab.shown = map[string]routing.Certificate{"www.shop.test": wrong}
			file := lab.file
			if _, out := lab.send(t, m, s, management.AutomaticCertificate, automatic); out != (agent.Result{State: agent.Failed, Info: "https_failed"}) {
				t.Fatal(out)
			}
			if after := byID(t, m, s.ID); !after.Equal(s) || !equal(file, lab.file) || m.keys(t) != 1 || len(lab.files) != 1 {
				t.Fatal("changed something")
			}
		})
	}
}

// The program can end at every step. Visitors always have one of the two
// certificates, and a repair brings back the imported state or finds the change
// finished.
func TestAutomaticStops(t *testing.T) {
	for _, c := range []struct {
		stop          string
		second, fails bool
	}{
		{stop: "before install"}, {stop: "after install"}, {stop: "while waiting"},
		{stop: "before install", second: true}, {stop: "after install", second: true}, {stop: "last check"},
		{stop: "before restore", fails: true}, {stop: "after restore", fails: true}, {stop: "before sweep"},
	} {
		for _, repair := range []string{"agent", "reconcile", "dashboard off"} {
			name := c.stop + ", " + repair
			if c.second {
				name = "second " + name
			}
			t.Run(name, func(t *testing.T) {
				m, lab, s := importedShop(t)
				file := lab.file
				if c.fails {
					certificateWait, lab.noACME = 0, true
				}
				lab.stop, lab.stopSecond = c.stop, c.second
				j, out := lab.send(t, m, s, management.AutomaticCertificate, automatic)
				if out.State != "stopped" {
					t.Fatal("missed the stop", out)
				}
				lab.stop, lab.noACME, certificateWait = "", false, 5*time.Second
				if repair == "dashboard off" && c.stop != "before sweep" {
					must(t, m.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
						known, err := pendingManagementRoute(db)
						base := file
						for _, k := range append(known, base) {
							if equal(k, lab.file) {
								return err
							}
						}
						return errors.Join(err, errors.New("does not know the file"))
					}))
				}
				if repair == "reconcile" {
					must(t, m.Reconcile(t.Context()))
				}
				found := m.Recover(j)
				after := byID(t, m, s.ID)
				if c.stop == "before sweep" {
					if found.State != agent.Success || len(after.Route.Certificates) != 0 || len(lab.files) != 0 || m.keys(t) != 0 {
						t.Fatal("lost a finished change", found)
					}
					return
				}
				if found != (agent.Result{State: agent.Failed, Info: "https_failed"}) || !after.Equal(s) || !equal(file, lab.file) || len(lab.files) != 1 || m.keys(t) != 1 {
					t.Fatal("neither the old nor the new state", found)
				}
				if len(lab.early) != 0 {
					t.Fatal("visitors saw an error under", lab.early)
				}
				lab.done(t, m, after, management.AutomaticCertificate, automatic)
			})
		}
	}
}
