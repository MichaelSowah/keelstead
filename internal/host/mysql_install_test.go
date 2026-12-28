// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/management"
)

func mysqlFolders(t *testing.T) mysqlFiles {
	t.Helper()
	etc := filepath.Join(t.TempDir(), "etc")
	must(t, os.MkdirAll(filepath.Join(etc, "tmpfiles.d"), 0755))
	must(t, os.MkdirAll(filepath.Join(etc, "systemd"), 0755))
	return mysqlFiles{
		folder: filepath.Join(etc, "tmpfiles.d/keelstead-mysql.conf"), unit: filepath.Join(etc, "systemd/mysql.service.d/keelstead.conf"),
		settings: filepath.Join(etc, "mysql/mysql.conf.d/keelstead.cnf"), data: filepath.Join(etc, "../lib/mysql"), program: filepath.Join(etc, "mysqld"), socket: filepath.Join(etc, "mysqld.sock"),
	}
}

func TestMySQLOfSomebodyElse(t *testing.T) {
	for _, list := range []string{"mysql-server-8.0 installed", "mariadb-server config-files", "mysql-community-server half-configured", "percona-server-server installed"} {
		name, _, _ := strings.Cut(list, " ")
		if found, e := mysqlFolders(t).foreign("caddy installed\n" + list + "\n"); e != nil || !slices.Equal(found, []string{name}) {
			t.Error(list, found, e)
		}
	}
	// Clients and shared files are no server.
	f := mysqlFolders(t)
	if found, e := f.foreign("mysql-common installed\nmysql-client-8.0 installed\nmysql-server-8.0 not-installed\n"); e != nil || found != nil {
		t.Error(found, e)
	}
	must(t, os.MkdirAll(f.data, 0755))
	if found, e := f.foreign(""); e != nil || found != nil {
		t.Error("an empty folder", found, e)
	}
	must(t, os.WriteFile(filepath.Join(f.data, "ibdata1"), nil, 0600))
	if found, e := f.foreign(""); e != nil || !slices.Equal(found, []string{f.data}) {
		t.Error("left data", found, e)
	}
	// One that runs without a package.
	f = mysqlFolders(t)
	must(t, os.WriteFile(f.socket, nil, 0600))
	if found, e := f.foreign(""); e != nil || !slices.Equal(found, []string{f.socket}) {
		t.Error("a running server", found, e)
	}
}

func TestMySQLFilesAreKept(t *testing.T) {
	f := mysqlFolders(t)
	must(t, writeMySQL(f.contents()))
	if f.installed() {
		t.Error("installed without the program")
	}
	must(t, os.WriteFile(f.program, nil, 0755))
	must(t, writeMySQL(f.contents()))
	// From here on the packages and the data are Keelstead's own.
	must(t, os.MkdirAll(f.data+"/mysql", 0755))
	if found, e := f.foreign("mysql-server-8.0 installed\n"); !f.installed() || e != nil || found != nil {
		t.Error(found, e)
	}
	// A run that was killed while it wrote the settings can be repeated.
	half := mysqlFolders(t)
	must(t, os.MkdirAll(filepath.Dir(half.settings), 0755))
	if publish(half.settings, func(tmp string) error {
		must(t, os.WriteFile(tmp+"0", []byte("[mys"), 0600))
		return errors.New("killed")
	}) == nil {
		t.Fatal("published")
	}
	if found, e := half.foreign(""); e != nil || found != nil {
		t.Error("its own unfinished file", found, e)
	}
	// Packages come after the last file, so without it none of them is ours.
	must(t, os.Remove(f.settings))
	if found, e := f.foreign("mysql-server-8.0 half-installed\n"); e != nil || !slices.Equal(found, []string{"mysql-server-8.0", f.data}) {
		t.Error(found, e)
	}
	must(t, writeMySQL(f.contents()))
	text := read(t, f.settings)
	for _, line := range []string{"skip_networking", "mysqlx = OFF"} {
		if !bytes.Contains(text, []byte(line+"\n")) {
			t.Error("no", line)
		}
	}
	// A changed file stops it and stays.
	must(t, os.WriteFile(f.settings, []byte("[mysqld]\nport = 3306\n"), 0644))
	if _, e := f.foreign(""); e == nil {
		t.Error("accepted changed settings")
	}
	if writeMySQL(f.contents()) == nil || !bytes.Contains(read(t, f.settings), []byte("3306")) {
		t.Error("replaced changed settings")
	}
}

// halfMySQL is what an installation leaves when it is cut off.
func halfMySQL(t *testing.T, more ...string) mysqlFiles {
	t.Helper()
	f := mysqlFolders(t)
	must(t, os.MkdirAll(f.data, 0700))
	for _, name := range append([]string{"auto.cnf", "ibdata1", "mysql.ibd", "debian-5.7.flag", "mysql/", "performance_schema/", "sys/", "#innodb_redo/", "#innodb_temp/"}, more...) {
		putMySQL(t, f, name)
	}
	return f
}

func putMySQL(t *testing.T, f mysqlFiles, name string) {
	t.Helper()
	path := filepath.Join(f.data, name)
	if strings.HasSuffix(name, "/") {
		must(t, os.Mkdir(path, 0700))
	} else {
		must(t, os.WriteFile(path, []byte(name), 0600))
	}
}

// aside lists the folders that recover made.
func aside(t *testing.T, f mysqlFiles) []string {
	t.Helper()
	found, e := filepath.Glob(f.data + "-*")
	must(t, e)
	return found
}

func TestMySQLNeverFinished(t *testing.T) {
	for _, c := range []struct {
		name, state string
		more        []string
		want        bool
	}{
		{"cut off in the setup", "half-configured ", nil, true},
		{"cut off before the setup", "unpacked ", nil, true},
		{"the setup was completed", "installed ", nil, false},
		{"cut off in an update", "half-configured 8.0.45-0ubuntu0.24.04.1", nil, false},
		{"no package", "not-installed ", nil, false},
		{"unknown", "", nil, false},
		{"MySQL was stopped properly once", "half-configured ", []string{"ib_buffer_pool"}, false},
		{"a database", "half-configured ", []string{"shop/"}, false},
	} {
		if got, e := halfMySQL(t, c.more...).unfinished(c.state); got != c.want || e != nil {
			t.Error(c.name, got, e)
		}
	}
	// Ubuntu's setup can use an empty folder, and makes a missing one.
	f := mysqlFolders(t)
	for range 2 {
		if got, e := f.unfinished("half-configured "); got || e != nil {
			t.Error("nothing there", got, e)
		}
		must(t, os.MkdirAll(f.data, 0700))
	}
	// Somebody keeps the files elsewhere.
	other := halfMySQL(t)
	must(t, os.Remove(f.data))
	must(t, os.Symlink(other.data, f.data))
	if got, e := f.unfinished("half-configured "); got || e != nil {
		t.Error("a link", got, e)
	}
}

// The complete commands of Ubuntu's package, and what only looks like them.
func TestMySQLOfTheSetup(t *testing.T) {
	const dir = "/tmp/tmp.ol2ny6gd5s"
	for line, want := range map[string]bool{
		"mysqld --user=mysql --daemonize --socket=" + dir + "/mysqld.sock --pid-file=" + dir + "/mysqld.pid --skip-networking":                   true,
		"mysqld --user=mysql --init-file=/var/lib/mysql-files/tmp.AF8MB6Sluj --socket=" + dir + "/mysqld.sock --pid-file=" + dir + "/mysqld.pid": true,
		"mysqld --initialize-insecure --user=mysql --init-file=/var/lib/mysql-files/tmp.AF8MB6Sluj":                                              true,

		"mysqld --daemonize":              false,
		"mysqld --initialize-insecure":    false,
		"mysqld --init-file=/root/my.sql": false,
		"/usr/sbin/mysqld":                false,
		"":                                false,
		"mysqld --daemonize --socket=/tmp/other-server/other.sock --pid-file=/tmp/other-server/other.pid --log-error=/tmp/other-server/log": false,
		"mysqld --user=mysql --daemonize --socket=/tmp/mine/mysqld.sock --pid-file=/tmp/mine/mysqld.pid --skip-networking":                  false,
		"mysqld --user=mysql --daemonize --socket=" + dir + "/mysqld.sock --pid-file=/tmp/tmp.0000000000/mysqld.pid --skip-networking":      false,
		"mysqld --user=mysql --daemonize --socket=" + dir + "/mysqld.sock --pid-file=" + dir + "/mysqld.pid":                                false,
		"mysqld --user=mysql --daemonize --socket=" + dir + "/mysqld.sock --pid-file=" + dir + "/mysqld.pid --skip-networking --port=3306":  false,
		"mysqld --user=mysql --init-file=/root/tmp.AF8MB6Sluj --socket=" + dir + "/mysqld.sock --pid-file=" + dir + "/mysqld.pid":           false,
	} {
		if got := ofMySQLSetup(strings.Fields(line)); got != want {
			t.Error(line, got)
		}
	}
}

// Nothing is deleted, and what changes while MySQL stops counts too.
func TestMySQLRecovery(t *testing.T) {
	half := func() (string, error) { return "half-configured ", nil }
	f := halfMySQL(t, "shop.sql")
	stops := 0
	var out bytes.Buffer
	must(t, f.recover(&out, half, func() error { stops++; return nil }))
	kept := aside(t, f)
	if len(kept) != 1 || stops != 1 || !strings.Contains(out.String(), kept[0]) {
		t.Fatal(kept, stops, out.String())
	}
	for _, name := range []string{"shop.sql", "ibdata1"} {
		if string(read(t, filepath.Join(kept[0], name))) != name {
			t.Error("changed", name)
		}
	}
	if _, e := os.Lstat(f.data); !os.IsNotExist(e) {
		t.Error("still there", e)
	}
	// The next run has nothing to do.
	must(t, f.recover(&out, half, func() error { stops++; return nil }))
	if stops != 1 || len(aside(t, f)) != 1 {
		t.Error("again", stops, aside(t, f))
	}

	for _, name := range []string{"ib_buffer_pool", "shop/"} {
		f = halfMySQL(t)
		must(t, f.recover(&out, half, func() error { putMySQL(t, f, name); return nil }))
		if len(aside(t, f)) != 0 || string(read(t, filepath.Join(f.data, "ibdata1"))) != "ibdata1" {
			t.Error("moved although it appeared meanwhile:", name)
		}
	}
	f = halfMySQL(t)
	asked := 0
	must(t, f.recover(&out, func() (string, error) {
		asked++
		return []string{"half-configured ", "installed "}[asked-1], nil
	}, func() error { return nil }))
	if asked != 2 || len(aside(t, f)) != 0 {
		t.Error("moved although the setup was completed meanwhile", asked)
	}
	if e := f.recover(&out, half, func() error { return os.ErrPermission }); e == nil || len(aside(t, f)) != 0 {
		t.Error("moved although MySQL did not stop", e)
	}
	// One that works is not stopped.
	f = halfMySQL(t, "shop/")
	must(t, f.recover(&out, half, func() error { t.Error("stopped a MySQL with a database"); return nil }))
}

func TestMySQLInLists(t *testing.T) {
	m, _ := previewLab(t)
	m.connect = func() (candidateEngine, error) { return nil, os.ErrPermission } // MySQL needs no Docker.
	previous, oldRun := mysqlInstalled, runCommand
	t.Cleanup(func() { mysqlInstalled, runCommand = previous, oldRun })
	runCommand = func(_ context.Context, path string, args ...string) ([]byte, error) {
		if path == "/usr/sbin/mysqld" {
			return []byte("/usr/sbin/mysqld  Ver 8.0.46-0ubuntu0.24.04.6 for Linux on aarch64 ((Ubuntu))\n"), nil
		}
		return []byte("Id=mysql.service\nActiveState=active\nMemoryCurrent=167772160\n"), nil
	}
	for _, there := range []bool{false, true} {
		mysqlInstalled = func() bool { return there }
		got, e := m.ManagementServices(t.Context())
		must(t, e)
		at := slices.IndexFunc(got.Services, func(s management.Service) bool { return s.Name == "mysql" })
		if (at >= 0) != there || there && (got.Services[at].Version != "8.0.46" || got.Services[at].State != "running" || *got.Services[at].MemoryBytes != 167772160) {
			t.Errorf("%v: %+v", there, got.Services)
		}
		if e := got.DatabaseEngines[1]; e.Name != "mysql" || e.Available != there || (e.Command == installMySQL) == there {
			t.Errorf("%v: %+v", there, e)
		}
		use, e := m.ManagementStorage(t.Context())
		must(t, e)
		if slices.ContainsFunc(use.Categories, func(c management.DiskCategory) bool { return c.Name == "mysql" }) != there {
			t.Errorf("%v: %+v", there, use.Categories)
		}
	}
}
