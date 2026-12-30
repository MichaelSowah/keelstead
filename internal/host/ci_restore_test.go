// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/sshkeys"
)

// A site that is restored on its own, beside the first one or on another server,
// starts without the switch for commands and without keys.
func TestRestoredSiteHasNoSwitch(t *testing.T) {
	m, d, id := deploymentLabKey(t, 34)
	c := withSSH(t, m, d)
	s := c.online(t, "shop.test", "local")
	c.grant(t, s)
	must(t, c.atOnce(t.Context(), func(db *inventory.Store) error { return db.SetCICommands(s.ID, true) }))
	r, _, data := openBackup(t, c.SiteManager, id, s.Domain)
	path := filepath.Join(t.TempDir(), "site.tar")
	must(t, os.WriteFile(path, data, 0600))
	other, engine, _ := deploymentLabKey(t, 34)
	for name, target := range map[string]*ciTest{"beside.test": c, "another.test": withSSH(t, other, engine)} {
		confirm := ""
		for range 2 {
			plan, err := target.RestoreSite(t.Context(), r.ID, path, name, confirm, bytes.NewReader(read(t, c.host.key())))
			must(t, err)
			confirm = plan.Confirmation
		}
		if p := target.page(t, target.site(t, name)); p.RunCommands || len(p.Keys) != 0 {
			t.Errorf("%s: %+v", name, p)
		}
	}
	if !c.page(t, s).RunCommands {
		t.Error("the first site lost its own")
	}
}

// A server is restored on the same machine, so root's file still has the lines
// from before. None of them may work again, whether the backup knew the key or
// not, and whatever the owner stopped since.
func TestRestoreEndsEarlierCILines(t *testing.T) {
	for _, schema := range []int{32, 33, 34} {
		t.Run(fmt.Sprint(schema), func(t *testing.T) {
			ctx := t.Context()
			m, d, id := deploymentLabKey(t, schema)
			c := withSSH(t, m, d)
			s := c.online(t, "shop.example.com", "public")
			used, stopped, unused := ciTestKey(t), ciTestKey(t), ciTestKey(t)
			keys := []sshkeys.Key{used, stopped, unused}
			for _, k := range keys {
				c.appendLine(t, oldLineOf(oldGrant(s, "public", k), k))
			}
			_, err := c.DeployCI(ctx, oldGrant(s, "public", used), ciImage("b"), 1)
			must(t, err)
			allow := func(on bool) {
				if schema == 34 {
					must(t, c.atOnce(ctx, func(db *inventory.Store) error { return db.SetCICommands(s.ID, on) }))
				}
			}
			allow(true) // The backup knows it.
			r, _, data := openBackup(t, c.SiteManager, id, "")
			allow(false)
			_, err = c.DeployCI(ctx, oldGrant(s, "public", stopped), ciImage("c"), 2)
			must(t, err)
			if schema == 34 {
				for _, k := range keys {
					c.change(t, s, management.CIStopKey, management.CIInput{ID: k.Fingerprint})
				}
			}

			target, newID := newServer(t)
			target, restore := target.withRestore(t, c.SiteManager, r.ID, data)
			plan, err := restore("")
			must(t, err)
			_, err = restore(plan.Confirmation)
			must(t, err)
			target.tools = c.tools
			n := &ciTest{SiteManager: target, engine: d, file: c.file}
			private := s.ID + ".restore.test"
			none := func(when, name string) {
				t.Helper()
				now := n.site(t, name)
				for i, k := range keys {
					g := oldGrant(now, now.Mode, k)
					if _, err := n.DeployCI(ctx, g, ciImage("d"), now.Revision); !errors.Is(err, inventory.CIStoppedKey) {
						t.Errorf("%s: line %d deploys: %v", when, i, err)
					}
					if _, err := n.CIStatus(g); !errors.Is(err, inventory.CIStoppedKey) {
						t.Errorf("%s: line %d reads: %v", when, i, err)
					}
				}
				if p := n.page(t, now); len(p.Keys) != 0 || p.RunCommands {
					t.Errorf("%s: shown: %+v, commands %v", when, p.Keys, p.RunCommands)
				}
			}
			none("private", private)
			must(t, n.Lifecycle(ctx, private, "stop", 2))
			preview, err := n.Cutover(ctx, private, "")
			must(t, err)
			_, err = n.Cutover(ctx, private, preview.Confirmation)
			must(t, err)
			s = n.site(t, "shop.example.com")
			none("public", s.Domain)

			// A line that works at once needs its entry in the log.
			call, stop := labAgent(t, target)
			call.call("pause", "", nil)
			stop()
			queue := filepath.Join(target.host.data, "queue.db")
			full := func(q string) {
				db, err := sql.Open("sqlite", "file:"+queue)
				must(t, err)
				_, err = db.Exec(q)
				must(t, errors.Join(err, db.Close()))
			}
			full("CREATE TRIGGER full BEFORE INSERT ON audit BEGIN SELECT RAISE(ABORT,'disk full'); END")
			silent := ciTestKey(t)
			if _, err = n.BindCI(s.Domain, "public", silent.Fingerprint); err == nil || !strings.Contains(err.Error(), "disk full") {
				t.Fatal("made without a log", err)
			}
			if _, err = n.DeployCI(ctx, oldGrant(s, "public", silent), ciImage("d"), s.Revision); !errors.Is(err, inventory.CIStoppedKey) {
				t.Fatal("works without a log", err)
			}
			full("DROP TRIGGER full")

			// Root writes a line for this server. It works, also after the upgrade
			// and after another line was used.
			fresh, idle := ciTestKey(t), ciTestKey(t)
			for _, k := range []sshkeys.Key{fresh, fresh, idle} {
				g, err := n.BindCI(s.Domain, "public", k.Fingerprint)
				must(t, err)
				n.appendLine(t, oldLineOf(g, k))
			}
			a, err := agent.OpenAdmin(queue)
			must(t, err)
			for _, k := range []sshkeys.Key{fresh, idle, silent} {
				var out strings.Builder
				must(t, a.Export(ctx, &out))
				want := 1
				if k == silent {
					want = 0
				}
				if got := strings.Count(out.String(), sshkeys.Display(k.Fingerprint)); got != want || !strings.Contains(out.String(), "ci.key") {
					t.Fatal(got, out.String())
				}
			}
			a.Close()
			_, err = n.DeployCI(ctx, oldGrant(s, "public", fresh), ciImage("d"), s.Revision)
			must(t, err)
			// A site that is new here never had an earlier line.
			later, elsewhere := n.online(t, "later.example.com", "public"), ciTestKey(t)
			_, err = n.DeployCI(ctx, oldGrant(later, "public", elsewhere), ciImage("b"), 1)
			must(t, err)
			for v := schema + 1; v <= inventory.NewestVersion; v++ {
				b, _, _ := openBackup(t, n.SiteManager, newID, "")
				must(t, upgradeInventory(t, ctx, n.SiteManager, v, b.ID))
			}
			s = n.site(t, s.Domain)
			for i, k := range keys {
				if _, err := n.DeployCI(ctx, oldGrant(s, "public", k), ciImage("e"), s.Revision); !errors.Is(err, inventory.CIStoppedKey) {
					t.Errorf("line %d deploys after the upgrade: %v", i, err)
				}
			}
			if p := n.page(t, s); len(p.Keys) != 2 || keyState(p, fresh) != "old" || keyState(p, idle) != "old" {
				t.Errorf("%+v", p.Keys)
			}
			n.refused(t, s, management.CIStopKey, management.CIInput{ID: unused.Fingerprint}, "key_missing", "")
			_, err = n.DeployCI(ctx, oldGrant(s, "public", idle), ciImage("e"), s.Revision)
			must(t, err)
			_, err = n.DeployCI(ctx, oldGrant(later, "public", elsewhere), ciImage("c"), 2)
			must(t, err)
			n.change(t, s, management.CIStopKey, management.CIInput{ID: idle.Fingerprint})
			if _, err = n.BindCI(s.Domain, "public", idle.Fingerprint); !errors.Is(err, inventory.CIStoppedKey) {
				t.Error("root's command allows a stopped key", err)
			}
			if _, _, err = n.RemoveCI(ctx, s.Domain, unused.Fingerprint); err != nil {
				t.Error(err)
			}
		})
	}
}

// The marks of a restore stay in the journal, also for a site that was retired
// before the backup. They do not keep its files from being purged.
func TestPurgeAfterARestore(t *testing.T) {
	x, key := purgeLabAt(t, 34)
	old := retiredStatic(t, x)
	r, _, data := openBackup(t, x.manager, key, "")
	target, newID := newServer(t)
	target, restore := target.withRestore(t, x.manager, r.ID, data)
	plan, err := restore("")
	must(t, err)
	_, err = restore(plan.Confirmation)
	must(t, err)
	ended := func() (n int) {
		t.Helper()
		must(t, target.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
			was, err := db.CILinesEnded(old.ID)
			if was {
				n = 1
			}
			return errors.Join(err, db.CheckSnapshot())
		}))
		return
	}
	if ended() != 1 {
		t.Fatal("no mark")
	}
	y := purgerOf(t, target)
	r, _, _ = openBackup(t, target, newID, "")
	check, err := y.check(t.Context(), old.ID, r.ID)
	must(t, err)
	state, err := y.confirm(t.Context(), old.ID, check.Token, approvePurge)
	must(t, err)
	if state.Finished == "" || ended() != 1 {
		t.Fatal(state)
	}
	_, b, _ := openBackup(t, target, newID, "")
	if len(b.Coverage.Targets) != 0 {
		t.Fatal(b.Coverage.Targets)
	}
}
