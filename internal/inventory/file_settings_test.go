// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"errors"
	"reflect"
	"testing"

	"github.com/keelstead/keelstead/internal/site"
)

// Commands that create files are saved with the other commands of the site, in
// one set with one approval.
func TestFileCommandsAreSavedWithTheSet(t *testing.T) {
	s, _, old := setupFixture(t, 33)
	item := approvedSite(t, s, old.ServerID, "shop.test")
	cache := []site.Command{{Text: "php artisan package:discover", Limit: 5}}
	deploy := site.CommandSet{Commands: []site.Command{{Text: "php artisan queue:restart", Limit: 5}}}
	first := deploy
	first.Files = cache
	want := func(number int64, approved bool, set site.CommandSet) {
		t.Helper()
		got, err := s.Commands(item.ID)
		workerCheck(t, err)
		if got.Number != number || got.Approved != approved || !reflect.DeepEqual(got.CommandSet, set) {
			t.Fatalf("%+v", got)
		}
	}
	if yes, err := s.TakesFiles(item); err != nil || yes {
		t.Fatal(yes, err)
	}
	_, err := s.SaveCommands(item, first, 0)
	workerCheck(t, err)
	want(1, true, first)
	if yes, err := s.TakesFiles(item); err != nil || !yes {
		t.Fatal(yes, err)
	}
	// Who does not speak of them leaves them alone.
	next := site.CommandSet{Commands: []site.Command{}}
	_, err = s.SaveCommands(item, next, 1)
	workerCheck(t, err)
	next.Files = cache
	want(2, true, next)
	// Without an approval neither part runs.
	_, err = s.db.Exec("UPDATE file_command_sets SET approved=0")
	workerCheck(t, err)
	want(2, false, next)
	next.Files = []site.Command{}
	_, err = s.SaveCommands(item, next, 2)
	workerCheck(t, err)
	next.Files = nil
	want(3, true, next)
	earlier, err := s.CommandSet(item.ID, 1)
	if err != nil || !reflect.DeepEqual(earlier.Files, cache) {
		t.Fatal(earlier, err)
	}
	for name, bad := range map[string][]site.Command{"no words": {{Text: "", Limit: 1}}, "too long": {{Text: "a", Limit: 31}}, "too many": make([]site.Command, 11)} {
		next.Files = bad
		if _, err = s.SaveCommands(item, next, 3); err == nil {
			t.Error("saved", name)
		}
	}
	// A site that runs finished images has none, and neither has another type.
	image := item
	image.Active = site.Candidate{ID: "one", Image: "x"}
	if _, err = s.SaveCommands(image, first, 3); !errors.Is(err, site.FilesImage) {
		t.Fatal(err)
	}
	for kind, want := range map[string]error{"docker": site.FilesType, "node": site.NodeUpgrade, "go": site.GoUpgrade, "python": site.PythonUpgrade} {
		other := item
		other.Type = kind
		if _, err = s.SaveCommands(other, first, 3); !errors.Is(err, want) {
			t.Fatal(kind, err)
		}
	}
	want(3, true, site.CommandSet{Commands: []site.Command{}})
}
