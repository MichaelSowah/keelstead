// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

//go:build linux

package host

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"filippo.io/age"

	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/mysql"
	"github.com/keelstead/keelstead/internal/site"
)

func TestMySQLRetireAndRemove(t *testing.T) {
	requireLab(t, site.MySQL)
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
	x := newSeveralDatabases(t, m, "old_", site.MySQL)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	open := asUser(ctx, x.s.Databases()[1], "old_mover", x.added[1].password, "SELECT SLEEP(60)")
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
		if got := askDatabase(t, d, "SELECT COUNT(*) FROM people"); got != "1" {
			t.Error("retirement lost data", got)
		}
	}
	p, e := r.check(ctx, x.s.ID, "waive")
	must(t, e)
	if text := strings.Join(p.Preview.Resources, "\n"); !strings.Contains(text, "MySQL database old_orders ") || !strings.Contains(text, "MySQL database old_analytics ") {
		t.Error(text)
	}
	// Die after every step of the first database, and in the second one.
	for _, at := range []string{"after:drop retired MySQL database", "after:drop disabled MySQL users", "after:drop retired MySQL database"} {
		killAt(t, r, x.s.ID, p, at)
		p, e = r.check(ctx, x.s.ID, "waive")
		must(t, e)
	}
	_, e = r.confirm(ctx, x.s.ID, p.Token, approvePurge)
	must(t, e)
	for _, d := range x.s.Databases() {
		if got, e := mysql.InspectRemoval(ctx, d); e != nil || got != (mysql.RetiredObjects{}) {
			t.Error(d.Name, got, e)
		}
	}
	// Every name is free again.
	_, e = m.Create(site.Spec{Domain: "next.test", Type: "docker", Health: "/", Port: 8080})
	must(t, e)
	_, e = m.CreateDatabase(ctx, "next.test", site.DatabaseChoice{Name: "old_analytics", Engine: site.MySQL})
	must(t, e)
}

func TestRemoveDatabaseOnMySQL(t *testing.T) {
	requireLab(t, site.MySQL)
	m, _, key := deploymentLabKey(t, 30)
	x := newSeveralDatabases(t, m, "cut_", site.MySQL)
	ctx := t.Context()
	gone, rest := x.s.Databases()[1], x.s.Databases()[0]
	open := asUser(ctx, gone, "cut_mover", x.added[1].password, "SELECT SLEEP(60)")
	must(t, open.Start())
	// The application writes all the time. Each row that was accepted counts.
	askDatabase(t, gone, "CREATE TABLE written(n int)")
	writer := make(chan int)
	app := x.own[slices.IndexFunc(x.own, func(l labLogin) bool { return l.name == gone.Role(false) })]
	p, e := m.RemoveDatabase(ctx, x.s.Domain, gone.Name, "test", func(DatabaseRemoval) error {
		started := make(chan bool)
		go func() {
			for n := 1; ; n++ {
				if asUser(context.Background(), gone, app.name, app.password, fmt.Sprintf("INSERT INTO written VALUES(%d)", n)).Run() != nil {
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
	accepted, rows := <-writer, -1
	plain, e := age.Decrypt(bytes.NewReader(read(t, filepath.Join(m.host.backups(), p.Backup, backup.Archive))), key)
	must(t, e)
	tr := tar.NewReader(plain)
	for h, e := tr.Next(); e != io.EOF; h, e = tr.Next() {
		must(t, e)
		if strings.HasSuffix(h.Name, "databases/"+gone.ID+".dump") {
			z, e := gzip.NewReader(tr)
			must(t, e)
			data, e := io.ReadAll(z)
			must(t, e)
			rows = 0
			for line := range strings.Lines(string(data)) {
				if strings.HasPrefix(line, "INSERT INTO `written`") {
					rows += strings.Count(line, "(") - strings.Count(line, "` (")
				}
			}
		}
	}
	if t.Log("rows", accepted, "in the backup", rows); accepted < 5 || rows != accepted {
		t.Error("the backup misses rows")
	}
	if open.Wait() == nil || p.Bytes == 0 || p.Backup == "" {
		t.Errorf("%+v", p)
	}
	if got, e := mysql.InspectRemoval(ctx, gone); e != nil || got != (mysql.RetiredObjects{}) {
		t.Error(got, e)
	}
	for _, l := range append(slices.Clone(x.own), x.added...) {
		if canOpen(t, l.d, l.name, l.password) != (l.d.ID == rest.ID) {
			t.Error("wrong access:", l.name)
		}
	}
	must(t, serverOf(rest).Managed(ctx, rest))
	// A removal that stopped after any step continues.
	saved := ""
	for done := range 4 {
		d, e := m.CreateDatabase(ctx, x.s.Domain, site.DatabaseChoice{Name: gone.Name, Engine: site.MySQL})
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
			must(t, mysql.Disable(ctx, d))
		}
		for range done - 1 {
			o, e := mysql.InspectRemoval(ctx, d)
			must(t, e)
			must(t, o.Apply(ctx, d))
		}
		p, e = m.RemoveDatabase(ctx, x.s.Domain, gone.Name, "test", agreeRemoval)
		must(t, e)
		if done > 0 && p.Backup != saved || p.Backup == "" {
			t.Error("another backup", done, p.Backup, saved)
		}
		if got, e := mysql.InspectRemoval(ctx, d); !p.Continuing || e != nil || got != (mysql.RetiredObjects{}) {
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
}

// A restore lets in who could get in at the time of the backup.
func TestRestoreMySQLPasswords(t *testing.T) {
	requireLab(t, site.MySQL)
	m, _, key := deploymentLabKey(t, 30)
	x := newSeveralDatabases(t, m, "real_", site.MySQL)
	ctx := t.Context()
	hostKey := read(t, m.host.key())
	main := x.s.Database
	change := func(l labLogin, password string) labLogin {
		if text, e := asUser(ctx, l.d, l.name, l.password, "ALTER USER USER() IDENTIFIED BY '"+password+"'").CombinedOutput(); e != nil {
			t.Fatal(string(text), e)
		}
		return labLogin{l.d, l.name, password}
	}
	in, out := map[string]labLogin{"an untouched user": x.added[1]}, map[string]labLogin{}
	out["the password before"] = x.added[0]
	in["a password its user chose"] = change(x.added[0], "hand-made")
	pw, e := m.AddDatabaseUser(ctx, x.s.Domain, main.Name, site.DatabaseUser{Name: "real_late", Role: site.UserRead})
	must(t, e)
	late := labLogin{main, "real_late", pw}
	verifier, e := mysql.Verifier(labPassword)
	must(t, e)
	must(t, m.withInventory(true, func(db *inventory.Store, _ inventory.Server) error {
		// The planned change never reached the server.
		return db.ChangeUser(x.s, main, site.DatabaseUser{Name: late.name, Role: site.UserRead}, verifier, hostKey)
	}))
	in["a change that was only planned"], out["the planned password"] = late, labLogin{main, late.name, labPassword}
	owner := x.own[slices.IndexFunc(x.own, func(l labLogin) bool { return l.name == main.Role(true) })]
	change(owner, "by-hand")
	out["an owner changed by hand"] = labLogin{main, owner.name, "by-hand"}

	r, _, plain := openBackup(t, m, key, "")
	hashes := strings.Fields(askDatabase(t, main, "SELECT HEX(authentication_string) FROM mysql.user WHERE user LIKE 'real%'"))
	for _, secret := range append(hashes, "hand-made", "by-hand", labPassword) {
		if bytes.Contains(plain, []byte(secret)) {
			t.Error("a readable password in the backup")
		}
	}
	loseDatabases(t, x.s.Databases())
	target, restore := restoreFixture(t, m, r.ID, plain)
	p, e := restore("")
	must(t, e)
	_, e = restore(p.Confirmation)
	must(t, e)
	for what, l := range in {
		if !canOpen(t, l.d, l.name, l.password) {
			t.Error("does not get in:", what)
		}
	}
	for what, l := range out {
		if canOpen(t, l.d, l.name, l.password) {
			t.Error("gets in:", what)
		}
	}
	for _, l := range x.logins(t, target, x.s) {
		if !canOpen(t, l.d, l.name, l.password) {
			t.Error("Keelstead lost its login:", l.name)
		}
	}
}
