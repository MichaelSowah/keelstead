// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"testing"
	"time"

	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

// A piece that a slow disk holds up keeps nobody else waiting: neither another
// site nor the list of the same one.
func TestStalledPieceHoldsNobody(t *testing.T) {
	task := func(of, id string) *diskTask {
		return &diskTask{site: site.Site{ID: of}, upload: &diskUpload{}, view: management.DiskTask{ID: id, State: "running"}}
	}
	d, stalled := &siteDisks{}, task("one", "a")
	if err := d.add(stalled); err != nil {
		t.Fatal(err)
	}
	stalled.mu.Lock()
	seen := make(chan int, 1)
	go func() {
		_ = d.add(task("two", "b"))
		seen <- len(d.list("two").Items) + len(d.clear("one").Items)
	}()
	select {
	case n := <-seen:
		if n != 2 {
			t.Errorf("%d tasks", n)
		}
	case <-time.After(5 * time.Second):
		t.Error("another site waits for the stalled piece")
	}
	stalled.endLocked("done", nil, nil)
	stalled.mu.Unlock()
	if got := stalled.now().State; got != "done" {
		t.Errorf("state %s", got)
	}
	if n := len(d.clear("one").Items); n != 0 {
		t.Errorf("%d tasks after clear", n)
	}
}
