// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/static"
)

func TestStaticStopAndStart(t *testing.T) {
	x := newStaticCheckLab(t)
	for _, domain := range []string{"one.test", previewName} {
		s := x.setUp(t, domain, viteProject)
		online := x.routes.file
		if _, _, err := x.ManagementDeployment(t.Context(), s.ID, "restart", management.Selection{}); refusedAs(err) != "invalid" {
			t.Fatal("restarted", err)
		}
		if _, _, err := x.ManagementDeployment(t.Context(), s.ID, "start", management.Selection{}); refusedAs(err) != "stale_plan" {
			t.Fatal("started twice", err)
		}
		stopped := applyDeployment(t, x.SiteManager, s, "stop", management.Selection{})
		if !stopped.Stopped || stopped.Revision != 1 || stopped.Active != s.Active || x.published(t, stopped, "assets/a.js") != "x" || online.Targets[domain] == "" || x.routes.file.Targets[domain] != "" {
			t.Fatalf("%+v\n%s", stopped, x.routes.file.File)
		}
		if e, err := x.ManagementEnvironment(t.Context(), s.ID); err != nil || e.State != "stopped" {
			t.Fatal(e.State, err)
		}
		must(t, x.Lifecycle(t.Context(), domain, "stop", 1)) // Again changes nothing.
		// Nothing goes online on a stopped site.
		in := chosen(x.zipped(t, s.ID, map[string]string{"index.html": "two"}))
		if _, _, err := x.ManagementDeployment(t.Context(), s.ID, "update", in); refusedAs(err) != "site_stopped" {
			t.Fatal(err)
		}
		if _, _, err := x.ManagementDeployment(t.Context(), s.ID, "runtime", showing("index.html", false, "")); refusedAs(err) != "site_stopped" {
			t.Fatal(err)
		}
		if again := applyDeployment(t, x.SiteManager, stopped, "start", management.Selection{}); again.Stopped || again.Active != s.Active || !equal(x.routes.file, online) {
			t.Fatalf("%+v", again)
		}
	}
}

// Without its marker the route answers 503, see TestStaticStoppedCaddy.
// The process can end while the route changes. The repair finishes it.
func TestStaticPowerStopped(t *testing.T) {
	x := newStaticCheckLab(t)
	s := x.setUp(t, "one.test", viteProject)
	for _, op := range []string{"stop", "start"} {
		j, r := reviewDeployment(t, x.SiteManager, s, op, management.Selection{})
		x.routes.reject = func() { panic("killed") }
		func() {
			defer func() {
				if recover() != "killed" {
					t.Fatal("not killed")
				}
			}()
			x.Execute(t.Context(), j, r, func() bool { return true })
		}()
		x.routes.reject = nil
		must(t, x.Reconcile(t.Context()))
		now, err := x.recorded("one.test")
		must(t, err)
		if now.Stopped != (op == "stop") || (x.routes.file.Targets["one.test"] == "") != now.Stopped {
			t.Fatalf("%s: %+v", op, now)
		}
		s = now
	}
}

// A site whose files are damaged or that does not answer stays stopped.
func TestStaticStartFails(t *testing.T) {
	x := newStaticCheckLab(t)
	s := applyDeployment(t, x.SiteManager, x.setUp(t, "one.test", viteProject), "stop", management.Selection{})
	file := x.routes.file
	still := func(out agent.Result) {
		t.Helper()
		now, err := x.recorded("one.test")
		must(t, err)
		if out.State != agent.Failed || !now.Stopped || !equal(x.routes.file, file) {
			t.Fatalf("%v %+v", out, now)
		}
		must(t, x.Reconcile(t.Context()))
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	j, r := reviewDeployment(t, x.SiteManager, s, "start", management.Selection{})
	x.routes.reject = context.CancelFunc(cancel)
	still(x.Execute(ctx, j, r, func() bool { return true }))

	dir, err := static.Directory(x.host.publicRoot(), s.ID, s.Active.Digest)
	must(t, err)
	script := filepath.Join(dir, "public/assets/a.js")
	must(t, os.Remove(script))
	j, r = reviewDeployment(t, x.SiteManager, s, "start", management.Selection{})
	still(x.Execute(t.Context(), j, r, func() bool { return true }))
}
