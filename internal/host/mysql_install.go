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
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"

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

// mysqlFiles are what Keelstead writes for MySQL. The settings are written last,
// right before the packages are installed, when the server still has no other
// MySQL. So they say that this one is Keelstead's.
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
	for _, c := range f.contents() {
		if err := verifyManaged(c[0], textDigest(c[1])); err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	}
	if own, err := f.claimed(); own || err != nil {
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
			// What publish leaves when it is killed is Keelstead's own.
			entries = slices.DeleteFunc(entries, func(e os.DirEntry) bool { return strings.HasPrefix(e.Name(), ".install-") })
			if len(entries) == 0 {
				continue
			}
		}
		found = append(found, path)
	}
	return found, nil
}

// claimed reports that Keelstead began to install the packages.
func (f mysqlFiles) claimed() (bool, error) {
	_, err := os.Lstat(f.settings)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

func writeMySQL(list [][2]string) error {
	for _, c := range list {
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
	err := noOtherMySQL()
	if err != nil {
		return err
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
	started, err := productionMySQL.claimed()
	if err != nil {
		return err
	}
	files := productionMySQL.contents()
	if err = writeMySQL(files[:2]); err != nil {
		return err
	}
	steps := [][]string{
		{"/usr/bin/systemctl", "daemon-reload"},
		{"/usr/bin/apt-get", "-o", "APT::Update::Error-Mode=any", "update"},
		{"/usr/bin/apt-get", "-y", "--no-remove", "--no-install-recommends", "-o", "Dpkg::Options::=--force-confold", "install", "mysql-server-8.0"},
		{"/usr/bin/systemd-tmpfiles", "--create", productionMySQL.folder},
		{"/usr/bin/systemctl", "enable", "--now", "mysql.service"},
	}
	if started {
		// An earlier run can have died while packages were being installed.
		steps = slices.Insert(steps, 1, []string{"/usr/bin/dpkg", "--force-confold", "--configure", "-a"})
	}
	if started {
		if err = productionMySQL.resume(out); err != nil {
			return err
		}
	}
	for _, c := range steps {
		if slices.Contains(c, "install") {
			// Somebody can have installed a server since the first check, or
			// after an earlier run that never got here.
			if err = noOtherMySQL(); err != nil {
				return err
			}
			if err = writeMySQL(files[2:]); err != nil {
				return err
			}
		}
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

// resume makes room for Ubuntu's setup after an earlier run was cut off. The
// setup creates MySQL's files only in an empty folder, so it cannot continue
// with half of them. Nor can it while its own temporary server still runs.
func (f mysqlFiles) resume(out io.Writer) error {
	// The setup can go on after the command ended. Then nothing may be touched.
	for _, path := range []string{"/var/lib/dpkg/lock-frontend", "/var/lib/dpkg/lock"} {
		busy, err := os.OpenFile(path, os.O_RDWR, 0)
		if err != nil {
			return err
		}
		defer busy.Close()
		if err = unix.FcntlFlock(busy.Fd(), unix.F_SETLK, &unix.Flock_t{Type: unix.F_WRLCK}); err != nil {
			return fmt.Errorf("Ubuntu is still installing packages. Wait until it has finished and run %s again", installMySQL)
		}
	}
	// One that only creates the files ends by itself.
	for try := 0; ; try++ {
		left, err := f.processes()
		if err != nil {
			return err
		}
		if len(left) == 0 {
			break
		}
		if try == 10 {
			return fmt.Errorf("an earlier installation was cut off, and its temporary MySQL server still runs. End it with: kill %s. Then run %s again", strings.Trim(fmt.Sprint(left), "[]"), installMySQL)
		}
		time.Sleep(time.Second)
	}
	query := exec.Command("/usr/bin/dpkg-query", "-W", "-f=${db:Status-Status} ${Config-Version}", "mysql-server-8.0")
	query.Env = environment
	state, err := query.Output()
	if err != nil {
		return nil // Ubuntu does not know the package yet.
	}
	remains, err := f.unfinished(string(state))
	if err != nil || remains == nil {
		return err
	}
	// Otherwise systemd keeps trying to start it.
	stop := exec.Command("/usr/bin/systemctl", "stop", "mysql.service")
	stop.Env = environment
	if err = stop.Run(); err != nil {
		return errors.New("cannot stop mysql.service")
	}
	fmt.Fprintln(out, "An earlier installation was cut off while MySQL created its files. Removing them to create them again.")
	for _, path := range remains {
		if err = os.RemoveAll(path); err != nil {
			return err
		}
	}
	return nil
}

// unfinished lists the files of a MySQL that never finished creating them.
// Then it never served anybody. The state is what dpkg says about its package,
// with the version that was set up last. Anything that could be a database, or
// a sign that MySQL worked once, keeps all files.
func (f mysqlFiles) unfinished(state string) ([]string, error) {
	fields := strings.Fields(state)
	if len(fields) != 1 || fields[0] != "half-configured" && fields[0] != "unpacked" {
		return nil, nil
	}
	info, err := os.Lstat(f.data)
	if errors.Is(err, os.ErrNotExist) || err == nil && !info.IsDir() {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(f.data)
	if err != nil {
		return nil, err
	}
	var found []string
	for _, e := range entries {
		switch name := e.Name(); name {
		case "lost+found":
			continue
		case "ib_buffer_pool":
			// MySQL writes it when it stops properly, also after creating the files.
			return nil, nil
		case "mysql", "performance_schema", "sys", "#innodb_redo", "#innodb_temp":
		default:
			// Each database has a folder.
			if e.IsDir() {
				return nil, nil
			}
		}
		found = append(found, filepath.Join(f.data, e.Name()))
	}
	return found, nil
}

// processes lists the running MySQL servers of the package that are not its
// service. One in a container has the same name but is another file.
func (f mysqlFiles) processes() ([]int, error) {
	program, err := os.Stat(f.program)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	list, err := os.ReadDir("/proc")
	if err != nil {
		return nil, err
	}
	var found []int
	for _, e := range list {
		id, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		// A process can end meanwhile, and one of the kernel has no program.
		dir := filepath.Join("/proc", e.Name())
		if exe, err := os.Stat(filepath.Join(dir, "exe")); err != nil || !os.SameFile(exe, program) {
			continue
		}
		if group, err := os.ReadFile(filepath.Join(dir, "cgroup")); err != nil || strings.Contains(string(group), "/mysql.service") {
			continue
		}
		found = append(found, id)
	}
	slices.Sort(found)
	return found, nil
}

// noOtherMySQL refuses a server that already has one from somebody else.
func noOtherMySQL() error {
	query := exec.Command("/usr/bin/dpkg-query", "-W", "-f=${Package} ${db:Status-Status}\\n")
	query.Env = environment
	packages, err := query.Output()
	if err != nil {
		return errors.New("cannot check installed packages")
	}
	found, err := productionMySQL.foreign(string(packages))
	if err == nil && len(found) > 0 {
		err = fmt.Errorf("this server already has a MySQL or compatible database server: %s. Keelstead does not take it over and did not change it", strings.Join(found, ", "))
	}
	return err
}

func mysqlReady() error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return mysql.Ready(ctx)
}
