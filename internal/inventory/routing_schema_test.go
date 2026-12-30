// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"database/sql"
	"fmt"
	"os"
	"os/exec"
	"reflect"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/inspect"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/testutil"
	"github.com/keelstead/keelstead/internal/vault"
)

var routingTables = []string{"site_names", "route_edits", "certificates", "certificate_names", "routing_versions", "site_routing",
	"command_sets", "release_commands", "command_steps", "cron_jobs", "cron_pauses", "shown_commands"}

// before32 is the last inventory that exists before this upgrade.
func before32(t *testing.T) (*Store, string, site.Site) {
	t.Helper()
	s, path, old := setupFixture(t, 30)
	workerCheck(t, s.UpgradeServingSchema(t.Context(), uuid.NewString()))
	checkNodeVersion(t, s.db, 31)
	return s, path, old
}

func TestRoutingUpgrade(t *testing.T) {
	s, path, old := before32(t)
	shop := earlierSite(t, s, old.ServerID, "shop.test")
	before := inventoryRows(t, s.db)
	archive := uuid.NewString()
	workerCheck(t, s.UpgradeRoutingSchema(t.Context(), archive))
	checkNodeVersion(t, s.db, 32)
	after := inventoryRows(t, s.db)
	for name, rows := range before.tables {
		if name == "purge_audit" {
			if n := len(after.tables[name]); n != len(rows)+1 || !reflect.DeepEqual(rows, after.tables[name][:n-1]) {
				t.Fatal("audit history changed")
			}
			continue
		}
		if !reflect.DeepEqual(rows, after.tables[name]) {
			t.Fatal(name)
		}
	}
	for key, ddl := range before.objects {
		if after.objects[key] != ddl {
			t.Fatal(key)
		}
	}
	if len(after.tables) != len(before.tables)+len(routingTables) {
		t.Fatal("unexpected tables", len(after.tables)-len(before.tables))
	}
	for _, name := range routingTables {
		if rows, ok := after.tables[name]; !ok || len(rows) != 0 {
			t.Fatal("missing or backfilled", name)
		}
	}
	workerCheck(t, s.UpgradeRoutingSchema(t.Context(), ""))
	if !reflect.DeepEqual(after, inventoryRows(t, s.db)) {
		t.Fatal("repeat changed inventory")
	}
	if err := s.UpgradeDatabasesSchema(t.Context(), archive); err == nil || !reflect.DeepEqual(after, inventoryRows(t, s.db)) {
		t.Fatal("implicit downgrade", err)
	}
	if got, err := s.Site("shop.test"); err != nil || !got.Equal(shop) {
		t.Fatal("a site changed", err)
	}
	workerCheck(t, s.Close())
	db, err := Open(path, true)
	workerCheck(t, err)
	defer db.Close()
	_, err = retirementSchema(t.Context(), inspect.Queries(db.db), 32)
	workerCheck(t, err)
	t.Run("preview", func(t *testing.T) {
		testutil.RequireInspector(t)
		_, err := PreviewRetired(t.Context(), path, old.ID)
		workerCheck(t, err)
	})
}

// The same with an inventory in which everything of schema 31 is in use, and
// then with both releases side by side in one site.
func TestRoutingUpgradeKeepsServing(t *testing.T) {
	s, _, old := before32(t)
	key := hostKey(t, s)
	shop, other := approvedSite(t, s, old.ServerID, "shop.test"), approvedSite(t, s, old.ServerID, "other.test")
	job := servedRelease(t, s, shop.ID, 3000)
	servedRelease(t, s, other.ID, 4000)
	login := saveCredential(t, s, key, "ghcr.io", "a private token")
	before := inventoryRows(t, s.db)
	workerCheck(t, s.UpgradeRoutingSchema(t.Context(), uuid.NewString()))
	after := inventoryRows(t, s.db)
	for _, name := range append([]string{"secrets", "sites", "candidates", "releases"}, servingTables...) {
		if len(before.tables[name]) == 0 || !reflect.DeepEqual(before.tables[name], after.tables[name]) {
			t.Fatal(name, len(before.tables[name]))
		}
	}
	fillRouting(t, s, shop, "www.shop.test")
	fillRouting(t, s, other, "www.other.test")
	records, err := s.BackupRecords(t.Context(), shop)
	workerCheck(t, err)
	if rows := records["release_serving"]; len(rows) != 1 || rows[0]["job_id"] != job || len(records["site_limits"]) != 1 || len(records["site_names"]) != 1 || len(records["cron_jobs"]) != 1 || records["credentials"] != nil {
		t.Fatal(records)
	}

	// Another server: the login moves to the new key, and no job goes on.
	src, err := s.Server()
	workerCheck(t, err)
	target, next := src, vault.Generate()
	target.ID, target.Job = uuid.NewString(), uuid.NewString()
	workerCheck(t, s.Rebind(target, 1, key, next, uuid.NewString()))
	token, err := s.Secret(next, CredentialScope(login))
	if err != nil || string(token) != "a private token" {
		t.Fatal("lost the login", err)
	}
	if jobs, err := s.CronJobs(shop.ID); err != nil || len(jobs) != 1 || jobs[0].Enabled || jobs[0].Approved {
		t.Fatal(jobs, err)
	}

	tx, err := s.db.Begin()
	workerCheck(t, err)
	defer tx.Rollback()
	workerCheck(t, retirePayload(t.Context(), tx, shop.ID))
	for _, name := range routingTables {
		if name == "cron_pauses" {
			continue // The restore ended them.
		}
		if mine, others := countRouting(t, tx, name, shop.ID), countRouting(t, tx, name, other.ID); mine != 0 || others != 1 {
			t.Error(name, mine, others)
		}
	}
	var serving, limits, credentials int
	workerCheck(t, tx.QueryRow("SELECT (SELECT count(*) FROM release_serving),(SELECT count(*) FROM site_limits),(SELECT count(*) FROM credentials)").Scan(&serving, &limits, &credentials))
	if serving != 1 || limits != 1 || credentials != 1 {
		t.Fatal(serving, limits, credentials)
	}
}

func TestRoutingUpgradeRefusals(t *testing.T) {
	for mode, q := range map[string]string{
		"wrong layout": "ALTER TABLE private_sites ADD COLUMN experimental TEXT",
		"foreign keys": "PRAGMA foreign_keys=OFF",
		"newer":        fmt.Sprintf("PRAGMA user_version=%d", RoutingSchemaVersion+1),
		"only number":  "PRAGMA user_version=32",
		"unfinished":   "UPDATE jobs SET finished_at=NULL",
		"old":          "PRAGMA user_version=30",
		"no archive":   "",
	} {
		t.Run(mode, func(t *testing.T) {
			s, _, _ := before32(t)
			archive := uuid.NewString()
			if mode == "no archive" {
				archive = ""
			}
			if q != "" {
				_, err := s.db.Exec(q)
				workerCheck(t, err)
			}
			before := inventoryRows(t, s.db)
			if err := s.UpgradeRoutingSchema(t.Context(), archive); err == nil || !reflect.DeepEqual(before, inventoryRows(t, s.db)) {
				t.Fatal(err)
			}
		})
	}
}

func TestRoutingUpgradeCrash(t *testing.T) {
	if path := os.Getenv("KS_TEST_ROUTING_MIGRATION"); path != "" {
		db, err := Open(path, false)
		workerCheck(t, err)
		workerCheck(t, db.upgradeAdditive(t.Context(), RoutingSchemaVersion, uuid.NewString(), func(_ *sql.Tx, phase string) error {
			if phase == os.Getenv("KS_TEST_ROUTING_PHASE") {
				return killSelf()
			}
			return nil
		}))
		t.Fatal("missed kill")
	}
	for _, point := range []string{"schema", "before commit", "after commit"} {
		t.Run(point, func(t *testing.T) {
			s, path, _ := before32(t)
			before := inventoryRows(t, s.db)
			workerCheck(t, s.Close())
			cmd := exec.Command(os.Args[0], "-test.run=^TestRoutingUpgradeCrash$")
			cmd.Env = append(os.Environ(), "KS_TEST_ROUTING_MIGRATION="+path, "KS_TEST_ROUTING_PHASE="+point)
			out, err := cmd.CombinedOutput()
			if err == nil || cmd.ProcessState.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
				t.Fatal(err, string(out))
			}
			db, err := Open(path, false)
			workerCheck(t, err)
			defer db.Close()
			if point == "after commit" {
				checkNodeVersion(t, db.db, 32)
				return
			}
			checkNodeVersion(t, db.db, 31)
			if !reflect.DeepEqual(before, inventoryRows(t, db.db)) {
				t.Fatal("partial upgrade")
			}
		})
	}
}

// rows adds test rows directly, as another version of the code could.
type rows struct {
	t *testing.T
	s *Store
}

func (r rows) add(query string, args ...any) error {
	r.t.Helper()
	_, err := r.s.db.Exec(query, args...)
	return err
}

func (r rows) must(query string, args ...any) {
	r.t.Helper()
	workerCheck(r.t, r.add(query, args...))
}

func (r rows) job(target string, open bool) string {
	r.t.Helper()
	id := uuid.NewString()
	r.must("INSERT INTO jobs(id,operation,target,step,finished_at) VALUES(?,'site.test',?,'x',CASE WHEN ? THEN NULL ELSE CURRENT_TIMESTAMP END)", id, target, open)
	return id
}

const (
	addName    = "INSERT INTO site_names(site_id,name,serves,enabled) VALUES(?,?,0,1)"
	addEdit    = "INSERT INTO route_edits(job_id,site_id,before,after,names) VALUES(?,?,'{}','{}',?)"
	addSet     = "INSERT INTO command_sets(site_id,number,job_id,commands,approved) VALUES(?,?,?,'{}',1)"
	addStep    = "INSERT INTO command_steps(version,site_id,set_number,command,database_id,state) VALUES(?,?,1,?,?,'planned')"
	addCron    = "INSERT INTO cron_jobs(id,site_id,name,schedule,command,seconds,enabled,approved) VALUES(?,?,?,'* * * * *','php cron.php',60,1,1)"
	addVersion = "INSERT INTO routing_versions(site_id,number,job_id,document) VALUES(?,?,?,'{}')"
	addCert    = "INSERT INTO certificates(id,site_id,job_id,fingerprint,issuer,covers,not_before,not_after,state) VALUES(?,?,?,?,'Test','[]','2026-01-01','2027-01-01','active')"
)

// The tables themselves give a name to one site only, so that no path through
// the code can hand it to two.
func TestNamesBelongToOneSite(t *testing.T) {
	s, _, old := setupFixture(t, 32)
	a, b := earlierSite(t, s, old.ServerID, "a.test"), earlierSite(t, s, old.ServerID, "b.test")
	r := rows{t, s}
	r.must(addName, a.ID, "www.a.test")
	r.must("INSERT INTO site_names(site_id,name,serves,enabled) VALUES(?,'waiting.test',0,0)", a.ID)
	r.must(addName, b.ID, "waiting.test") // A name that is off holds nothing.
	job := r.job(a.ID, true)
	r.must(addEdit, job, a.ID, `["wanted.test"]`)
	for name, err := range map[string]error{
		"same name on another site":     r.add(addName, b.ID, "WWW.a.test"),
		"main name of another site":     r.add(addName, a.ID, "B.test"),
		"a site's own main name":        r.add(addName, a.ID, "a.test"),
		"turned on while in use":        r.add("UPDATE site_names SET enabled=1 WHERE site_id=? AND name='waiting.test'", a.ID),
		"changed to a main name":        r.add("UPDATE site_names SET name='a.test' WHERE site_id=? AND name='waiting.test'", b.ID),
		"main name changed to a used":   r.add("UPDATE sites SET domain='www.A.test' WHERE id=?", b.ID),
		"main name changed to a wanted": r.add("UPDATE sites SET domain='Wanted.test' WHERE id=?", b.ID),
	} {
		if err == nil {
			t.Error("accepted: " + name)
		}
	}
	for _, name := range []string{"www.a.test", "wanted.test", "WANTED.test", "a.test"} {
		if taken, err := s.DomainTaken(t.Context(), name); err != nil || !taken {
			t.Error("free:", name, err)
		}
	}
	for _, name := range []string{"www.a.test", "wanted.test"} {
		if _, err := s.Register(old.ServerID, site.Spec{Type: "node", Domain: name, Port: 8080, Health: "/"}); err != site.ErrConflict {
			t.Error(name, err)
		}
		if _, err := s.db.Exec("INSERT INTO sites(id,server_id,domain,type,port,health,spa) VALUES('x',?,?,'node',1,'/',0)", old.ServerID, name); err == nil {
			t.Error("the table accepted", name)
		}
	}
	// The site that wants the name gets it, and leaves its old one behind.
	r.must("UPDATE sites SET domain='wanted.test' WHERE id=?", a.ID)
	r.must(addName, a.ID, "a.test")
	// An unfinished change no longer holds anything once it has ended.
	r.must("UPDATE route_edits SET finished=1,names='[\"later.test\"]' WHERE job_id=?", job)
	r.must("UPDATE sites SET domain='later.test' WHERE id=?", b.ID)
}

// One change of the routes is open on the server, of either kind.
func TestOneRouteChange(t *testing.T) {
	s, _, old := setupFixture(t, 32)
	a, b := earlierSite(t, s, old.ServerID, "a.test"), earlierSite(t, s, old.ServerID, "b.test")
	r := rows{t, s}
	candidate := func(id string) string {
		job := r.job(id, false)
		r.must("INSERT INTO candidates(job_id,site_id,expected_revision,image) VALUES(?,?,0,'x')", job, id)
		return job
	}
	const route = "INSERT INTO route_changes(job_id,site_id,revision,candidate_id,mode) VALUES(?,?,1,?,'local')"
	edit := r.job(a.ID, true)
	r.must(addEdit, edit, a.ID, "[]")
	if r.add(addEdit, r.job(b.ID, true), b.ID, "[]") == nil {
		t.Fatal("two open edits")
	}
	if r.add(route, r.job(b.ID, true), b.ID, candidate(b.ID)) == nil {
		t.Fatal("a deployment beside an open edit")
	}
	// A new main name is one job with both rows.
	r.must(route, edit, a.ID, candidate(a.ID))
	r.must("UPDATE route_edits SET finished=1")
	r.must("UPDATE jobs SET finished_at=CURRENT_TIMESTAMP")
	switching := r.job(b.ID, true)
	r.must(route, switching, b.ID, candidate(b.ID))
	if r.add(addEdit, r.job(a.ID, true), a.ID, "[]") == nil {
		t.Fatal("an edit beside an open deployment")
	}
	r.must(addEdit, switching, b.ID, "[]")
}

func TestCommandTablesRefuse(t *testing.T) {
	s, _, old := setupFixture(t, 32)
	a := earlierSite(t, s, old.ServerID, "a.test")
	r := rows{t, s}
	r.must(addSet, a.ID, 1, r.job(a.ID, false))
	version, database := uuid.NewString(), uuid.NewString()
	r.must(addStep, version, a.ID, 0, database)
	r.must(addStep, version, a.ID, 1, database)
	r.must(addStep, version, a.ID, 0, "")
	r.must(addStep, uuid.NewString(), a.ID, 0, database) // Try again is a new version.
	r.must(addCron, uuid.NewString(), a.ID, "nightly")
	r.must(addVersion, a.ID, 1, r.job(a.ID, false))
	r.must("INSERT INTO site_routing(site_id,active) VALUES(?,1)", a.ID)
	set := func(change string) error {
		return r.add("UPDATE command_steps SET "+change+" WHERE version=? AND command=0 AND database_id=?", version, database)
	}
	for name, err := range map[string]error{
		"the same command twice":      r.add(addStep, version, a.ID, 0, database),
		"a command of no set":         r.add("INSERT INTO command_steps(version,site_id,set_number,command,database_id,state) VALUES(?,?,2,0,'','planned')", uuid.NewString(), a.ID),
		"an eleventh deploy command":  r.add(addStep, version, a.ID, 11, database),
		"started without a job":       set("state='started',started_at='t'"),
		"finished without a time":     set("state='ok',exit_code=0,started_at='t',job_id=(SELECT id FROM jobs LIMIT 1)"),
		"ok with an error":            set("state='ok',exit_code=1,started_at='t',finished_at='t',job_id=(SELECT id FROM jobs LIMIT 1)"),
		"an unknown state":            set("state='paused'"),
		"a second job, same name":     r.add(addCron, uuid.NewString(), a.ID, "nightly"),
		"a job for longer than a day": r.add("UPDATE cron_jobs SET seconds=86401"),
		"on without approval":         r.add("UPDATE cron_jobs SET approved=0"),
		"a long command":              r.add("UPDATE cron_jobs SET command=?", strings.Repeat("é", 2049)),
		"a missing routing version":   r.add("UPDATE site_routing SET active=2"),
		"an unknown redirect":         r.add("UPDATE site_routing SET redirect_code=303"),
		"a large document":            r.add("UPDATE routing_versions SET document=?", strings.Repeat("x", 64<<10+1)),
		"a pause without an owner":    r.add("INSERT INTO cron_pauses(site_id,source,holder) VALUES(?,'change','')", a.ID),
	} {
		if err == nil {
			t.Error("accepted: " + name)
		}
	}
	workerCheck(t, set("state='started',started_at='t',job_id=(SELECT id FROM jobs LIMIT 1)"))
	workerCheck(t, set("state='unknown',finished_at='t'"))
}

// fillRouting gives a site one row in each table.
func fillRouting(t *testing.T, s *Store, item site.Site, name string) {
	t.Helper()
	r := rows{t, s}
	job, cert := r.job(item.ID, false), uuid.NewString()
	r.must(addName, item.ID, name)
	r.must(addEdit, job, item.ID, "[]")
	r.must("UPDATE route_edits SET finished=1")
	r.must(addCert, cert, item.ID, job, strings.Repeat("a", 64))
	r.must("INSERT INTO certificate_names(site_id,name,certificate_id) VALUES(?,?,?)", item.ID, name, cert)
	r.must(addVersion, item.ID, 1, job)
	r.must("INSERT INTO site_routing(site_id,active) VALUES(?,1)", item.ID)
	r.must(addSet, item.ID, 1, job)
	version := r.job(item.ID, false)
	r.must("INSERT INTO candidates(job_id,site_id,expected_revision,image) VALUES(?,?,0,'x')", version, item.ID)
	r.must("INSERT INTO release_commands(job_id,version,site_id,set_number) VALUES(?1,?1,?2,1)", version, item.ID)
	r.must(addStep, version, item.ID, 0, "")
	r.must(addCron, uuid.NewString(), item.ID, "nightly")
	r.must("INSERT INTO cron_pauses(site_id,source,holder) VALUES(?,'operator',?)", item.ID, job)
	r.must("INSERT INTO shown_commands(generation,environment_id) VALUES(?,?)", uuid.NewString(), item.ID)
}

func countRouting(t *testing.T, db rowReader, table, id string) (n int) {
	t.Helper()
	column := "site_id"
	if table == "shown_commands" {
		column = "environment_id"
	}
	workerCheck(t, db.QueryRow("SELECT count(*) FROM "+table+" WHERE "+column+"=?", id).Scan(&n))
	return n
}

// A permanent removal takes every row of its own site and none of another.
func TestRoutingTablesPurge(t *testing.T) {
	s, _, old := setupFixture(t, 32)
	other := earlierSite(t, s, old.ServerID, "other.test")
	fillRouting(t, s, old, "gone.test")
	fillRouting(t, s, other, "kept.test")
	tx, err := s.db.Begin()
	workerCheck(t, err)
	defer tx.Rollback()
	workerCheck(t, retirePayload(t.Context(), tx, old.ID))
	for _, name := range routingTables {
		if mine, others := countRouting(t, tx, name, old.ID), countRouting(t, tx, name, other.ID); mine != 0 || others != 1 {
			t.Errorf("%s: %d rows of the removed site, %d of the other", name, mine, others)
		}
	}
}

// Deleting a site frees its names at once, while its records remain.
func TestDeletedSiteFreesNames(t *testing.T) {
	s, _, old := setupFixture(t, 32)
	shop := earlierSite(t, s, old.ServerID, "shop.test")
	fillRouting(t, s, shop, "www.shop.test")
	p, err := s.BeginRetirement(shop)
	workerCheck(t, err)
	workerCheck(t, s.Archive(p))
	if taken, err := s.DomainTaken(t.Context(), "www.shop.test"); err != nil || taken {
		t.Fatal("a deleted site keeps its name", err)
	}
	next := earlierSite(t, s, old.ServerID, "www.shop.test")
	if next.ID == shop.ID || countRouting(t, s.db, "site_names", shop.ID) != 1 {
		t.Fatal("lost the record of the old name")
	}
	var on bool
	workerCheck(t, s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM cron_jobs WHERE enabled=1)").Scan(&on))
	if on {
		t.Fatal("a job of a deleted site is on")
	}
}

// On another server nothing acts before an operator has looked at it.
func TestRestoreSuspendsRouting(t *testing.T) {
	s, _, old := setupFixture(t, 32)
	key := hostKey(t, s)
	shop := earlierSite(t, s, old.ServerID, "shop.example.com")
	fillRouting(t, s, shop, "www.example.com")
	sc := vault.Scope{Site: shop.ID, Environment: "production", Name: "certificate/test"}
	record, err := vault.SealVersion(key, sc, []byte("private key"), 1)
	workerCheck(t, err)
	tx, err := s.db.Begin()
	workerCheck(t, err)
	workerCheck(t, put(tx, sc, record))
	workerCheck(t, tx.Commit())
	src, err := s.Server()
	workerCheck(t, err)
	target := src
	target.ID, target.Job = uuid.NewString(), uuid.NewString()
	next := vault.Generate()
	workerCheck(t, s.Rebind(target, 1, key, next, uuid.NewString()))
	var names, sets, jobs, pauses int
	workerCheck(t, s.db.QueryRow(`SELECT (SELECT count(*) FROM site_names WHERE enabled=1),(SELECT count(*) FROM command_sets WHERE approved=1),
 (SELECT count(*) FROM cron_jobs WHERE enabled=1 OR approved=1),(SELECT count(*) FROM cron_pauses)`).Scan(&names, &sets, &jobs, &pauses))
	if names+sets+jobs+pauses != 0 {
		t.Fatal("still on after a restore:", names, sets, jobs, pauses)
	}
	if countRouting(t, s.db, "site_names", shop.ID) != 1 || countRouting(t, s.db, "command_sets", shop.ID) != 1 {
		t.Fatal("a restore lost records")
	}
	value, err := s.Secret(next, sc)
	if err != nil || string(value) != "private key" {
		t.Fatal("the certificate key did not move to the new key", err)
	}
	// Meanwhile another site may take the public name in any form.
	other := earlierSite(t, s, target.ID, "other.example.com")
	workerCheck(t, rows{t, s}.add(addName, other.ID, "shop.example.com"))
	if name, taken, err := s.RestoredName(shop.ID); err != nil || name != "shop.example.com" || !taken {
		t.Fatal(name, taken, err)
	}
}

// The clear command stands in the routing settings and not in a table of
// commands. It waits for a password all the same, in every version of them.
func TestRestoreSuspendsClearCommand(t *testing.T) {
	s, _, old := setupFixture(t, ProtectionSchemaVersion)
	key := hostKey(t, s)
	shop := earlierSite(t, s, old.ServerID, "shop.example.com")
	tx, err := s.db.Begin()
	workerCheck(t, err)
	workerCheck(t, startRouting(tx, shop.ID, &site.Routing{Format: 2, Compression: "zstd", Clear: &site.ClearCommand{Command: site.Command{Text: "php artisan cache:clear", Limit: 5}, Approved: true}}, 301))
	workerCheck(t, tx.Commit())
	target, err := s.Server()
	workerCheck(t, err)
	target.ID, target.Job = uuid.NewString(), uuid.NewString()
	workerCheck(t, s.Rebind(target, 1, key, vault.Generate(), uuid.NewString()))
	items, err := s.Sites()
	workerCheck(t, err)
	i := slices.IndexFunc(items, func(x site.Site) bool { return x.ID == shop.ID })
	if i < 0 || items[i].Route == nil || items[i].Route.Rules == nil {
		t.Fatal("the restore lost the settings")
	}
	if r := items[i].Route.Rules; r.Compression != "zstd" || r.Clear == nil || r.Clear.Text != "php artisan cache:clear" || r.Clear.Limit != 5 || r.Clear.Approved {
		t.Fatalf("%+v %+v", r, r.Clear)
	}
}

func TestRoutingRecords(t *testing.T) {
	s, _, old := setupFixture(t, 32)
	shop := earlierSite(t, s, old.ServerID, "shop.test")
	before, err := s.BackupRecords(t.Context(), shop)
	workerCheck(t, err)
	for _, name := range routingTables {
		if _, ok := before[name]; ok {
			t.Fatal("a site without new settings has another record:", name)
		}
	}
	fillRouting(t, s, shop, "www.shop.test")
	records, err := s.BackupRecords(t.Context(), shop)
	workerCheck(t, err)
	for _, name := range routingTables {
		local := name == "route_edits" || name == "release_commands" || name == "command_steps" || name == "cron_pauses" || name == "shown_commands"
		if len(records[name]) == 1 == local {
			t.Error(name, len(records[name]))
		}
	}
}
