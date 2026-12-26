// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

//go:build linux

package host

import (
	"archive/tar"
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"filippo.io/age"

	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/postgres"
	"github.com/keelstead/keelstead/internal/site"
)

// canOpen tries a login exactly as an application or a developer would.
func canOpen(t *testing.T, d site.Database, user, password string) bool {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "/usr/bin/psql", "-XqAtw", "-h", site.Socket, "-d", d.Physical(), "-U", user, "-c", "SELECT 1")
	cmd.Env = []string{"PATH=/usr/bin:/bin", "PGPASSWORD=" + password}
	out, err := cmd.CombinedOutput()
	return err == nil && strings.TrimSpace(string(out)) == "1"
}

func askDatabase(t *testing.T, d site.Database, query string) string {
	t.Helper()
	out, e := probeSQL(t.Context(), site.Site{Database: d}, query)
	if e != nil {
		t.Fatal(d.Physical(), query, out, e)
	}
	return out
}

type labLogin struct {
	d              site.Database
	name, password string
}

// severalDatabases is a site with two databases, added users and rows.
type severalDatabases struct {
	SiteManager
	s     site.Site
	own   []labLogin
	added []labLogin
}

func (x *severalDatabases) logins(t *testing.T, m SiteManager, s site.Site) (out []labLogin) {
	t.Helper()
	key := read(t, m.host.key())
	must(t, m.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
		for _, d := range s.Databases() {
			for _, owner := range []bool{false, true} {
				pw, e := db.DatabasePassword(key, s, d, owner)
				must(t, e)
				out = append(out, labLogin{d, d.Role(owner), pw})
			}
		}
		return nil
	}))
	return
}

// The tests share one server, so each uses names of its own.
func newSeveralDatabases(t *testing.T, m SiteManager, own string) *severalDatabases {
	t.Helper()
	ctx := t.Context()
	s, e := m.Create(site.Spec{Domain: stageSource, Type: "docker", Health: "/", Port: 8080})
	must(t, e)
	for _, name := range []string{own + "orders", own + "analytics"} {
		d, e := m.CreateDatabase(ctx, s.Domain, site.DatabaseChoice{Name: name})
		must(t, e)
		askDatabase(t, d, "SET ROLE "+d.Role(true)+";CREATE TABLE people(email text);INSERT INTO people VALUES('"+name+"@production.test')")
	}
	must(t, m.Authorize(s.Domain, stageRepo))
	c, e := m.Launch(ctx, s.Domain, sourceImage, 0)
	must(t, e)
	must(t, m.Activate(ctx, s.Domain, c.ID, "local", 0))
	x := &severalDatabases{SiteManager: m}
	x.s, e = m.recorded(s.Domain)
	must(t, e)
	for i, u := range []site.DatabaseUser{{Name: own + "reader", Role: site.UserRead}, {Name: own + "mover", Role: site.UserMigration}} {
		d := x.s.Databases()[i]
		pw, e := m.AddDatabaseUser(ctx, s.Domain, d.Name, u)
		must(t, e)
		x.added = append(x.added, labLogin{d, u.Name, pw})
	}
	x.own = x.logins(t, m, x.s)
	for _, l := range append(slices.Clone(x.own), x.added...) {
		if !canOpen(t, l.d, l.name, l.password) {
			t.Fatal(l.name, "cannot open its own database")
		}
	}
	return x
}

func TestSeveralDatabases(t *testing.T) {
	requireBackupLab(t)
	m, _, key := deploymentLabKey(t, 30)
	x := newSeveralDatabases(t, m, "")
	ctx := t.Context()
	r, manifest, plain := openBackup(t, m, key, x.s.Domain)

	env := manifest.Environments[0]
	if len(env.Databases) != 2 {
		t.Fatalf("%+v", env.Databases)
	}
	for i, want := range []struct{ name, user, role string }{{"orders", "reader", "read"}, {"analytics", "mover", "migration"}} {
		got := env.Databases[i]
		if got.Database != want.name || got.Owner != want.name+"_owner" || got.App != want.name+"_app" || got.Engine != "postgresql" || !strings.HasPrefix(got.Version, "16.") ||
			got.Snapshot.Before(manifest.Started) || got.Snapshot.After(manifest.Completed) || !slices.Equal(got.Users, []site.DatabaseUser{{Name: want.user, Role: want.role}}) {
			t.Errorf("%+v", got)
		}
	}
	for _, l := range append(slices.Clone(x.own), x.added...) {
		if bytes.Contains(plain, []byte(l.password)) {
			t.Error("password in a backup")
		}
	}

	t.Run("restore beside the original", func(t *testing.T) {
		path := t.TempDir() + "/site.tar"
		must(t, os.WriteFile(path, plain, 0600))
		copied := func(confirm string) ImportPlan {
			p, e := m.RestoreSite(ctx, r.ID, path, "copy.test", confirm, bytes.NewReader(read(t, m.host.key())))
			must(t, e)
			return p
		}
		p := copied("")
		if !slices.Equal(p.Users, []string{"reader (read) on orders", "mover (migration) on analytics"}) {
			t.Error(p.Users)
		}
		copied(p.Confirmation)
		s, e := m.recorded("copy.test")
		must(t, e)
		x.separate(t, s, "@production.test")
		// The copy gets further changes like any other site.
		_, e = m.CreateDatabase(ctx, s.Domain, site.DatabaseChoice{Name: "later"})
		must(t, e)
	})

	t.Run("staging", func(t *testing.T) {
		base, e := m.CloneBaseline(x.s.Domain, stageTarget, x.s.Revision, "")
		must(t, e)
		mask := t.TempDir() + "/mask.json"
		const hide = `[{"table":"people","column":"email","action":"email"}]`
		must(t, os.WriteFile(mask, []byte(hide), 0600))
		if _, e = m.SeedStage(ctx, x.s.Domain, stageTarget, base.ID, mask, ""); e == nil {
			t.Fatal("masked two databases with rules for one")
		}
		must(t, os.WriteFile(mask, []byte(`{"orders":`+hide+`,"analytics":`+hide+`}`), 0600))
		token, e := m.SeedStage(ctx, x.s.Domain, stageTarget, base.ID, mask, "")
		must(t, e)
		_, e = m.SeedStage(ctx, x.s.Domain, stageTarget, base.ID, mask, token)
		must(t, e)
		s, e := m.recorded(stageTarget)
		must(t, e)
		x.separate(t, s, "@example.invalid")
		must(t, m.Delete(ctx, s.Domain, Confirmation(s)))
		for _, l := range x.logins(t, m, s) {
			if canOpen(t, l.d, l.name, l.password) {
				t.Error("a retired staging copy opens its database")
			}
		}
	})

	t.Run("empty staging", func(t *testing.T) {
		base, e := m.CloneBaseline(x.s.Domain, "empty.test", x.s.Revision, "")
		must(t, e)
		s, e := m.AllocateStaging(ctx, x.s.Domain, "empty.test", base.ID)
		must(t, e)
		if len(s.Further) != 1 {
			t.Fatalf("%+v", s)
		}
		for _, d := range s.Databases() {
			if askDatabase(t, d, "SELECT to_regclass('public.people') IS NULL") != "t" {
				t.Error("copied tables")
			}
		}
		again, e := m.AllocateStaging(ctx, x.s.Domain, "empty.test", base.ID)
		must(t, e)
		if !slices.Equal(again.Databases(), s.Databases()) {
			t.Error("a repeat made other databases")
		}
	})
	// Nothing above changed production.
	for _, l := range append(slices.Clone(x.own), x.added...) {
		if !canOpen(t, l.d, l.name, l.password) {
			t.Error(l.name, "lost its access")
		}
	}
}

// separate checks a copy: the same data, and no login in common.
func (x *severalDatabases) separate(t *testing.T, s site.Site, rows string) {
	t.Helper()
	if len(s.Databases()) != 2 {
		t.Fatalf("%+v", s.Databases())
	}
	for i, d := range s.Databases() {
		from := x.s.Databases()[i]
		if d.State != "complete" || d.Name != from.Name || d.Real != "" || d.Physical() == from.Physical() {
			t.Errorf("%+v", d)
		}
		if got := askDatabase(t, d, "SELECT email FROM people"); !strings.HasSuffix(got, rows) {
			t.Error(got)
		}
		for _, l := range append(slices.Clone(x.own), x.added...) {
			for _, name := range []string{l.name, d.Role(false), d.Role(true)} {
				if canOpen(t, d, name, l.password) {
					t.Error("a production password opens the copy as", name)
				}
			}
		}
		if users, e := postgres.Users(t.Context(), d); e != nil || len(users) != 0 {
			t.Error("copied added users", users, e)
		}
	}
	for _, l := range x.logins(t, x.SiteManager, s) {
		if !canOpen(t, l.d, l.name, l.password) {
			t.Error("the copy cannot open its own database as", l.name)
		}
		for _, d := range x.s.Databases() {
			if canOpen(t, d, l.name, l.password) {
				t.Error("the copy opens production")
			}
		}
	}
}

func TestSeveralDatabasesRetireAndRemove(t *testing.T) {
	requireBackupLab(t)
	crashChild(t, os.Geteuid())
	r, _ := purgeLabAt(t, 30)
	m := r.manager
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(200) }))
	defer srv.Close()
	m.connect = func() (candidateEngine, error) {
		return &testDocker{port: uint16(srv.Listener.Addr().(*net.TCPAddr).Port)}, nil
	}
	m.services = func() []Check { return nil }
	r.manager = m
	before := read(t, postgres.HBAPath)
	x := newSeveralDatabases(t, m, "old_")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	open := exec.CommandContext(ctx, "/usr/bin/psql", "-XqAtw", "-h", site.Socket, "-d", "old_analytics", "-U", "old_mover", "-c", "SELECT pg_sleep(60)")
	open.Env = []string{"PATH=/usr/bin:/bin", "PGPASSWORD=" + x.added[1].password}
	must(t, open.Start())
	must(t, m.Delete(ctx, x.s.Domain, Confirmation(x.s)))
	if open.Wait() == nil || ctx.Err() != nil {
		t.Error("a connection of an added user survived")
	}
	for _, l := range append(slices.Clone(x.own), x.added...) {
		if canOpen(t, l.d, l.name, l.password) {
			t.Error("access after retirement:", l.name)
		}
	}
	for _, d := range x.s.Databases() {
		if got := askDatabase(t, d, "SELECT count(*) FROM people"); got != "1" {
			t.Error("retirement lost data", got)
		}
	}
	p, e := r.check(ctx, x.s.ID, "waive")
	must(t, e)
	if text := strings.Join(p.Preview.Resources, "\n"); !strings.Contains(text, "Database old_orders") || !strings.Contains(text, "Database old_analytics") {
		t.Error(text)
	}
	// Die in the first database, between the two, and twice in the second.
	for _, at := range []string{"after:drop retired database", "after:verify PostgreSQL reload", "after:drop retired database", "after:remove exact managed HBA"} {
		killAt(t, r, x.s.ID, p, at)
		p, e = r.check(ctx, x.s.ID, "waive")
		must(t, e)
	}
	_, e = r.confirm(ctx, x.s.ID, p.Token, approvePurge)
	must(t, e)
	for _, d := range x.s.Databases() {
		if got, e := postgres.InspectRemoval(ctx, d); e != nil || got != (postgres.RetiredObjects{}) {
			t.Error(d.Name, got, e)
		}
	}
	if !bytes.Equal(before, read(t, postgres.HBAPath)) {
		t.Error("access file differs")
	}
	// Every name is free again.
	_, e = m.Create(site.Spec{Domain: "next.test", Type: "docker", Health: "/", Port: 8080})
	must(t, e)
	_, e = m.CreateDatabase(ctx, "next.test", site.DatabaseChoice{Name: "old_analytics"})
	must(t, e)
}

// A new server takes the place of the old one, so every login stays.
func TestSeveralDatabasesOnNewServer(t *testing.T) {
	requireBackupLab(t)
	m, _, key := deploymentLabKey(t, 30)
	x := newSeveralDatabases(t, m, "moved_")
	ctx := t.Context()
	// An application password change stopped halfway: its second login exists.
	d := x.s.Database
	hostKey := read(t, m.host.key())
	var second site.DatabaseUser
	must(t, m.withInventory(true, func(db *inventory.Store, _ inventory.Server) error {
		must(t, db.BeginPassword(hostKey, x.s, d, false, labPassword))
		_, e := m.openSecond(ctx, db, hostKey, x.s, d)
		must(t, e)
		u, e := db.SecondLogin(d)
		second = u.DatabaseUser
		return e
	}))
	old, e := m.Create(site.Spec{Domain: "gone.test", Type: "docker", Health: "/", Port: 8080})
	must(t, e)
	for _, name := range []string{"moved_gone", "moved_gone_too"} {
		d, e := m.CreateDatabase(ctx, old.Domain, site.DatabaseChoice{Name: name})
		must(t, e)
		askDatabase(t, d, "SET ROLE "+d.Role(true)+";CREATE TABLE people(email text);INSERT INTO people VALUES('kept')")
	}
	old, e = m.recorded(old.Domain)
	must(t, e)
	closed := x.logins(t, m, old)
	must(t, m.Delete(ctx, old.Domain, Confirmation(old)))
	r, _, plain := openBackup(t, m, key, "")
	for _, d := range append(x.s.Databases(), old.Databases()...) {
		users, e := postgres.Users(ctx, d)
		must(t, e)
		must(t, postgres.Disable(ctx, d))
		askDatabase(t, site.Database{ID: d.ID, Real: "postgres", Name: "postgres"}, "DROP DATABASE "+d.Physical())
		askDatabase(t, site.Database{ID: d.ID, Real: "postgres", Name: "postgres"}, "DROP ROLE "+d.Role(false)+","+d.Role(true))
		hba := string(read(t, postgres.HBAPath))
		must(t, os.WriteFile(postgres.HBAPath, []byte(strings.Replace(hba, postgres.RetiredBlock([]byte(hba), d), "", 1)), 0600))
		if len(users) == 0 && !strings.Contains(d.Name, "gone") {
			t.Fatal("expected added users")
		}
	}
	target, restore := restoreFixture(t, m, r.ID, plain)
	p, e := restore("")
	must(t, e)
	_, e = restore(p.Confirmation)
	must(t, e)
	s, e := target.recorded(x.s.Domain)
	must(t, e)
	if !slices.Equal(s.Databases(), x.s.Databases()) {
		t.Fatalf("%+v", s.Databases())
	}
	for _, d := range s.Databases() {
		if got := askDatabase(t, d, "SELECT email FROM people"); got != d.Name+"@production.test" {
			t.Error(got)
		}
		must(t, postgres.InspectManaged(ctx, d, true))
	}
	for _, l := range append(append(slices.Clone(x.own), x.added...), labLogin{d, second.Name, labPassword}) {
		if !canOpen(t, l.d, l.name, l.password) {
			t.Error("lost its password:", l.name)
		}
	}
	for _, l := range closed {
		if opens := canOpen(t, l.d, l.name, l.password); opens || askDatabase(t, l.d, "SELECT email FROM people") != "kept" {
			t.Error("a retired database came back open or empty:", l.name, opens)
		}
	}
	// The interrupted change can continue there.
	must(t, target.withInventory(true, func(db *inventory.Store, _ inventory.Server) error {
		pending, e := db.PasswordPending(s, d, false)
		if e == nil && !pending {
			t.Error("forgot the unfinished change")
		}
		return e
	}))
}

func TestRemoveDatabaseOnPostgreSQL(t *testing.T) {
	requireBackupLab(t)
	m, _, key := deploymentLabKey(t, 30)
	before := string(read(t, postgres.HBAPath))
	x := newSeveralDatabases(t, m, "cut_")
	ctx := t.Context()
	gone, rest := x.s.Databases()[1], x.s.Databases()[0]
	open := exec.CommandContext(ctx, "/usr/bin/psql", "-XqAtw", "-h", site.Socket, "-d", gone.Physical(), "-U", "cut_mover", "-c", "SELECT pg_sleep(60)")
	open.Env = []string{"PATH=/usr/bin:/bin", "PGPASSWORD=" + x.added[1].password}
	must(t, open.Start())
	// The application writes all the time. Each row that was accepted counts.
	askDatabase(t, gone, "SET ROLE "+gone.Role(true)+";CREATE TABLE written(n int)")
	accepted, writer := 0, make(chan int)
	app := slices.IndexFunc(x.own, func(l labLogin) bool { return l.name == gone.Role(false) })
	p, e := m.RemoveDatabase(ctx, x.s.Domain, gone.Name, "test", func(DatabaseRemoval) error {
		started := make(chan bool)
		go func() {
			for n := 1; ; n++ {
				cmd := exec.Command("/usr/bin/psql", "-XqAtw", "-h", site.Socket, "-d", gone.Physical(), "-U", x.own[app].name, "-c", fmt.Sprintf("INSERT INTO written VALUES(%d)", n))
				cmd.Env = []string{"PATH=/usr/bin:/bin", "PGPASSWORD=" + x.own[app].password}
				if cmd.Run() != nil {
					writer <- n - 1
					return
				}
				if n == 5 {
					close(started)
				}
			}
		}()
		<-started
		return nil
	})
	must(t, e)
	accepted = <-writer
	plain, e := age.Decrypt(bytes.NewReader(read(t, filepath.Join(m.host.backups(), p.Backup, backup.Archive))), key)
	must(t, e)
	tr := tar.NewReader(plain)
	rows := -1
	for h, e := tr.Next(); e != io.EOF; h, e = tr.Next() {
		must(t, e)
		if strings.HasSuffix(h.Name, "databases/"+gone.ID+".dump") {
			cmd := exec.CommandContext(ctx, "/usr/lib/postgresql/16/bin/pg_restore", "--data-only", "--table=written", "--file=-")
			cmd.Stdin = tr
			out, e := cmd.Output()
			must(t, e)
			_, data, _ := strings.Cut(string(out), "FROM stdin;\n")
			data, _, _ = strings.Cut(data, "\\.")
			rows = strings.Count(data, "\n")
		}
	}
	if t.Log("rows", accepted, "in the backup", rows); accepted < 5 || rows != accepted {
		t.Error("the backup misses rows")
	}
	if open.Wait() == nil || p.Bytes == 0 || p.Backup == "" {
		t.Errorf("%+v", p)
	}
	if got, e := postgres.InspectRemoval(ctx, gone); e != nil || got != (postgres.RetiredObjects{}) {
		t.Error(got, e)
	}
	for _, l := range append(slices.Clone(x.own), x.added...) {
		if canOpen(t, l.d, l.name, l.password) != (l.d.ID == rest.ID) {
			t.Error("wrong access:", l.name)
		}
	}
	must(t, postgres.InspectManaged(ctx, rest, true))
	// A removal that stopped after any step continues.
	saved := ""
	for done := range 5 {
		d, e := m.CreateDatabase(ctx, x.s.Domain, site.DatabaseChoice{Name: gone.Name})
		must(t, e)
		_, e = m.AddDatabaseUser(ctx, x.s.Domain, d.Name, site.DatabaseUser{Name: "cut_mover", Role: site.UserMigration})
		must(t, e)
		must(t, m.withInventory(true, func(db *inventory.Store, _ inventory.Server) error {
			s, e := db.Site(x.s.Domain)
			must(t, e)
			must(t, db.BeginRemoval(s, d))
			if done > 0 {
				s, e = db.Site(x.s.Domain)
				must(t, e)
				saved, e = m.removalBackup(ctx, db, s, s.Further[0], "test")
			}
			return e
		}))
		if done > 0 {
			must(t, postgres.Disable(ctx, d))
		}
		for range done - 1 {
			o, e := postgres.InspectRemoval(ctx, d)
			must(t, e)
			must(t, o.Apply(ctx, d))
		}
		p, e = m.RemoveDatabase(ctx, x.s.Domain, gone.Name, "test", agreeRemoval)
		must(t, e)
		if done > 0 && p.Backup != saved || p.Backup == "" {
			t.Error("another backup", done, p.Backup, saved)
		}
		if got, e := postgres.InspectRemoval(ctx, d); !p.Continuing || e != nil || got != (postgres.RetiredObjects{}) {
			t.Error(done, got, e)
		}
	}
	// The site can still be retired and removed for good.
	s, e := m.recorded(x.s.Domain)
	must(t, e)
	must(t, m.Delete(ctx, s.Domain, Confirmation(s)))
	r := crashPurger(m)
	c, e := r.check(ctx, s.ID, "waive")
	must(t, e)
	_, e = r.confirm(ctx, s.ID, c.Token, approvePurge)
	must(t, e)
	if string(read(t, postgres.HBAPath)) != before {
		t.Error("access file differs")
	}
}
