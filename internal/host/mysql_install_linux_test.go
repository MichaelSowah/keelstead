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

// TestMySQLHolderHelper locks a file as MySQL locks its first one.
func TestMySQLHolderHelper(t *testing.T) {
	path := os.Getenv("KEELSTEAD_TEST_HOLD")
	if path == "" {
		t.Skip("only for TestMySQLHolder")
	}
	f, e := os.OpenFile(path, os.O_RDWR, 0)
	must(t, e)
	must(t, unix.FcntlFlock(f.Fd(), unix.F_SETLK, &unix.Flock_t{Type: unix.F_WRLCK}))
	os.Stdout.WriteString("ready")
	time.Sleep(time.Minute)
	f.Close()
}

// Only the process that uses these files matters, and only the server of the
// setup may be ended without a look at it.
func TestMySQLHolder(t *testing.T) {
	old := mysqlPatience
	mysqlPatience = 0
	t.Cleanup(func() { mysqlPatience = old })
	hold := func(path string, args ...string) *exec.Cmd {
		cmd := exec.Command(os.Args[0], append([]string{"-test.run=^TestMySQLHolderHelper$", "--"}, args...)...)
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

	f := halfMySQL(t)
	f.program = self
	cmd := hold(filepath.Join(f.data, "ibdata1"), "--daemonize")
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
	hold(filepath.Join(f.data, "ibdata1"))
	if said := try(f, half); said == "" || strings.Contains(said, "kill") {
		t.Error("started by somebody:", said)
	}

	// A MySQL with files of its own has nothing to do with this one.
	f = halfMySQL(t)
	f.program = self
	hold(filepath.Join(halfMySQL(t).data, "ibdata1"), "--daemonize")
	if said := try(f, half); said != "" || len(aside(t, f)) != 1 {
		t.Error("an independent server:", said)
	}
}
