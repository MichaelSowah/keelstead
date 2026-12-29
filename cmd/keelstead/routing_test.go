// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/host"
	"github.com/keelstead/keelstead/internal/management"
)

type fakeRouting struct {
	state    management.RoutingState
	loosens  []string
	reverted string
	fail     error
}

func (f *fakeRouting) Routing(context.Context, string) (management.RoutingState, error) {
	return f.state, f.fail
}

func (f *fakeRouting) PreviewRoutingRevert(domain string, number int64) (host.RoutingRevert, error) {
	return host.RoutingRevert{Domain: domain, Active: 3, Number: number, Changes: []string{"Changed Compression: gzip → Off"}, Lines: []string{"shop.example.com {", "}"}, Reload: true, Token: "abc", Loosens: f.loosens}, f.fail
}

func (f *fakeRouting) RevertRouting(_ context.Context, domain string, number int64, token string) error {
	if f.fail == nil {
		f.reverted = domain + " " + token
	}
	return f.fail
}

func TestRoutingCommand(t *testing.T) {
	f := &fakeRouting{state: management.RoutingState{Active: 3, Lines: []string{"shop.example.com {", "}"},
		Draft:   management.RoutingDraft{Saved: "2026-12-27T10:00:00Z", Changes: []string{"one", "two"}},
		History: []management.RoutingVersion{{Number: 3, Applied: "2026-12-27T09:00:00Z", Label: "Compression: gzip", Active: true}, {Number: 2, Applied: "2026-12-26T09:00:00Z", Label: "First settings"}}}}
	run := func(args string, want int, parts ...string) string {
		t.Helper()
		var out, errs bytes.Buffer
		if code := routingCommand(strings.Fields(args), &out, &errs, f); code != want {
			t.Fatal(args, code, errs.String())
		}
		text := out.String() + errs.String()
		for _, part := range parts {
			if !strings.Contains(text, part) {
				t.Errorf("%s: no %q in %q", args, part, text)
			}
		}
		return text
	}
	run("show shop.example.com", 0, "# Version 3 of", "# A draft from 2026-12-27T10:00:00Z", "Changes: 2", "\nshop.example.com {\n}\n")
	run("history shop.example.com", 0, "VERSION", "3        2026-12-27T09:00:00Z  yes     Compression: gzip", "First settings")
	run("revert shop.example.com --version=2", 0, "Preview only", "Changed Compression", "Caddy reloads once", "keelstead site routing revert shop.example.com --version=2 --confirm=abc")
	if text := run("revert shop.example.com --version=2", 0); strings.Contains(text, "WARN") {
		t.Error("warns of nothing", text)
	}
	f.loosens = []string{"Basic authentication off"}
	run("revert shop.example.com --version=2", 0, "WARN  This lets in visitors who are kept out now:\n- Basic authentication off\n", "--confirm=abc")
	if f.reverted != "" {
		t.Fatal("a preview reverted")
	}
	run("revert shop.example.com --version=2 --confirm=abc", 0, "version 2 are in use")
	if f.reverted != "shop.example.com abc" {
		t.Fatal(f.reverted)
	}
	for _, args := range []string{"", "show", "show shop.example.com more", "show -x", "history", "revert shop.example.com", "revert shop.example.com --version=0", "revert shop.example.com --version=2 x", "change shop.example.com"} {
		run(args, 2, "keelstead site routing revert DOMAIN")
	}
	f.fail = errors.New("no such site")
	for _, args := range []string{"show shop.example.com", "revert shop.example.com --version=2", "revert shop.example.com --version=2 --confirm=abc"} {
		run(args, 1, "no such site")
	}
	f.fail, f.state = nil, management.RoutingState{Upgrade: "keelstead inventory upgrade --to=32"}
	run("show shop.example.com", 0, "no settings of its own", "first run: keelstead inventory upgrade --to=32")
	run("history shop.example.com", 0, "No routing settings were applied")
}
