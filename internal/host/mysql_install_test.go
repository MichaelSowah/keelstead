// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"context"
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
	must(t, os.WriteFile(filepath.Join(filepath.Dir(half.settings), ".install-123"), []byte("[mys"), 0600))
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

// Only files that MySQL never finished creating may be removed.
func TestMySQLNeverFinished(t *testing.T) {
	half := []string{"auto.cnf", "ibdata1", "mysql.ibd", "debian-5.7.flag", "mysql/", "performance_schema/", "sys/", "#innodb_redo/", "#innodb_temp/", "lost+found/"}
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
		f := mysqlFolders(t)
		must(t, os.MkdirAll(f.data, 0700))
		if left, e := f.unfinished(c.state); left != nil || e != nil {
			t.Error(c.name, "an empty folder", left, e)
		}
		for _, name := range slices.Concat(half, c.more) {
			path := filepath.Join(f.data, name)
			if strings.HasSuffix(name, "/") {
				must(t, os.Mkdir(path, 0700))
			} else {
				must(t, os.WriteFile(path, []byte("x"), 0600))
			}
		}
		left, e := f.unfinished(c.state)
		must(t, e)
		if (left != nil) != c.want {
			t.Error(c.name, left)
		}
		if c.want && (len(left) != len(half)-1 || slices.Contains(left, filepath.Join(f.data, "lost+found"))) {
			t.Error(c.name, "every file but the one of the file system", left)
		}
	}
	// A folder that somebody moved elsewhere is not cleared through its link.
	f := mysqlFolders(t)
	other := t.TempDir()
	must(t, os.WriteFile(filepath.Join(other, "ibdata1"), nil, 0600))
	must(t, os.MkdirAll(filepath.Dir(f.data), 0755))
	must(t, os.Symlink(other, f.data))
	if left, e := f.unfinished("half-configured "); left != nil || e != nil {
		t.Error("a link", left, e)
	}
}

func TestMySQLInLists(t *testing.T) {
	m, _ := previewLab(t)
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
