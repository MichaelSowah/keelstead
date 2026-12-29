// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"errors"
	"reflect"
	"testing"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/site"
)

func phpText(threads int) string {
	v := site.DefaultPHP()
	v.Threads, v.Directives = threads, []site.Directive{{Name: "precision", Value: 10}}
	return v.Encode()
}

// restarted puts other settings online.
func restarted(t *testing.T, s *Store, domain, php string) site.Site {
	t.Helper()
	item := reload(t, s, domain)
	var err error
	item.Candidate, err = s.BeginPHP(item, php)
	workerCheck(t, err)
	return online(t, s, item, RuntimeOp)
}

func TestPHPOfAVersion(t *testing.T) {
	s, _, old := setupFixture(t, 34)
	approvedSite(t, s, old.ServerID, "shop.test")
	shop := switchedTo(t, s, begun(t, s, "shop.test", "a"))
	if shop.Active.Tree.PHP != "" {
		t.Fatal("a version without settings has some", shop.Active.Tree.PHP)
	}
	before := inventoryRows(t, s.db)
	bad := site.DefaultPHP()
	bad.Directives = []site.Directive{{Name: "auto_prepend_file", Value: "x"}}
	for _, text := range []string{"", "{}", phpText(33), bad.Encode()} {
		if _, err := s.BeginPHP(shop, text); err == nil || !reflect.DeepEqual(before, inventoryRows(t, s.db)) {
			t.Error("accepted", text, err)
		}
	}
	shop = restarted(t, s, "shop.test", phpText(4))
	if shop.Revision != 2 || shop.Active.Tree.PHP != phpText(4) || shop.Active.Tree.Files != digestOf("a") {
		t.Fatal(shop.Active.Tree)
	}
	first, _, err := s.Deployment(shop, 1)
	workerCheck(t, err)
	if first.Tree.PHP != "" || first.SameRelease(shop.Active) {
		t.Fatal("the earlier version changed", first.Tree.PHP)
	}
	// New files take the settings over, also with another PHP version. What
	// repeats a version keeps those of that version.
	other := commit("b")
	other.Image = shopImage + digestOf("e")
	for name, tc := range map[string]struct {
		begin func(site.Site) (site.Candidate, error)
		want  string
	}{
		"new files": {func(i site.Site) (site.Candidate, error) { return s.BeginRelease(i, commit("b"), 2) }, phpText(4)},
		"new PHP":   {func(i site.Site) (site.Candidate, error) { return s.BeginRelease(i, other, 2) }, phpText(4)},
		"rollback":  {func(i site.Site) (site.Candidate, error) { return s.BeginRelease(i, first.Release(), 2) }, ""},
		"memory":    {func(i site.Site) (site.Candidate, error) { return s.BeginRuntime(i, site.Serving{MemoryMiB: 512}) }, phpText(4)},
	} {
		item := reload(t, s, "shop.test")
		item.Candidate, err = tc.begin(item)
		workerCheck(t, err)
		if got := reload(t, s, "shop.test").Candidate; got.Tree.PHP != tc.want || item.Candidate.Tree.PHP != tc.want {
			t.Error(name, got.Tree.PHP)
		}
		discarded(t, s, item)
	}
	// A record that nobody can have written never starts a container.
	rows{t, s}.must("UPDATE release_php SET settings=? WHERE job_id=?", bad.Encode(), shop.Active.ID)
	if got, err := s.Site("shop.test"); err == nil {
		t.Fatal("loaded", got.Active.Tree.PHP)
	}
}

func TestPHPNeedsItsSchema(t *testing.T) {
	s, _, old := setupFixture(t, 33)
	approvedSite(t, s, old.ServerID, "shop.test")
	shop := switchedTo(t, s, begun(t, s, "shop.test", "a"))
	before := inventoryRows(t, s.db)
	if _, err := s.BeginPHP(shop, phpText(4)); !errors.Is(err, site.PHPUpgrade) || !reflect.DeepEqual(before, inventoryRows(t, s.db)) {
		t.Fatal(err)
	}
	// Everything else goes on as before.
	discarded(t, s, begun(t, s, "shop.test", "b"))
	image := approvedSite(t, s, old.ServerID, "image.test")
	image.Active, image.Revision = site.Candidate{ID: uuid.NewString(), Image: shopImage + digestOf("e")}, 1
	if _, err := s.BeginPHP(image, phpText(4)); !errors.Is(err, site.PHPImage) {
		t.Fatal(err)
	}
	r := site.Release{Image: shopImage + digestOf("e"), Tree: site.Tree{PHP: phpText(4)}}
	if _, err := s.BeginRelease(reload(t, s, "image.test"), r, 0); err == nil {
		t.Fatal("a finished image got settings")
	}
}

// Staging starts with the settings of production, and a promotion brings those
// that staging tested, also if it has none.
func TestPHPInStaging(t *testing.T) {
	s, _, old := setupFixture(t, 34)
	approvedSite(t, s, old.ServerID, "shop.test")
	switchedTo(t, s, begun(t, s, "shop.test", "a"))
	shop := restarted(t, s, "shop.test", phpText(4))
	b, err := s.CloneBaseline(shop, "copy.test", 2, "")
	workerCheck(t, err)
	stage, err := s.AllocateStaging(shop, "copy.test", b.ID)
	workerCheck(t, err)
	workerCheck(t, s.Authorize(stage, "registry.test/shop"))
	stage = reload(t, s, "copy.test")
	stage.Candidate, err = s.BeginRelease(stage, shop.Active.Release(), 0)
	workerCheck(t, err)
	stage = switchedTo(t, s, readied(t, s, stage))
	if stage.Active.Tree.PHP != phpText(4) {
		t.Fatal(stage.Active.Tree.PHP)
	}
	for _, want := range []string{phpText(8), ""} {
		if want == "" {
			first, _, err := s.Deployment(shop, 1)
			workerCheck(t, err)
			stage.Candidate, err = s.BeginRelease(stage, first.Release(), stage.Revision)
			workerCheck(t, err)
			stage = switchedTo(t, s, readied(t, s, stage))
		} else {
			stage = restarted(t, s, "copy.test", want)
		}
		if now := reload(t, s, "shop.test"); now.Active.Tree.PHP != phpText(4) {
			t.Fatal("staging changed production")
		}
		c, err := s.BeginPromotion(shop, stage.Active, Promotion{Stage: stage, BackupID: uuid.NewString(), Confirmation: digestOf("c"), Schema: "none"})
		workerCheck(t, err)
		if c.Tree.PHP != want {
			t.Fatal(want, c.Tree.PHP)
		}
		shop.Candidate = c
		discarded(t, s, shop)
		shop = reload(t, s, "shop.test")
	}
}
