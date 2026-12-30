// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

// A restored copy never sends a browser to the live site. What is saved stays,
// so the site that returns to its real name has its real address again.
func TestRestoredCopyHasItsOwnAddress(t *testing.T) {
	for name, tc := range map[string]struct{ own, copied, live string }{
		"supplied": {"", "", "https://" + publicName},
		"path":     {"https://www.example.org/app/", "/app/", "https://www.example.org/app/"},
		"no URL":   {"shop", "shop", "shop"},
	} {
		t.Run(name, func(t *testing.T) {
			form := laravelForm()
			form.Domain, form.Database, form.Migrate, form.Workers, form.Scheduler = publicName, false, false, 0, false
			if tc.own != "" {
				form.Variables = append(form.Variables, management.SetupVariable{Name: "APP_URL", Value: tc.own})
			}
			h := setupHostLab(t, 29)
			if _, out := h.run(t, uuid.NewString(), "setup", form); out.State != agent.Success {
				t.Fatal(out)
			}
			r, _, data := openBackup(t, h.SiteManager, h.key, publicName)
			path := filepath.Join(t.TempDir(), "site.tar")
			must(t, os.WriteFile(path, data, 0600))
			target, _ := newServer(t)
			var e error
			target.host.data, e = filepath.EvalSymlinks(target.host.data)
			must(t, e)
			target.connect, target.services, target.tools = h.connect, func() []Check { return nil }, h.tools
			plan, e := target.RestoreSite(t.Context(), r.ID, path, "copy.test", "", bytes.NewReader(read(t, h.host.key())))
			must(t, e)
			_, e = target.RestoreSite(t.Context(), r.ID, path, "copy.test", plan.Confirmation, bytes.NewReader(read(t, h.host.key())))
			must(t, e)
			copied := &setupHost{SiteManager: target, docker: h.docker, pg: h.pg, units: h.units}
			s, e := target.recorded("copy.test")
			must(t, e)
			host := "copy-" + s.ID + ".localhost"
			want := "https://" + host + ":9443" + tc.copied
			if tc.own == "shop" {
				want = "shop"
			}
			if got := envValue(t, h.docker.env, "APP_URL"); got != want || copied.saved(t, s)["APP_URL"].Value != tc.live {
				t.Fatal(got, copied.saved(t, s)["APP_URL"].Value)
			}
			if at, e := target.ManagementPreview(t.Context(), s.ID); e != nil || at != host {
				t.Fatal(at, e)
			}
			if list, e := target.ManagementList(t.Context(), "", 10); e != nil || len(list) != 1 || !list[0].Restored {
				t.Fatal(list, e)
			}
			cutoverWorkers(t, target, "copy.test")
			s, e = target.recorded(publicName)
			must(t, e)
			if got := envValue(t, h.docker.env, "APP_URL"); got != tc.live || copied.saved(t, s)["APP_URL"].Value != tc.live {
				t.Fatal("the live site has the address of the copy", got)
			}
			if _, e = target.ManagementPreview(t.Context(), s.ID); planCode(e) != "invalid" {
				t.Fatal(e)
			}
			if list, e := target.ManagementList(t.Context(), "", 10); e != nil || len(list) != 1 || list[0].Restored {
				t.Fatal(list, e)
			}
		})
	}
}

// A staging copy starts without variables. It still learns its own address if the
// live site has one, and an address that somebody saves for it stays.
func TestStagingCopyKnowsItsAddress(t *testing.T) {
	x := newDeployLab(t)
	st := x.staged(t)
	address := func() (value string, given bool) {
		t.Helper()
		must(t, x.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
			s, e := db.Site(filesStage)
			if e != nil {
				return e
			}
			names, e := givenNames(db, s)
			if e != nil {
				return e
			}
			env, e := x.environment(db, s, site.Candidate{Config: s.Config})
			value, given = envValue(t, env, "APP_URL"), slices.Contains(names, "APP_URL")
			return e
		}))
		return
	}
	if v, given := address(); v != "" || given {
		t.Fatal("made up a variable", v)
	}
	must(t, x.set("APP_URL"))
	if v, given := address(); v != "https://copy-"+st.ID+".localhost:9443" || !given {
		t.Fatal(v, given)
	}
	_, e := x.ChangeSettings(filesStage, map[string]site.Setting{"APP_URL": {Value: "https://stage.test:8443"}})
	must(t, e)
	if v, _ := address(); v != "https://stage.test:8443" {
		t.Fatal(v)
	}
}
