// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/site"
)

func TestSourceOfSite(t *testing.T) {
	s, _, old := setupFixture(t, 33)
	shop := approvedSite(t, s, old.ServerID, "shop.test")
	one, two := site.Source{Repository: "a/b", Branch: "main"}, site.Source{Folder: "api"}
	request := uuid.NewString()
	workerCheck(t, s.BeginRequest(request, "source-save", shop.ID, [32]byte{1}))
	workerCheck(t, s.SaveSource(shop, one, site.Source{}))
	jobs, err := s.RequestJobs(request)
	workerCheck(t, err)
	if len(jobs) != 1 || jobs[0].Operation != SaveSourceOp || jobs[0].Step != "complete" {
		t.Fatal(jobs)
	}
	s.request = ""
	// The agent was killed before the answer. The next one finds the job.
	workerCheck(t, s.FinishInterrupted(request, "succeeded", "complete"))
	if err = s.SaveSource(shop, two, site.Source{}); !errors.Is(err, ErrSourceChanged) {
		t.Fatal(err)
	}
	workerCheck(t, s.SaveSource(shop, two, one))
	if got, err := s.FileSource(shop.ID); err != nil || got != two {
		t.Fatal(got, err)
	}
	image := reload(t, s, shop.Domain)
	image.Active = site.Candidate{ID: uuid.NewString(), Image: "x"}
	if err = s.SaveSource(image, one, two); !errors.Is(err, site.FilesImage) {
		t.Fatal(err)
	}
	image.Type = "node"
	if err = s.SaveSource(image, one, two); !errors.Is(err, site.FilesType) {
		t.Fatal(err)
	}
	// Nothing was saved before this one stopped.
	id := uuid.NewString()
	workerCheck(t, s.BeginRequest(id, "source-save", shop.ID, [32]byte{1}))
	s.request = ""
	workerCheck(t, s.FinishInterrupted(id, "failed", "refused before changes"))
}

func TestPreparedFiles(t *testing.T) {
	ctx := t.Context()
	s, _, old := setupFixture(t, 33)
	shop := approvedSite(t, s, old.ServerID, "shop.test")
	var ids []string
	for _, digit := range []string{"a", "b", "c"} {
		p := Prepared{ID: uuid.NewString(), Origin: "zip", Image: shopImage + digestOf("f"), Size: 9, SHA256: digestOf("1"), Files: digestOf(digit), Report: `{"files":1}`}
		workerCheck(t, s.SavePrepared(shop, p))
		ids = append(ids, p.ID)
	}
	list, err := s.PreparedFiles(ctx, shop.ID)
	workerCheck(t, err)
	if len(list) != PreparedPerSite || list[0].ID != ids[2] || list[1].ID != ids[1] || list[0].Files != digestOf("c") || list[0].Created == "" {
		t.Fatal(list)
	}
	starts := reload(t, s, shop.Domain)
	starts.Candidate, err = s.BeginRelease(starts, commit("d"), 0)
	workerCheck(t, err)
	if open, err := s.OpenTrees(ctx); err != nil || !slices.Equal(open, []string{digestOf("b"), digestOf("c"), digestOf("d")}) {
		t.Fatal(open, err)
	}
	readied(t, s, starts)
	names, err := s.NamedTrees(ctx)
	workerCheck(t, err)
	if want := []string{digestOf("b"), digestOf("c"), digestOf("d")}; !slices.Equal(names, want) {
		t.Fatal(names)
	}
	workerCheck(t, s.DropPrepared(ids...))
	if list, err = s.PreparedFiles(ctx, ""); err != nil || len(list) != 0 {
		t.Fatal(list, err)
	}
	named := Prepared{ID: uuid.NewString(), Origin: "github", Revision: strings.Repeat("c", 40), Name: "acme/shop", Folder: "backend", Image: "x", Size: 9, SHA256: digestOf("1"), Files: digestOf("a"), Report: "{}"}
	workerCheck(t, s.SavePrepared(shop, named))
	if list, err = s.PreparedFiles(ctx, shop.ID); err != nil || len(list) != 1 || list[0].Name != "acme/shop" || list[0].Folder != "backend" || list[0].Image != "x" {
		t.Fatal(list, err)
	}
	good := Prepared{ID: uuid.NewString(), Origin: "zip", Image: shopImage + digestOf("f"), Size: 9, SHA256: digestOf("1"), Files: digestOf("a"), Report: "{}"}
	for _, change := range []func(*Prepared){func(p *Prepared) { p.Report = "{" }, func(p *Prepared) { p.Files = "../a" }} {
		bad := good
		change(&bad)
		if err = s.SavePrepared(shop, bad); err == nil {
			t.Fatal("saved a broken record", bad)
		}
	}
	workerCheck(t, s.SavePrepared(shop, good))
}

// Only what was really online on this very site stays good.
func TestWasOnline(t *testing.T) {
	s, _, old := setupFixture(t, 33)
	shop, other := approvedSite(t, s, old.ServerID, "shop.test"), approvedSite(t, s, old.ServerID, "other.test")
	id := strings.Repeat("a", 40)
	want := func(shopSeen bool) {
		t.Helper()
		for siteID, want := range map[string]bool{shop.ID: shopSeen, other.ID: false, "": false} {
			if got, err := s.WasOnline(t.Context(), siteID, "Acme/Shop", id); err != nil || got != want {
				t.Fatal(siteID, got, err)
			}
		}
	}
	item := begun(t, s, "shop.test", "a")
	want(false)
	route := uuid.NewString()
	_, err := s.db.Exec("INSERT INTO jobs(id,operation,target,step) VALUES(?,'site.activate',?,'complete')", route, shop.ID)
	workerCheck(t, err)
	_, err = s.db.Exec("INSERT INTO route_changes(job_id,site_id,candidate_id,revision,mode,committed) VALUES(?,?,?,1,'local',0)", route, shop.ID, item.Candidate.ID)
	workerCheck(t, err)
	want(false) // The switch began and never ended.
	_, err = s.db.Exec("UPDATE route_changes SET committed=1 WHERE job_id=?", route)
	workerCheck(t, err)
	want(true)
}

func TestImportSource(t *testing.T) {
	s, _, old := setupFixture(t, 33)
	key := hostKey(t, s)
	shop, target := approvedSite(t, s, old.ServerID, "shop.test"), approvedSite(t, s, old.ServerID, "new.test")
	from := site.Source{Repository: "a/b", Branch: "main", Folder: "api"}
	workerCheck(t, s.SaveSource(shop, from, site.Source{}))
	export := func(change func([]map[string]any) []map[string]any) []byte {
		records, err := s.BackupRecords(t.Context(), shop)
		workerCheck(t, err)
		records["file_sources"] = change(records["file_sources"])
		raw, err := json.Marshal(records)
		workerCheck(t, err)
		return raw
	}
	good := export(func(r []map[string]any) []map[string]any { return r })
	workerCheck(t, s.ImportRecords(target, shop, good, key, key))
	if got, err := s.FileSource(target.ID); err != nil || got != from {
		t.Fatal(got, err)
	}
	third := approvedSite(t, s, old.ServerID, "third.test")
	for name, change := range map[string]func([]map[string]any) []map[string]any{
		"another site": func(r []map[string]any) []map[string]any { r[0]["site_id"] = target.ID; return r },
		"two":          func(r []map[string]any) []map[string]any { return append(r, r[0]) },
	} {
		if err := s.ImportRecords(third, shop, export(change), key, key); err == nil || !strings.Contains(err.Error(), "foreign source") {
			t.Error("imported", name, err)
		}
	}
	older, _, o := setupFixture(t, 32)
	if err := older.ImportRecords(approvedSite(t, older, o.ServerID, "shop.test"), shop, good, hostKey(t, older), hostKey(t, older)); !errors.Is(err, site.FilesUpgrade) {
		t.Fatal("lost the source of a backup", err)
	}
}
