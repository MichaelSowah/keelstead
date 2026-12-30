// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/site"
)

func TestTrashRows(t *testing.T) {
	ctx := t.Context()
	s, _, old := setupFixture(t, 35)
	item := earlierSite(t, s, old.ServerID, "shop.test")
	one := Trashed{ID: uuid.NewString(), Place: "storage/app", Path: "a\nb\xff.txt", Size: 7, Reason: "edited"}
	two := Trashed{ID: uuid.NewString(), Path: "photos", Directory: true, Reason: "deleted"}
	workerCheck(t, s.AddTrash(ctx, item, []Trashed{one, two}))
	list, err := s.Trash(ctx, item.ID)
	workerCheck(t, err)
	byID := map[string]Trashed{}
	for _, r := range list {
		byID[r.ID] = r
	}
	if got := byID[one.ID]; len(list) != 2 || got.Path != one.Path || got.Place != one.Place || got.Size != 7 || got.Reason != "edited" || got.State != TrashArriving || got.Deleted.IsZero() || !byID[two.ID].Directory {
		t.Fatalf("%+v", list)
	}
	workerCheck(t, s.MarkTrash(ctx, TrashKept, one.ID, two.ID))
	workerCheck(t, s.ForgetTrash(ctx, two.ID))
	if list, err = s.Trash(ctx, item.ID); err != nil || len(list) != 1 || list[0].State != TrashKept {
		t.Fatalf("%+v %v", list, err)
	}
	// Nothing is left behind when one of several cannot be recorded.
	three := two
	three.ID = uuid.NewString()
	if err = s.AddTrash(ctx, item, []Trashed{three, {ID: one.ID, Path: "again", Reason: "deleted"}}); err == nil {
		t.Fatal("took an id twice")
	}
	if list, err = s.Trash(ctx, item.ID); err != nil || len(list) != 1 {
		t.Fatalf("%+v %v", list, err)
	}
	// A retired site gets nothing more.
	p, err := s.BeginRetirement(item)
	workerCheck(t, err)
	workerCheck(t, s.Archive(p))
	if err = s.AddTrash(ctx, item, []Trashed{three}); !errors.Is(err, site.ErrMissing) {
		t.Fatal(err)
	}
}
