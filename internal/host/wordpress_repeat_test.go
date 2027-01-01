// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

// The database holds something that no installation of ours wrote.
func TestWordPressDatabaseInUse(t *testing.T) {
	x, _ := wordpressSetupLab(t)
	x.docker.status = databaseInUse
	id := uuid.NewString()
	if _, out := x.run(t, id, "setup", x.wordpressForm(t, management.WordPress, nil)); out != (agent.Result{State: agent.Failed, Info: "database_not_empty"}) {
		t.Fatal(out)
	}
	if s := x.made(t, id); s.Revision != 0 {
		t.Fatal("online with somebody's data")
	}
}

// Killed in the middle of the installation, Keelstead goes on with the same site.
func TestWordPressSetupCrash(t *testing.T) {
	x, _ := wordpressSetupLab(t)
	id := uuid.NewString()
	_, j, r := x.review(t, id, "setup", x.wordpressForm(t, management.WordPress, nil))
	x.docker.migrated = func() error { panic("killed") }
	func() {
		defer func() {
			if recover() != "killed" {
				t.Fatal("not killed")
			}
		}()
		x.Execute(t.Context(), j, r, func() bool { return true })
	}()
	x.docker.migrated = nil
	if out := x.Recover(j); out != (agent.Result{State: agent.Failed, Info: "setup_interrupted"}) {
		t.Fatal(out)
	}
	p, _, _ := x.review(t, id, "setup-continue", nil)
	if !p.MissingAdmin || p.Stages[0] != "wordpress" {
		t.Fatalf("%+v", p)
	}
	again := &management.Setup{WordPress: &management.SetupWordPress{Password: administratorPassword}}
	if _, out := x.run(t, id, "setup-continue", again); out.State != agent.Success {
		t.Fatal(out)
	}
	x.nowhere(t, administratorPassword)
}

// An older inventory cannot record WordPress, so it takes no backup with one. The
// lab with a real MySQL restores one completely.
func TestRestoreWordPressNeedsInventory(t *testing.T) {
	x, _ := wordpressSetupLab(t)
	form := x.wordpressForm(t, management.WooCommerce, nil)
	id := uuid.NewString()
	if _, out := x.run(t, id, "setup", form); out.State != agent.Success {
		t.Fatal(out)
	}
	r, _, data := openBackup(t, x.SiteManager, x.key, x.made(t, id).Domain)
	if bytes.Contains(data, []byte(administratorPassword)) {
		t.Fatal("the backup holds the password")
	}
	path := filepath.Join(t.TempDir(), "site.tar")
	must(t, os.WriteFile(path, data, 0600))
	target, _, _ := deploymentLabKey(t, 38)
	target.connect, target.tools = x.connect, x.tools
	if _, err := target.RestoreSite(t.Context(), r.ID, path, "copy.test", "", bytes.NewReader(read(t, x.host.key()))); !errors.Is(err, site.AppsUpgrade) {
		t.Fatal(err)
	}
}
