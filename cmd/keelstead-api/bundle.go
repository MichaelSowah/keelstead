//go:build dashboard

// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"crypto/sha256"
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"runtime/debug"
)

//go:embed all:dist
var bundle embed.FS

func loadDashboard() (dashboard, error) {
	root, err := fs.Sub(bundle, "dist")
	if err != nil {
		return dashboard{}, err
	}
	var revision string
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, s := range info.Settings {
			if s.Key == "vcs.revision" {
				revision = s.Value
			}
		}
	}
	return verifyBundle(root, revision)
}

var assetName = regexp.MustCompile(`^assets/[a-zA-Z0-9_-]+-[a-zA-Z0-9_-]{8}\.(css|js|svg|woff2)$`)
var commit = regexp.MustCompile(`^[a-f0-9]{40}$`)

func verifyBundle(root fs.FS, revision string) (dashboard, error) {
	raw, err := fs.ReadFile(root, "manifest.json")
	if err != nil {
		return dashboard{}, err
	}
	var m struct {
		Revision string
		Files    map[string]struct {
			Size   int
			SHA256 string
		}
	}
	if json.Unmarshal(raw, &m) != nil || !commit.MatchString(m.Revision) || revision != "" && m.Revision != revision {
		return dashboard{}, fmt.Errorf("invalid or stale dashboard manifest")
	}
	media := map[string]string{".html": "text/html; charset=utf-8", ".js": "text/javascript; charset=utf-8", ".css": "text/css; charset=utf-8", ".svg": "image/svg+xml", ".woff2": "font/woff2"}
	files := make(map[string]asset)
	err = fs.WalkDir(root, ".", func(name string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if e.IsDir() || name == "manifest.json" {
			return nil
		}
		item, ok := m.Files[name]
		if !ok || (name != "index.html" && !assetName.MatchString(name)) {
			return fmt.Errorf("unexpected dashboard file %q", name)
		}
		data, err := fs.ReadFile(root, name)
		if err != nil || len(data) == 0 || len(data) != item.Size || fmt.Sprintf("%x", sha256.Sum256(data)) != item.SHA256 {
			return fmt.Errorf("dashboard verification failed for %q", name)
		}
		files["/"+name] = asset{data, media[path.Ext(name)]}
		return nil
	})
	if err != nil {
		return dashboard{}, err
	}
	if len(files) != len(m.Files) || len(files) < 3 || files["/index.html"].data == nil {
		return dashboard{}, fmt.Errorf("incomplete dashboard bundle")
	}
	return dashboard{files, fmt.Sprintf("dashboard-sha256=%x", sha256.Sum256(raw))}, nil
}
