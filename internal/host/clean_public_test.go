// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/static"
)

// upload puts sent files online, without the check and the review.
func (l *staticLab) upload(name string, files map[string]string) site.Site {
	l.Helper()
	return l.online(name, DirectRelease{Sent: &SentFiles{Tree: l.sent(files), Origin: "zip", Name: "site.zip"}})
}

func twoPages(text string) map[string]string {
	return map[string]string{"index.html": text, "a.html": "the same"}
}

// has compares the stored files of a site with those of these versions.
func (l *staticLab) has(s site.Site, versions ...site.Site) {
	l.Helper()
	var want []string
	for _, v := range versions {
		want = append(want, v.Active.Digest)
	}
	slices.Sort(want)
	if got := l.names(s); !slices.Equal(got, want) {
		l.Fatalf("stored %v, want %v", got, want)
	}
	for _, v := range versions {
		must(l.T, l.checkFiles(l.Context(), s, v.Active))
	}
	entries, err := os.ReadDir(l.host.publicRoot())
	must(l.T, err)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".removed-") {
			l.Fatal("not deleted:", e.Name())
		}
	}
}

func (l *staticLab) clean() {
	l.Helper()
	must(l.T, l.cleanVersions(l.Context()))
}

// The review names exactly the versions whose files go, and the history shows
// it afterwards. The same files can be deployed again.
func TestStaticCleanup(t *testing.T) {
	x := newStaticCheckLab(t)
	l := &staticLab{T: t, SiteManager: x.SiteManager, routes: x.routes}
	pages := func(text string) map[string]string { return map[string]string{"index.html": text} }
	one := x.setUp(t, "one.test", pages("one"))
	other := x.setUp(t, "two.test", pages("one")) // The same files on another site.
	next := func(s site.Site, text string, removes ...int64) site.Site {
		t.Helper()
		in := chosen(x.zipped(t, s.ID, pages(text)))
		p, _, err := x.ManagementDeployment(t.Context(), s.ID, "update", in)
		must(t, err)
		var got []int64
		for _, v := range p.RemovesFiles {
			got = append(got, v.Revision)
		}
		if !slices.Equal(got, removes) {
			t.Fatalf("%s removes %v, want %v", text, got, removes)
		}
		s = applyDeployment(t, x.SiteManager, s, "update", in)
		l.clean()
		return s
	}
	two := next(one, "two")
	l.has(two, one, two)
	three := next(two, "three", 1)
	l.has(three, two, three)
	l.has(other, other)
	if got := x.versions(t, three); !slices.Equal(got, []string{"deploy zip .", "deploy zip .", "deploy zip . gone"}) {
		t.Fatal(got)
	}

	// Going back removes nothing: that review named nothing.
	must(t, x.Rollback(t.Context(), "one.test", 3))
	l.clean()
	back := l.site("one.test")
	l.has(back, two, three)
	if back.Active.Digest != two.Active.Digest {
		t.Fatal(back.Active)
	}
	// Other choices for the same files remove nothing.
	back = applyDeployment(t, x.SiteManager, back, "runtime", showing("index.html", true, ""))
	l.clean()
	l.has(back, two, three)

	// The files of the first version again. They count as new.
	again := next(back, "one", 3)
	l.has(again, two, again)
	if again.Active.Digest != one.Active.Digest {
		t.Fatal("other files")
	}
	if got := x.versions(t, again); strings.Contains(got[0], "gone") || strings.Contains(got[len(got)-1], "gone") || !strings.Contains(got[3], "gone") {
		t.Fatal(got)
	}

	// A waiting version keeps its files, and one that was dropped does not.
	c, err := x.PrepareRelease(t.Context(), "one.test", DirectRelease{Kind: "static", Sent: &SentFiles{Tree: l.sent(pages("four")), Origin: "zip"}, Expected: again.Revision})
	must(t, err)
	l.clean()
	waiting := site.Site{Active: c.Candidate}
	l.has(again, two, again, waiting)
	must(t, x.discard(t.Context(), "one.test", c.ID))
	l.clean()
	l.has(again, two, again)
	backup, err := x.Backup(t.Context(), "one.test", "test")
	must(t, err)
	_, err = x.VerifyBackup(backup.ID)
	must(t, err)
}

// Nothing goes on a site that only a terminal serves, however many versions it
// has. The next one from the dashboard names them first.
func TestStaticCleanupOfTerminalSites(t *testing.T) {
	x := newStaticCheckLab(t)
	l := &staticLab{T: t, SiteManager: x.SiteManager, routes: x.routes}
	l.register("old.test", false)
	var all []site.Site
	for _, text := range []string{"one", "two", "three", "four"} {
		all = append(all, l.online("old.test", DirectRelease{Input: l.folder(twoPages(text))}))
	}
	l.clean()
	s := all[3]
	l.has(s, all...)
	in := chosen(x.zipped(t, s.ID, twoPages("five")))
	p, _, err := x.ManagementDeployment(t.Context(), s.ID, "update", in)
	must(t, err)
	if len(p.RemovesFiles) != 3 || p.RemovesFiles[0].Revision != 3 || p.RemovesFiles[0].Files != all[2].Active.Digest || p.RemovesFiles[0].PublishedAt == "" {
		t.Fatalf("%+v", p.RemovesFiles)
	}
	s = applyDeployment(t, x.SiteManager, s, "update", in)
	l.clean()
	l.has(s, all[3], s)
}

// A backup that copies keeps the files that it began with.
func TestStaticCleanupWaitsForBackup(t *testing.T) {
	l := newStaticLab(t, 37)
	l.register("files.test", false)
	var all []site.Site
	for _, text := range []string{"one", "two", "three"} {
		all = append(all, l.upload("files.test", twoPages(text)))
	}
	s := all[2]
	copying, err := waitLock(asCaller(targets(t.Context(), s.Domain), agentCopy), l.host.data)
	must(t, err)
	copying.scope.Request = "backup"
	must(t, copying.detach(t.Context(), []site.Site{s}))
	l.clean()
	l.has(s, all...)
	must(t, copying.Close())
	l.clean()
	l.has(s, all[1:]...)
}

// A stop at any point of the clean-up, or of a copy into the store, holds up
// nothing, and the next clean-up finishes it.
func TestStaticCleanupStopped(t *testing.T) {
	for name, left := range map[string]func(l *staticLab, s site.Site, old string){
		"nothing": func(*staticLab, site.Site, string) {},
		"after the record": func(l *staticLab, s site.Site, old string) {
			must(l.T, l.writeSite(s.Domain, func(db *inventory.Store, s site.Site) error { return db.RecordRemoved(s, old) }))
		},
		"after the rename": func(l *staticLab, s site.Site, old string) {
			must(l.T, l.writeSite(s.Domain, func(db *inventory.Store, s site.Site) error { return db.RecordRemoved(s, old) }))
			must(l.T, static.TakeAway(l.host.publicRoot(), s.ID, slices.DeleteFunc(l.names(s), func(name string) bool { return name == old })))
		},
		"in the deletion": func(l *staticLab, s site.Site, old string) {
			must(l.T, l.writeSite(s.Domain, func(db *inventory.Store, s site.Site) error { return db.RecordRemoved(s, old) }))
			must(l.T, static.TakeAway(l.host.publicRoot(), s.ID, slices.DeleteFunc(l.names(s), func(name string) bool { return name == old })))
			list, err := filepath.Glob(filepath.Join(l.host.publicRoot(), ".removed-*"))
			must(l.T, err)
			for _, dir := range list {
				if err := os.Remove(filepath.Join(dir, "public/a.html")); err != nil && !os.IsNotExist(err) {
					l.Fatal(err)
				}
			}
		},
		"files missing after the record": func(l *staticLab, s site.Site, old string) {
			must(l.T, l.writeSite(s.Domain, func(db *inventory.Store, s site.Site) error { return db.RecordRemoved(s, old) }))
			must(l.T, os.Remove(filepath.Join(l.host.publicRoot(), s.ID, old, "public/a.html")))
		},
		"before the version is recorded": func(l *staticLab, s site.Site, old string) {
			_, err := static.Publish(l.Context(), l.host.publicRoot(), s.ID, l.folder(twoPages("lost")), site.UploadRule, func(static.Manifest) error { return nil }, false)
			must(l.T, err)
		},
		"in a copy": func(l *staticLab, s site.Site, old string) {
			dir, err := os.MkdirTemp(filepath.Join(l.host.publicRoot(), s.ID), ".publish-")
			must(l.T, err)
			must(l.T, os.Mkdir(filepath.Join(dir, "public"), 0755))
			must(l.T, os.WriteFile(filepath.Join(dir, "public/index.html"), []byte("ha"), 0600))
		},
	} {
		t.Run(name, func(t *testing.T) {
			l := newStaticLab(t, 37)
			start := func(name string) (site.Site, []site.Site) {
				l.T = t
				l.register(name, false)
				var all []site.Site
				for _, text := range []string{"one", "two", "three"} {
					all = append(all, l.upload(name, twoPages(text)))
				}
				left(l, all[2], all[0].Active.Digest)
				return all[2], all
			}

			// The same files can go online again.
			s, all := start("again.test")
			openBackup(t, l.SiteManager, l.key, s.Domain)
			again := l.upload(s.Domain, twoPages("one"))
			if again.Active.Digest != all[0].Active.Digest {
				t.Fatal("other files")
			}
			must(t, l.checkFiles(t.Context(), again, again.Active))
			must(t, l.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
				gone, err := db.RemovedFiles(t.Context(), s)
				if err == nil && len(gone) != 0 {
					err = errors.New("still recorded as removed")
				}
				return err
			}))

			// A retired site can be removed for good, and nothing stays.
			gone, _ := start("gone.test")
			must(t, l.Delete(t.Context(), gone.Domain, Confirmation(gone)))
			r, _, _ := openBackup(t, l.SiteManager, l.key, "")
			var p PurgePreview // What coverage and the preview of the removal look at.
			var err error
			p.RetirementPreview, err = inventory.PreviewRetired(t.Context(), l.host.database(), gone.ID)
			must(t, err)
			must(t, p.inspectStatic(t.Context(), l.host.publicRoot()))
			x := crashPurger(l.SiteManager)
			check, err := x.check(t.Context(), gone.ID, r.ID)
			must(t, err)
			state, err := x.confirm(t.Context(), gone.ID, check.Token, approvePurge)
			if err != nil || state.Finished == "" {
				t.Fatal(state, err)
			}
			if _, err = os.Lstat(filepath.Join(l.host.publicRoot(), gone.ID)); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("files stay:", err)
			}

			// The next clean-up finishes everything.
			next, versions := start("next.test")
			l.clean()
			l.has(next, versions[1:]...)
			l.has(again, all[2], again)
			openBackup(t, l.SiteManager, l.key, "")
		})
	}
}

// An entry that Keelstead does not know still stops the final removal.
func TestStaticCleanupLeavesUnknown(t *testing.T) {
	l := newStaticLab(t, 37)
	l.register("files.test", false)
	s := l.upload("files.test", twoPages("one"))
	unknown := filepath.Join(l.host.publicRoot(), s.ID, uuid.NewString())
	must(t, os.Mkdir(unknown, 0755))
	l.clean()
	if _, err := os.Lstat(unknown); err != nil {
		t.Fatal(err)
	}
	must(t, l.Delete(t.Context(), s.Domain, Confirmation(s)))
	if _, err := crashPurger(l.SiteManager).check(t.Context(), s.ID, "waive"); err == nil {
		t.Fatal("not refused")
	}
}

// A clean-up between a review and its confirmation changes nothing that the
// review asked about.
func TestStaticCleanupDuringReview(t *testing.T) {
	x := newStaticCheckLab(t)
	l := &staticLab{T: t, SiteManager: x.SiteManager, routes: x.routes}
	s := x.setUp(t, "one.test", twoPages("one"))
	s = x.deploy(t, s, twoPages("two"))
	s = x.deploy(t, s, twoPages("three"))
	in := chosen(x.zipped(t, s.ID, twoPages("four")))
	p, _, err := x.ManagementDeployment(t.Context(), s.ID, "update", in)
	must(t, err)
	if len(p.RemovesFiles) != 2 {
		t.Fatalf("%+v", p.RemovesFiles)
	}
	j, r := reviewDeployment(t, x.SiteManager, s, "update", in)
	l.clean()
	if out := x.Execute(t.Context(), j, r, func() bool { return true }); out.State != agent.Success {
		t.Fatal(out)
	}
}

// Going back and Put online show no files that go, so none do.
func TestStaticCleanupAfterPutOnline(t *testing.T) {
	x := newStaticCheckLab(t)
	x.tools.points = pointsHere
	l := &staticLab{T: t, SiteManager: x.SiteManager, routes: x.routes}
	x.setUp(t, previewName, twoPages("one"))
	two := l.online(previewName, DirectRelease{Input: l.folder(twoPages("two"))})
	three := x.deploy(t, two, twoPages("three"))
	l.clean()
	four := l.online(previewName, DirectRelease{Input: l.folder(twoPages("four"))})
	must(t, x.Rollback(t.Context(), previewName, four.Revision))
	l.clean()
	l.has(four, two, three, four)
	if _, out := x.publish(t, l.site(previewName), publicName); out.State != agent.Success {
		t.Fatal(out)
	}
	l.clean()
	l.has(four, two, three, four)
	// The next version names them, and then they go.
	s := l.site(publicName)
	in := chosen(x.zipped(t, s.ID, twoPages("five")))
	p, _, err := x.ManagementDeployment(t.Context(), s.ID, "update", in)
	must(t, err)
	if len(p.RemovesFiles) != 2 {
		t.Fatalf("%+v", p.RemovesFiles)
	}
	s = applyDeployment(t, x.SiteManager, s, "update", in)
	l.clean()
	l.has(s, three, s)
}

// Files that a stop left on a retired site go with the next clean-up too.
func TestStaticCleanupOfRetired(t *testing.T) {
	l := newStaticLab(t, 37)
	l.register("files.test", false)
	s := l.upload("files.test", twoPages("one"))
	_, err := static.Publish(t.Context(), l.host.publicRoot(), s.ID, l.folder(twoPages("lost")), site.UploadRule, func(static.Manifest) error { return nil }, false)
	must(t, err)
	must(t, l.Delete(t.Context(), s.Domain, Confirmation(s)))
	l.clean()
	l.has(s, s)
}
