// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/host"
	"github.com/keelstead/keelstead/internal/site"
)

type testFollower struct{ asked string }

func (f *testFollower) Follow(_ context.Context, domain string, on bool) error {
	f.asked = domain
	if on {
		f.asked += " on"
	}
	if domain == "private.test" {
		return site.OriginFollow
	}
	return nil
}

func TestFollowCommand(t *testing.T) {
	for args, want := range map[string]struct {
		code  int
		asked string
	}{
		"SHOP.test --on": {0, "shop.test on"}, "shop.test --off": {0, "shop.test"}, "private.test --on": {1, "private.test on"},
		"shop.test": {2, ""}, "shop.test --on --off": {2, ""}, "shop.test on": {2, ""}, "-- --on": {2, ""},
	} {
		var out bytes.Buffer
		f := &testFollower{}
		if code := followCommand(strings.Fields(args), &out, &out, f); code != want.code || f.asked != want.asked {
			t.Errorf("%s: %d %q %s", args, code, f.asked, out.String())
		}
	}
}

func TestProxyFlags(t *testing.T) {
	m := &testSites{item: site.Site{Spec: site.Spec{Domain: "shop.test", Type: "proxy"}}}
	run := func(args string) (int, string) {
		var out bytes.Buffer
		return siteCommand(strings.Fields(args), &out, &out, m), out.String()
	}
	for args, want := range map[string]int{
		"authorize shop.test --upstream=http://10.0.0.5:3000 --allow-private":         0,
		"authorize shop.test --upstream=https://EXAMPLE.com:443":                      0,
		"authorize shop.test --allow-private":                                         2,
		"authorize shop.test --repository=ghcr.io/a/b --allow-private":                2,
		"authorize shop.test --upstream=http://169.254.169.254 --allow-private":       2,
		"deploy shop.test --upstream=http://10.0.0.5:3000 --keep-host=on --dry-run":   0,
		"deploy shop.test --upstream=http://10.0.0.5:3000 --keep-host=true --dry-run": 2,
		"deploy shop.test --dir=/srv/site --keep-host=on --dry-run":                   2,
		"deploy shop.test --upstream=http://10.0.0.5:3000 --health= --dry-run":        2,
		"deploy shop.test --upstream=http://10.0.0.5:3000 --health=/ready --private":  0,
	} {
		if code, out := run(args); code != want {
			t.Errorf("%s: %d %s", args, code, out)
		}
	}
	if _, out := run("authorize shop.test --upstream=http://10.0.0.5:3000 --allow-private"); !strings.Contains(out, "private") {
		t.Error(out)
	}
	run("deploy shop.test --upstream=http://10.0.0.5:3000 --health=/ready --keep-host=off --private")
	if r := m.release; r.Health != "/ready" || r.KeepHost == nil || *r.KeepHost {
		t.Error(r)
	}
}

func TestRestoredProxyText(t *testing.T) {
	var out bytes.Buffer
	printProxy(&out, host.ImportPlan{Target: "copy.test", Proxy: &host.ImportedProxy{Origin: site.Origin{URL: "http://10.0.0.5:3000", Address: "10.0.0.5:3000"}, Health: "/up", KeepHost: true, Follows: true, Files: "sites/one/static/two/public", Folder: "web"}})
	for _, want := range []string{"http://10.0.0.5:3000 at 10.0.0.5:3000, health path /up", "keelstead site authorize copy.test --upstream=http://10.0.0.5:3000 --allow-private\n", "keelstead site deploy copy.test --upstream=http://10.0.0.5:3000 --files=sites/one/static/two/public --root=web --keep-host=on --private\n", "tar -xf ARCHIVE sites/one/static/two/public\n", "followed"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q in %s", want, out.String())
		}
	}
}
