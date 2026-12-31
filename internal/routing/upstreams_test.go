// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package routing

import (
	"context"
	"errors"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/site"
)

const proxyID = "3a1b2c3d-0000-4000-8000-0000000000aa"

func forwardSite(revision int64, url, address, host string) site.Site {
	s := site.Site{ID: proxyID, Spec: site.Spec{Domain: "files.test", Type: "proxy", Health: "/"}, Mode: "local", Revision: revision}
	s.Active = site.Candidate{Host: host}.Forwards(site.Origin{URL: url, Address: address}, s.Health)
	return s
}

func (l *folderLab) bindings(folder string) (out []string) {
	l.Helper()
	root := filepath.Join(l.dir, "keelstead", folder, proxyID)
	filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			name, _ := filepath.Rel(root, path)
			out = append(out, name[strings.Index(name, "/")+1:])
		}
		return nil
	})
	slices.Sort(out)
	return
}

// The first version with choices costs one reload, and every other change of
// the destination none.
func TestUpstreamBindings(t *testing.T) {
	l := newFolderLab(t)
	ctx := t.Context()
	old := forwardSite(1, "https://one.example.org", "11.22.33.44:443", "")
	require(t, l.Install(ctx, l.config(), l.config(old), false))
	if got := l.bindings(".pins"); !slices.Equal(got, []string{"https/11.22.33.44:443/one.example.org"}) {
		t.Fatal(got)
	}
	l.loads, l.live = 0, nil
	next := forwardSite(2, "https://one.example.org", "11.22.33.45:443", site.SendsUpstream)
	require(t, l.Install(ctx, l.config(old), l.config(next), false))
	// The rules came first, and the version that was online still answered.
	if l.loads != 1 || l.live[0] != old.Active.Digest+"-1.live" || l.marker() != next.Active.Digest+"-2.live" {
		t.Fatal(l.loads, l.live, l.marker())
	}
	want := []string{"https/upstream/11.22.33.44:443/one.example.org/default", "https/upstream/11.22.33.45:443/one.example.org/default"}
	if got := l.bindings(".upstreams"); !slices.Equal(got, want) {
		t.Fatal(got)
	}
	if len(l.bindings(".pins")) != 1 {
		t.Fatal("changed an earlier binding")
	}
	now := next
	for i, v := range []struct{ url, address, host, binding string }{
		{"https://one.example.org:8444", "11.22.33.45:8444", site.SendsUpstream, "https/upstream/11.22.33.45:8444/one.example.org/8444"},
		{"https://one.example.org:8444", "11.22.33.45:8444", site.SendsVisitor, "https/visitor/11.22.33.45:8444/one.example.org/8444"},
		{"http://10.0.0.5", "10.0.0.5:80", site.SendsUpstream, "http/upstream/10.0.0.5:80/10.0.0.5/default"},
		{"http://localhost:3000", "127.0.0.1:3000", site.SendsVisitor, "http/visitor/127.0.0.1:3000/localhost/3000"},
		{"https://one.example.org", "11.22.33.44:443", "", ""}, // A rollback to the first version.
	} {
		next = forwardSite(int64(i+3), v.url, v.address, v.host)
		next.Forwarded = true
		require(t, l.Install(ctx, l.config(now), l.config(next), false))
		if got := l.bindings(".upstreams"); v.binding != "" && !slices.Contains(got, v.binding) {
			t.Fatal(got)
		}
		require(t, l.Check(ctx, l.config(next), next))
		now = next
	}
	if l.loads != 1 {
		t.Fatal("reloads:", l.loads)
	}
	// Undoing the first step brings the earlier rules back.
	require(t, l.Install(ctx, l.config(now), l.config(old), true))
	if l.loads != 2 || l.marker() != old.Active.Digest+"-1.live" {
		t.Fatal(l.loads, l.marker())
	}
}

func TestUpstreamRules(t *testing.T) {
	good := forwardSite(1, "https://one.example.org:8444", "11.22.33.44:8444", site.SendsUpstream)
	cfg, err := Render([]site.Site{good})
	require(t, err)
	if cfg.previous != nil {
		t.Fatal("no earlier release wrote these rules")
	}
	text := string(cfg.File)
	if strings.Count(text, "tls_server_name {name}") != 2 || strings.Count(text, "header_up Host {http.request.hostport}") != 2 || strings.Contains(text, "11.22.33.44") || strings.Contains(text, "one.example.org") {
		t.Fatal(text)
	}
	for name, change := range map[string]func(*site.Site){
		"address without a new digest": func(s *site.Site) { s.Active.Origin.Address = "11.22.33.45:8444" },
		"forbidden address": func(s *site.Site) {
			s.Active = s.Active.Forwards(site.Origin{URL: "https://one.example.org", Address: "169.254.169.254:443"}, "/")
		},
		"other name": func(s *site.Site) { s.Active.Host = site.SendsVisitor },
		"old form":   func(s *site.Site) { s.Active.Host = ""; s.Active = s.Active.Forwards(s.Active.Origin, "/") },
		"itself": func(s *site.Site) {
			s.Active = s.Active.Forwards(site.Origin{URL: "https://files.test", Address: "11.22.33.44:443"}, "/")
		},
	} {
		s := good
		change(&s)
		if _, err := Render([]site.Site{s}); err == nil {
			t.Error("accepted", name)
		}
	}
	// A private preview needs the new form, and its service must answer.
	private := good
	private.Domain, private.Private = "site-0a43bd69.localhost", true
	if cfg, err = Render([]site.Site{private}); err != nil || len(cfg.private) != 1 || strings.Contains(string(cfg.File), private.Domain) || cfg.pins[private.Domain].sends == "" {
		t.Fatal(cfg, err)
	}
	private.Active = site.Candidate{}.Forwards(site.Origin{URL: "https://one.example.org", Address: "11.22.33.44:443"}, "/")
	if _, err = Render([]site.Site{private}); err == nil {
		t.Fatal("a private site of the old form")
	}
	private.Active = site.Candidate{Host: site.SendsVisitor}.Forwards(site.Origin{URL: "http://127.0.0.1:1", Address: "127.0.0.1:1"}, "/")
	l := newFolderLab(t)
	if err = l.Verify(context.Background(), private); !errors.Is(err, site.OriginUnreachable) {
		t.Fatal(err)
	}
}
