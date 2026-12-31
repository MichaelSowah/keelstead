// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package routing

import (
	"bytes"
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/site"
)

const filesID = "5b236508-44c4-4abe-bb3a-7abed22cee92"

func filesSite(revision int64, digest, folder string) site.Site {
	s := site.Site{ID: filesID, Spec: site.Spec{Domain: "files.test", Type: "static", Health: "/", SPA: true}, Revision: revision, Mode: "local"}
	s.Active.Digest, s.Active.Folder = strings.Repeat(digest, 64), folder
	return s
}

func directSites() []site.Site {
	plain := filesSite(4, "a", "")
	plain.ID, plain.Domain, plain.SPA = "0e1c1f5e-3d1c-4a51-8e60-8a0b9d1a6a11", "plain.test", false
	proxy := site.Site{ID: "e8131482-f064-4f30-97ea-799efde64f21", Spec: site.Spec{Domain: "proxy.test", Type: "proxy", Health: "/"}, Revision: 1, Mode: "local"}
	proxy.Active.Origin = site.Origin{URL: "https://one.example.org", Address: "11.22.33.44:443"}
	proxy.Active.Digest = proxy.Active.Origin.Digest("/")
	return []site.Site{filesSite(1, "a", ""), plain, proxy, route("app.test", 20001)}
}

// Hosts without a chosen folder keep the exact file of v0.3.13.
func TestUnchangedDirectRoutes(t *testing.T) {
	cfg, err := Render(directSites())
	require(t, err)
	golden, err := os.ReadFile("testdata/direct-v0313.caddy")
	require(t, err)
	if !bytes.Equal(cfg.File, golden) {
		t.Fatalf("routes without a folder changed:\n%s", cfg.File)
	}
}

type folderLab struct {
	*testing.T
	Caddy
	dir   string
	loads int
	live  []string // The live marker at each reload.
}

func newFolderLab(t *testing.T) *folderLab {
	dir := t.TempDir()
	l := &folderLab{T: t, dir: dir}
	l.Caddy = Caddy{path: filepath.Join(dir, "Caddyfile"), backup: filepath.Join(dir, "previous"),
		validate: func(context.Context, string) error { return nil },
		reload: func(context.Context) error {
			l.loads++
			l.live = append(l.live, l.marker())
			return nil
		}}
	require(t, os.WriteFile(l.path, []byte(Bootstrap), 0644))
	require(t, os.Chmod(l.path, 0644))
	return l
}

func (l *folderLab) marker() string {
	entries, _ := os.ReadDir(filepath.Join(l.dir, "keelstead/files.test"))
	if len(entries) != 1 {
		return ""
	}
	return entries[0].Name()
}

func (l *folderLab) config(sites ...site.Site) Config {
	l.Helper()
	cfg, err := Render(sites)
	require(l.T, err)
	return cfg
}

func (l *folderLab) root(revision, folder string) string {
	return filepath.Join(l.dir, "keelstead/.roots", filesID, revision, folder, ".folder")
}

func (l *folderLab) folder(revision, folder string) bool {
	_, err := os.Lstat(l.root(revision, folder))
	return err == nil
}

func TestFolderRoutes(t *testing.T) {
	ctx := t.Context()
	l := newFolderLab(t)
	whole := filesSite(1, "a", "")
	first := l.config(whole)
	require(t, l.Install(ctx, l.config(), first, false))
	l.loads, l.live = 0, nil
	if l.folder("1", "") {
		t.Fatal("wrote a folder marker without a folder")
	}

	// The new rules load while the old release is still live. Otherwise the
	// old rules would publish the whole new bundle until the reload.
	dist := filesSite(2, "b", "dist/en")
	second := l.config(dist)
	require(t, l.Install(ctx, first, second, false))
	if l.loads != 1 || l.live[0] != first.Targets["files.test"] || l.marker() != second.Targets["files.test"] {
		t.Fatal(l.loads, l.live, l.marker())
	}
	if !l.folder("1", "") || !l.folder("2", "dist/en") {
		t.Fatal("missing folder marker")
	}
	require(t, l.Check(ctx, second, dist))

	// Every later switch only moves markers, including back to no folder.
	from := second
	for i, folder := range []string{"dist", "", "dist/en"} {
		s := filesSite(int64(3+i), "b", folder)
		s.Rooted = true
		to := l.config(s)
		if !bytes.Equal(to.File, from.File) {
			t.Fatal("a later folder changed the Caddyfile")
		}
		require(t, l.Install(ctx, from, to, false))
		require(t, l.Check(ctx, to, s))
		from = to
	}
	if l.loads != 1 {
		t.Fatal("later switches reloaded", l.loads)
	}
	require(t, os.Remove(l.root("5", "dist/en")))
	s := filesSite(5, "b", "dist/en")
	if l.Check(ctx, from, s) == nil {
		t.Fatal("missing folder marker unnoticed")
	}
}

func TestFolderMarkerConflicts(t *testing.T) {
	ctx := t.Context()
	l := newFolderLab(t)
	one := filesSite(1, "a", "web")
	first := l.config(one)
	require(t, l.Install(ctx, l.config(), first, false))
	if l.loads != 1 || !l.folder("1", "web") {
		t.Fatal("first release", l.loads)
	}
	// An aborted switch leaves a marker for the revision number that the
	// next attempt uses again.
	next := l.config(filesSite(2, "b", "wrong/deep"))
	require(t, l.checkRoot(next.roots["files.test"], true))
	next = l.config(filesSite(2, "b", "web/en"))
	require(t, l.Install(ctx, first, next, false))
	if l.folder("2", "wrong/deep") || !l.folder("2", "web/en") {
		t.Fatal("kept the aborted folder")
	}
	// Never change what a live revision serves.
	if l.checkRoot(folderRoot{filesID, "files.test", 2, "", "other", false}, true) == nil || !l.folder("2", "web/en") {
		t.Fatal("changed the folder of a live revision")
	}
	// Refuse content that Keelstead did not write.
	extra := filepath.Join(l.dir, "keelstead/.roots", filesID, "3")
	require(t, os.MkdirAll(extra, 0755))
	require(t, os.WriteFile(filepath.Join(extra, "note.txt"), []byte("x"), 0644))
	third := l.config(filesSite(3, "b", "web"))
	if err := l.Install(ctx, next, third, false); !errors.Is(err, ErrUntouched) || l.marker() != next.Targets["files.test"] {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(extra, "note.txt")); err != nil {
		t.Fatal("removed foreign content")
	}
	if l.loads != 1 {
		t.Fatal(l.loads)
	}
}

func TestFolderRecovery(t *testing.T) {
	ctx := t.Context()
	for _, phase := range []string{"rules loaded", "marker moved", "refused"} {
		t.Run(phase, func(t *testing.T) {
			l := newFolderLab(t)
			whole, dist := filesSite(1, "a", ""), filesSite(2, "b", "dist")
			before, after := l.config(whole), l.config(dist)
			require(t, l.Install(ctx, l.config(), before, false))
			switch phase {
			case "rules loaded":
				mid, ok := markerStep(before, after)
				if !ok {
					t.Fatal("no intermediate step")
				}
				require(t, l.install(ctx, before, mid, false, false))
			case "marker moved":
				require(t, l.Install(ctx, before, after, false))
			case "refused":
				bad := filepath.Join(l.dir, "keelstead/.roots", filesID, "2")
				require(t, os.MkdirAll(bad, 0755))
				require(t, os.WriteFile(filepath.Join(bad, "note.txt"), nil, 0644))
				// The rules already changed, so the caller must restore them.
				if err := l.Install(ctx, before, after, false); err == nil || errors.Is(err, ErrUntouched) {
					t.Fatal(err)
				}
			}
			require(t, l.Restore(ctx, after, before, whole))
			require(t, l.Check(ctx, before, whole))
			data, err := os.ReadFile(l.path)
			require(t, err)
			if !bytes.Equal(data, before.File) || l.marker() != before.Targets["files.test"] {
				t.Fatal("previous route not restored")
			}
			if phase != "refused" {
				require(t, l.Install(ctx, before, after, false))
				require(t, l.Check(ctx, after, dist))
			}
		})
	}
}

// A whole-host restore writes every live marker before it loads the rules.
// Folders then belong to the live releases, not to a switch.
func TestFolderHostRestore(t *testing.T) {
	ctx := t.Context()
	for _, folder := range []string{"", "dist"} {
		l := newFolderLab(t)
		s, proxy := filesSite(3, "b", folder), directSites()[2]
		current, final := l.config(), l.config(s, proxy)
		for _, domain := range slices.Sorted(maps.Keys(final.Targets)) {
			next := current
			next.Targets = maps.Clone(current.Targets)
			next.Targets[domain] = final.Targets[domain]
			require(t, l.Install(ctx, current, next, false))
			current = next
		}
		before := l.loads
		require(t, l.Install(ctx, current, final, false))
		if l.loads != before+1 || folder != "" && (!l.folder("3", folder) || l.folder("3", "")) {
			t.Fatal(folder, "reloads", l.loads-before, "marker", l.folder("3", folder), "whole bundle", l.folder("3", ""))
		}
		for _, live := range []site.Site{s, proxy} {
			require(t, l.Check(ctx, final, live))
		}
	}
}

// A failed deployment leaves its folder behind. A rollback then takes the same
// number without one. The next version with a folder still goes online.
func TestFolderAfterFailedSwitchAndRollback(t *testing.T) {
	ctx := t.Context()
	l := newFolderLab(t)
	old, failed := filesSite(2, "b", ""), filesSite(3, "c", "dist")
	before, after := l.config(old), l.config(failed)
	require(t, l.Install(ctx, l.config(), before, false))
	require(t, l.Install(ctx, before, after, false))
	require(t, l.Restore(ctx, after, before, old))
	if !l.folder("3", "dist") {
		t.Fatal("the failed switch left no folder")
	}
	back, next := filesSite(3, "a", ""), filesSite(4, "d", "dist")
	rolled, final := l.config(back), l.config(next)
	require(t, l.Install(ctx, before, rolled, false))
	require(t, l.Check(ctx, rolled, back))
	require(t, l.Install(ctx, rolled, final, false))
	require(t, l.Check(ctx, final, next))
	if l.folder("3", "dist") || !l.folder("3", "") || !l.folder("4", "dist") {
		t.Fatal("wrong folders")
	}
}
