// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

// A server that used v0.4.3 has a saved login, versions on two ports and a
// grace period. All of it comes through the upgrade to schema 32, a restore of
// the server, a restore of the site and a permanent removal, together with the
// names, rules and jobs that came after the upgrade.
func TestServingInventoryGoesOn(t *testing.T) {
	x := newPrivateLab(t, 31)
	login := x.add(t)
	s := x.site(t)
	s = applyDeployment(t, x.SiteManager, s, "update", management.Selection{Digest: x.second, Port: 3000, Health: "/up"})
	s = applyDeployment(t, x.SiteManager, s, "runtime", management.Selection{Memory: 512, Grace: 40, Restart: true})
	now := site.Serving{Port: 3000, Health: "/up", MemoryMiB: 512, GraceSeconds: 40}
	want := []site.Serving{{Port: 8080, Health: "/", MemoryMiB: 256, GraceSeconds: 15}, {Port: 3000, Health: "/up", MemoryMiB: 256, GraceSeconds: 15}, now}
	whole := func(t *testing.T, m SiteManager, versionsWant []site.Serving) site.Site {
		t.Helper()
		got := recordedSite(t, m, stageSource)
		if v := versions(t, m, stageSource); !slices.Equal(v, versionsWant) || got.Port != 3000 || got.Health != "/up" || got.MemoryMiB != 512 || got.GraceSeconds != 40 {
			t.Fatal(v, got)
		}
		l, err := (logins{m}).For(t.Context(), stageRepo)
		if err != nil || l.Token != registryToken || l.ID != login.ID {
			t.Fatal(l.ID, err)
		}
		return got
	}
	whole(t, x.SiteManager, want)
	saved := x.saved(t)

	r, _, _ := openBackup(t, x.SiteManager, x.key, "")
	a, stop := labAgent(t, x.SiteManager)
	a.call("pause", "", nil)
	stop()
	must(t, upgradeInventory(t, t.Context(), x.SiteManager, 32, r.ID))
	checkInventoryVersion(t, x.SiteManager, 32)
	if after := whole(t, x.SiteManager, want); !after.Equal(s) || !reflect.DeepEqual(x.saved(t), saved) {
		t.Fatal(after, x.saved(t))
	}
	must(t, x.RecoverInventory(t.Context(), io.Discard))

	routes := &routeLab{testRoutes: x.router.(*testRoutes)}
	x.router = routes
	rules := site.NewRouting(false)
	rules.Redirects = []site.Redirect{{From: "/old", To: "/new", Code: 301}}
	_, err := routes.apply(t, x.SiteManager, stageSource, routeEdit{operation: "site.routing", route: &site.Route{Rules: rules}})
	must(t, err)
	must(t, x.writeSite(stageSource, func(db *inventory.Store, s site.Site) error {
		_, e := db.SaveCron(s, inventory.CronJob{Name: "Reports", Schedule: "* * * * *", Command: site.Command{Text: reportLine, Limit: 60}, Enabled: true})
		return e
	}))
	job := func(t *testing.T, m SiteManager, domain string) (j inventory.CronJob) {
		t.Helper()
		must(t, m.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
			s, err := db.Site(domain)
			if err != nil {
				return err
			}
			list, err := db.CronJobs(s.ID)
			if len(list) != 1 {
				t.Fatal(list)
			}
			j = list[0]
			return err
		}))
		return j
	}
	hostKey := read(t, x.host.key())

	t.Run("server", func(t *testing.T) {
		r, _, data := openBackup(t, x.SiteManager, x.key, "")
		x.daemon.Forget()
		target, _ := newServer(t)
		target.services = func() []Check { return nil }
		x.through(t, &target, x.docker)
		path := filepath.Join(t.TempDir(), "restore.tar")
		must(t, os.WriteFile(path, data, 0600))
		plan, err := target.Restore(t.Context(), r.ID, path, "", bytes.NewReader(hostKey))
		must(t, err)
		_, err = target.Restore(t.Context(), r.ID, path, plan.Confirmation, bytes.NewReader(hostKey))
		must(t, err)
		checkInventoryVersion(t, target, 32)
		got := whole(t, target, want)
		if len(got.Route.Rules.Redirects) != 1 {
			t.Fatal("lost the rules", got.Route)
		}
		if j := job(t, target, stageSource); j.Enabled || j.Approved || j.Text != reportLine {
			t.Fatal(j)
		}
		noToken(t, labRoot(target))
	})
	t.Run("site", func(t *testing.T) {
		r, _, data := openBackup(t, x.SiteManager, x.key, stageSource)
		target, _ := newServer(t)
		target.services = func() []Check { return nil }
		// The backup of one site has no login, so the other server has its own.
		y := &privateLab{setupHost: &setupHost{SiteManager: target}, registry: x.registry, daemon: x.daemon}
		y.through(t, &y.SiteManager, x.docker)
		y.add(t)
		target = y.SiteManager
		path := filepath.Join(t.TempDir(), "site.tar")
		must(t, os.WriteFile(path, data, 0600))
		plan, err := target.RestoreSite(t.Context(), r.ID, path, "copy.test", "", bytes.NewReader(hostKey))
		must(t, err)
		_, err = target.RestoreSite(t.Context(), r.ID, path, "copy.test", plan.Confirmation, bytes.NewReader(hostKey))
		must(t, err)
		if got := recordedSite(t, target, "copy.test"); !slices.Equal(versions(t, target, "copy.test"), []site.Serving{now}) || got.Port != 3000 || got.GraceSeconds != 40 {
			t.Fatal(got)
		}
		if j := job(t, target, "copy.test"); j.Enabled || j.Approved {
			t.Fatal(j)
		}
		noToken(t, labRoot(target))
	})

	// The version from before the upgrade comes back with its own port.
	must(t, x.Rollback(t.Context(), stageSource, 3))
	if s = recordedSite(t, x.SiteManager, stageSource); s.Port != 8080 || s.Health != "/" || s.MemoryMiB != 512 {
		t.Fatal(s)
	}
	must(t, x.Delete(t.Context(), s.Domain, Confirmation(s)))
	purgeRetired(t, crashPurger(x.SiteManager), x.key, s)
	if left := x.saved(t); len(left) != 1 || left[0].ID != login.ID {
		t.Fatal("a removed site took the login of the server", left)
	}
}
