// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package backup

import (
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/site"
)

// A list of removed files excuses only what Keelstead can have removed.
func TestRemovedFilesOfAnArchive(t *testing.T) {
	a, b, c := strings.Repeat("a", 64), strings.Repeat("b", 64), strings.Repeat("c", 64)
	env := func(change func(*Environment)) Environment {
		e := Environment{Site: site.Site{ID: "one", Spec: site.Spec{Type: "static"}, Active: site.Candidate{Digest: c}}}
		for i, digest := range []string{a, b, a, c} {
			e.Revisions = append(e.Revisions, Revision{Number: int64(i + 1), Release: site.Candidate{Digest: digest}})
		}
		e.Removed = []string{a, b}
		change(&e)
		return e
	}
	same := func(*Environment) {}
	check(t, env(same).checkRemoved(37, nil))
	check(t, env(func(e *Environment) { e.Removed = nil }).checkRemoved(36, nil))
	for name, v := range map[string]struct {
		env    Environment
		schema int
		seen   map[string]bool
	}{
		"older schema":   {env(same), 36, nil},
		"online":         {env(func(e *Environment) { e.Removed = []string{a, c} }), 37, nil},
		"unknown":        {env(func(e *Environment) { e.Removed = []string{strings.Repeat("d", 64)} }), 37, nil},
		"twice":          {env(func(e *Environment) { e.Removed = []string{a, a} }), 37, nil},
		"order":          {env(func(e *Environment) { e.Removed = []string{b, a} }), 37, nil},
		"another type":   {env(func(e *Environment) { e.Site.Type = "proxy" }), 37, nil},
		"in the archive": {env(same), 37, map[string]bool{"sites/one/static/" + a + "/manifest.json": true}},
	} {
		if v.env.checkRemoved(v.schema, v.seen) == nil {
			t.Error("accepted:", name)
		}
	}
}
