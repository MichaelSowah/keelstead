// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package routing

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/site"
)

// chosenSite is a site whose version has choices of its own.
func chosenSite(revision int64, digest string, choices site.Static) site.Site {
	s := filesSite(revision, digest, "")
	choices.Rule, choices.Origin = site.TerminalRule, "terminal"
	s.Active.Static, s.Chosen = choices, true
	return s
}

func privateFiles(revision int64, digest string, choices site.Static) site.Site {
	s := chosenSite(revision, digest, choices)
	s.Domain, s.Private = privateName, true
	return s
}

func (l *folderLab) choice(revision string) string {
	l.Helper()
	entries, err := os.ReadDir(filepath.Join(l.dir, "keelstead/.choices", filesID, revision))
	if os.IsNotExist(err) {
		return ""
	}
	require(l.T, err)
	names := make([]string, len(entries))
	for i, e := range entries {
		names[i] = e.Name()
	}
	return strings.Join(names, " ")
}

func TestChoiceRoutes(t *testing.T) {
	ctx := t.Context()
	l := newFolderLab(t)
	old := filesSite(1, "a", "")
	first := l.config(old)
	require(t, l.Install(ctx, l.config(), first, false))
	l.loads, l.live = 0, nil
	if l.choice("1") != "" {
		t.Fatal("wrote choices for a release without them")
	}

	// The new rules load while the old release is live, and it keeps what the
	// site had: the single page and nothing else.
	s := chosenSite(2, "b", site.Static{Index: "home.html", Missing: site.MissingPage, Clean: true})
	second := l.config(s)
	require(t, l.Install(ctx, first, second, false))
	if l.loads != 1 || l.live[0] != first.Targets["files.test"] || l.marker() != second.Targets["files.test"] {
		t.Fatal(l.loads, l.live, l.marker())
	}
	if l.choice("1") != "100-index.html.choice" || l.choice("2") != "011-home.html.choice" {
		t.Fatal(l.choice("1"), l.choice("2"))
	}
	require(t, l.Check(ctx, second, s))

	// Every later switch only moves the marker, also back to a release from
	// before the choices.
	from := second
	back := filesSite(4, "a", "")
	back.Chosen = true
	for want, s := range map[string]site.Site{
		"101-index.html.choice": chosenSite(3, "c", site.Static{Index: "index.html", SPA: true, Clean: true}),
	} {
		to := l.config(s)
		require(t, l.Install(ctx, from, to, false))
		if l.choice("3") != want || !bytes.Equal(from.File, to.File) {
			t.Fatal(l.choice("3"))
		}
		from = to
	}
	to := l.config(back)
	require(t, l.Install(ctx, from, to, false))
	require(t, l.Check(ctx, to, back))
	if l.loads != 1 || l.choice("4") != "100-index.html.choice" || !bytes.Equal(from.File, to.File) {
		t.Fatal(l.loads, l.choice("4"))
	}
	require(t, os.Remove(filepath.Join(l.dir, "keelstead/.choices", filesID, "4", l.choice("4"))))
	if l.Check(ctx, to, back) == nil {
		t.Fatal("missing choices unnoticed")
	}
}

// One reload brings the rules for folders and for choices together.
func TestChoicesWithFolder(t *testing.T) {
	l := newFolderLab(t)
	first := l.config(filesSite(1, "a", ""))
	require(t, l.Install(t.Context(), l.config(), first, false))
	l.loads = 0
	s := chosenSite(2, "b", site.Static{Index: "index.html"})
	s.Active.Folder, s.Rooted = "dist", true
	next := l.config(s)
	require(t, l.Install(t.Context(), first, next, false))
	require(t, l.Check(t.Context(), next, s))
	if l.loads != 1 || !l.folder("1", "") || !l.folder("2", "dist") || l.choice("1") == "" || l.choice("2") == "" {
		t.Fatal(l.loads, l.choice("1"), l.choice("2"))
	}
}

func TestChoiceMarkerConflicts(t *testing.T) {
	ctx := t.Context()
	l := newFolderLab(t)
	one := chosenSite(1, "a", site.Static{Index: "index.html"})
	first := l.config(one)
	require(t, l.Install(ctx, l.config(), first, false))
	// An aborted switch leaves choices for the number that comes next.
	aborted := newChoices(chosenSite(2, "b", site.Static{Index: "wrong.html"}))
	require(t, l.checkChoices(aborted, true))
	two := chosenSite(2, "b", site.Static{Index: "right.html"})
	next := l.config(two)
	require(t, l.Install(ctx, first, next, false))
	if l.choice("2") != "000-right.html.choice" {
		t.Fatal(l.choice("2"))
	}
	if l.checkChoices(aborted, true) == nil || l.choice("2") != "000-right.html.choice" {
		t.Fatal("changed the choices of a live release")
	}
	extra := filepath.Join(l.dir, "keelstead/.choices", filesID, "3")
	require(t, os.MkdirAll(extra, 0755))
	require(t, os.WriteFile(filepath.Join(extra, "note.txt"), nil, 0644))
	if err := l.Install(ctx, next, l.config(chosenSite(3, "c", site.Static{Index: "index.html"})), false); !errors.Is(err, ErrUntouched) || l.marker() != next.Targets["files.test"] {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(extra, "note.txt")); err != nil {
		t.Fatal("removed foreign content")
	}
}

// A failed first deployment leaves its choices behind. A rollback then takes
// the same number without any. The next version still goes online.
func TestChoicesAfterFailedSwitchAndRollback(t *testing.T) {
	ctx := t.Context()
	l := newFolderLab(t)
	old, failed := filesSite(2, "b", ""), chosenSite(3, "c", site.Static{Index: "index.html", Clean: true})
	failed.Chosen = false
	before, after := l.config(old), l.config(failed)
	require(t, l.Install(ctx, l.config(), before, false))
	require(t, l.Install(ctx, before, after, false))
	require(t, l.Restore(ctx, after, before, old))
	if l.choice("3") != "001-index.html.choice" {
		t.Fatal("the failed switch left", l.choice("3"))
	}
	back, next := filesSite(3, "a", ""), chosenSite(4, "d", site.Static{Index: "index.html", Clean: true})
	next.Chosen = false
	rolled, final := l.config(back), l.config(next)
	require(t, l.Install(ctx, before, rolled, false))
	require(t, l.Check(ctx, rolled, back))
	require(t, l.Install(ctx, rolled, final, false))
	require(t, l.Check(ctx, final, next))
	if l.choice("3") != "100-index.html.choice" || l.choice("4") != "001-index.html.choice" {
		t.Fatal(l.choice("3"), l.choice("4"))
	}
}

func TestChoiceRecovery(t *testing.T) {
	ctx := t.Context()
	for _, phase := range []string{"rules loaded", "marker moved"} {
		t.Run(phase, func(t *testing.T) {
			l := newFolderLab(t)
			old, s := filesSite(1, "a", ""), chosenSite(2, "b", site.Static{Index: "home.html"})
			before, after := l.config(old), l.config(s)
			require(t, l.Install(ctx, l.config(), before, false))
			if phase == "rules loaded" {
				mid, ok := markerStep(before, after)
				if !ok {
					t.Fatal("no intermediate step")
				}
				require(t, l.install(ctx, before, mid, false, false))
			} else {
				require(t, l.Install(ctx, before, after, false))
			}
			require(t, l.Restore(ctx, after, before, old))
			data, err := os.ReadFile(l.path)
			require(t, err)
			if !bytes.Equal(data, before.File) || l.marker() != before.Targets["files.test"] {
				t.Fatal("previous route not restored")
			}
			require(t, l.Install(ctx, before, after, false))
			require(t, l.Check(ctx, after, s))
		})
	}
}

// A private static site has no public address. Only the guarded listener of the
// dashboard has its files.
func TestPrivateStaticSite(t *testing.T) {
	online := route("shop.test", 30001)
	want, err := Render([]site.Site{online})
	require(t, err)
	got, err := Render([]site.Site{online, privateFiles(1, "a", site.Static{Index: "index.html"})})
	require(t, err)
	if !bytes.Equal(got.File, want.File) || got.Targets[privateName] == "" || got.choices[privateName].name == "" {
		t.Fatal(string(got.File), got.Targets)
	}
	if off := (Management{}).render(got); !bytes.Equal(off.File, want.File) {
		t.Fatal("reachable without the dashboard")
	}
	file := string(Management{ID: apiID}.render(got).File)
	block := file[strings.Index(file, "https://"+privateName):]
	if guard, files := strings.Index(block, "uri /check"), strings.Index(block, "file_server"); guard < 0 || files < guard {
		t.Fatal("the files come before the guard:\n", block)
	}
}
