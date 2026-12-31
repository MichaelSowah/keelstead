// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package routing

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/site"
)

// recordedProxies are proxies as servers have them since before inventory 39,
// in every form that a Caddyfile can give them.
func recordedProxies() []site.Site {
	item := func(n int, name, health string, o site.Origin) site.Site {
		s := site.Site{ID: fmt.Sprintf("e8131482-f064-4f30-97ea-799efde64f%02d", n), Spec: site.Spec{Domain: name, Type: "proxy", Health: health}, Revision: int64(n), Mode: "local"}
		s.ApplicationID, s.EnvironmentName = s.ID, "production"
		s.Active.Origin, s.Active.Digest = o, o.Digest(health)
		return s
	}
	remote := site.Origin{URL: "https://one.example.org", Address: "11.22.33.44:443"}
	local := site.Origin{URL: "http://127.0.0.1:17432", Address: "127.0.0.1:17432"}
	plain, loopback := item(1, "plain.test", "/", remote), item(2, "loopback.test", "/ready", local)
	public := item(3, "shop.example.com", "/up", remote)
	public.Mode = "public"
	stopped := item(4, "stopped.test", "/", remote)
	stopped.Stopped = true
	stage := item(5, "stage.test", "/", site.Origin{URL: "https://test.example.org", Address: "11.22.33.45:443"})
	stage.EnvironmentName, stage.ApplicationID, stage.BaselineID = "staging", public.ID, public.ID
	files := item(6, "files.test", "/", remote)
	files.Active.Files, files.Active.Folder, files.Rooted = strings.Repeat("d", 64), "web", true
	routed := item(7, "routed.test", "/", remote)
	routed.Route = &site.Route{}
	return []site.Site{plain, loopback, public, stopped, stage, files, routed}
}

// written puts one site after the other online and returns every file below the
// folder of Keelstead.
func written(t *testing.T, sites []site.Site) string {
	l := newFolderLab(t)
	for i := range sites {
		require(t, l.Install(context.Background(), l.config(sites[:i]...), l.config(sites[:i+1]...), false))
	}
	var out strings.Builder
	root := filepath.Join(l.dir, "keelstead")
	require(t, filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if path == root && os.IsNotExist(err) {
			return nil // A stopped proxy has no files.
		}
		if err != nil || d.IsDir() {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		name, err := filepath.Rel(root, path)
		fmt.Fprintf(&out, "%s %v %d\n", name, info.Mode(), info.Size())
		return err
	}))
	return out.String()
}

// An existing proxy keeps its digest, its Caddyfile and its files. The recorded
// text comes from the version before proxies had choices of their own.
func TestRecordedProxies(t *testing.T) {
	var out bytes.Buffer
	record := func(name string, sites ...site.Site) {
		cfg, err := Render(sites)
		require(t, err)
		fmt.Fprintf(&out, "=== %s\n", name)
		for _, s := range sites {
			data, err := json.Marshal(s.Active)
			require(t, err)
			fmt.Fprintf(&out, "%s %s\n", s.Domain, data)
		}
		fmt.Fprintf(&out, "--- file\n%s--- legacy\n%s", cfg.File, cfg.legacy)
		if cfg.previous != nil {
			fmt.Fprintf(&out, "--- previous\n%s", cfg.previous.File)
		}
		for _, p := range cfg.private {
			fmt.Fprintf(&out, "--- private %s\n%s", p.name, privateBlock(p))
		}
		for _, name := range slices.Sorted(maps.Keys(cfg.Targets)) {
			fmt.Fprintf(&out, "--- target %s %s\n", name, cfg.Targets[name])
		}
		fmt.Fprintf(&out, "--- written\n%s", written(t, sites))
	}
	all := recordedProxies()
	for _, s := range all {
		record(s.Domain, s)
	}
	record("all", all...)
	const path = "testdata/proxies-v061.txt"
	if os.Getenv("RECORD_PROXIES") == "1" {
		require(t, os.WriteFile(path, out.Bytes(), 0644))
	}
	want, err := os.ReadFile(path)
	require(t, err)
	if !bytes.Equal(out.Bytes(), want) {
		t.Fatalf("an existing proxy changed:\n%s", out.Bytes())
	}
}
