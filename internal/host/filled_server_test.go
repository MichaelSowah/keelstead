// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/activity"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/vault"
)

// siteRows prints the rows of every table that names a site, by table.
func siteRows(t *testing.T, path, id string) map[string][]string {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro")
	must(t, err)
	defer db.Close()
	list := func(query string, args ...any) (out []string) {
		t.Helper()
		rows, err := db.Query(query, args...)
		must(t, err)
		defer rows.Close()
		names, err := rows.Columns()
		must(t, err)
		for rows.Next() {
			row, into := make([]any, len(names)), make([]any, len(names))
			for i := range row {
				into[i] = &row[i]
			}
			must(t, rows.Scan(into...))
			out = append(out, strings.TrimSpace(fmt.Sprintln(row...)))
		}
		must(t, rows.Err())
		return out
	}
	found := map[string][]string{}
	for _, name := range list("SELECT name FROM sqlite_schema WHERE type='table' ORDER BY name") {
		var where []string
		for _, column := range list("SELECT name FROM pragma_table_info(?)", name) {
			if column == "site_id" || column == "environment_id" || column == "site" {
				where = append(where, column+"=?1")
			}
		}
		if len(where) == 0 {
			continue
		}
		if rows := list("SELECT * FROM "+name+" WHERE "+strings.Join(where, " OR "), id); len(rows) > 0 {
			slices.Sort(rows)
			found[name] = rows
		}
	}
	return found
}

// What a site can have since v0.4.4, in the inventory and beside it. Schedules
// and trash stay behind when a server is restored.
var (
	typeRows       = []string{"node_clients", "go_clients", "package_groups", "image_sites", "proxy_sites", "site_news", "site_checks", "disk_limits"}
	protectionRows = []string{"backup_schedules", "sftp_accounts", "trash", "visitor_names"}

	addedRows    = []string{"certificate_names", "certificates", "command_sets", "command_steps", "cron_jobs", "cron_pauses", "release_commands", "route_edits", "routing_versions", "shown_commands", "site_names", "site_routing"}
	activityRows = []string{"drafts", "outputs", "runs"}
)

func deployedImage(t *testing.T, m SiteManager, domain, image string, revision int64) site.Site {
	t.Helper()
	c, err := m.Launch(t.Context(), domain, image, revision)
	must(t, err)
	must(t, m.Activate(t.Context(), domain, c.ID, "local", revision))
	s, err := m.recorded(domain)
	must(t, err)
	return s
}

// fill gives a site everything that v0.4.4 can save about it.
func fill(t *testing.T, m SiteManager, lab *routeLab, s site.Site) site.Site {
	t.Helper()
	www := "www." + s.Domain
	s = lab.done(t, m, s, management.AddNames, named("serve", www))
	s = lab.done(t, m, s, management.InstallCertificate, entered(t, s.Domain, www))
	for _, from := range []string{"/one", "/two"} {
		state, err := m.ManagementRouting(t.Context(), s.ID)
		must(t, err)
		next := state.Document
		next.Rules = []management.RoutingRule{{Type: "Redirect", Path: from, Dest: "/new", Code: "301"}}
		draft, err := save(t, m, s.ID, state.Draft.Number, next)
		must(t, err)
		s = applyDeployment(t, m, s, management.RoutingApply, management.Selection{RoutingDraft: draft.Number})
	}
	open, err := m.ManagementRouting(t.Context(), s.ID)
	must(t, err)
	next := open.Document
	next.Rules = nil
	_, err = save(t, m, s.ID, open.Draft.Number, next)
	must(t, err)

	var step, job string
	must(t, m.writeSite(s.Domain, func(db *inventory.Store, s site.Site) (err error) {
		if _, err = db.SaveCommands(s, site.CommandSet{Commands: []site.Command{{Text: "php cache:clear", Limit: 5}}}, 0); err != nil {
			return err
		}
		job, err = db.SaveCron(s, inventory.CronJob{Name: "Reports", Schedule: "0 3 * * *", Command: site.Command{Text: reportLine, Limit: 60}, Enabled: true})
		return err
	}))
	c, err := m.Launch(t.Context(), s.Domain, s.Active.Image, s.Revision)
	must(t, err)
	must(t, m.writeSite(s.Domain, func(db *inventory.Store, s site.Site) error {
		set, err := db.Commands(s.ID)
		if err != nil {
			return err
		}
		version, err := db.NewVersion(s, c.ID, set, nil)
		if err != nil {
			return err
		}
		if step, err = db.BeginStep(version, 1); err != nil {
			return err
		}
		return db.FinishStep(step, inventory.StepOK, 0)
	}))
	must(t, m.Activate(t.Context(), s.Domain, c.ID, "local", s.Revision))
	labSQL(t, m, "INSERT INTO shown_commands(generation,environment_id) VALUES('"+uuid.NewString()+"','"+s.ID+"')")
	labSQL(t, m, "INSERT INTO cron_pauses(site_id,source,holder) VALUES('"+s.ID+"','operator','"+uuid.NewString()+"')")
	must(t, m.host.withActivity(func(a *activity.Store) error {
		run := activity.Run{ID: uuid.NewString(), Job: job, Site: s.ID, Due: minute0}
		must(t, a.BeginRun(run))
		must(t, a.EndRun(run.ID, "ok", "", 0, time.Now()))
		must(t, a.SaveOutput(step, s.ID, activity.Output{Body: []byte("cleared")}, time.Now()))
		return a.SaveOutput(run.ID, s.ID, activity.Output{Body: []byte("sent")}, time.Now())
	}))
	protect(t, m, s)
	labSQL(t, m, "INSERT INTO node_clients(site_id) VALUES('"+s.ID+"')")
	labSQL(t, m, "INSERT INTO go_clients(site_id) VALUES('"+s.ID+"')")
	labSQL(t, m, "INSERT INTO package_groups(site_id,names) VALUES('"+s.ID+"','[\"web\"]')")
	labSQL(t, m, `INSERT INTO release_start(job_id,command) VALUES('`+c.ID+`','["node","server.js"]')`)
	// No real site has all of these. Each of them has to come and go with it.
	labSQL(t, m, `INSERT INTO release_wordpress(job_id,version,mode,parts) VALUES('`+c.ID+`','7.2','managed','[{"name":"shop"}]')`)
	labSQL(t, m, "INSERT INTO image_sites(site_id,overlap,clients) VALUES('"+s.ID+"',0,1)")
	labSQL(t, m, `INSERT INTO release_image(job_id,folders) VALUES('`+c.ID+`','["/data"]')`)
	labSQL(t, m, "INSERT INTO proxy_sites(site_id) VALUES('"+s.ID+"')")
	labSQL(t, m, "INSERT INTO release_proxy(job_id,keep_host) VALUES('"+c.ID+"',1)")
	labSQL(t, m, `INSERT INTO site_news(site_id,found) VALUES('`+s.ID+`','{}')`)
	labSQL(t, m, "INSERT INTO site_checks(site_id,minutes) VALUES('"+s.ID+"',15)")
	labSQL(t, m, "INSERT INTO disk_limits(site_id,bytes) VALUES('"+s.ID+"',1000000)")
	s, err = m.recorded(s.Domain)
	must(t, err)
	return s
}

const visitorHash = "$2a$hash"

// protect gives a site one row in every table of schema 35. The account has the
// first part of the name of the site.
func protect(t *testing.T, m SiteManager, s site.Site) {
	t.Helper()
	account, _, _ := strings.Cut(s.Domain, ".")
	key := read(t, m.host.key())
	scope := vault.Scope{Site: s.ID, Environment: s.EnvironmentName, Name: "visitor/client"}
	hash, err := vault.SealVersion(key, scope, []byte(visitorHash), m.host.keyVersion())
	must(t, err)
	db, err := sql.Open("sqlite", m.host.database())
	must(t, err)
	defer db.Close()
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{"INSERT INTO secrets VALUES(?,?,?,?,?,?)", []any{scope.Site, scope.Environment, scope.Name, hash.Version, hash.Nonce, hash.Ciphertext}},
		{"INSERT INTO visitor_names(site_id,name) VALUES(?,'client')", []any{s.ID}},
		{"INSERT INTO sftp_accounts(name,site_id,uid,public_key,enabled) SELECT ?,?,2000+count(*),'ssh-ed25519 AAAA',1 FROM sftp_accounts", []any{account, s.ID}},
		{"INSERT INTO backup_schedules(id,site_id,kind,keep_days) VALUES(?,?,'hourly',7)", []any{uuid.NewString(), s.ID}},
		{"INSERT INTO trash(id,site_id,place,path,directory,size,reason,state) VALUES(?,?,'',x'610aff',0,3,'deleted','kept')", []any{uuid.NewString(), s.ID}},
	} {
		if _, err = db.Exec(q.sql, q.args...); err != nil {
			t.Fatal(err, q.sql)
		}
	}
}

func acceptNetworks(t *testing.T, m SiteManager, list []netip.Prefix) {
	t.Helper()
	must(t, m.withInventory(true, func(db *inventory.Store, _ inventory.Server) error {
		return db.AcceptCloudflareNetworks(list)
	}))
}

func openVisitor(t *testing.T, m SiteManager, s site.Site) string {
	t.Helper()
	var hash []byte
	must(t, m.withInventory(false, func(db *inventory.Store, _ inventory.Server) (err error) {
		hash, err = db.Secret(read(t, m.host.key()), vault.Scope{Site: s.ID, Environment: s.EnvironmentName, Name: "visitor/client"})
		return err
	}))
	return string(hash)
}

func (m SiteManager) filled(t *testing.T, id string) (inv, act map[string][]string) {
	t.Helper()
	inv, act = siteRows(t, m.host.database(), id), siteRows(t, m.host.activity(), id)
	if got := slices.Collect(maps.Keys(act)); len(got) != len(activityRows) {
		t.Fatal("not filled", got)
	}
	for _, name := range slices.Concat(addedRows, protectionRows, typeRows) {
		if len(inv[name]) == 0 {
			t.Fatal("not filled", name)
		}
	}
	if !strings.Contains(strings.Join(inv["secrets"], "\n"), "certificate/") {
		t.Fatal("no key of a certificate")
	}
	return inv, act
}

// filledCopy restores a filled site under another name. It has everything, but
// nothing of it works before somebody approves it. An SFTP account whose name is
// taken here is left out.
func (m SiteManager) filledCopy(t *testing.T, from SiteManager, receipt, path string, original site.Site, taken string) {
	t.Helper()
	before := siteRows(t, m.host.database(), original.ID)
	var plan ImportPlan
	var err error
	for range 2 {
		plan, err = m.RestoreSite(t.Context(), receipt, path, "copy.test", plan.Confirmation, bytes.NewReader(read(t, from.host.key())))
		must(t, err)
	}
	s, err := m.recorded("copy.test")
	must(t, err)
	if s.ID == original.ID || s.Route == nil || len(s.Route.Names)+len(s.Route.Certificates) != 0 || !reflect.DeepEqual(s.Route.Rules, original.Route.Rules) {
		t.Fatalf("%+v", s.Route)
	}
	if w := m.waitingNames(t, s); len(w.Names) != 1 || len(w.Certificates) != 1 {
		t.Fatalf("%+v", w)
	}
	rows, accounts := siteRows(t, m.host.database(), s.ID), 1
	if taken != "" {
		accounts = 0
	}
	if strings.Join(plan.Accounts, " ") != taken || len(rows["sftp_accounts"]) != accounts || openVisitor(t, m, s) != visitorHash || len(rows["backup_schedules"])+len(rows["trash"]) != 0 {
		t.Fatal(plan.Accounts, rows)
	}
	if page, err := m.ManagementSFTP(t.Context(), s.ID); err != nil || strings.Join(page.LeftOut, " ") != taken {
		t.Fatal(page, err)
	}
	commands, err := m.ManagementCommands(t.Context(), s.ID)
	must(t, err)
	if commands.Approved || len(commands.Commands) != 1 {
		t.Fatalf("%+v", commands)
	}
	must(t, m.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
		jobs, err := db.CronJobs(s.ID)
		if len(jobs) != 1 || jobs[0].Enabled || jobs[0].Approved {
			t.Fatalf("%+v", jobs)
		}
		return err
	}))
	if after := siteRows(t, m.host.database(), original.ID); !reflect.DeepEqual(after, before) {
		t.Errorf("the original changed:\n%v\n%v", before, after)
	}
}

// A server with sites from v0.4.2 takes every upgrade and loses nothing. With
// everything that v0.4.4 adds, a backup of it opens on another server. A site
// that is removed for good leaves nothing behind, and its neighbor stays as it is.
func TestFilledServer(t *testing.T) {
	ownFolders(t)
	h := setupHostLab(t, 30)
	cronLabOn(t, h, site.Site{})
	m, key := h.SiteManager, h.key
	m.tools.points = func(context.Context, string) (string, error) { return "here", nil }
	long := nameWait
	nameWait = 500 * time.Millisecond
	t.Cleanup(func() { nameWait = long })
	lab := &routeLab{testRoutes: m.router.(*testRoutes)}
	m.router = &draftLab{routeLab: lab}
	shop := liveSite(t, m, "shop.test")
	// Two sites with the same image share its record, which keeps both.
	_, err := m.Create(site.Spec{Domain: "near.test", Type: "docker", Health: "/up", Port: 8080})
	must(t, err)
	must(t, m.Authorize("near.test", stageRepo))
	near := deployedImage(t, m, "near.test", stageRepo+"@"+secondDigest, 0)
	_, err = m.ChangeSettings(shop.Domain, map[string]site.Setting{"API_KEY": {Secret: true, Value: "from v0.4.2"}})
	must(t, err)
	shop = deployedImage(t, m, shop.Domain, sourceImage, 1)

	old := map[string]map[string][]string{shop.ID: siteRows(t, m.host.database(), shop.ID), near.ID: siteRows(t, m.host.database(), near.ID)}
	a, stop := labAgent(t, m)
	a.call("pause", "", nil)
	stop()
	for _, schema := range []int{31, 32, 33, 34, 35, 36, 37, 38, 39, 40} {
		r, _, _ := openBackup(t, m, key, "")
		must(t, upgradeInventory(t, t.Context(), m, schema, r.ID))
		for id, before := range old {
			now := siteRows(t, m.host.database(), id)
			for name, rows := range before {
				if !slices.Equal(now[name], rows) {
					t.Errorf("schema %d changed %s:\n%s\n%s", schema, name, rows, now[name])
				}
			}
		}
		must(t, m.RecoverInventory(t.Context(), io.Discard))
	}

	shop, near = fill(t, m, lab, shop), fill(t, m, lab, near)
	inv, _ := m.filled(t, shop.ID)
	// Only a PHP site can be WordPress.
	blog, err := m.Create(site.Spec{Domain: "blog.test", Type: "php", Health: "/", Port: 8080})
	must(t, err)
	labSQL(t, m, "INSERT INTO wordpress(site_id,mode,network,updates,administrator) VALUES('"+blog.ID+"','managed',0,1,'owner')")
	blog, err = m.recorded(blog.Domain)
	must(t, err)
	if blog.WordPress != (site.WordPress{Mode: "managed", Updates: true, Administrator: "owner"}) {
		t.Fatalf("%+v", blog.WordPress)
	}
	accepted := []netip.Prefix{netip.MustParsePrefix("103.21.244.0/22"), netip.MustParsePrefix("2400:cb00::/32")}
	acceptNetworks(t, m, accepted)
	r, _, data := openBackup(t, m, key, "")
	target, run := restoreFixture(t, m, r.ID, data)
	plan, err := run("")
	must(t, err)
	_, err = run(plan.Confirmation)
	must(t, err)
	restored := siteRows(t, target.host.database(), shop.ID)
	for _, name := range addedRows {
		// A pause stays behind: the jobs come back off anyway.
		if name != "cron_pauses" && len(restored[name]) != len(inv[name]) {
			t.Errorf("%s: %d rows restored of %d", name, len(restored[name]), len(inv[name]))
		}
	}
	for _, name := range typeRows {
		if len(restored[name]) != 1 {
			t.Error("a restored server lost", name)
		}
	}
	if len(siteRows(t, target.host.database(), blog.ID)["wordpress"]) != 1 {
		t.Error("a restored server lost its WordPress")
	}
	if len(restored["visitor_names"]) != 1 || len(restored["sftp_accounts"]) != 1 || len(restored["backup_schedules"])+len(restored["trash"]) != 0 || openVisitor(t, target, shop) != visitorHash {
		t.Error("restored protection:", restored)
	}
	must(t, target.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
		// The restored server renders the same Caddyfile.
		list, err := db.CloudflareNetworks()
		if err != nil || !slices.Equal(list.Networks, accepted) {
			t.Error("networks of Cloudflare:", list, err)
		}
		s, err := db.ActiveEnvironment(t.Context(), shop.ID)
		if err != nil {
			return err
		}
		pair, err := db.OpenCertificate(s, shop.Route.Certificates[0], read(t, target.host.key()))
		pair.Clear()
		return err
	}))

	// The same site alone, beside the restored one and on an empty server.
	one, _, data := openBackup(t, m, key, shop.Domain)
	path := filepath.Join(t.TempDir(), "site.tar")
	must(t, os.WriteFile(path, data, 0600))
	empty, _, _ := deploymentLabKey(t, 40)
	empty.connect = m.connect
	for account, server := range map[string]SiteManager{"shop": target, "": empty} {
		server.filledCopy(t, m, one.ID, path, shop, account)
	}
	older, _, _ := deploymentLabKey(t, 34)
	older.connect = m.connect
	if _, err = older.RestoreSite(t.Context(), one.ID, path, "copy.test", "", bytes.NewReader(read(t, m.host.key()))); !errors.Is(err, site.ImageUpgrade) || !strings.Contains(err.Error(), "--to=35 first") {
		t.Fatal(err)
	}

	must(t, m.Delete(t.Context(), shop.Domain, Confirmation(shop)))
	must(t, m.Delete(t.Context(), blog.Domain, Confirmation(blog)))
	x := crashPurger(m)
	r, _, _ = openBackup(t, m, key, "")
	nearInv, nearAct := m.filled(t, near.ID)
	check, err := x.check(t.Context(), shop.ID, r.ID)
	must(t, err)
	state, err := x.confirm(t.Context(), shop.ID, check.Token, approvePurge)
	must(t, err)
	if state.Finished == "" {
		t.Fatal(state)
	}
	check, err = x.check(t.Context(), blog.ID, r.ID)
	must(t, err)
	state, err = x.confirm(t.Context(), blog.ID, check.Token, approvePurge)
	must(t, err)
	if state.Finished == "" || len(siteRows(t, m.host.database(), blog.ID)["wordpress"]) != 0 {
		t.Fatal(state)
	}
	left := siteRows(t, m.host.database(), shop.ID)
	for name := range inv {
		if len(left[name]) != 0 {
			t.Errorf("%s keeps %s", name, left[name])
		}
	}
	if gone := siteRows(t, m.host.activity(), shop.ID); len(gone) != 0 {
		t.Error("left beside the inventory:", gone)
	}
	afterInv, afterAct := siteRows(t, m.host.database(), near.ID), siteRows(t, m.host.activity(), near.ID)
	if !reflect.DeepEqual(afterInv, nearInv) || !reflect.DeepEqual(afterAct, nearAct) {
		t.Errorf("the neighbor changed:\n%v\n%v\n%v\n%v", nearInv, afterInv, nearAct, afterAct)
	}
	if again, err := m.recorded(near.Domain); err != nil || !again.Equal(near) {
		t.Fatal(again, err)
	}
}
