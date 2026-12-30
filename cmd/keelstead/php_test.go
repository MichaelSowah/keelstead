// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/management"
)

type fakePHP struct {
	list      []management.PHPImage
	installed string
	fail      error
}

func (f *fakePHP) Images(_ context.Context, kind string) (out []management.PHPImage, _ error) {
	for _, p := range f.list {
		if (kind == "node") == (p.Node != "") {
			out = append(out, p)
		}
	}
	return out, f.fail
}
func (f *fakePHP) InstallImage(_ context.Context, version string) error {
	f.installed = version
	return f.fail
}

func TestPHPCommand(t *testing.T) {
	f, kind := &fakePHP{}, "php"
	run := func(want int, part string, args ...string) {
		t.Helper()
		var out, errs bytes.Buffer
		if got := imageCommand(kind, args, &out, &errs, f); got != want || !strings.Contains(out.String()+errs.String(), part) {
			t.Fatal(args, got, out.String(), errs.String())
		}
	}
	run(0, "no PHP images", "list")
	f.list = []management.PHPImage{{PHP: "8.5", State: "installed", SupportUntil: "2029-12-31", Sites: []management.PHPSite{{Domain: "a.test", Newer: true}, {Domain: "b.test"}}}}
	run(0, "a.test (newer image available), b.test", "list")
	run(0, "PHP 8.6 is on this server", "install", "8.6")
	if f.installed != "8.6" {
		t.Fatal(f.installed)
	}
	kind = "node"
	run(0, "no Node.js images", "list")
	f.list = append(f.list, management.PHPImage{Node: "26", State: "available", SupportUntil: "2029-04-30"})
	run(0, "26       available  2029-04-30", "list")
	run(0, "Node.js 26 is on this server", "install", "26")
	run(2, "keelstead node install VERSION", "install", "8.6")
	kind = "php"
	f.fail = errors.New("no connection")
	run(1, "no connection", "install", "8.6")
	run(1, "no connection", "list")
	for _, args := range [][]string{{}, {"install"}, {"install", "latest"}, {"list", "x"}, {"remove", "8.4"}} {
		run(2, "keelstead php install VERSION", args...)
	}
}
