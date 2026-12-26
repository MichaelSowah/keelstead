// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

//go:build linux

package host

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// A process of this program that locks a file as MySQL locks its first one. It
// runs before the flags are read, so it can carry the arguments of MySQL.
func init() {
	path := os.Getenv("KEELSTEAD_TEST_HOLD")
	if path == "" {
		return
	}
	f, e := os.OpenFile(path, os.O_RDWR, 0)
	if e != nil || unix.FcntlFlock(f.Fd(), unix.F_SETLK, &unix.Flock_t{Type: unix.F_WRLCK}) != nil {
		os.Exit(1)
	}
	os.Stdout.WriteString("ready")
	time.Sleep(time.Minute)
	f.Close()
	os.Exit(0)
}

// Only the process that uses these files matters, and only the server of the
// setup may be ended without a look at it.
func TestMySQLHolder(t *testing.T) {
	old := mysqlPatience
	mysqlPatience = 0
	t.Cleanup(func() { mysqlPatience = old })
	hold := func(path string, args ...string) *exec.Cmd {
		cmd := exec.Command(os.Args[0])
		cmd.Args = append([]string{"mysqld"}, args...)
		cmd.Env = append(os.Environ(), "KEELSTEAD_TEST_HOLD="+path)
		pipe, e := cmd.StdoutPipe()
		must(t, e)
		must(t, cmd.Start())
		t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
		b := make([]byte, 5)
		if _, e = io.ReadFull(pipe, b); e != nil || string(b) != "ready" {
			t.Fatal(string(b), e)
		}
		return cmd
	}
	half := func() (string, error) { return "half-configured ", nil }
	try := func(f mysqlFiles, state func() (string, error)) string {
		t.Helper()
		var out bytes.Buffer
		e := f.recover(&out, state, func() error { return nil })
		if e == nil {
			return ""
		}
		if len(aside(t, f)) != 0 {
			t.Error("moved files that are in use")
		}
		return e.Error()
	}
	self, e := os.Executable()
	must(t, e)

	setup := []string{"--user=mysql", "--daemonize", "--socket=/tmp/tmp.ol2ny6gd5s/mysqld.sock", "--pid-file=/tmp/tmp.ol2ny6gd5s/mysqld.pid", "--skip-networking"}
	f := halfMySQL(t)
	f.program = self
	cmd := hold(filepath.Join(f.data, "ibdata1"), setup...)
	id := strconv.Itoa(cmd.Process.Pid)
	if got, e := f.holder(); e != nil || got != cmd.Process.Pid {
		t.Fatal(got, id, e)
	}
	if said := try(f, half); !strings.Contains(said, "kill "+id+".") {
		t.Error("the server of the setup:", said)
	}
	if said := try(f, func() (string, error) { return "installed ", nil }); !strings.Contains(said, "process "+id) || strings.Contains(said, "kill") {
		t.Error("the setup was completed:", said)
	}
	if said := try(f, func() (string, error) { return "", os.ErrPermission }); !strings.Contains(said, "process "+id) || strings.Contains(said, "kill") {
		t.Error("the state of the package is unknown:", said)
	}
	putMySQL(t, f, "shop/")
	if said := try(f, half); !strings.Contains(said, "process "+id) || strings.Contains(said, "kill") {
		t.Error("there is a database:", said)
	}
	must(t, os.Remove(filepath.Join(f.data, "shop")))
	f.program = "/bin/true"
	if said := try(f, half); !strings.Contains(said, "process "+id) || strings.Contains(said, "kill") {
		t.Error("another program:", said)
	}
	must(t, cmd.Process.Kill())
	cmd.Wait()
	if said := try(f, half); said != "" || len(aside(t, f)) != 1 {
		t.Error("it ended:", said)
	}

	// The same program, but not as the setup starts it.
	f = halfMySQL(t)
	f.program = self
	hold(filepath.Join(f.data, "ibdata1"), "--daemonize", "--socket=/tmp/other-server/other.sock", "--pid-file=/tmp/other-server/other.pid", "--log-error=/tmp/other-server/log")
	if said := try(f, half); said == "" || strings.Contains(said, "kill") {
		t.Error("started by somebody:", said)
	}

	// A MySQL with files of its own has nothing to do with this one.
	f = halfMySQL(t)
	f.program = self
	hold(filepath.Join(halfMySQL(t).data, "ibdata1"), setup...)
	if said := try(f, half); said != "" || len(aside(t, f)) != 1 {
		t.Error("an independent server:", said)
	}
}
