// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"errors"
	"fmt"
	"testing"

	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/sshkeys"
)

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
			r, _, data := openBackup(t, c.SiteManager, id, "")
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
				if p := n.page(t, now); len(p.Keys) != 0 {
					t.Errorf("%s: shown: %+v", when, p.Keys)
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

			// Root writes a line for this server. It works, also after the upgrade
			// and after another line was used.
			fresh, idle := ciTestKey(t), ciTestKey(t)
			for _, k := range []sshkeys.Key{fresh, fresh, idle} {
				g, err := n.BindCI(s.Domain, "public", k.Fingerprint)
				must(t, err)
				n.appendLine(t, oldLineOf(g, k))
			}
			_, err = n.DeployCI(ctx, oldGrant(s, "public", fresh), ciImage("d"), s.Revision)
			must(t, err)
			// A site that is new here never had an earlier line.
			later, elsewhere := n.online(t, "later.example.com", "public"), ciTestKey(t)
			_, err = n.DeployCI(ctx, oldGrant(later, "public", elsewhere), ciImage("b"), 1)
			must(t, err)
			for v := schema + 1; v <= 34; v++ {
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
