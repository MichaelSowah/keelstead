// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

// A rollback whose commands fail leaves the site alone. Then it can go back
// without them, and only to those very folders.
func TestStartWithEmptyFolders(t *testing.T) {
	h := newFilesLab(t)
	version := func(name string) site.Release {
		r := commitOf(t, h.SiteManager, name)
		r.Tree.Commands = cacheCommands
		return r
	}
	set := func(value string) {
		t.Helper()
		_, err := h.ChangeSettings(h.domain, map[string]site.Setting{"APP_NAME": {Value: value}})
		must(t, err)
	}
	plan := func(offered bool) management.RollbackPlan {
		t.Helper()
		p, _, err := h.ManagementRollback(t.Context(), h.now().ID)
		must(t, err)
		if !p.Eligible || p.EmptyFolders != offered {
			t.Fatalf("%+v", p)
		}
		return p
	}
	empty := WithEmptyFolders(t.Context())
	_, err := h.ChangeSettings(h.domain, map[string]site.Setting{site.AddressVariable: {Value: "https://" + h.domain}})
	must(t, err)
	one := h.deploy(version("one"))
	h.deploy(version("two"))
	set("next")
	must(t, h.Lifecycle(t.Context(), h.domain, "restart", 2))
	h.started()
	plan(false)

	h.docker.deploy.did = fails(configLine, ended(1))
	// Nobody saw them fail yet, so they run.
	if err := h.Rollback(empty, h.domain, 3); !errors.Is(err, agent.Refusal(site.FilesCommand)) || len(h.started()) != 1 {
		t.Fatal(err)
	}
	offered := plan(true)
	if err := h.Rollback(t.Context(), h.domain, 3); !errors.Is(err, agent.Refusal(site.FilesCommand)) || len(h.started()) != 1 {
		t.Fatal(err)
	}
	if plan(true).Digest != offered.Digest || h.now().Revision != 3 {
		t.Fatal("another plan")
	}
	// It would run them again for other variables or additions, so it does not
	// offer to skip them.
	h.tools.additions = func(site.Site, site.Candidate) (site.Addition, error) {
		return site.Addition{Values: []string{"PHP_X=1"}}, nil
	}
	plan(false)
	h.tools.additions = nil
	set("changed")
	plan(true) // Saved for later, so a rollback does not use it.
	set("next")
	must(t, h.Rollback(empty, h.domain, 3))
	s := h.now()
	if s.Active.Tree.Files != one.Active.Tree.Files || s.Revision != 4 || len(h.started()) != 0 {
		t.Fatal(s.Active.Tree)
	}
	made := h.mount(s.Active, "/app/bootstrap/cache")
	if _, err := os.Stat(filepath.Join(made, "config.php")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("not as sent", err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(made), madeReady)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("marked as complete", err)
	}
	// The version online starts again without them.
	must(t, h.Lifecycle(t.Context(), h.domain, "restart", 4))
	if len(h.started()) != 0 {
		t.Fatal("ran at a restart")
	}
	// Other variables need other folders, and those need the commands.
	set("other")
	if err := h.Lifecycle(empty, h.domain, "restart", 5); !errors.Is(err, agent.Refusal(site.FilesCommand)) {
		t.Fatal(err)
	}
	// Once they work, a later return to it does not use the empty folders.
	h.started()
	h.docker.deploy.did = nil
	set("next")
	h.deploy(version("three"))
	h.started()
	must(t, h.Rollback(t.Context(), h.domain, h.now().Revision))
	if h.now().Active.Tree.Files != one.Active.Tree.Files || len(h.started()) == 0 {
		t.Fatal("used the empty folders again")
	}
	// The way back to three uses its folders, and then the newest run is one
	// that worked, for the version before.
	must(t, h.Rollback(t.Context(), h.domain, h.now().Revision))
	if len(h.started()) != 0 {
		t.Fatal("made its folders again")
	}
	plan(false)
}

// The page sends the choice only when the plan offers it.
func TestEmptyFoldersRequest(t *testing.T) {
	h := newFilesLab(t)
	for _, name := range []string{"one", "two"} {
		r := commitOf(t, h.SiteManager, name)
		r.Tree.Commands = cacheCommands
		h.deploy(r)
	}
	s := h.now()
	must(t, os.RemoveAll(filepath.Join(h.host.sites, s.ApplicationID, s.ID, madeFolders)))
	h.docker.deploy.did = fails(configLine, ended(1))
	send := func(empty bool) agent.Result {
		t.Helper()
		p, b, err := h.ManagementRollback(t.Context(), s.ID)
		must(t, err)
		r := agent.Request{ID: "10000000-0000-4000-8000-000000000001", Operation: "rollback", Domain: s.Domain, ExpectedRevision: s.Revision, EmptyFolders: empty}
		must(t, r.Validate())
		if empty {
			r.ID = "10000000-0000-4000-8000-000000000002"
			if !p.EmptyFolders {
				t.Fatal("not offered")
			}
		}
		r.PlanDigest = p.Digest
		j := agent.Job{ID: r.ID, Domain: s.Domain, Operation: r.Operation, ExpectedRevision: s.Revision, Binding: b}
		j.Action = "signed"
		return h.Execute(t.Context(), j, r, func() bool { return true })
	}
	if res := send(false); res.State != agent.Failed {
		t.Fatal(res)
	}
	if res := send(true); res.State != agent.Success || h.now().Revision != 3 {
		t.Fatal(res)
	}
	r := agent.Request{ID: "10000000-0000-4000-8000-000000000003", Operation: "backup", EmptyFolders: true}
	if r.Validate() == nil {
		t.Fatal("another operation took the choice")
	}
}
