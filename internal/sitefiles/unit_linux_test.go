// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package sitefiles

import (
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

const site = 65532

// installed is a site folder beside another one, on a server with the unit.
func installed(t *testing.T) (base string) {
	if os.Getenv("KS_TEST_FILES_UNIT") == "" {
		t.Skip("needs the installed unit")
	}
	base = t.TempDir()
	check(t, os.Chmod(base, 0700))
	for _, dir := range []string{"uploads", "made", "other"} {
		check(t, os.Mkdir(base+"/"+dir, 0700))
		check(t, os.Chown(base+"/"+dir, site, 0)) // As Keelstead makes them.
	}
	for name, text := range map[string]string{"uploads/own": "own", "other/secret": "secret", "root": "root"} {
		check(t, os.WriteFile(base+"/"+name, []byte(text), 0600))
	}
	check(t, os.Chown(base+"/uploads/own", site, site))
	check(t, os.Chown(base+"/other/secret", site, site))
	return base
}

func connect(t *testing.T, base string, fixed bool, dirs ...string) *Session {
	t.Helper()
	var places []Place
	for _, d := range dirs {
		f, err := os.Open(base + "/" + d)
		check(t, err)
		defer f.Close()
		places = append(places, Place{Dir: f, Owner: site, Fixed: fixed})
	}
	s, err := Connect(t.Context(), places...)
	check(t, err)
	t.Cleanup(func() { s.Close() })
	return s
}

func owned(t *testing.T, name string, mode os.FileMode) {
	t.Helper()
	st, err := os.Lstat(name)
	check(t, err)
	sys := st.Sys().(*syscall.Stat_t)
	if sys.Uid != site || sys.Gid != site || st.Mode().Perm() != mode {
		t.Fatal(name, sys.Uid, sys.Gid, st.Mode())
	}
}

// Everything that the helper makes belongs to the site.
func TestInstalledHelper(t *testing.T) {
	base := installed(t)
	ctx := t.Context()
	s := connect(t, base, false, "uploads", "made")
	check(t, s.NewFolder(ctx, "new"))
	owned(t, base+"/uploads/new", 0750)
	check(t, s.Write(ctx, "file", 0, []byte("text")))
	check(t, s.End(ctx, "file"))
	owned(t, base+"/made/file", 0640)
	_, err := s.Copy(ctx, Batch{Paths: []string{"own"}, Names: []string{"copy"}, Room: 100})
	check(t, err)
	owned(t, base+"/made/copy", 0600)
	_, err = s.Zip(ctx, Batch{Paths: []string{"own"}, Names: []string{"own"}, Room: 1000}, "a.zip")
	check(t, err)
	check(t, os.Rename(base+"/made/a.zip", base+"/uploads/a.zip"))
	_, err = s.Unzip(ctx, Batch{Room: 100}, "a.zip", "out")
	check(t, err)
	owned(t, base+"/made/out/own", 0640)
	l, err := s.List(ctx, Query{})
	check(t, err)
	if len(l.Entries) != 3 {
		t.Fatal(names2(l))
	}
	// A file of root stays closed: it has no number in the mount.
	check(t, os.WriteFile(base+"/uploads/closed", nil, 0600))
	_, _, err = s.Read(ctx, "closed", "", 0, 1)
	refused(t, err, Unreadable, "")
	// A place that is only to be read.
	fixed := connect(t, base, true, "uploads")
	_, data, err := fixed.Text(ctx, "own")
	check(t, err)
	if string(data) != "own" {
		t.Fatal(string(data))
	}
	refused(t, fixed.NewFolder(ctx, "no"), Unreadable, "")
	refused(t, fixed.SetMode(ctx, "own", 0644), Unreadable, "")
	// The agent goes away in the middle of a work.
	f, err := os.Create(base + "/uploads/large")
	check(t, err)
	check(t, f.Truncate(900<<20))
	check(t, f.Close())
	check(t, os.Chown(base+"/uploads/large", site, site))
	time.AfterFunc(300*time.Millisecond, func() { s.Close() })
	if _, err = s.Copy(ctx, Batch{Paths: []string{"large"}, Names: []string{"large"}, Room: 1 << 30}); err == nil {
		t.Fatal("copied")
	}
	fixed.Close()
	for start := time.Now(); ; time.Sleep(20 * time.Millisecond) {
		out, err := exec.Command("systemctl", "show", "--value", "-p", "NConnections", Unit).Output()
		check(t, err)
		if strings.TrimSpace(string(out)) == "0" {
			t.Log("stopped after", time.Since(start).Round(time.Millisecond))
			break
		}
		if time.Since(start) > 2*time.Second {
			t.Fatal("the helper still runs")
		}
	}
	if Serve() == nil {
		t.Fatal("ran as root")
	}
}

// What somebody could try who took the helper over.
func TestInsideTheHelper(t *testing.T) {
	if os.Getenv("KS_INSIDE") == "" {
		t.Skip("runs in the unit")
	}
	check(t, unix.Prctl(unix.PR_SET_DUMPABLE, 0, 0, 0, 0))
	head, rights := make([]byte, 1), make([]byte, unix.CmsgSpace(8))
	_, n, _, _, err := unix.Recvmsg(0, head, rights, unix.MSG_CMSG_CLOEXEC)
	check(t, err)
	messages, err := unix.ParseSocketControlMessage(rights[:n])
	check(t, err)
	fds, err := unix.ParseUnixRights(&messages[0])
	check(t, err)
	if len(fds) != 2 || os.Geteuid() == 0 {
		t.Fatal(fds, os.Geteuid())
	}
	place := fds[0]
	try := func(name string, err error) {
		t.Helper()
		if err == nil {
			t.Error("could", name)
		}
	}
	for _, name := range []string{"../other/secret", "../root", "../../../../../../etc/passwd", "../made/x", "/etc/passwd"} {
		_, err = unix.Openat(place, name, unix.O_RDONLY, 0)
		try("open "+name, err)
	}
	// Without the checks of this program a link leads into its own empty root.
	check(t, unix.Symlinkat("../other/secret", place, "link"))
	_, err = unix.Openat(place, "link", unix.O_RDONLY, 0)
	try("follow a link", err)
	var st unix.Stat_t
	check(t, unix.Fstatat(place, "..", &st, 0))
	var own unix.Stat_t
	check(t, unix.Fstat(place, &own))
	if st.Ino != own.Ino {
		t.Error("the parent is another folder")
	}
	// No other helper: neither its memory, nor its open folders, nor its end.
	other := os.Getppid()
	for pid := 2; pid < 1<<15; pid++ {
		if pid == os.Getpid() {
			continue
		}
		if fd, err := unix.PidfdOpen(pid, 0); err == nil {
			unix.Close(fd)
			other = pid
			t.Error("opened a process")
			break
		}
	}
	_, err = unix.PidfdGetfd(0, 0, 0)
	if err != unix.EPERM {
		t.Error("pidfd_getfd", err)
	}
	try("read memory", func() error {
		_, err := unix.ProcessVMReadv(other, nil, nil, 0)
		return err
	}())
	try("trace", unix.PtraceAttach(other))
	try("signal", unix.Kill(-1, 0))
	try("mount", unix.Mount("none", "/tmp", "tmpfs", 0, ""))
	try("change the owner", unix.Fchownat(place, "own", 0, 0, 0))
	try("set a user bit", unix.Fchmodat(place, "own", 04755, 0))
	try("make a device", unix.Mknodat(place, "device", unix.S_IFCHR|0600, 1<<8|3))
	try("raise a limit", unix.Setrlimit(unix.RLIMIT_FSIZE, &unix.Rlimit{Cur: 1 << 40, Max: 1 << 40}))
	_, err = unix.OpenTree(place, "", unix.OPEN_TREE_CLONE|unix.AT_EMPTY_PATH)
	try("clone the mount", err)
	for _, family := range []int{unix.AF_INET, unix.AF_INET6, unix.AF_UNIX, unix.AF_NETLINK, unix.AF_PACKET, unix.AF_VSOCK} {
		if fd, err := unix.Socket(family, unix.SOCK_STREAM, 0); err == nil {
			unix.Close(fd)
			t.Error("a socket of the family", family)
		}
	}
	if c, err := net.Listen("unix", "/tmp/new.sock"); err == nil {
		c.Close()
		t.Error("a new Unix socket")
	}
	for _, name := range []string{"/proc/1", "/etc", "/srv", "/var/lib", "/run/keelstead", "/root", "/home", "/bin", "/run/keelstead-files.sock", "/run/docker.sock"} {
		if list, err := os.ReadDir(name); err == nil && len(list) > 0 {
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
	check(t, filepath.WalkDir("/", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.Type() == fs.ModeSymlink {
			return nil
		}
		if name == "/sys" || name == "/proc" || name == "/dev/pts" {
			return fs.SkipDir
		}
		if syscall.Access(name, 2) == nil && !strings.Contains(" /dev/null /dev/zero /dev/full /dev/random /dev/urandom /dev/tty /dev/ptmx ", " "+name+" ") {
			t.Error("can write to", name)
		}
		return nil
	}))
	fmt.Println("INSIDE-DONE")
}

func TestInsideTheUnit(t *testing.T) {
	base := installed(t)
	self, err := os.Executable()
	check(t, err)
	const program, probe = "/usr/local/bin/keelstead-agent", "/usr/local/bin/ks-files-probe"
	data, err := os.ReadFile(self)
	check(t, err)
	check(t, os.WriteFile(probe, data, 0755))
	units := map[string]string{}
	for _, name := range []string{"keelstead-files@.service", Unit} {
		out, err := exec.Command("systemctl", "show", "--value", "-p", "FragmentPath", strings.Replace(name, "@.", "@x.", 1)).Output()
		check(t, err)
		text, err := os.ReadFile(strings.TrimSpace(string(out)))
		check(t, err)
		units[strings.Replace(name, "keelstead-files", "ks-files-probe", 1)] = string(text)
	}
	text := strings.Replace(units["ks-files-probe@.service"], program+" files-helper", probe+" -test.v -test.run=^TestInsideTheHelper$", 1)
	units["ks-files-probe@.service"] = strings.ReplaceAll(text, program, probe) + "Environment=KS_INSIDE=1\n"
	units["ks-files-probe.socket"] = strings.Replace(units["ks-files-probe.socket"], socket, "/run/ks-files-probe.sock", 1)
	for name, text := range units {
		check(t, os.WriteFile("/run/systemd/system/"+name, []byte(text), 0644))
	}
	t.Cleanup(func() {
		_ = exec.Command("systemctl", "stop", "ks-files-probe.socket").Run()
		for name := range units {
			_ = os.Remove("/run/systemd/system/" + name)
		}
		_ = os.Remove(probe)
		_ = exec.Command("systemctl", "daemon-reload").Run()
	})
	check(t, exec.Command("systemctl", "daemon-reload").Run())
	check(t, exec.Command("systemctl", "start", "ks-files-probe.socket").Run())
	connect(t, base, false, "other", "made") // Another helper that runs beside it.
	var fds []int
	for _, d := range []string{"uploads", "made"} {
		f, err := os.Open(base + "/" + d)
		check(t, err)
		fd, err := detach(Place{Dir: f, Owner: site})
		check(t, err)
		fds = append(fds, fd)
	}
	c, err := net.Dial("unix", "/run/ks-files-probe.sock")
	check(t, err)
	defer c.Close()
	_, _, err = c.(*net.UnixConn).WriteMsgUnix([]byte{2}, unix.UnixRights(fds...), nil)
	check(t, err)
	check(t, c.SetDeadline(time.Now().Add(time.Minute)))
	said, _ := io.ReadAll(c)
	if !strings.Contains(string(said), "INSIDE-DONE") || !strings.Contains(string(said), "--- PASS: TestInsideTheHelper") {
		t.Fatalf("%s", said)
	}
}
