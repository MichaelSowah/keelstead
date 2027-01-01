// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package routing

import (
	"bytes"
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

const panelDomain = "panel.example.com"

type panelFixture struct {
	*testing.T
	Caddy
	reloads *int
}

// A server with a dashboard, one site for visitors and one private site.
func newPanel(t *testing.T) (panelFixture, Config) {
	c, empty, n := managementFixture(t)
	require(t, c.Toggle(t.Context(), empty, apiID, true, socketOK))
	shop, err := Render([]site.Site{route("shop.test", 30001)})
	require(t, err)
	require(t, c.Install(t.Context(), empty, shop, false))
	base, err := Render([]site.Site{route("shop.test", 30001), privateRoute(privateName, 30002)})
	require(t, err)
	require(t, c.Install(t.Context(), shop, base, false))
	*n = 0
	return panelFixture{t, c, n}, base
}

func (f panelFixture) file() string {
	f.Helper()
	data, err := os.ReadFile(f.path)
	require(f.T, err)
	return string(data)
}

func (f panelFixture) state(want Panel, public string) {
	f.Helper()
	m, err := readManagement(f.policy)
	if err != nil || !m.Enabled() || m.Panel != want || m.PublicHost() != public {
		f.Fatalf("%+v %v, want %+v %q", m, err, want, public)
	}
}

func (f panelFixture) open(base Config) {
	f.Helper()
	require(f.T, f.OpenPanel(f.Context(), base, panelDomain))
	require(f.T, f.KeepPanel(panelDomain))
}

func TestPanelOpensAndCloses(t *testing.T) {
	f, base := newPanel(t)
	before := f.file()
	require(t, f.OpenPanel(t.Context(), base, panelDomain))
	// Nobody gets in before the address was tried.
	f.state(Panel{panelDomain, true}, "")
	require(t, f.KeepPanel(panelDomain))
	f.state(Panel{panelDomain, false}, panelDomain)
	if *f.reloads != 1 {
		t.Fatal("reloads", *f.reloads)
	}
	added, ok := strings.CutPrefix(f.file(), before)
	if !ok {
		t.Fatal("the lines of the sites or of the tunnel changed")
	}
	for _, want := range []string{"http://" + panelDomain + " {\n    redir https://" + panelDomain + "{uri} 308\n}", "https://" + panelDomain + " {\n    tls force_automate\n",
		"https://site-3f9a1c20." + panelDomain + " {\n    tls {\n        on_demand\n    }\n", "uri /check", "header_up X-Keelstead-Site " + privateID} {
		if !strings.Contains(added, want) {
			t.Errorf("without %q", want)
		}
	}
	if strings.Contains(added, "tls internal") || strings.Contains(added, "9443") || strings.Count(added, panelVisitor) != 3 {
		t.Error(added)
	}
	if err := f.OpenPanel(t.Context(), base, "other.example.com"); err == nil {
		t.Error("a second address")
	}
	require(t, f.ClosePanel(t.Context(), base, apiID))
	f.state(Panel{}, "")
	if f.file() != before || *f.reloads != 2 {
		t.Fatal("reloads", *f.reloads)
	}
	// Once more changes nothing.
	require(t, f.ClosePanel(t.Context(), base, apiID))
	if *f.reloads != 2 {
		t.Fatal("reloads", *f.reloads)
	}
}

// A change to a site keeps the public address, and a new private site gets one.
func TestPanelStaysWhenSitesChange(t *testing.T) {
	f, base := newPanel(t)
	f.open(base)
	second := privateRoute("site-00000001.localhost", 30003)
	second.ID = filesID
	shop, next := route("shop.test", 30001), base
	for _, list := range [][]site.Site{{shop, privateRoute(privateName, 30002), second}, {shop, second}} {
		to, err := Render(list)
		require(t, err)
		require(t, f.Install(t.Context(), next, to, false))
		next = to
	}
	require(t, f.Check(t.Context(), next, shop))
	file := f.file()
	if !strings.Contains(file, "https://site-00000001."+panelDomain+" {") || strings.Contains(file, "site-3f9a1c20") || strings.Count(file, panelMark) != 1 {
		t.Fatal(file)
	}
	for _, text := range [][]byte{next.File, base.File} {
		if bytes.Contains(text, []byte(panelDomain)) {
			t.Fatal("the address is in what a backup keeps")
		}
	}
	require(t, f.ClosePanel(t.Context(), next, apiID))
	if strings.Contains(f.file(), panelDomain) {
		t.Fatal(f.file())
	}
}

func TestPanelRefusals(t *testing.T) {
	f, base := newPanel(t)
	ctx := t.Context()
	for _, name := range []string{"", "panel.test", "site-3f9a1c20.localhost", "Panel.example.com", "panel.example.com\nrespond", "127.0.0.1", "*.example.com", "panel.internal"} {
		if err := f.OpenPanel(ctx, base, name); err == nil {
			t.Errorf("%q", name)
		}
	}
	before := f.file()
	require(t, os.WriteFile(f.path, []byte(before+"#"), 0644))
	if err := f.OpenPanel(ctx, base, panelDomain); !errors.Is(err, errUnknownCaddyfile) {
		t.Error(err)
	}
	if err := f.ClosePanel(ctx, base, apiID); !errors.Is(err, errUnknownCaddyfile) {
		t.Error(err)
	}
	require(t, os.WriteFile(f.path, []byte(before), 0644))
	f.state(Panel{}, "")
	require(t, f.Toggle(ctx, base, apiID, false, nil))
	if err := f.OpenPanel(ctx, base, panelDomain); err == nil || !strings.Contains(err.Error(), "keelstead api enable") {
		t.Error(err)
	}
	if err := f.KeepPanel(panelDomain); err == nil {
		t.Error("kept what was never opened")
	}
	if *f.reloads != 1 {
		t.Error("reloads", *f.reloads)
	}
}

// Whatever stops the change, the old file comes back and the tunnel stays.
func TestPanelRecovery(t *testing.T) {
	stop := errors.New("interrupted")
	for _, step := range []string{"validation", "reload", "untried", "closing"} {
		t.Run(step, func(t *testing.T) {
			f, base := newPanel(t)
			before, ctx, broken := f.file(), t.Context(), f.Caddy
			if step == "validation" {
				broken.validate = func(context.Context, string) error { return stop }
			} else {
				broken.applyManagement = func(context.Context) error { return stop }
			}
			switch step {
			case "untried":
				require(t, f.OpenPanel(ctx, base, panelDomain))
			case "closing":
				f.open(base)
				if err := broken.ClosePanel(ctx, base, apiID); !errors.Is(err, stop) {
					t.Fatal(err)
				}
			default:
				if err := broken.OpenPanel(ctx, base, panelDomain); !errors.Is(err, stop) {
					t.Fatal(err)
				}
			}
			f.state(Panel{panelDomain, true}, "")
			require(t, f.ClosePanel(ctx, base, apiID))
			f.state(Panel{}, "")
			if f.file() != before {
				t.Fatal(f.file())
			}
		})
	}
}

// Nothing that is wrong with the public address reaches the tunnel, and turning
// it off needs no readable state of either.
func TestPanelDamagedState(t *testing.T) {
	for name, damage := range map[string]func(string) error{
		"text":  func(path string) error { return os.WriteFile(path, []byte("panel.example.com\n"), 0600) },
		"empty": func(path string) error { return os.WriteFile(path, nil, 0600) },
		"long":  func(path string) error { return os.WriteFile(path, bytes.Repeat([]byte("a"), 400), 0600) },
		"mode":  func(path string) error { return os.Chmod(path, 0644) },
		"gone":  os.Remove,
	} {
		t.Run(name, func(t *testing.T) {
			f, base := newPanel(t)
			before := f.file()
			f.open(base)
			require(t, damage(f.panelPath()))
			m, err := readManagement(f.policy)
			if err != nil || !m.Enabled() || m.PublicHost() != "" {
				t.Fatalf("%+v %v", m, err)
			}
			require(t, f.ClosePanel(t.Context(), base, apiID))
			f.state(Panel{}, "")
			if f.file() != before {
				t.Fatal(f.file())
			}
		})
	}
	f, base := newPanel(t)
	before := f.file()
	f.open(base)
	require(t, os.WriteFile(f.policy, []byte("damaged"), 0600))
	require(t, f.ClosePanel(t.Context(), base, apiID))
	if f.file() != before {
		t.Fatal(f.file())
	}
}

// The tunnel can be turned on again and off with a public address beside it.
func TestTunnelTogglesWithPanel(t *testing.T) {
	f, base := newPanel(t)
	f.open(base)
	file := f.file()
	require(t, f.Toggle(t.Context(), base, apiID, true, socketOK))
	if f.file() != file {
		t.Fatal("enabling again changed the file")
	}
	require(t, f.Toggle(t.Context(), base, apiID, false, nil))
	if f.file() != string(base.File) {
		t.Fatal(f.file())
	}
	require(t, f.Toggle(t.Context(), base, apiID, true, socketOK))
	f.state(Panel{}, "")
	if strings.Contains(f.file(), panelDomain) {
		t.Fatal("the public address came back by itself")
	}
}

func TestPanelHeadersKeepThePolicyOfTheTunnel(t *testing.T) {
	for _, line := range strings.Split(strings.TrimSpace(dashboardHeaders), "\n") {
		if !strings.Contains(panelHeaders, line) {
			t.Error(line)
		}
	}
	for _, want := range []string{"Strict-Transport-Security \"max-age=2592000\"", "X-Robots-Tag \"noindex", "Cache-Control no-store", "CDN-Cache-Control no-store"} {
		if !strings.Contains(panelHeaders, want) {
			t.Error(want)
		}
	}
	if management.VisitorHeader != "X-Keelstead-Address" {
		t.Error("the header is part of the startup files of other versions")
	}
}
