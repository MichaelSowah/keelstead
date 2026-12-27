// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package routing

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/site"
)

// blocksOf splits a Caddyfile into its blocks, in a fixed order.
func blocksOf(text string) []string {
	blocks := strings.Split(strings.Trim(text, "\n"), "\n\n")
	slices.Sort(blocks)
	return blocks
}

// realBlocks is the real file with the paths, ports and certificate files of
// every site replaced by the names in the view.
func realBlocks(t *testing.T, sites []site.Site) []string {
	t.Helper()
	cfg, err := Render(sites)
	require(t, err)
	text, found := strings.CutPrefix(string(cfg.File), globalOptions+Bootstrap)
	if !found {
		t.Fatal("unexpected start of the file")
	}
	for _, s := range sites {
		scratch := Config{Targets: map[string]string{}, pins: map[string]pin{}, roots: map[string]folderRoot{}}
		more, depth := "", 1
		if s.Route != nil {
			more, depth = streamDelay, 2
		}
		application, err := scratch.application(s, "/etc/caddy/keelstead", more)
		require(t, err)
		if s.Route != nil {
			application = indent(application)
		}
		v := view{site: s}
		v.application(depth, s.Route != nil)
		if !strings.Contains(text, application) {
			t.Fatal("no application of", s.Domain)
		}
		text = strings.ReplaceAll(text, application, strings.Join(v.lines, "\n")+"\n")
		text = strings.ReplaceAll(text, AccessLog(s.ID), "(site log)")
		if s.Route != nil {
			for _, c := range s.Route.Certificates {
				chain, key := CertificateFiles(c.ID)
				text = strings.ReplaceAll(text, fmt.Sprintf("tls %q %q", chain, key), "tls (imported certificate "+c.Fingerprint[:12]+") (its key)")
			}
		}
	}
	return blocksOf(text)
}

// The view is written a second time. For every type of site, with and without
// settings, it must say exactly what the real file says.
func TestView(t *testing.T) {
	public := everySite()
	public = slices.DeleteFunc(public, func(s site.Site) bool { return s.Private })
	variants := map[string]func(*site.Site){
		"none":       func(*site.Site) {},
		"all":        func(s *site.Site) { *s = settings(*s); s.Route.Certificates[0].ID = s.ID },
		"plain HTTP": func(s *site.Site) { *s = settings(*s); s.Route.Certificates = nil; s.Route.Rules.HTTP = true },
		"names":      func(s *site.Site) { *s = settings(*s); s.Route.Certificates, s.Route.Rules = nil, nil },
		"empty":      func(s *site.Site) { s.Route = &site.Route{Rules: &site.Routing{Format: 1}} },
		"console": func(s *site.Site) {
			s.Route = &site.Route{Rules: &site.Routing{Format: 1, Compression: "gzip", Logs: &site.AccessLog{Format: "console", Days: 365}}}
		},
		"few headers": func(s *site.Site) {
			s.Route = &site.Route{Rules: &site.Routing{Format: 1, RealIP: true, Headers: []site.Header{{On: "request", Name: "X-A", Value: "b c"}}}}
		},
		"own certificate": func(s *site.Site) {
			s.Route = &site.Route{Certificates: []site.Certificate{{ID: s.ID, Fingerprint: strings.Repeat("b", 64), Names: []string{s.Domain}, Covers: []string{s.Domain}}}}
		},
	}
	for name, change := range variants {
		sites := slices.Clone(public)
		for i := range sites {
			change(&sites[i])
		}
		// One imported wildcard touches other sites too.
		if name == "none" {
			sites[0].Route = &site.Route{Names: []site.Name{{Name: "www.example.com", Serves: true}}, Code: 301, Certificates: []site.Certificate{{ID: sites[0].ID, Fingerprint: strings.Repeat("d", 64), Names: []string{"www.example.com"}, Covers: []string{"*.example.com"}}}}
		}
		var all []string
		for _, s := range sites {
			lines, err := View(sites, s.ID)
			require(t, err)
			text := strings.Join(lines, "\n")
			for _, secret := range []string{"/etc/caddy", "/var/", "/srv/", "20000", "11.22.33.44", ".live", s.ID} {
				if strings.Contains(text, secret) {
					t.Errorf("%s: the view of %s shows %s", name, s.Domain, secret)
				}
			}
			all = append(all, lines...)
			all = append(all, "")
		}
		if got, want := blocksOf(strings.Join(all, "\n")), realBlocks(t, sites); !slices.Equal(got, want) {
			t.Errorf("%s:\n%s\n\n==== real\n%s", name, strings.Join(got, "\n\n"), strings.Join(want, "\n\n"))
		}
	}
}

// A site that visitors cannot reach shows what it would get.
func TestViewOffline(t *testing.T) {
	fresh := route("new.example.com", 0)
	fresh.ID, fresh.Revision, fresh.Mode = importedID, 0, ""
	fresh.Route = &site.Route{Rules: &site.Routing{Format: 1, HTTP: true}}
	private := privateRoute(privateName, 20001)
	for _, s := range []site.Site{fresh, private} {
		lines, err := View([]site.Site{s}, s.ID)
		require(t, err)
		if len(lines) == 0 || !strings.HasPrefix(lines[0], "https://"+s.Domain) {
			t.Error(s.Domain, lines)
		}
	}
	if _, err := View(nil, importedID); err != site.ErrMissing {
		t.Error("unknown site", err)
	}
}
