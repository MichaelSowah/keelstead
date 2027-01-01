// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/site"
)

func forward(url, address, host string) site.Candidate {
	return site.Candidate{Host: host}.Forwards(site.Origin{URL: url, Address: address}, "/")
}

func TestProxyChoices(t *testing.T) {
	s, _, old := setupFixture(t, 38)
	spec := site.Spec{Type: "proxy", Domain: "proxy.test", Health: "/"}
	item, err := s.Register(old.ServerID, spec)
	workerCheck(t, err)
	earlier := forward("https://one.example.org", "11.22.33.44:443", "")
	workerCheck(t, s.ApproveOrigin(item, earlier.Origin))
	item = putOnline(t, s, item, earlier)
	ports := forward("https://one.example.org:8444", "11.22.33.44:8444", site.SendsUpstream)
	workerCheck(t, s.ApproveOrigin(item, ports.Origin))
	if _, err = s.StageArtifact(item, ports); !errors.Is(err, site.OriginUpgrade) {
		t.Fatal(err)
	}
	if err = s.Follow(item, true); !errors.Is(err, site.OriginUpgrade) {
		t.Fatal(err)
	}
	hidden := site.Spec{Type: "proxy", Domain: "site-0a43bd70.localhost", Health: "/"}
	if _, err = s.RegisterPrivate(old.ServerID, hidden); !errors.Is(err, site.OriginUpgrade) {
		t.Fatal(err)
	}

	workerCheck(t, s.UpgradeAppsSchema(t.Context(), uuid.NewString()))
	before := item
	item, err = s.Site(item.Domain)
	workerCheck(t, err)
	if !reflect.DeepEqual(before, item) || item.HasForwards() || item.Follows {
		t.Fatal("the upgrade changed a proxy", item)
	}
	if err = s.Follow(item, true); !errors.Is(err, site.OriginFollow) {
		t.Fatal("an earlier version cannot follow", err)
	}
	// A destination that did not exist before needs the new form.
	if _, err = s.StageArtifact(item, forward("https://one.example.org:8444", "11.22.33.44:8444", "")); err == nil {
		t.Fatal("old form with a port")
	}
	item = putOnline(t, s, item, ports)
	if !item.Forwarded || item.Active.Host != site.SendsUpstream || item.Active.Digest != ports.Digest {
		t.Fatal(item)
	}
	workerCheck(t, s.Follow(item, true))
	workerCheck(t, s.Follow(item, true))
	item, err = s.Site(item.Domain)
	workerCheck(t, err)
	if !item.Follows {
		t.Fatal(item)
	}
	// Back to the earlier version: it stays as it was, the site keeps its form.
	item = putOnline(t, s, item, earlier)
	if !item.Forwarded || item.Active.Host != "" || item.Active.Digest != earlier.Digest || item.Follows {
		t.Fatal(item)
	}
	first, _, err := s.Deployment(item, 2)
	if err != nil || first.Host != site.SendsUpstream || first.Digest != ports.Digest {
		t.Fatal(first, err)
	}
	workerCheck(t, s.Follow(item, false))
	if item, err = s.Site(item.Domain); err != nil || item.Follows {
		t.Fatal(item, err)
	}
	private, err := s.RegisterPrivate(old.ServerID, hidden)
	if err != nil || !private.Private {
		t.Fatal(private, err)
	}
	local := forward("http://localhost:3000", "127.0.0.1:3000", site.SendsVisitor)
	workerCheck(t, s.ApproveOrigin(private, local.Origin))
	private = putOnline(t, s, private, local)
	if private.Active.Host != site.SendsVisitor {
		t.Fatal(private)
	}
	if err = s.Follow(private, true); !errors.Is(err, site.OriginFollow) {
		t.Fatal(err)
	}
	// It cannot take the name that it forwards to.
	loop, err := s.RegisterPrivate(old.ServerID, site.Spec{Type: "proxy", Domain: "site-0a43bd71.localhost", Health: "/"})
	workerCheck(t, err)
	workerCheck(t, s.ApproveOrigin(loop, ports.Origin))
	loop = putOnline(t, s, loop, ports)
	if _, err = s.PublishTarget(loop, "one.example.org"); err == nil {
		t.Fatal("a proxy to itself")
	}
	if own, err := s.OwnOrigin(loop, "one.example.org"); err != nil || !own {
		t.Fatal(own, err)
	}
	if own, err := s.OwnOrigin(loop, "example.org"); err != nil || own {
		t.Fatal(own, err)
	}
}

func TestProxyNews(t *testing.T) {
	s, _, old := setupFixture(t, 38)
	item, err := s.Register(old.ServerID, site.Spec{Type: "proxy", Domain: "proxy.test", Health: "/"})
	workerCheck(t, err)
	if n, err := s.ProxyNews(item); err != nil || n.URL != "" {
		t.Fatal(n, err)
	}
	workerCheck(t, s.UpgradeAppsSchema(t.Context(), uuid.NewString()))
	want := ProxyNews{URL: "https://one.example.org", Address: "11.22.33.44:443", Next: "11.22.33.45:443", Since: time.Now().UTC().Truncate(time.Second), Problem: "certificate"}
	for range 2 {
		workerCheck(t, s.SaveProxyNews(item, want))
		if n, err := s.ProxyNews(item); err != nil || !reflect.DeepEqual(n, want) {
			t.Fatal(n, err)
		}
		want.Problem = ""
	}
}
