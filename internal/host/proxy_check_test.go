// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

func TestCheckUpstream(t *testing.T) {
	l := newProxyLab(t)
	yes := true
	for in, want := range map[management.UpstreamInput]management.UpstreamCheck{
		{Upstream: "https://EXAMPLE.com:443"}:                       {ProxyTarget: management.ProxyTarget{Upstream: "https://example.com", Address: "93.184.216.34:443", Health: "/", CanFollow: true}, Host: "example.com"},
		{Upstream: "http://nas.home.arpa:3000", Health: "/missing"}: {ProxyTarget: management.ProxyTarget{Upstream: "http://nas.home.arpa:3000", Address: "10.0.0.5:3000", Health: "/missing", Private: true}, Host: "nas.home.arpa"},
		{Upstream: "https://example.com", Health: "/missing"}: {ProxyTarget: management.ProxyTarget{Upstream: "https://example.com", Address: "93.184.216.34:443", Health: "/missing", CanFollow: true},
			Host: "example.com", Code: "upstream_status", Status: 404, Path: "/missing"},
		{Upstream: "http://localhost:3000", Domain: "shop.test"}: {ProxyTarget: management.ProxyTarget{Upstream: "http://localhost:3000", Address: "127.0.0.1:3000", Health: "/", KeepHost: true, Local: true}, Host: "localhost"},
		{Upstream: "https://10.0.0.5", KeepHost: &yes}:           {ProxyTarget: management.ProxyTarget{Upstream: "https://10.0.0.5", Address: "10.0.0.5:443", Health: "/", KeepHost: true, Private: true}, Host: "10.0.0.5"},
	} {
		got, err := l.CheckUpstream(t.Context(), in)
		if err != nil || got != want {
			t.Errorf("%s: %+v %v", in.Upstream, got, err)
		}
	}
	if got, err := l.CheckUpstream(t.Context(), management.UpstreamInput{Upstream: "http://localhost:3000", Domain: "shop.test"}); err != nil || l.last.Host != "shop.test" || l.last.Header.Get("X-Forwarded-Host") != "shop.test" {
		t.Error(got, err, l.last.Host)
	}

	// Neither a refusal nor a private address that nobody approved yet connects to
	// anything, so they say nothing about what is there.
	if slices.ContainsFunc(l.dialed, func(at string) bool { return strings.HasPrefix(at, "10.") }) {
		t.Fatal("connected to", l.dialed)
	}
	dialed := len(l.dialed)
	l.names["inside.test"] = []string{"93.184.216.34", "127.0.0.1"}
	for url, code := range map[string]site.OriginError{
		"http://127.0.0.1:2019":  site.OriginForbidden,
		"http://169.254.169.254": site.OriginForbidden,
		"https://inside.test":    site.OriginForbidden,
		"http://example.com":     site.OriginInsecure,
		"example.com":            site.OriginInvalid,
		"https://silent.test":    site.OriginDNS,
	} {
		_, err := l.CheckUpstream(t.Context(), management.UpstreamInput{Upstream: url})
		if !errors.Is(err, agent.Refusal(code)) || site.RefusedField(err) != "upstream" {
			t.Error(url, err)
		}
	}
	if _, err := l.CheckUpstream(t.Context(), management.UpstreamInput{Upstream: "https://example.com", Health: "up"}); !errors.Is(err, agent.Refusal("invalid")) || site.RefusedField(err) != "healthPath" {
		t.Error(err)
	}
	if len(l.dialed) != dialed {
		t.Fatal("connected to", l.dialed[dialed:])
	}

	// The settings of a site keep its name, path and address.
	s := l.online("shop.example.org", "https://example.com")
	s = l.change(s, management.ProxyChange{Health: "/ready"})
	l.names["example.com"] = []string{"93.184.216.33", "93.184.216.34"}
	got, err := l.CheckUpstream(t.Context(), management.UpstreamInput{Upstream: "https://example.com", Environment: s.ID})
	if err != nil || got.Address != "93.184.216.34:443" || got.Health != "/ready" || got.KeepHost {
		t.Fatal(got, err)
	}
	// One address is chosen before it is approved. The one in use may be old.
	for typed, want := range map[string]string{"93.184.216.33": "93.184.216.33:443", "93.184.216.33:443": "93.184.216.33:443", "93.184.216.34": "93.184.216.34:443"} {
		if got, err = l.CheckUpstream(t.Context(), management.UpstreamInput{Upstream: "https://example.com", Address: typed, Environment: s.ID}); err != nil || got.Address != want {
			t.Fatal(typed, got, err)
		}
	}
	l.names["example.com"] = []string{"93.184.216.33"}
	if got, err = l.CheckUpstream(t.Context(), management.UpstreamInput{Upstream: "https://example.com", Address: "93.184.216.34:443", Environment: s.ID}); err != nil || got.Address != "93.184.216.34:443" {
		t.Fatal(got, err)
	}
	dialed = len(l.dialed)
	for _, in := range []management.UpstreamInput{{Upstream: "https://example.com", Address: "10.0.0.5", Environment: s.ID}} {
		if _, err = l.CheckUpstream(t.Context(), in); !errors.Is(err, agent.Refusal(site.OriginAddress)) || site.RefusedField(err) != "address" {
			t.Fatal(in, err)
		}
	}
	if len(l.dialed) != dialed {
		t.Fatal("asked an address that DNS does not give")
	}
	if _, err = l.CheckUpstream(t.Context(), management.UpstreamInput{Upstream: "https://shop.example.org", Environment: s.ID}); !errors.Is(err, agent.Refusal(site.OriginDNS)) {
		t.Fatal(err)
	}
}
