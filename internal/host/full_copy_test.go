// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/wordpress"
)

// copyOfSite allocates a staging copy without data.
func (x *sourceLab) copyOfSite(t *testing.T, prod site.Site) site.Site {
	t.Helper()
	in := management.Selection{StageDomain: filesStage}
	prod = applyDeployment(t, x.SiteManager, prod, "stage-prepare", in)
	facts, err := x.ManagementStaging(t.Context(), prod.ID)
	must(t, err)
	in.Baseline = facts.BaselineID
	applyDeployment(t, x.SiteManager, prod, "stage-create", in)
	st, err := x.recorded(filesStage)
	must(t, err)
	return st
}

// liveVersion is the choice to repeat in staging what is online.
func liveVersion(prod site.Site) management.Selection {
	_, digest, _ := strings.Cut(prod.Active.Image, "@")
	return management.Selection{Digest: digest}
}

// A copy has a key of its own, and its database gets its own address before its
// first version answers.
func TestStagedWordPress(t *testing.T) {
	x, _, prod := wordpressSite(t, wordpress.Standard)
	x.docker.wp = fakeWordPress{home: site.URL("shop.test")}
	st := x.copyOfSite(t, prod)
	key := x.setupHost.saved(t, st)[wordpress.KeyVariable]
	if len(key.Value) != 64 || !key.Secret || key.Value == x.setupHost.saved(t, prod)[wordpress.KeyVariable].Value || st.WordPress != prod.WordPress || !st.Database.Tables {
		t.Fatalf("%+v", st)
	}
	launch := liveVersion(prod)
	x.docker.wp.hook = func(string) int { x.docker.wp.hook = nil; return 35 }
	j, r := reviewDeployment(t, x.SiteManager, st, "stage-launch", launch)
	if out := x.Execute(t.Context(), j, r, func() bool { return true }); out.State != agent.Failed {
		t.Fatal(out)
	}
	st = applyDeployment(t, x.SiteManager, byID(t, x.SiteManager, st.ID), "stage-launch", launch)
	own := site.PreviewURL(st.GuardedHost())
	if !st.Candidate.Open() || own == "" || x.docker.wp.home != own || envValue(t, x.docker.env, site.AddressVariable) != own {
		t.Fatal(x.docker.wp.home, own)
	}
	st = applyDeployment(t, x.SiteManager, st, "stage-activate", management.Selection{Candidate: st.Candidate.ID, Visibility: "local"})
	x.docker.wp.calls = nil
	must(t, x.Lifecycle(t.Context(), filesStage, "restart", st.Revision))
	if x.moves() != 0 {
		t.Fatal("moved again")
	}
}

func TestFullCopyReview(t *testing.T) {
	x, _, prod := wordpressSite(t, wordpress.Managed)
	in := management.Selection{StageDomain: filesStage}
	prod = applyDeployment(t, x.SiteManager, prod, "stage-prepare", in)
	facts, err := x.ManagementStaging(t.Context(), prod.ID)
	must(t, err)
	in.Baseline, in.Full = facts.BaselineID, true
	p, _, err := x.ManagementDeployment(t.Context(), prod.ID, "stage-seed", in)
	must(t, err)
	if p.Database != "full" || !strings.Contains(strings.Join(management.Requires(p), " "), "password") {
		t.Fatalf("%+v", p)
	}
	in.Full = false
	if _, _, err = x.ManagementDeployment(t.Context(), prod.ID, "stage-seed", in); planCode(err) != "stale_plan" {
		t.Fatal(err)
	}
}

func TestCopyRunningFolders(t *testing.T) {
	x, _, prod := wordpressSite(t, wordpress.Standard)
	dir := func(s site.Site, name string) string {
		return x.keptPath(s, site.Folder{Path: name, Kept: true})
	}
	plugins, uploads := dir(prod, "wp-content/plugins"), dir(prod, "wp-content/uploads")
	must(t, os.MkdirAll(plugins+"/tea/inc", 0755))
	must(t, os.WriteFile(plugins+"/tea/tea.php", []byte("<?php // tea"), 0644))
	must(t, os.WriteFile(plugins+"/tea/inc/a.PHP", []byte("<?php // a"), 0644))
	must(t, os.MkdirAll(uploads+"/2026/12", 0755))
	must(t, os.WriteFile(uploads+"/2026/12/cup.jpg", []byte(strings.Repeat("cup", 200_000)), 0644))
	must(t, os.Symlink("/etc/passwd", uploads+"/2026/link"))
	must(t, x.inventoryContext(t.Context(), true, func(db *inventory.Store, _ inventory.Server) error {
		tmp := t.TempDir()
		list, err := x.copyFolders(t.Context(), db, prod, tmp)
		if err != nil {
			return err
		}
		if b := read(t, filepath.Join(tmp, "kept-"+site.Folder{Path: "wp-content/plugins"}.Name(), "tea/inc/a.PHP")); string(b) != "<?php // a" {
			t.Errorf("%q", b)
		}
		copied := filepath.Join(tmp, "kept-"+site.Folder{Path: "wp-content/uploads"}.Name(), "2026")
		if st, err := os.Stat(copied + "/12/cup.jpg"); err != nil || st.Size() != 600_000 || st.Mode() != 0600 {
			t.Error(st, err)
		}
		if _, err = os.Lstat(copied + "/link"); !errors.Is(err, os.ErrNotExist) {
			t.Error("copied a link", err)
		}
		if len(list) != 4 {
			t.Errorf("%+v", list)
		}
		return nil
	}))
	st := x.copyOfSite(t, prod)
	must(t, x.inventoryContext(t.Context(), true, func(db *inventory.Store, _ inventory.Server) error {
		// A try before this one has left something.
		must(t, os.MkdirAll(dir(st, "wp-content/plugins")+"/half", 0700))
		list, err := x.copyFolders(t.Context(), db, prod, t.TempDir())
		return errors.Join(err, x.placeCopies(db, st, list))
	}))
	if b := read(t, dir(st, "wp-content/plugins")+"/tea/tea.php"); string(b) != "<?php // tea" {
		t.Fatalf("%q", b)
	}
	if _, err := os.Stat(dir(st, "wp-content/plugins") + "/half"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	// Its first version takes them as they are.
	st = applyDeployment(t, x.SiteManager, st, "stage-launch", liveVersion(prod))
	if got := x.filesOf(t, st)["wp-content/plugins/tea/tea.php"]; got == "" {
		t.Fatal(x.filesOf(t, st))
	}
}

// An update of a plugin in the middle would leave half of it in the copy.
func TestCopyWhilePluginChanges(t *testing.T) {
	c := runningCopy{ctx: t.Context(), limits: keptLimits, buf: make([]byte, 1024)}
	ownFolders(t)
	dir, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	must(t, os.MkdirAll(dir+"/tea/inc", 0755))
	for name, text := range map[string]string{"/tea/tea.php": "<?php", "/tea/inc/b.php": "<?php", "/tea/log.txt": "x"} {
		must(t, os.WriteFile(dir+name, []byte(text), 0644))
	}
	src, err := os.Open(dir)
	must(t, err)
	defer src.Close()
	mark := func() [32]byte {
		m, err := c.programs(src)
		must(t, err)
		return m
	}
	before := mark()
	must(t, os.WriteFile(dir+"/tea/log.txt", []byte("more"), 0600))
	if mark() != before || before == [32]byte{} {
		t.Fatal("a log counts")
	}
	must(t, os.WriteFile(dir+"/tea/inc/b.php", []byte("<?php // 2"), 0600))
	if mark() == before {
		t.Fatal("a changed program does not count")
	}
}

// Changes on a copy work as on the live site, but without a backup.
func TestChangesOnCopy(t *testing.T) {
	for _, mode := range []string{wordpress.Standard, wordpress.Managed} {
		t.Run(mode, func(t *testing.T) {
			x, w, prod, _ := liveWordPress(t, mode)
			st := x.copyOfSite(t, prod)
			must(t, x.inventoryContext(t.Context(), true, func(db *inventory.Store, _ inventory.Server) error {
				list, err := x.copyFolders(t.Context(), db, prod, t.TempDir())
				return errors.Join(err, x.placeCopies(db, st, list))
			}))
			st = applyDeployment(t, x.SiteManager, st, "stage-launch", liveVersion(prod))
			st = applyDeployment(t, x.SiteManager, st, "stage-activate", management.Selection{Candidate: st.Candidate.ID, Visibility: "local"})
			// Managed plugins are part of the version, so there are no folders to read.
			parts := func(s site.Site) map[string]string {
				if mode == wordpress.Managed {
					return map[string]string{"version": s.Active.Tree.Files}
				}
				return x.filesOf(t, s)
			}
			live, copied := parts(prod), parts(st)
			if !sameFiles(live, copied) {
				t.Fatal("other files in the copy", live, copied)
			}
			in := fourChanges(t, x, w, st)
			if _, _, err := x.ManagementDeployment(t.Context(), st.ID, "update", in); planCode(err) != "invalid" {
				t.Fatal("a backup of a copy", err)
			}
			in.Backup = false
			st = applyDeployment(t, x.SiteManager, st, "update", in)
			if sameFiles(parts(st), copied) || !sameFiles(parts(byID(t, x.SiteManager, prod.ID)), live) {
				t.Fatal("wrong site changed")
			}
			// Nothing else goes online there at once.
			if _, _, err := x.ManagementDeployment(t.Context(), st.ID, "update", management.Selection{Digest: liveVersion(prod).Digest}); planCode(err) != "invalid" {
				t.Fatal(err)
			}
		})
	}
}

func TestSiteReads(t *testing.T) {
	const other = 1 << 20
	for _, v := range []struct {
		uid, gid int
		mode     uint32
		want     bool
	}{{siteUser, other, 0, true}, {other, siteGroup, 0640, true}, {other, siteGroup, 0604, false}, {other, other, 0640, false}, {other, other, 0644, true}} {
		if siteReads(v.uid, v.gid, v.mode) != v.want {
			t.Errorf("%+v", v)
		}
	}
}
