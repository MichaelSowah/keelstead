// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package archive

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/keelstead/keelstead/internal/tree"
)

// Runs in a lab where the package is installed: the same archives, read by the
// helper that systemd starts.
func TestInstalledHelper(t *testing.T) {
	if os.Getenv("KS_TEST_ARCHIVE_UNIT") == "" {
		t.Skip("needs the installed unit")
	}
	unpack := func(format byte, data []byte) (Result, error) {
		c, err := Connect(t.Context())
		check(t, err)
		root := t.TempDir()
		d, err := tree.Begin(filepath.Join(root, "files"))
		check(t, err)
		defer d.Discard()
		return Unpack(t.Context(), c, bytes.NewReader(data), Options{Format: format, Size: int64(len(data)), Writable: []string{"storage"}, Begin: func(Plan) (Sink, error) { return d, nil }})
	}
	for _, h := range hostileArchives(t) {
		if _, err := unpack(h.format, h.data); Reason(err) == nil || *Reason(err) != h.want {
			t.Errorf("%s: %v", h.name, err)
		}
	}
	// The largest archive, and two at once.
	big := strings.Repeat("\x00", 90<<20)
	stored := storedZIP(t, big, uint64(len(big)))
	var wait sync.WaitGroup
	for range 2 {
		wait.Go(func() {
			if res, err := unpack(ZIP, stored); err != nil || res.Bytes != int64(len(big)) {
				t.Error(res.Bytes, err)
			}
		})
	}
	wait.Wait()
	if err := Serve(strings.NewReader(""), io.Discard); err == nil {
		t.Fatal("ran as root")
	}
}

// A place is free again soon after the agent goes away, also while the helper
// has a lot to do.
func TestHelperStopsWithTheAgent(t *testing.T) {
	if os.Getenv("KS_TEST_ARCHIVE_UNIT") == "" {
		t.Skip("needs the installed unit")
	}
	long := longTar(t)
	for range 4 {
		c, err := Connect(t.Context())
		check(t, err)
		_, err = c.Write(append(binary.BigEndian.AppendUint64([]byte{TarGz}, uint64(len(long))), long...))
		check(t, err)
		time.Sleep(200 * time.Millisecond)
		if n := connections(t, Unit); n != 1 {
			t.Fatal("the helper does not run", n)
		}
		check(t, c.Close())
		start := time.Now()
		for connections(t, Unit) != 0 {
			if time.Since(start) > 250*time.Millisecond {
				t.Fatal("the helper still runs")
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Log("stopped after", time.Since(start).Round(time.Millisecond))
	}
}

func connections(t *testing.T, unit string) int {
	t.Helper()
	out, err := exec.Command("systemctl", "show", "--value", "-p", "NConnections", unit).Output()
	check(t, err)
	n, err := strconv.Atoi(strings.TrimSpace(string(out)))
	check(t, err)
	return n
}

// What somebody could try who took the helper over. This test runs in a copy of
// the installed unit that starts this program in place of the agent.
func TestInsideTheHelper(t *testing.T) {
	if os.Getenv("KS_INSIDE") == "" {
		t.Skip("runs in the unit")
	}
	if os.Geteuid() == 0 {
		t.Error("runs as root")
	}
	for _, family := range []int{syscall.AF_INET, syscall.AF_INET6, syscall.AF_UNIX, syscall.AF_NETLINK, syscall.AF_PACKET, 40 /* AF_VSOCK */} {
		if fd, err := syscall.Socket(family, syscall.SOCK_STREAM, 0); err == nil {
			syscall.Close(fd)
			t.Error("a socket of the family", family)
		}
	}
	if c, err := net.Listen("unix", "/work/new.sock"); err == nil {
		c.Close()
		t.Error("a new Unix socket")
	}
	devices, err := os.ReadFile("/proc/self/net/dev")
	check(t, err)
	if lines := strings.Split(strings.TrimSpace(string(devices)), "\n"); len(lines) != 3 || !strings.HasPrefix(strings.TrimSpace(lines[2]), "lo:") {
		t.Errorf("%s", devices)
	}
	for _, name := range []string{
		"/etc/keelstead", "/var/lib/keelstead", "/var/log/keelstead", "/srv/keelstead", "/srv/keelstead-public", "/run/keelstead", "/run/keelstead-archive.sock",
		"/etc/caddy", "/var/log/caddy", "/var/lib/caddy", "/var/lib/docker", "/run/docker.sock", "/run/postgresql", "/run/mysqld", "/run/dbus", "/run/systemd/private",
		"/etc/passwd", "/etc/ssh", "/root", "/home", "/bin/sh", "/usr/bin/env", "/opt", "/boot",
	} {
		if f, err := os.Open(name); err == nil {
			list, _ := f.Readdirnames(-1)
			f.Close()
			t.Error("can open", name, list)
		} else if _, err = os.ReadDir(name); err == nil {
			t.Error("can list", name)
		}
	}
	processes, err := filepath.Glob("/proc/[0-9]*")
	check(t, err)
	for _, p := range processes {
		if p != fmt.Sprint("/proc/", os.Getpid()) {
			t.Error("sees", p)
		}
	}
	// Whatever can be opened for writing is in /work.
	for _, dir := range []string{"/", "/dev", "/dev/shm", "/dev/mqueue", "/etc", "/proc", "/run", "/run/user", "/sys/fs/cgroup", "/tmp", "/usr/local/bin", "/var", "/var/tmp"} {
		if err := os.WriteFile(filepath.Join(dir, "new"), nil, 0600); err == nil {
			t.Error("can write in", dir)
		}
	}
	check(t, filepath.WalkDir("/", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.Type() == fs.ModeSymlink {
			return nil
		}
		if name == "/proc" || name == "/sys" || name == "/work" || name == "/dev/pts" {
			return fs.SkipDir
		}
		if syscall.Access(name, 2) == nil && !slices.Contains([]string{"/dev/null", "/dev/zero", "/dev/full", "/dev/random", "/dev/urandom", "/dev/tty", "/dev/ptmx"}, name) {
			t.Error("can write to", name)
		}
		return nil
	}))
	// Many files together do not get more room than one.
	total, piece := 0, make([]byte, 1<<20)
	for n := range 40 {
		f, err := os.Create(fmt.Sprintf("/work/%d", n))
		if err != nil {
			break
		}
		for range 10 {
			wrote, err := f.Write(piece)
			if total += wrote; err != nil {
				break
			}
		}
		check(t, f.Close())
	}
	if total < MaxSent-1<<20 || total > MaxSent+2<<20 {
		t.Errorf("wrote %d MiB in /work", total>>20)
	}
	for n := range 40 {
		_ = os.Remove(fmt.Sprintf("/work/%d", n))
	}
	made := 0
	for ; made < 1000; made++ {
		if os.WriteFile(fmt.Sprintf("/work/n%d", made), nil, 0600) != nil {
			break
		}
	}
	if made > 16 {
		t.Error("made", made, "files")
	}
}

func TestInsideTheUnit(t *testing.T) {
	if os.Getenv("KS_TEST_ARCHIVE_UNIT") == "" {
		t.Skip("needs the installed unit")
	}
	self, err := os.Executable()
	check(t, err)
	const program = "/usr/local/bin/keelstead-agent"
	probe := "/usr/local/bin/ks-archive-probe"
	data, err := os.ReadFile(self)
	check(t, err)
	check(t, os.WriteFile(probe, data, 0755))
	units := map[string]string{}
	for _, name := range []string{"keelstead-archive@.service", Unit} {
		out, err := exec.Command("systemctl", "show", "--value", "-p", "FragmentPath", strings.Replace(name, "@.", "@x.", 1)).Output()
		check(t, err)
		text, err := os.ReadFile(strings.TrimSpace(string(out)))
		check(t, err)
		units[strings.Replace(name, "keelstead-archive", "ks-archive-probe", 1)] = string(text)
	}
	text := units["ks-archive-probe@.service"]
	text = strings.Replace(text, program+" archive-helper", probe+" -test.v -test.run=^TestInsideTheHelper$", 1)
	units["ks-archive-probe@.service"] = strings.ReplaceAll(text, program, probe) + "Environment=KS_INSIDE=1\n"
	units["ks-archive-probe.socket"] = strings.Replace(units["ks-archive-probe.socket"], socket, "/run/ks-archive-probe.sock", 1)
	for name, text := range units {
		check(t, os.WriteFile("/run/systemd/system/"+name, []byte(text), 0644))
	}
	t.Cleanup(func() {
		_ = exec.Command("systemctl", "stop", "ks-archive-probe.socket").Run()
		for name := range units {
			_ = os.Remove("/run/systemd/system/" + name)
		}
		_ = os.Remove(probe)
		_ = exec.Command("systemctl", "daemon-reload").Run()
	})
	check(t, exec.Command("systemctl", "daemon-reload").Run())
	check(t, exec.Command("systemctl", "start", "ks-archive-probe.socket").Run())
	c, err := net.Dial("unix", "/run/ks-archive-probe.sock")
	check(t, err)
	defer c.Close()
	said, err := io.ReadAll(c)
	if err != nil || !strings.Contains(string(said), "--- PASS: TestInsideTheHelper") {
		t.Fatalf("%v\n%s", err, said)
	}
}
