// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

func wrongHealth(t *testing.T) (*setupHost, string) {
	t.Helper()
	h := setupHostLab(t, 32)
	h.answering(t)
	id, form := uuid.NewString(), laravelForm()
	form.Health = "/missing"
	if _, out := h.runBriefly(t, id, "setup", form); out.Info != "readiness_failed" {
		t.Fatal(out)
	}
	return h, id
}

// A wrong health path is corrected where the setup continues.
func TestSetupContinuesWithAnotherHealthPath(t *testing.T) {
	h, id := wrongHealth(t)
	for _, wrong := range []*management.Setup{{Health: "up"}, {Port: 15000}} {
		if _, _, e := h.ManagementDeployment(t.Context(), id, "setup-continue", management.Selection{Draft: uuid.NewString(), Setup: wrong}); !errors.Is(e, agent.Refusal("invalid")) {
			t.Error(wrong, e)
		}
	}
	p, _, _ := h.review(t, id, "setup-continue", nil)
	if p.Health != "/missing" || p.Next == nil || p.Next.Port != 8080 || p.Next.Health != "/missing" {
		t.Fatalf("%+v %+v", p, p.Next)
	}
	p, _, _ = h.review(t, id, "setup-continue", &management.Setup{Health: "/up"})
	if p.Health != "/up" || p.Next.Health != "/up" || p.Next.Port != 8080 {
		t.Fatalf("%+v %+v", p, p.Next)
	}
	j, out := h.runBriefly(t, id, "setup-continue", &management.Setup{Health: "/up"})
	if out.State != agent.Success || h.Recover(j) != out {
		t.Fatal(out)
	}
	if s := h.online(t, id); s.Health != "/up" || s.Active.Serving.Health != "/up" {
		t.Fatal(s)
	}
}

// Settings can do the same as long as no version was online. Nothing restarts.
func TestHealthPathBeforeFirstVersion(t *testing.T) {
	h, id := wrongHealth(t)
	s, e := h.recorded("store.test")
	must(t, e)
	out, e := h.ManagementSettings(t.Context(), id)
	must(t, e)
	if r := out.Runtime; !r.Health.Editable || r.Health.Active != nil || r.Health.Saved != "/missing" {
		t.Fatalf("%+v", r.Health)
	}
	s = applyDeployment(t, h.SiteManager, s, "runtime", management.Selection{Health: "/up", Memory: 640})
	if s.Health != "/up" || s.Port != 8080 || s.MemoryMiB != 640 || s.Revision != 0 {
		t.Fatal(s)
	}
	if _, out := h.runBriefly(t, id, "setup-continue", nil); out.State != agent.Success {
		t.Fatal(out)
	}
	s = h.online(t, id)
	// A site that visitors use keeps its path until a version passed there.
	folderReviews{t, h.SiteManager}.refused(s, "runtime", management.Selection{Health: "/"}, "invalid")
	if h.ChangeRuntime(t.Context(), s.Domain, site.Serving{Health: "/"}, false, 1) == nil {
		t.Fatal("saved without a check")
	}
}
