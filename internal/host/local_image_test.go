// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"errors"
	"testing"

	"github.com/keelstead/keelstead/internal/engine"
)

// Restart and rollback bring back a release this server already ran, so they
// must work while the registry is down or the image was deleted there.
func TestRestartAndRollbackWithoutRegistry(t *testing.T) {
	m, d := deploymentLab(t)
	setupRescue(t, m)
	s, e := m.recorded(rescue)
	must(t, e)
	d.registry = engine.ErrImagePull
	d.pulls = 0
	second := s.Active.Image
	d.local = map[string]string{sourceImage: "verified-id", second: "verified-id"}
	must(t, m.Lifecycle(t.Context(), rescue, "restart", 2))
	s, e = m.recorded(rescue)
	must(t, e)
	if s.Revision != 3 || s.Active.Image != second || d.pulls != 0 {
		t.Fatal(s, d.pulls)
	}
	must(t, m.Rollback(t.Context(), rescue, 3))
	s, e = m.recorded(rescue)
	must(t, e)
	if s.Revision != 4 || s.Active.Image != sourceImage || d.pulls != 0 {
		t.Fatal(s, d.pulls)
	}

	// Anything else under that name is not the recorded release.
	d.local[sourceImage] = "another-id"
	if e = m.Lifecycle(t.Context(), rescue, "restart", 4); !errors.Is(e, engine.ErrImagePull) || d.pulls != 1 {
		t.Fatal(e, d.pulls)
	}
	s, e = m.recorded(rescue)
	must(t, e)
	if s.Revision != 4 || s.Candidate.Open() {
		t.Fatal(s)
	}

	// A new release always comes from the registry.
	d.local[sourceImage] = "verified-id"
	if _, e = m.Launch(t.Context(), rescue, sourceImage, 4); !errors.Is(e, engine.ErrImagePull) {
		t.Fatal(e)
	}
}
