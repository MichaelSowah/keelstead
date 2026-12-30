// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

func pointsHere(context.Context, string) (string, error) { return "here", nil }

// A private static site gets its public name with the same files and choices.
func TestStaticPutOnline(t *testing.T) {
	for name, mode := range map[string]string{publicName: "public", "online.test": "local"} {
		x := newStaticCheckLab(t)
		x.tools.points = pointsHere
		before := x.setUp(t, previewName, viteProject)
		p, _, err := x.ManagementDeployment(t.Context(), before.ID, "publish", management.Selection{Address: name})
		must(t, err)
		if p.NewDomain != name || p.Domain != previewName || p.Visibility != mode || p.DNS != "here" || p.Release != before.Active.Digest || len(management.Requires(p)) != 0 {
			t.Fatalf("%+v", p)
		}
		j, out := x.publish(t, before, name)
		if out != (agent.Result{State: agent.Success, Info: "complete"}) || x.Recover(j) != out {
			t.Fatal(out, x.Recover(j))
		}
		s, err := x.recorded(name)
		must(t, err)
		if s.ID != before.ID || s.Private || s.Mode != mode || s.Revision != 2 || s.Candidate.Open() || s.Active.Digest != before.Active.Digest || s.Active.Static != before.Active.Static || x.published(t, s, "assets/a.js") != "x" {
			t.Fatalf("%+v", s)
		}
		if _, err = x.recorded(previewName); !errors.Is(err, site.ErrMissing) {
			t.Fatal("both names exist", err)
		}
		if file := string(x.routes.file.File); strings.Contains(file, previewName) || !strings.Contains(file, name) {
			t.Fatal("wrong address", file)
		}
		must(t, x.Reconcile(t.Context()))
		if _, _, err = x.ManagementDeployment(t.Context(), s.ID, "publish", management.Selection{Address: "again.example.org"}); err == nil {
			t.Fatal("moved a public site")
		}
	}
}

// If HTTPS does not work or the process ends, the site is private as before and
// can go online later.
func TestStaticPutOnlineStopped(t *testing.T) {
	for _, killed := range []bool{false, true} {
		x := newStaticCheckLab(t)
		x.tools.points = pointsHere
		before := x.setUp(t, previewName, viteProject)
		file := x.routes.file
		j, r := reviewDeployment(t, x.SiteManager, before, "publish", management.Selection{Address: publicName})
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		x.routes.reject = func() {
			if killed {
				panic("killed")
			}
			cancel() // Nobody asks again.
		}
		out := agent.Result{}
		func() {
			defer func() {
				if (recover() == "killed") != killed {
					t.Fatal("not as planned")
				}
			}()
			out = x.Execute(ctx, j, r, func() bool { return true })
		}()
		x.routes.reject = nil
		if killed {
			if out = x.Recover(j); out != (agent.Result{State: agent.Failed, Info: "publish_failed"}) {
				t.Fatal(out)
			}
		} else if out != (agent.Result{State: agent.Failed, Info: "https_failed"}) {
			t.Fatal(out)
		}
		s, err := x.recorded(previewName)
		must(t, err)
		if !s.Private || s.Revision != 1 || s.Candidate.Open() || s.Active != before.Active || !equal(x.routes.file, file) {
			t.Fatalf("not the private site from before: %+v", s)
		}
		if _, out = x.publish(t, s, publicName); out.State != agent.Success {
			t.Fatal(out)
		}
	}
}
