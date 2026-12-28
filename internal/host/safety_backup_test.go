// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

// The backup that a deployment or a promotion makes first is the way back. The
// files lab does the same with a real database.
func TestSafetyBackupBringsTheSiteBack(t *testing.T) {
	x := newDeployLab(t)
	kept := func() string { return x.keptPath(x.now(), site.Folder{Path: "storage"}) }
	before := map[string]string{"app/photo.jpg": "of the site", "logs/.keep": ""}
	put(t, kept(), before)
	// The job that makes the backup says what is not in it.
	execute := func(j agent.Job, r agent.Request, want string) {
		t.Helper()
		link := filepath.Join(kept(), "app/link")
		must(t, os.Symlink("photo.jpg", link))
		if out := x.Execute(t.Context(), j, r, func() bool { return true }); out.State != want {
			t.Fatal(out)
		}
		must(t, os.Remove(link))
		if w, err := x.ManagementJobBackup(uuid.NewString()); err != nil || len(w.Kept) != 0 {
			t.Fatalf("of another job: %+v %v", w, err)
		}
		w, err := x.ManagementJobBackup(j.ID)
		if err != nil || len(w.Kept) != 1 || w.Kept[0].NotSaved != 1 || w.Kept[0].Changed != 0 || w.Kept[0].Files[0].Path != "app/link" {
			t.Fatalf("%+v %v", w, err)
		}
	}
	value := func(m SiteManager, domain string) (value string) {
		t.Helper()
		s, err := m.recorded(domain)
		must(t, err)
		must(t, m.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
			key := read(t, m.host.key())
			env, err := db.Settings(s, s.Config, key)
			value = env["NOTE"].Value
			return err
		}))
		return
	}
	set := func(text string) {
		t.Helper()
		_, err := x.ChangeSettings(x.domain, map[string]site.Setting{"NOTE": {Value: text}})
		must(t, err)
	}
	set("before")
	x.deploy(x.first.Active.Release()) // Variables go online with a deployment.
	first := x.now().Active.Tree.Files

	receipts := func() map[string]Receipt {
		t.Helper()
		list, err := x.localReceipts(x.now().ServerID)
		must(t, err)
		all := map[string]Receipt{}
		for _, r := range list {
			all[r.ID] = r
		}
		return all
	}
	// back restores exactly this archive as another site, here and elsewhere.
	back := func(id, copied, files string, want map[string]string) {
		t.Helper()
		m, data := readBackup(t, x.SiteManager, x.key, receipts()[id])
		if len(m.Environments) != 1 || m.Environments[0].Files != files {
			t.Fatalf("%+v", m.Environments)
		}
		path := filepath.Join(t.TempDir(), "site.tar")
		must(t, os.WriteFile(path, data, 0600))
		for _, target := range []SiteManager{x.SiteManager, newFilesLab(t).SiteManager} {
			restore := func(token string) ImportPlan {
				t.Helper()
				plan, err := target.RestoreSite(t.Context(), id, path, copied, token, bytes.NewReader(read(t, x.host.key())))
				must(t, err)
				return plan
			}
			restore(restore("").Confirmation)
			s, err := target.recorded(copied)
			must(t, err)
			if s.Stopped || s.Active.ContainerID == "" || s.Active.Tree.Files != files {
				t.Fatalf("%+v", s)
			}
			if got := contents(t, target.keptPath(s, site.Folder{Path: "storage"})); !reflect.DeepEqual(got, want) {
				t.Fatal(got)
			}
			if got := value(target, copied); got != "before" {
				t.Fatal(got)
			}
		}
	}

	// A command of the new version changes the data and fails.
	x.save(t, x.domain, site.CommandSet{Commands: []site.Command{{Text: syncLine, Limit: 5}}})
	x.docker.deploy.inside = func(*labRun) engine.CommandResult {
		must(t, os.Remove(filepath.Join(kept(), "app/photo.jpg")))
		put(t, kept(), map[string]string{"app/broken.jpg": "of the new version"})
		return ended(1)
	}
	c := x.zipped(t, page("two", nil))
	j, r := reviewDeployment(t, x.SiteManager, x.now(), "update", management.Selection{Prepared: c.ID, Backup: true})
	execute(j, r, agent.Failed)
	set("after")
	if s := x.now(); s.Active.Tree.Files != first || s.Candidate.Open() {
		t.Fatalf("%+v", s)
	}
	if got := contents(t, kept()); got["app/photo.jpg"] != "" || got["app/broken.jpg"] == "" {
		t.Fatal("the command changed nothing", got)
	}
	saved := attemptsOf(t, x.SiteManager, j.ID)
	if len(saved) != 1 || saved[0].State != "complete" {
		t.Fatal(saved)
	}
	back(saved[0].Archive, "copy.test", first, before)

	// The same before a promotion.
	set("before")
	x.docker.deploy.inside = nil
	x.save(t, x.domain, site.CommandSet{})
	x.deploy(x.first.Active.Release())
	x.staged(t)
	x.stageOnline(t, management.Selection{Prepared: x.zipped(t, page("three", nil)).ID})
	now := contents(t, kept())
	old := receipts()
	j, r = reviewDeployment(t, x.SiteManager, x.now(), "stage-promote", management.Selection{})
	execute(j, r, agent.Success)
	set("after")
	put(t, kept(), map[string]string{"app/broken.jpg": "of the promotion"})
	made := slices.DeleteFunc(slices.Collect(maps.Keys(receipts())), func(id string) bool { return old[id].ID != "" })
	if len(made) != 1 || x.now().Active.Tree.Files == first {
		t.Fatal(made, x.now().Active)
	}
	back(made[0], "promoted.test", first, now)
}
