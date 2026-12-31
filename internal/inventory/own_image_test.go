// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/site"
)

// dockerSite is one from the form when managed is set, otherwise one as every
// earlier version made them.
func dockerSite(t *testing.T, s *Store, server, domain string, managed bool) site.Site {
	t.Helper()
	spec := site.Spec{Type: "docker", Domain: domain, Health: "/up", Port: 3000}
	if managed {
		id := uuid.NewString()
		setupRequest(t, s, "site.setup", domain)
		workerCheck(t, s.RegisterSetup(server, spec, plannedSetup(id)))
		s.request = ""
	} else {
		_, err := s.Register(server, spec)
		workerCheck(t, err)
	}
	item := reload(t, s, domain)
	workerCheck(t, s.Authorize(item, "registry.test/shop"))
	return reload(t, s, domain)
}

func keptPaths(paths ...string) (list []site.Folder) {
	for _, path := range paths {
		list = append(list, site.Folder{Path: path, Kept: true})
	}
	return
}

func imageRelease(digit, start string, paths ...string) site.Release {
	r := site.Release{Image: shopImage + digestOf(digit), Tree: site.Tree{Folders: site.EncodeFolders(keptPaths(paths...))}}
	if start != "" {
		r.Tree.Start = site.EncodeStart(strings.Fields(start))
	}
	return r
}

func TestDockerVersion(t *testing.T) {
	s, _, old := setupFixture(t, 39)
	item := dockerSite(t, s, old.ServerID, "app.test", true)
	if item.OwnImage != (site.OwnImage{Managed: true, Clients: true}) {
		t.Fatal(item.OwnImage)
	}
	if names, err := s.UsesNames(item); err != nil || !names {
		t.Fatal(names, err)
	}
	before := inventoryRows(t, s.db)
	for name, change := range map[string]func(*site.Release){
		"a relative path": func(r *site.Release) { r.Tree.Folders = site.EncodeFolders(keptPaths("data")) },
		"the system":      func(r *site.Release) { r.Tree.Folders = site.EncodeFolders(keptPaths("/etc")) },
		"per version":     func(r *site.Release) { r.Tree.Folders = site.EncodeFolders([]site.Folder{{Path: "/data"}}) },
		"an origin":       func(r *site.Release) { r.Tree.Origin = "zip" },
		"PHP settings":    func(r *site.Release) { r.Tree.PHP = "{}" },
		"a shell":         func(r *site.Release) { r.Tree.Start = `["sh","-c","x"]` },
		"no list at all":  func(r *site.Release) { r.Tree = site.Tree{Start: `["./api"]`} },
	} {
		r := imageRelease("a", "", "/data")
		change(&r)
		if _, err := s.BeginRelease(item, r, 0); err == nil || !reflect.DeepEqual(before, inventoryRows(t, s.db)) {
			t.Error("accepted:", name, err)
		}
	}
	c, err := s.BeginRelease(item, imageRelease("a", "node server.js", "/data", "/app/up"), 0)
	workerCheck(t, err)
	item = reload(t, s, "app.test")
	if item.Candidate.Tree != c.Tree || !c.Listed() || c.Tree.StartLine() != "node server.js" {
		t.Fatal(item.Candidate.Tree, c.Tree)
	}
	workerCheck(t, s.AdvanceCandidate(&c, "creating", "linux/arm64", "sha256:image"))
	saved := site.Contents{Mounts: []site.Mount{{Source: "/srv/kept/+data", Target: "/data", Writable: true}}}.Encode()
	workerCheck(t, s.SaveContents(&c, digestOf("k"), saved))
	if s.SaveContents(&c, digestOf("k"), saved) == nil {
		t.Fatal("changed the list of a version")
	}
	item.Candidate = c
	if got := reload(t, s, "app.test").Candidate; got.Tree != c.Tree || got.Tree.Contents != saved {
		t.Fatal(got.Tree)
	}
	for _, step := range []string{"starting", "probing", "ready"} {
		item.Candidate.ContainerID, item.Candidate.Port = "container", 40000
		workerCheck(t, s.AdvanceCandidate(&item.Candidate, step, "linux/arm64", "image"))
	}
	item = switchedTo(t, s, item)
	if !item.Active.Listed() || item.Active.Tree.Contents != saved {
		t.Fatal(item.Active.Tree)
	}
	made, err := s.KeptFolder(item.ID, "/data")
	if err != nil || !made {
		t.Fatal("the data of the site is not recorded", err)
	}

	// The next version gets what is saved, whoever begins it.
	workerCheck(t, s.SaveFolders(item, []SiteFolder{{Folder: keptPaths("/data")[0], LeaveOut: []string{"cache"}}}))
	next, err := s.BeginCI(item, shopImage+digestOf("b"), "robot", "local")
	workerCheck(t, err)
	if next.Tree.Folders != site.EncodeFolders(keptPaths("/data")) || next.Tree.StartLine() != "node server.js" {
		t.Fatal(next.Tree)
	}
	item.Candidate = next
	workerCheck(t, s.AdvanceCandidate(&item.Candidate, "removing", "", ""))
	workerCheck(t, s.AdvanceCandidate(&item.Candidate, "failed", "", ""))
	// An earlier one keeps its own.
	item = reload(t, s, "app.test")
	again, err := s.BeginRelease(item, item.Active.Release(), item.Revision)
	workerCheck(t, err)
	if again.Tree != item.Active.Tree.Choice() {
		t.Fatal(again.Tree)
	}
}

// A site from before behaves as it always did, until somebody saves one of the
// new choices for it.
func TestEarlierDockerSite(t *testing.T) {
	s, _, old := setupFixture(t, 39)
	item := dockerSite(t, s, old.ServerID, "app.test", false)
	if item.OwnImage != (site.OwnImage{}) {
		t.Fatal(item.OwnImage)
	}
	var err error
	item.Candidate, err = s.BeginCandidate(item, shopImage+digestOf("a"), "", 0)
	workerCheck(t, err)
	if item.Candidate.Tree != (site.Tree{}) {
		t.Fatal(item.Candidate.Tree)
	}
	item = switchedTo(t, s, readied(t, s, item))
	if item.Managed || item.Active.HasContents() || item.Clients() != site.UsualClients || item.ConnectionNames("", nil) != nil {
		t.Fatal(item)
	}
	if s.SaveOverlap(item, true) == nil {
		t.Fatal("saved a choice for a site that has none")
	}
	workerCheck(t, s.SaveFolders(item, []SiteFolder{{Folder: keptPaths("/data")[0]}}))
	if item = reload(t, s, "app.test"); item.OwnImage != (site.OwnImage{Managed: true}) || item.ConnectionNames("", nil) != nil {
		t.Fatal(item.OwnImage)
	}
	// Its old versions still come back as they were.
	r, err := s.NextRelease(item, item.Active.Release())
	if err != nil || r.Tree != (site.Tree{}) {
		t.Fatal(r, err)
	}
	c, err := s.BeginStart(item, site.EncodeStart([]string{"./api"}))
	workerCheck(t, err)
	if c.Tree.Folders != site.EncodeFolders(keptPaths("/data")) || c.Tree.StartLine() != "./api" || c.Image != item.Active.Image {
		t.Fatal(c.Tree)
	}

	workerCheck(t, s.SaveOverlap(item, true))
	if s.SaveOverlap(item, true) == nil || !reload(t, s, "app.test").Overlap {
		t.Fatal("the choice is not saved once")
	}
	for _, bad := range [][]site.Folder{keptPaths("storage"), keptPaths("/usr"), {{Path: "/data"}}, keptPaths("/data", "/data/x")} {
		var list []SiteFolder
		for _, f := range bad {
			list = append(list, SiteFolder{Folder: f})
		}
		var code site.FoldersError
		if err = s.SaveFolders(item, list); !errors.As(err, &code) {
			t.Error(bad, err)
		}
	}
}

func TestDockerBeforeSchema39(t *testing.T) {
	s, _, old := setupFixture(t, 38)
	item := dockerSite(t, s, old.ServerID, "app.test", false)
	setupRequest(t, s, "site.setup", "b.test")
	before := inventoryRows(t, s.db)
	for name, do := range map[string]func() error{
		"version": func() error { _, err := s.BeginRelease(item, imageRelease("a", "", "/data"), 0); return err },
		"folders": func() error { return s.SaveFolders(item, nil) },
		"overlap": func() error { return s.SaveOverlap(item, true) },
		"setup": func() error {
			return s.RegisterSetup(old.ServerID, site.Spec{Type: "docker", Domain: "b.test", Health: "/", Port: 80}, plannedSetup(uuid.NewString()))
		},
		"restore": func() error {
			return s.importClients(item, site.Site{Spec: item.Spec, OwnImage: site.OwnImage{Managed: true}})
		},
	} {
		if err := do(); !errors.Is(err, site.ImageUpgrade) || !strings.Contains(err.Error(), "--to=39 first") {
			t.Error(name, err)
		}
	}
	if !reflect.DeepEqual(before, inventoryRows(t, s.db)) {
		t.Fatal("something was written")
	}
}

// A staging copy follows production, and so does a restored site.
func TestCopiesOfADockerSite(t *testing.T) {
	s, _, old := setupFixture(t, 39)
	item := dockerSite(t, s, old.ServerID, "app.test", true)
	workerCheck(t, s.SaveFolders(item, []SiteFolder{{Folder: keptPaths("/data")[0], LeaveOut: []string{"cache"}}}))
	workerCheck(t, s.SaveOverlap(item, true))
	item = reload(t, s, "app.test")
	stage, err := s.RegisterStaging(item, "stage.test")
	workerCheck(t, err)
	if stage.OwnImage != item.OwnImage || !stage.Overlap {
		t.Fatal(stage.OwnImage)
	}
	target := dockerSite(t, s, old.ServerID, "restored.test", false)
	workerCheck(t, s.importClients(target, item))
	workerCheck(t, s.importFolders(target, item, []folderRecord{{Site: item.ID, Path: "/data", Kept: 1, Listed: 1, LeaveOut: `["cache"]`, Made: new(string)}}))
	if got := reload(t, s, "restored.test"); got.OwnImage != item.OwnImage {
		t.Fatal(got.OwnImage)
	}
	if made, err := s.KeptFolder(target.ID, "/data"); err != nil || !made {
		t.Fatal(made, err)
	}
	for _, r := range []folderRecord{{Path: "/etc", Kept: 1}, {Path: "/data", Kept: 0}, {Path: "/a/../b", Kept: 1}} {
		r.Site, r.LeaveOut = item.ID, "[]"
		if s.importFolders(dockerSite(t, s, old.ServerID, uuid.NewString()[:8]+".test", false), item, []folderRecord{r}) == nil {
			t.Error("accepted", r.Path)
		}
	}
}

// Only a new Docker site makes its own tables. The right follows from its
// record, so every check of the database server knows it.
func TestDatabaseOfADockerSite(t *testing.T) {
	s, _, old := setupFixture(t, 39)
	key := hostKey(t, s)
	for domain, managed := range map[string]bool{"new.test": true, "old.test": false} {
		item := dockerSite(t, s, old.ServerID, domain, managed)
		d, err := s.PlanDatabase(item, "app", key)
		workerCheck(t, err)
		item.Database = d
		workerCheck(t, s.FinishDatabase(item))
		workerCheck(t, s.SaveFolders(item, []SiteFolder{{Folder: keptPaths("/data")[0]}}))
		if got := reload(t, s, domain).Database; d.Owns != managed || got.Owns != managed {
			t.Fatal(domain, d.Owns, got.Owns)
		}
	}
}
