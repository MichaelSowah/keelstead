// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/site"
)

func TestRetained(t *testing.T) {
	image := "Retain encrypted settings, storage, backups, releases and history under the original ID.\n"
	files := site.Candidate{ID: "one", Tree: site.Tree{Files: strings.Repeat("a", 64)}}
	cleaned := "Removed later by the clean-up: earlier versions, and checked files that were never deployed.\n"
	for name, c := range map[string]struct {
		site site.Site
		want string
	}{
		"image":                {site.Site{Active: site.Candidate{ID: "one"}}, image},
		"static":               {site.Site{Spec: site.Spec{Type: "static"}}, image},
		"new":                  {site.Site{}, image},
		"files":                {site.Site{Active: files}, "Retain the online version, kept folders, uploads, databases, encrypted settings, backups and history under the original ID.\n" + cleaned},
		"files, never online":  {site.Site{Candidate: files}, "Retain kept folders, uploads, databases, encrypted settings, backups and history under the original ID.\n" + cleaned},
		"files, a new version": {site.Site{Active: files, Candidate: files}, "Retain the online version, kept folders, uploads, databases, encrypted settings, backups and history under the original ID.\n" + cleaned},
	} {
		if got := retained(c.site); got != c.want {
			t.Errorf("%s: %q", name, got)
		}
	}
}
