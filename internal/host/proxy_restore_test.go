// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/testutil"
)

// A proxy that is restored alone has everything but a destination, on whatever
// server. The same address can be another service there.
func TestRestoredProxyNeedsApproval(t *testing.T) {
	for name, url := range map[string]string{"local": "http://localhost:3000", "private": "http://nas.home.arpa:3000", "public": "https://example.com"} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			l := newProxyLab(t)
			s := l.online("shop.example.org", url)
			if name == "public" {
				s = l.follow(s, true)
			}
			s = l.change(s, management.ProxyChange{Health: "/ready"})
			r, _, data := openBackup(t, l.SiteManager, l.id, s.Domain)
			path := filepath.Join(t.TempDir(), "site.tar")
			must(t, os.WriteFile(path, data, 0600))
			key := read(t, l.host.key())
			dialed, confirm := len(l.dialed), ""
			var plan ImportPlan
			for range 2 {
				var err error
				plan, err = l.RestoreSite(ctx, r.ID, path, "copy.test", confirm, bytes.NewReader(key))
				must(t, err)
				confirm = plan.Confirmation
			}
			if v := plan.Proxy; v == nil || v.Origin != s.Active.Origin || v.Health != "/ready" || v.KeepHost != (name == "local") || v.Follows != (name == "public") {
				t.Fatalf("%+v", plan.Proxy)
			}
			copied := l.site("copy.test")
			if copied.Revision != 0 || copied.Follows || copied.Health != "/ready" || !copied.Recovery || len(l.dialed) != dialed {
				t.Fatalf("%+v", copied)
			}
			// Nothing works without an approval, and it works with one.
			if _, err := l.Prepare(ctx, "copy.test", "proxy", url, 0, false); err == nil || !strings.Contains(err.Error(), "authorize") {
				t.Fatal(err)
			}
			if name != "public" {
				if _, err := l.AuthorizeOrigin(ctx, "copy.test", url, false); !errors.Is(err, errPrivateUpstream) {
					t.Fatal(err)
				}
			}
			_, err := l.AuthorizePrivate(ctx, "copy.test", url, false)
			must(t, err)
			c, err := l.Prepare(ctx, "copy.test", "proxy", url, 0, false)
			must(t, err)
			must(t, l.Activate(ctx, "copy.test", c.ID, "local", 0))
			if copied = l.site("copy.test"); copied.Active.Origin != s.Active.Origin {
				t.Fatal(copied.Active)
			}
		})
	}
}

func TestRestoredProxyUpgradeFirst(t *testing.T) {
	l := newProxyLab(t)
	s := l.online("shop.example.org", "https://example.com")
	r, _, data := openBackup(t, l.SiteManager, l.id, s.Domain)
	path := filepath.Join(t.TempDir(), "site.tar")
	must(t, os.WriteFile(path, data, 0600))
	older, _ := deploymentLabAt(t, inventory.AppsSchemaVersion-1)
	_, err := older.RestoreSite(t.Context(), r.ID, path, "copy.test", "", bytes.NewReader(read(t, l.host.key())))
	if err == nil || !strings.Contains(err.Error(), "keelstead inventory upgrade") {
		t.Fatal(err)
	}
	if _, err = older.recorded("copy.test"); !errors.Is(err, site.ErrMissing) {
		t.Fatal(err)
	}
}

// Permanent deletion leaves nothing of the choices behind, and what a backup
// from before holds can still be restored.
func TestPurgeProxy(t *testing.T) {
	testutil.RequireInspector(t)
	w := newWatchLab(t)
	s := w.online("shop.example.org", "https://example.com")
	w.names["example.com"] = []string{"93.184.216.35"}
	w.check()
	s = w.change(s, management.ProxyChange{Address: "93.184.216.35", KeepHost: &[]bool{true}[0]})
	s = w.follow(s, true)
	w.names["example.com"] = []string{"10.0.0.9"}
	w.check()
	if got := w.found(s); got == nil || got.Problem == "" {
		t.Fatal(got)
	}
	must(t, w.Delete(t.Context(), s.Domain, Confirmation(s)))
	x := purgerOf(t, w.SiteManager)
	purgeRetired(t, x, w.id, s)
	db, err := sql.Open("sqlite", w.host.database())
	must(t, err)
	defer db.Close()
	for _, table := range []string{"proxy_sites", "release_proxy", "site_news"} {
		var n int
		must(t, db.QueryRow("SELECT count(*) FROM "+table).Scan(&n))
		if n != 0 {
			t.Error(table, n)
		}
	}
}
