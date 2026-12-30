// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package routing

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/site"
)

const (
	copyID   = "22222222-2222-4222-8222-000000000019"
	copyName = "copy-" + copyID + ".localhost"
)

func stagingRoute(domain string, port uint16) site.Site {
	s := route(domain, port)
	s.ID, s.EnvironmentName = copyID, "staging"
	return s
}

// A copy has a guarded address beside its local one, and nothing about its local
// one changes.
func TestCopyIsGuarded(t *testing.T) {
	online := route("shop.test", 30001)
	restored := stagingRoute("stage.test", 30002)
	restored.EnvironmentName, restored.Recovery = "production", true
	for name, s := range map[string]site.Site{"staging": stagingRoute("stage.test", 30002), "restored": restored} {
		t.Run(name, func(t *testing.T) {
			cfg, err := Render([]site.Site{online, s})
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(cfg.File), copyName) || len(cfg.Targets) != 2 {
				t.Fatal(string(cfg.File), cfg.Targets)
			}
			// v0.4.7 wrote the same file without it.
			old := cfg
			old.private = nil
			m := Management{ID: apiID}
			before, with := m.render(old), m.render(cfg)
			file := string(with.File)
			at := strings.Index(file, "\nhttps://"+copyName+":9443 {\n    bind 127.0.0.1\n    tls internal\n")
			if at < 0 || strings.Count(file, "https://"+copyName) != 1 {
				t.Fatal(file)
			}
			last := at
			for _, part := range []string{"X-Keelstead-Access private", "request_header X-Keelstead-Environment staging", "+Content-Security-Policy", "@entry path " + site.PreviewPath,
				"forward_auth unix/", "header_up X-Keelstead-Site " + copyID, `root "/etc/caddy/keelstead/stage.test"`, "stream_timeout 60s"} {
				next := strings.Index(file[at:], part) + at
				if next <= last {
					t.Fatalf("%q is missing or out of order in\n%s", part, file[at:])
				}
				last = next
			}
			if !with.matches(before.File) || before.matches(with.File) {
				t.Fatal("an upgraded server would not recognize its own file")
			}
			if off := (Management{}).render(cfg); !bytes.Equal(off.File, cfg.File) {
				t.Fatal("open without the dashboard")
			}
		})
	}
	first := stagingRoute("stage.test", 30002)
	first.Revision = 0
	if cfg, err := Render([]site.Site{online, first}); err != nil || len(cfg.private) != 0 {
		t.Fatal(err, cfg.private)
	}
	first = stagingRoute("stage.test", 30002)
	first.ID = "b"
	if cfg, err := Render([]site.Site{online, first}); err != nil || len(cfg.private) != 0 {
		t.Fatal("an address without an ID", err)
	}
	// The older file with a private site and without this copy counts too.
	both, err := Render([]site.Site{privateRoute(privateName, 30003), stagingRoute("stage.test", 30002)})
	if err != nil {
		t.Fatal(err)
	}
	old := both
	old.private = old.private[len(old.private)-1:]
	if old.private[0].name != privateName {
		old.private = both.private[:1]
	}
	m := Management{ID: apiID}
	if with := m.render(both); !with.matches(m.render(old).File) || strings.Count(string(with.File), "forward_auth") != 2 {
		t.Fatal(string(with.File))
	}
}

// Turning the dashboard on again after an upgrade adds the address.
func TestCopyAfterUpgrade(t *testing.T) {
	c, base, _ := managementFixture(t)
	ctx := t.Context()
	if err := c.Toggle(ctx, base, apiID, true, socketOK); err != nil {
		t.Fatal(err)
	}
	s := stagingRoute("stage.test", 30002)
	next, err := Render([]site.Site{s})
	if err != nil {
		t.Fatal(err)
	}
	old := next
	old.private = nil
	if err = c.Install(ctx, base, old, false); err != nil {
		t.Fatal(err)
	}
	if err = c.Check(ctx, next, s); err != nil {
		t.Fatal(err)
	}
	if err = c.Toggle(ctx, next, apiID, true, socketOK); err != nil {
		t.Fatal(err)
	}
	if raw, _ := os.ReadFile(c.path); !bytes.Contains(raw, []byte(copyName)) {
		t.Fatal(string(raw))
	}
	if err = c.Install(ctx, next, base, false); err != nil {
		t.Fatal(err)
	}
	if raw, _ := os.ReadFile(c.path); bytes.Contains(raw, []byte("copy-")) {
		t.Fatal(string(raw))
	}
}
