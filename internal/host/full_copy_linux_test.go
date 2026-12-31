// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"os"
	"testing"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/wordpress"
)

// TestFullCopy copies a WordPress site with a real MySQL while it runs.
func TestFullCopy(t *testing.T) {
	requireLab(t, site.MySQL)
	x, _ := wordpressSetupLab(t)
	x.tools.database = nil
	form := x.wordpressForm(t, management.WooCommerce, func(f *management.Setup) { f.WordPress.Mode = wordpress.Standard })
	const id = "44444444-4444-4444-8444-444444444444"
	if _, out := x.run(t, id, "setup", form); out.State != agent.Success {
		t.Fatal(out)
	}
	prod := x.made(t, id)
	askDatabase(t, prod.Database, "CREATE TABLE wp_options(option_name varchar(191) PRIMARY KEY, option_value longtext);INSERT INTO wp_options VALUES('home','https://shop.test:8443'),('admin_email','ama@example.test')")
	plugins := x.keptPath(prod, site.Folder{Path: "wp-content/plugins", Kept: true})
	must(t, os.MkdirAll(plugins+"/tea", 0755))
	must(t, os.WriteFile(plugins+"/tea/tea.php", []byte("<?php // tea"), 0644))
	must(t, os.WriteFile(plugins+"/tea/secret", []byte("of root"), 0600))

	in := management.Selection{StageDomain: filesStage}
	prod = applyDeployment(t, x.SiteManager, prod, "stage-prepare", in)
	facts, err := x.ManagementStaging(t.Context(), prod.ID)
	must(t, err)
	in.Baseline, in.Full = facts.BaselineID, true
	prod = applyDeployment(t, x.SiteManager, prod, "stage-seed", in)
	st, err := x.recorded(filesStage)
	must(t, err)
	if st.Database.ID == prod.Database.ID || askDatabase(t, st.Database, "SELECT option_value FROM wp_options WHERE option_name='admin_email'") != "ama@example.test" {
		t.Fatal("no copy of the data")
	}
	if b := read(t, x.keptPath(st, site.Folder{Path: "wp-content/plugins", Kept: true})+"/tea/tea.php"); string(b) != "<?php // tea" {
		t.Fatalf("%q", b)
	}
	if _, err = os.Lstat(x.keptPath(st, site.Folder{Path: "wp-content/plugins", Kept: true}) + "/tea/secret"); !os.IsNotExist(err) {
		t.Fatal("copied what the site cannot read", err)
	}
	if v := x.setupHost.saved(t, st)[wordpress.KeyVariable]; len(v.Value) != 64 || v.Value == x.setupHost.saved(t, prod)[wordpress.KeyVariable].Value {
		t.Fatal("no key of its own")
	}
	// Each of the two works only on its own data, and the copy can make tables.
	for s, other := range map[*site.Site]site.Site{&prod: st, &st: prod} {
		for _, l := range (&severalDatabases{}).logins(t, x.SiteManager, *s) {
			if !canOpen(t, l.d, l.name, l.password) || canOpen(t, other.Database, l.name, l.password) {
				t.Error("wrong access of", l.name)
			}
		}
	}
	askDatabase(t, st.Database, "UPDATE wp_options SET option_value='copy'")
	if askDatabase(t, prod.Database, "SELECT COUNT(*) FROM wp_options WHERE option_value='copy'") != "0" {
		t.Fatal("changed the original")
	}
	st = applyDeployment(t, x.SiteManager, st, "stage-launch", liveVersion(prod))
	if own := site.PreviewURL(st.GuardedHost()); !st.Candidate.Open() || x.docker.wp.home != own {
		t.Fatal(x.docker.wp.home, own)
	}
	if left, _ := os.ReadDir(x.host.data); len(left) > 0 {
		for _, e := range left {
			if len(e.Name()) > 6 && e.Name()[:6] == ".seed-" {
				t.Error("left", e.Name())
			}
		}
	}
}
