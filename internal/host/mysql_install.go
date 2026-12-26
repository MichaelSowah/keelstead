// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/keelstead/keelstead/internal/mysql"
	"github.com/keelstead/keelstead/internal/site"
)

const installMySQL = "keelstead database install mysql"

// MySQL gets only a local socket. Two settings end both of its network ports.
// The others keep it small, and keep out what a backup would not hold.
const mysqlSettings = `# Keelstead: a local MySQL without any network port.
[mysqld]
skip_networking
mysqlx = OFF
disable_log_bin
performance_schema = OFF
max_connections = 100
event_scheduler = DISABLED
disabled_storage_engines = "MyISAM,BLACKHOLE,FEDERATED,ARCHIVE,CSV"
`

// Containers have the folder with the socket. It must stay the same folder
// while MySQL restarts, and be there before Docker starts them at boot.
const (
	mysqlFolder = `# Keelstead: the folder with the MySQL socket.
d /run/mysqld 0755 mysql mysql -
`
	mysqlUnit = `# Keelstead: keep the folder with the socket when MySQL restarts.
[Service]
RuntimeDirectoryPreserve=yes
`
)

// mysqlFiles are what Keelstead writes for MySQL. The first one is written
// first and says that this MySQL is Keelstead's.
type mysqlFiles struct{ folder, unit, settings, data, program, socket string }

var productionMySQL = mysqlFiles{
	"/etc/tmpfiles.d/keelstead-mysql.conf", "/etc/systemd/system/mysql.service.d/keelstead.conf",
	"/etc/mysql/mysql.conf.d/keelstead.cnf", "/var/lib/mysql", "/usr/sbin/mysqld", site.MySQLSocketFile,
}

// mysqlInstalled reports a MySQL that Keelstead installed. Tests replace it.
var mysqlInstalled = productionMySQL.installed

func (f mysqlFiles) installed() bool {
	for _, path := range []string{f.folder, f.settings, f.program} {
		if _, err := os.Lstat(path); err != nil {
			return false
		}
	}
	return true
}

func (f mysqlFiles) contents() [][2]string {
	return [][2]string{{f.folder, mysqlFolder}, {f.unit, mysqlUnit}, {f.settings, mysqlSettings}}
}

// foreign lists what belongs to a database server that somebody else set up.
// Removed packages count too, because their settings and data can remain.
func (f mysqlFiles) foreign(packages string) ([]string, error) {
	if _, err := os.Lstat(f.folder); err == nil {
		for _, c := range f.contents() {
			if err := verifyManaged(c[0], textDigest(c[1])); err != nil && !errors.Is(err, os.ErrNotExist) {
				return nil, err
			}
		}
		return nil, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	var found []string
	for line := range strings.Lines(packages) {
		fields := strings.Fields(line)
		if len(fields) != 2 || fields[1] == "not-installed" {
			continue
		}
		for _, name := range []string{"mysql-server", "mysql-community-server", "mysql-cluster", "mariadb-server", "percona-server", "percona-xtradb", "default-mysql-server"} {
			if strings.HasPrefix(fields[0], name) {
				found = append(found, fields[0])
				break
			}
		}
	}
	for _, path := range []string{f.data, filepath.Dir(f.settings), filepath.Join(f.settings, "../../mariadb.conf.d"), f.socket} {
		info, err := os.Stat(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if info.IsDir() {
			entries, err := os.ReadDir(path)
			if err != nil {
				return nil, err
			}
			if len(entries) == 0 {
				continue
			}
		}
		found = append(found, path)
	}
	return found, nil
}

func (f mysqlFiles) write() error {
	for _, c := range f.contents() {
		// The folders above it can be missing before the package is installed.
		for _, dir := range []string{filepath.Dir(filepath.Dir(c[0])), filepath.Dir(c[0])} {
			if err := os.Mkdir(dir, 0755); err == nil {
				err = os.Chmod(dir, 0755)
				if err != nil {
					return err
				}
			} else if !errors.Is(err, os.ErrExist) {
				return err
			}
		}
		if err := managedFile(c[0], []byte(c[1])); err != nil {
			return err
		}
	}
	return nil
}

// InstallMySQL adds MySQL beside PostgreSQL. It can be repeated, and it
// continues after an interruption.
func InstallMySQL(dry bool, out io.Writer, confirm func() error) error {
	if err := Supported(); err != nil {
		return err
	}
	if _, err := os.Stat(production.database()); err != nil {
		return errors.New("finish keelstead install first")
	}
	query := exec.Command("/usr/bin/dpkg-query", "-W", "-f=${Package} ${db:Status-Status}\\n")
	query.Env = environment
	packages, err := query.Output()
	if err != nil {
		return errors.New("cannot check installed packages")
	}
	found, err := productionMySQL.foreign(string(packages))
	if err != nil {
		return err
	}
	if len(found) > 0 {
		return fmt.Errorf("this server already has a MySQL or compatible database server: %s. Keelstead does not take it over. Nothing was changed", strings.Join(found, ", "))
	}
	if productionMySQL.installed() && mysqlReady() == nil {
		fmt.Fprintln(out, "MySQL 8.0 is already installed and running. Nothing to do.")
		return nil
	}
	fmt.Fprint(out, `This installs MySQL 8.0 from Ubuntu, once for the whole server.

  Memory: about 160 MB while idle, more when sites use it.
  Network: no port. Only this server can reach MySQL, through a local file.
  Sites: none of them restarts. PostgreSQL stays as it is.
  Updates: together with the system, from Ubuntu.

Files it writes:
`)
	for _, c := range productionMySQL.contents() {
		fmt.Fprintln(out, "  "+c[0])
	}
	if dry {
		return nil
	}
	if err = confirm(); err != nil {
		return err
	}
	guard, err := lock(production.data)
	if err != nil {
		return err
	}
	guard.Close()
	if err = os.Mkdir(journalDir, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	if guard, err = lock(journalDir); err != nil {
		return errors.New("another installation is running")
	}
	defer guard.Close()
	_, started := os.Lstat(productionMySQL.folder)
	if err = productionMySQL.write(); err != nil {
		return err
	}
	steps := [][]string{
		{"/usr/bin/systemctl", "daemon-reload"},
		{"/usr/bin/apt-get", "-o", "APT::Update::Error-Mode=any", "update"},
		{"/usr/bin/apt-get", "-y", "--no-remove", "--no-install-recommends", "-o", "Dpkg::Options::=--force-confold", "install", "mysql-server-8.0"},
		{"/usr/bin/systemd-tmpfiles", "--create", productionMySQL.folder},
		{"/usr/bin/systemctl", "enable", "--now", "mysql.service"},
	}
	if started == nil {
		// An earlier run can have died while packages were being installed.
		steps = slices.Insert(steps, 1, []string{"/usr/bin/dpkg", "--force-confold", "--configure", "-a"})
	}
	for _, c := range steps {
		cmd := exec.Command(c[0], c[1:]...)
		// Otherwise Ubuntu can restart other services after an installation,
		// and with them the sites.
		cmd.Env = append(environment[:len(environment):len(environment)], "NEEDRESTART_SUSPEND=1")
		cmd.Stdout, cmd.Stderr = out, out
		if err = cmd.Run(); err != nil {
			return fmt.Errorf("%s failed: %w. Correct the cause and run %s again", c[0], err, installMySQL)
		}
	}
	for try := 0; ; try++ {
		if err = mysqlReady(); err == nil {
			fmt.Fprintln(out, "MySQL 8.0 is ready.")
			return nil
		}
		if try == 30 {
			return fmt.Errorf("%w. Run %s again", err, installMySQL)
		}
		time.Sleep(time.Second)
	}
}

func mysqlReady() error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return mysql.Ready(ctx)
}
