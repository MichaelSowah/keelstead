// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/tree"
	"github.com/keelstead/keelstead/internal/wordpress"
)

// moves are the changes of the address since the last call.
func (x *sourceLab) moves() (n int) {
	for _, c := range x.docker.wp.calls {
		if c == "move" || len(c) > 5 && c[:5] == "move " {
			n++
		}
	}
	x.docker.wp.calls = nil
	return n
}

func (x *sourceLab) noJournal(t *testing.T, s site.Site) {
	t.Helper()
	if _, err := os.Lstat(x.host.movePath(s)); !errors.Is(err, os.ErrNotExist) {
		t.Error("the journal is still there", err)
	}
}

func privateWordPress(t *testing.T) (*sourceLab, *hookRoutes, site.Site) {
	t.Helper()
	x, _ := wordpressSetupLab(t)
	routes := &hookRoutes{router: x.router}
	x.router = routes
	x.tools.points = func(context.Context, string) (string, error) { return "here", nil }
	form := x.wordpressForm(t, management.WooCommerce, func(f *management.Setup) { f.Access, f.Domain = "private", privateName })
	if _, out := x.run(t, uuid.NewString(), "setup", form); out.State != agent.Success {
		t.Fatal(out)
	}
	s, err := x.recorded(privateName)
	must(t, err)
	x.docker.wp = fakeWordPress{home: privateURL}
	return x, routes, s
}

// A private WordPress opens at the public address of the dashboard too, unless its
// files are from before that.
func TestPrivateWordPressMoves(t *testing.T) {
	x, _, s := privateWordPress(t)
	if !x.PreviewMoves(t.Context(), s.ID) {
		t.Fatal("only through the tunnel")
	}
	if x.PreviewMoves(t.Context(), uuid.NewString()) {
		t.Fatal("a missing site")
	}
	app, err := tree.Dir(x.host.treeRoot(), s.Active.Tree.Files)
	must(t, err)
	name := filepath.Join(app, wordpress.ConfigPath)
	must(t, os.Chmod(name, 0600))
	must(t, os.WriteFile(name, []byte("<?php\n// Written by Keelstead.\ndefine('WP_HOME', getenv('APP_URL'));\n"), 0600))
	if x.PreviewMoves(t.Context(), s.ID) {
		t.Fatal("older files know only one address")
	}
}

func TestPutOnlineMovesWordPress(t *testing.T) {
	x, routes, before := privateWordPress(t)
	kept, err := x.BackupHistory()
	must(t, err)
	j, out := x.publish(t, before, publicName)
	if out != (agent.Result{State: agent.Success, Info: "complete"}) || x.Recover(j) != out {
		t.Fatal(out)
	}
	s := x.nowPublic(t, before, routes, publicName, "public")
	if w := x.docker.wp; w.home != "https://"+publicName || !slices.Equal(w.calls, []string{"move " + privateURL + " https://" + publicName}) {
		t.Fatal(w.home, w.calls)
	}
	x.noJournal(t, s)
	made, err := x.BackupHistory()
	must(t, err)
	if len(made) != len(kept)+1 || !slices.ContainsFunc(made, func(a Attempt) bool { return a.RequestID == j.ID && a.State == "complete" }) {
		t.Fatal("no backup before it", len(made)-len(kept))
	}
	must(t, x.Reconcile(t.Context()))
	x.docker.wp.calls = nil
	must(t, x.Lifecycle(t.Context(), publicName, "restart", s.Revision))
	if x.moves() != 0 {
		t.Fatal("moved again")
	}
}

func TestPutOnlineTakesAddressBack(t *testing.T) {
	broken := errors.New("broken")
	for name, c := range map[string]struct {
		arm   func(*sourceLab, *hookRoutes)
		code  string
		moves int
	}{
		"database": {func(x *sourceLab, _ *hookRoutes) {
			x.docker.wp.hook = func(string) int { x.docker.wp.hook, x.docker.wp.home = nil, "half"; return 35 }
		}, "wordpress_address_failed", 2},
		"backup": {func(x *sourceLab, _ *hookRoutes) { x.pg.dump = func() error { return broken } }, "backup_failed", 0},
		"start":  {func(x *sourceLab, _ *hookRoutes) { x.docker.startErr = broken }, "publish_failed", 0},
		"reload": {func(_ *sourceLab, r *hookRoutes) { r.installed = func() error { return broken } }, "https_failed", 2},
	} {
		t.Run(name, func(t *testing.T) {
			x, routes, before := privateWordPress(t)
			c.arm(x, routes)
			j, out := x.publish(t, before, publicName)
			if out != (agent.Result{State: agent.Failed, Info: c.code}) || x.Recover(j) != out {
				t.Fatal(out)
			}
			x.pg.dump, x.docker.startErr = nil, nil
			x.stillPrivate(t, before, routes)
			if n := x.moves(); n != c.moves || x.docker.wp.home != privateURL {
				t.Fatal(n, x.docker.wp.home)
			}
			x.noJournal(t, before)
			if _, out = x.publish(t, before, publicName); out.State != agent.Success || x.docker.wp.home != "https://"+publicName {
				t.Fatal(out, x.docker.wp.home)
			}
		})
	}
}

// Without its old address the site waits for a repair, and nothing else goes on.
func TestAddressStaysOpen(t *testing.T) {
	x, routes, before := privateWordPress(t)
	x.docker.wp.hook = func(string) int { x.docker.wp.home = "half"; return 35 }
	j, out := x.publish(t, before, publicName)
	if out != interrupted {
		t.Fatal(out)
	}
	if out = x.Recover(j); out != interrupted {
		t.Fatal(out)
	}
	x.docker.wp.hook = nil
	must(t, x.Reconcile(t.Context()))
	if x.docker.wp.home != privateURL {
		t.Fatal(x.docker.wp.home)
	}
	x.noJournal(t, before)
	x.stillPrivate(t, before, routes)
}

func TestPutOnlineMoveKilled(t *testing.T) {
	for name, c := range map[string]struct {
		arm    func(*sourceLab, *hookRoutes, func() error)
		online bool
	}{
		"before": {func(x *sourceLab, _ *hookRoutes, die func() error) {
			x.docker.wp.hook = func(string) int { _ = die(); return 0 }
		}, false},
		"during": {func(x *sourceLab, _ *hookRoutes, die func() error) {
			x.docker.wp.hook = func(string) int { x.docker.wp.home = "half"; _ = die(); return 0 }
		}, false},
		"installed": {func(_ *sourceLab, r *hookRoutes, die func() error) { r.installed = die }, false},
		"closing":   {func(_ *sourceLab, r *hookRoutes, die func() error) { r.closing = die }, true},
	} {
		t.Run(name, func(t *testing.T) {
			x, routes, before := privateWordPress(t)
			dead := false
			c.arm(x, routes, func() error { dead = true; panic("killed") })
			j, r := reviewDeployment(t, x.SiteManager, before, "publish", management.Selection{Address: publicName})
			func() {
				defer func() {
					if recover() != "killed" || !dead {
						t.Fatal("not killed")
					}
				}()
				x.Execute(t.Context(), j, r, func() bool { return true })
			}()
			x.docker.wp.hook, routes.installed, routes.closing = nil, nil, nil
			out := x.Recover(j)
			if x.Recover(j) != out {
				t.Fatal("recovered twice")
			}
			x.noJournal(t, before)
			if c.online {
				if out.State != agent.Success || x.docker.wp.home != "https://"+publicName {
					t.Fatal(out, x.docker.wp.home)
				}
				x.nowPublic(t, before, routes, publicName, "public")
				return
			}
			if out.State != agent.Failed || x.docker.wp.home != privateURL {
				t.Fatal(out, x.docker.wp.home)
			}
			x.stillPrivate(t, before, routes)
			if _, out = x.publish(t, before, publicName); out.State != agent.Success || x.docker.wp.home != "https://"+publicName {
				t.Fatal(out)
			}
		})
	}
}

func TestMainNameMovesWordPress(t *testing.T) {
	short := nameWait
	nameWait = 0
	t.Cleanup(func() { nameWait = short })
	x, _, s := wordpressSite(t, wordpress.Managed)
	lab := &routeLab{testRoutes: x.router.(*testRoutes)}
	x.router = lab
	x.docker.wp = fakeWordPress{home: site.URL("shop.test")}
	s = lab.done(t, x.SiteManager, s, management.AddNames, named("serve", "new.test"))
	if x.moves() != 0 {
		t.Fatal("moved for a further name")
	}
	lab.stop = "after install"
	j, r := reviewDeployment(t, x.SiteManager, s, management.ChangeMainName, named("", "new.test"))
	func() {
		defer func() {
			if _, ok := recover().(stopped); !ok {
				t.Fatal("not stopped")
			}
		}()
		x.Execute(t.Context(), j, r, func() bool { return true })
	}()
	lab.stop = ""
	if x.docker.wp.home != site.URL("new.test") {
		t.Fatal("stopped too early")
	}
	if out := x.Recover(j); out.State != agent.Failed || x.docker.wp.home != site.URL("shop.test") {
		t.Fatal(out, x.docker.wp.home)
	}
	x.noJournal(t, s)
	s = lab.done(t, x.SiteManager, byID(t, x.SiteManager, s.ID), management.ChangeMainName, named("", "new.test"))
	if s.Domain != "new.test" || x.docker.wp.home != site.URL("new.test") {
		t.Fatal(s.Domain, x.docker.wp.home)
	}
	x.noJournal(t, s)
}

// A restored copy brings the address of its original. It gets its own before it
// answers, and another one on its way online.
func TestRestoredWordPressMoves(t *testing.T) {
	x, _, s := wordpressSite(t, wordpress.Managed)
	_, err := x.ChangeSettings(s.Domain, map[string]site.Setting{site.AddressVariable: {Value: "https://shop.example.com", Visible: true}})
	must(t, err)
	must(t, x.Lifecycle(t.Context(), s.Domain, "restart", s.Revision))
	s = byID(t, x.SiteManager, s.ID)
	must(t, x.withInventory(true, func(db *inventory.Store, h inventory.Server) error {
		original := s
		original.Domain = "shop.example.com"
		if err := db.MarkRecovered(s, original, uuid.NewString()); err != nil {
			return err
		}
		// A real restore writes the routes of the copy.
		copied, err := db.Site(s.Domain)
		must(t, err)
		before, _, err := renderChange(db, copied)
		x.router.(*testRoutes).file = before
		return err
	}))
	must(t, x.Lifecycle(t.Context(), s.Domain, "stop", s.Revision))
	s = byID(t, x.SiteManager, s.ID)
	own := site.PreviewURL(s.GuardedHost())
	if !s.Isolated() || own == "" {
		t.Fatal("not a restored copy")
	}
	x.docker.wp = fakeWordPress{home: "https://shop.example.com"}
	must(t, x.Lifecycle(t.Context(), s.Domain, "start", s.Revision))
	if x.docker.wp.home != own {
		t.Fatal(x.docker.wp.home, own)
	}
	must(t, x.Lifecycle(t.Context(), s.Domain, "stop", s.Revision))
	plan, err := x.Cutover(t.Context(), s.Domain, "")
	must(t, err)
	x.docker.wp.hook = func(string) int { x.docker.wp.hook = nil; return 35 }
	if _, err = x.Cutover(t.Context(), s.Domain, plan.Confirmation); !errors.Is(err, wordpressAddress) || x.docker.wp.home != own {
		t.Fatal(err, x.docker.wp.home)
	}
	x.noJournal(t, s)
	x.docker.stopped = true // The fake has one state for the old container and the removed one.
	plan, err = x.Cutover(t.Context(), s.Domain, "")
	must(t, err)
	_, err = x.Cutover(t.Context(), s.Domain, plan.Confirmation)
	must(t, err)
	if x.docker.wp.home != "https://shop.example.com" {
		t.Fatal(x.docker.wp.home)
	}
	x.noJournal(t, s)
}
