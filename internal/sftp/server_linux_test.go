// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package sftp

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/keelstead/keelstead/internal/sshkeys"
)

// These tests change the users of the server and open port 2222, so they run on
// a throwaway Ubuntu machine only, as root, with the unit installed.

const siteA, siteB = "0a4d2c6e-1111-4111-8111-111111111111", "0b4d2c6e-2222-4222-8222-222222222222"

type lab struct {
	*testing.T
	dir string
	s   Service
}

func newLab(t *testing.T) *lab {
	if os.Getenv("KS_TEST_SFTP") != "1" {
		t.Skip("needs a throwaway server")
	}
	l := &lab{T: t, dir: t.TempDir(), s: Server()}
	l.apply()
	t.Cleanup(func() {
		if _, err := l.s.Apply(context.Background(), nil); err != nil {
			t.Error(err)
		}
	})
	for _, name := range []string{"key", "other"} {
		l.must("ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-f", l.dir+"/"+name)
	}
	l.must("ssh-keygen", "-q", "-t", "rsa", "-b", "2048", "-N", "", "-f", l.dir+"/rsa")
	l.write("/hello.txt", "hello")
	return l
}

func (l *lab) write(name, text string) {
	l.Helper()
	if err := os.WriteFile(l.dir+name, []byte(text), 0644); err != nil {
		l.Fatal(err)
	}
}

func (l *lab) must(name string, args ...string) string {
	l.Helper()
	out, err := exec.Command(name, args...).CombinedOutput()
	if err != nil {
		l.Fatalf("%s %v: %v\n%s", name, args, err, out)
	}
	return string(out)
}

func (l *lab) public(name string) string {
	l.Helper()
	b, err := os.ReadFile(l.dir + "/" + name + ".pub")
	if err != nil {
		l.Fatal(err)
	}
	k, err := sshkeys.ParsePerson(b)
	if err != nil {
		l.Fatal(err)
	}
	return k.Line
}

// folder is one of a site: closed for everybody but the number of all sites.
func (l *lab) folder(name string) Share {
	l.Helper()
	at := filepath.Join(l.dir, "site", name)
	if err := errors.Join(os.MkdirAll(at, 0700), os.Chown(at, 65532, 0), os.WriteFile(at+"/own.txt", []byte("of "+name), 0600), os.Chown(at+"/own.txt", 65532, 65532)); err != nil {
		l.Fatal(err)
	}
	if err := os.Chmod(l.dir+"/site", 0700); err != nil {
		l.Fatal(err)
	}
	f, err := os.Open(at)
	if err != nil {
		l.Fatal(err)
	}
	l.Cleanup(func() { f.Close() })
	return Share{Path: "/uploads", Dir: f, Owner: 65532}
}

func (l *lab) apply(list ...Account) {
	l.Helper()
	done, err := l.s.Lock(l.Context())
	if err != nil {
		l.Fatal(err)
	}
	defer done()
	if wrong, err := l.s.Apply(l.Context(), list); err != nil || len(wrong) != 0 {
		l.Fatal(wrong, err)
	}
}

func (l *lab) options(key string) []string {
	return []string{"-F", "/dev/null", "-i", l.dir + "/" + key, "-o", "IdentitiesOnly=yes", "-o", "StrictHostKeyChecking=no", "-o", "UserKnownHostsFile=/dev/null", "-o", "BatchMode=yes", "-o", "LogLevel=ERROR", "-o", "ConnectTimeout=5"}
}

func (l *lab) sftp(key, user string, lines ...string) (string, error) {
	c := exec.CommandContext(l.Context(), "sftp", append(append([]string{"-b", "-"}, l.options(key)...), "-P", "2222", user+"@127.0.0.1")...)
	c.Stdin = strings.NewReader(strings.Join(lines, "\n") + "\n")
	out, err := c.CombinedOutput()
	return string(out), err
}

func (l *lab) works(key, user string, lines ...string) string {
	l.Helper()
	out, err := l.sftp(key, user, lines...)
	if err != nil {
		l.Fatalf("%s %v: %v\n%s", user, lines, err, out)
	}
	return out
}

func (l *lab) refused(key, user string, lines ...string) string {
	l.Helper()
	out, err := l.sftp(key, user, lines...)
	if err == nil {
		l.Fatalf("%s may do %v\n%s", user, lines, out)
	}
	return out
}

func (l *lab) ssh(key, user, port string, args ...string) (string, error) {
	c := exec.CommandContext(l.Context(), "timeout", append(append([]string{"10", "ssh", "-p", port}, l.options(key)...), append([]string{user + "@127.0.0.1"}, args...)...)...)
	out, err := c.CombinedOutput()
	return string(out), err
}

func normalSSH(t *testing.T) string {
	t.Helper()
	var all strings.Builder
	list, _ := filepath.Glob("/etc/ssh/*")
	more, _ := filepath.Glob("/etc/ssh/*/*")
	for _, name := range append(list, more...) {
		if b, err := os.ReadFile(name); err == nil {
			st, _ := os.Stat(name)
			fmt.Fprintf(&all, "%s %v %v %x\n", name, st.Mode(), st.ModTime(), b)
		}
	}
	return all.String()
}

func account(name, site string, uid int, key string, shares ...Share) Account {
	return Account{Name: name, Site: site, UID: uid, Key: key, Home: "/uploads", On: true, Shares: shares}
}

// Everything that an account may do works, and every way out is closed.
func TestAccount(t *testing.T) {
	l := newLab(t)
	begin, before := time.Now().Truncate(time.Second), normalSSH(t)
	logs := l.folder("logs")
	logs.Path = "/storage/logs"
	l.apply(account("ks-a", siteA, 70001, l.public("key"), l.folder("uploads"), logs), account("ks-b", siteB, 70002, l.public("other"), l.folder("b")), account("ks-rsa", siteB, 70003, l.public("rsa"), l.folder("b")))
	site := l.dir + "/site/uploads"

	l.works("key", "ks-a", "put "+l.dir+"/hello.txt up", "mkdir dir", "rename up dir/file", "get own.txt "+l.dir+"/got", "put "+l.dir+"/hello.txt gone", "rm gone", "chmod 600 dir/file", "put "+l.dir+"/hello.txt /storage/logs/x")
	l.works("rsa", "ks-rsa", "ls /uploads")
	if got := l.must("stat", "-c", "%u:%g:%a", site+"/dir/file", site+"/dir"); got != "65532:65532:600\n65532:65532:750\n" {
		t.Fatal(got)
	}
	if got := l.works("key", "ks-a", "pwd", "ls -1 /"); !strings.Contains(got, "Remote working directory: /uploads") || !strings.Contains(got, "/storage") || strings.Contains(got, "etc") {
		t.Fatal(got)
	}

	if err := os.Symlink("/etc/passwd", site+"/link"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../../b", site+"/up"); err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{
		"ln -s /etc/passwd made", "ln own.txt made", "get link /dev/null", "ls up/", "get /etc/passwd /dev/null", "get ../../../etc/passwd /dev/null",
		"put " + l.dir + "/hello.txt /beside", "mkdir /beside", "rename /uploads /other", "rm /.home", "put " + l.dir + "/hello.txt /storage/beside", "rmdir /uploads",
		"chown 0 own.txt", "chmod 4755 own.txt", "ls /proc", "get /dev/null /dev/null",
	} {
		l.refused("key", "ks-a", line)
	}
	if mode := l.must("stat", "-c", "%a", site+"/own.txt"); mode != "600\n" {
		t.Fatal(mode)
	}
	for name, args := range map[string][]string{"a shell": nil, "a command": {"id"}, "another service": {"-s", "netconf"}, "scp": {"scp -f /uploads/own.txt"}} {
		if out, err := l.ssh("key", "ks-a", "2222", args...); err == nil || strings.Contains(out, "uid=") {
			t.Error(name, out)
		}
	}
	l.tunnels("key", "ks-a", "2222")

	// Another account, another key, root, and a name that nobody has.
	for _, c := range [][2]string{{"other", "ks-a"}, {"key", "ks-b"}, {"key", "root"}, {"key", "ks-nobody"}, {"key", "daemon"}} {
		if out := l.refused(c[0], c[1], "ls"); !strings.Contains(out, "Permission denied (publickey)") {
			t.Error(c, out)
		}
	}

	// At the normal service nothing helps, not even a key of its own.
	l.works("key", "ks-a", "-mkdir .ssh", "put "+l.dir+"/key.pub .ssh/authorized_keys", "chmod 600 .ssh/authorized_keys")
	if out, err := l.ssh("key", "ks-a", "22", "id"); err == nil || !strings.Contains(out, "Permission denied") {
		t.Error("the normal SSH", out)
	}
	l.tunnels("key", "ks-a", "22")
	if normalSSH(t) != before {
		t.Fatal("the normal SSH has other settings")
	}

	// The number of one account opens nothing of another one, even without the
	// folder that hides them.
	for _, file := range []string{l.dir + "/site/b/own.txt", runFolder + "/ks-b/uploads/own.txt", runFolder + "/ks-a/uploads/own.txt", etcFolder + "/host_key"} {
		c := exec.Command("cat", file)
		c.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: 70001, Gid: 70001}}
		if out, err := c.CombinedOutput(); err == nil {
			t.Errorf("%s: %s", file, out)
		}
	}
	if got := l.must("getent", "shadow", "ks-a"); !strings.HasPrefix(got, "ks-a:*:") {
		t.Fatal(got)
	}
	if got := l.must("id", "ks-a"); got != "uid=70001(ks-a) gid=70001(ks-a) groups=70001(ks-a)\n" {
		t.Fatal(got)
	}

	time.Sleep(time.Second) // The journal needs a moment.
	used, err := l.s.Logins(t.Context(), begin)
	if err != nil || used["ks-a"].IsZero() || used["ks-rsa"].IsZero() || !used["ks-b"].IsZero() || !used["root"].IsZero() {
		t.Fatal(used, err)
	}
	if used, err = l.s.Logins(t.Context(), time.Now().Add(time.Hour)); err != nil || len(used) != 0 {
		t.Fatal(used, err)
	}
}

func (l *lab) tunnels(key, user, port string) {
	l.Helper()
	c := exec.Command("ssh", append(l.options(key), "-p", port, "-o", "ExitOnForwardFailure=yes", "-N", "-L", "127.0.0.1:2299:127.0.0.1:22", user+"@127.0.0.1")...)
	if err := c.Start(); err != nil {
		l.Fatal(err)
	}
	time.Sleep(time.Second)
	out, _ := exec.Command("bash", "-c", "exec 3<>/dev/tcp/127.0.0.1/2299; read -t 2 -r x <&3; echo $x").CombinedOutput()
	if strings.Contains(string(out), "SSH-") {
		l.Errorf("a tunnel through port %s", port)
	}
	_ = c.Process.Kill()
	_ = c.Wait()
	for _, args := range [][]string{{"-N", "-R", "127.0.0.1:2298:127.0.0.1:22"}, {"-W", "127.0.0.1:22"}, {"-N", "-w", "0:0"}} {
		c := exec.CommandContext(l.Context(), "timeout", append(append([]string{"5", "ssh", "-p", port, "-o", "ExitOnForwardFailure=yes"}, l.options(key)...), append(args, user+"@127.0.0.1")...)...)
		out, err := c.CombinedOutput()
		var code *exec.ExitError
		if err == nil || strings.Contains(string(out), "SSH-") || errors.As(err, &code) && code.ExitCode() == 124 {
			l.Errorf("%v through port %s: %v %s", args, port, err, out)
		}
	}
}

// session is a client that stays connected.
type session struct {
	in  io.WriteCloser
	out *bytes.Buffer
	end chan error
}

func (l *lab) session(key, user string) *session {
	l.Helper()
	s := &session{out: &bytes.Buffer{}, end: make(chan error, 1)}
	c := exec.Command("sftp", append(l.options(key), "-P", "2222", user+"@127.0.0.1")...)
	c.Stdout, c.Stderr = s.out, s.out
	var err error
	if s.in, err = c.StdinPipe(); err != nil {
		l.Fatal(err)
	}
	if err = c.Start(); err != nil {
		l.Fatal(err)
	}
	go func() { s.end <- c.Wait() }()
	l.Cleanup(func() { _ = c.Process.Kill() })
	for range 100 {
		if list, _ := serving(user); len(list) >= 2 {
			return s
		}
		time.Sleep(50 * time.Millisecond)
	}
	l.Fatal("nobody is connected")
	return nil
}

func (s *session) ended(t *testing.T, want bool) {
	t.Helper()
	// The client notices it only when it asks for something.
	_, _ = io.WriteString(s.in, "ls\n")
	select {
	case <-s.end:
		if !want {
			t.Fatal("the connection ended")
		}
	case <-time.After(700 * time.Millisecond):
		if want {
			t.Fatal("the connection goes on")
		}
	}
}

// What changes for one account ends its connections and no others.
func TestChanges(t *testing.T) {
	l := newLab(t)
	first, second := account("ks-a", siteA, 70001, l.public("key"), l.folder("a")), account("ks-b", siteB, 70002, l.public("key"), l.folder("b"))
	l.apply(first, second)
	b := l.session("key", "ks-b")

	// The same again, and only another home.
	a := l.session("key", "ks-a")
	l.apply(first, second)
	more := l.folder("more")
	a.ended(t, false)

	// Another key.
	first.Key = l.public("other")
	l.apply(first, second)
	a.ended(t, true)
	l.refused("key", "ks-a", "ls")
	l.works("other", "ks-a", "ls")

	// Another folder at the same place, and one more.
	a = l.session("other", "ks-a")
	shown := l.folder("shown")
	first.Shares = []Share{shown, {Path: "/more/x", Dir: more.Dir, Owner: 65532}}
	l.apply(first, second)
	a.ended(t, true)
	l.works("other", "ks-a", "get /uploads/own.txt "+l.dir+"/got", "ls /more/x/own.txt")
	if got, _ := os.ReadFile(l.dir + "/got"); string(got) != "of shown" {
		t.Fatal(string(got))
	}
	a = l.session("other", "ks-a")
	first.Home = "/more/x"
	l.apply(first, second)
	a.ended(t, false)
	if got := l.works("other", "ks-a", "pwd"); !strings.Contains(got, "/more/x") {
		t.Fatal(got)
	}

	// Its site ends its connections. The next Apply lets it in again.
	if err := l.s.EndSite(t.Context(), siteA); err != nil {
		t.Fatal(err)
	}
	a.ended(t, true)
	l.refused("other", "ks-a", "ls")
	l.apply(first, second)
	l.works("other", "ks-a", "ls")

	// Off: the user stays.
	a = l.session("other", "ks-a")
	first.On = false
	l.apply(first, second)
	a.ended(t, true)
	l.refused("other", "ks-a", "ls")
	if users, err := l.s.Users(siteA); err != nil || users["ks-a"] != 70001 {
		t.Fatal(users, err)
	}
	if _, err := os.Lstat(root("ks-a")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}

	// Removed: the user goes too, and the files stay.
	if err := l.s.Forget(t.Context(), "ks-a", siteB); err != nil {
		t.Fatal(err)
	}
	if users, _ := l.s.Users(siteA); len(users) != 1 {
		t.Fatal("the user of another site went")
	}
	if err := l.s.Forget(t.Context(), "ks-a", siteA); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("getent", "passwd", "ks-a").CombinedOutput(); err == nil {
		t.Fatal(string(out))
	}
	if out, err := exec.Command("getent", "group", "ks-a").CombinedOutput(); err == nil {
		t.Fatal(string(out))
	}
	b.ended(t, false)

	// The last one stops the service, and nothing listens any more.
	second.On = false
	l.apply(second)
	b.ended(t, true)
	if l.s.Active(t.Context()) {
		t.Fatal("the service still runs")
	}
	if list, err := mounts(runFolder); err != nil || len(list) != 0 {
		t.Fatal(list, err)
	}
	if _, err := os.Stat(l.dir + "/site/shown/own.txt"); err != nil {
		t.Fatal(err)
	}
}

func TestNames(t *testing.T) {
	l := newLab(t)
	for _, name := range []string{"root", "daemon", "ssh", "sudo"} { // The last is a group.
		if err := l.s.Free(t.Context(), name, siteA); name != "ssh" && !errors.Is(err, NameTaken) {
			t.Error(name, err)
		}
	}
	if err := l.s.Free(t.Context(), "ks-free", siteA); err != nil {
		t.Fatal(err)
	}
	// A user that somebody made, and one that lost its mark, are never touched.
	l.must("useradd", "-M", "ks-person")
	t.Cleanup(func() { l.must("userdel", "ks-person") })
	person := l.must("getent", "passwd", "ks-person")
	good := account("ks-a", siteA, 70001, l.public("key"), l.folder("a"))
	wrong, err := l.s.Apply(t.Context(), []Account{account("ks-person", siteA, 70005, l.public("key"), l.folder("a")), good})
	if err != nil || len(wrong) != 1 || !errors.Is(wrong["ks-person"], NameTaken) {
		t.Fatal(wrong, err)
	}
	l.works("key", "ks-a", "ls")
	l.refused("key", "ks-person", "ls")
	if err = l.s.Forget(t.Context(), "ks-person", siteA); err != nil {
		t.Fatal(err)
	}
	if l.must("getent", "passwd", "ks-person") != person {
		t.Fatal("the user changed")
	}
	if n, err := l.s.Number(t.Context(), []int{70000}); err != nil || n != 70002 {
		t.Fatal(n, err)
	}
	// The user has no home that it could write to, and a password that somebody
	// gave it goes away.
	l.must("usermod", "-p", "x", "ks-a")
	l.apply(good)
	if got := l.must("getent", "shadow", "ks-a"); !strings.HasPrefix(got, "ks-a:*:") {
		t.Fatal(got)
	}
	// A group that was left halfway is used again.
	l.must("groupadd", "-g", "70009", "ks-half")
	l.apply(good, account("ks-half", siteA, 70009, l.public("key"), l.folder("a")))
	l.works("key", "ks-half", "ls")
	// Its number counts as used, so the next try has another one.
	l.must("groupadd", "-g", "70010", "ks-again")
	if err := l.s.Free(t.Context(), "ks-again", siteA); err != nil {
		t.Fatal(err)
	}
	l.apply(good, account("ks-again", siteA, 70011, l.public("key"), l.folder("a")))
	l.works("key", "ks-again", "ls")
	if got := l.must("getent", "group", "ks-again"); got != "ks-again:x:70011:\n" {
		t.Fatal(got)
	}
}

// Another program at the port is named, and the accounts work once it is gone.
func TestPort(t *testing.T) {
	l := newLab(t)
	a := account("ks-a", siteA, 70001, l.public("key"), l.folder("a"))
	c := exec.Command("python3", "-m", "http.server", "2222")
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Second)
	_, err := l.s.Apply(t.Context(), []Account{a})
	if !errors.Is(err, PortTaken) {
		t.Error(err)
	}
	_ = c.Process.Kill()
	_ = c.Wait()
	l.apply(a)
	l.works("key", "ks-a", "ls")
	id, err := l.s.Identity()
	if _, e := sshkeys.Parse([]byte(id)); err != nil || e != nil {
		t.Fatal(id, err, e)
	}
	// The identity stays when the last account goes and a new one comes.
	l.apply()
	l.apply(a)
	if again, _ := l.s.Identity(); again != id {
		t.Fatal("another identity")
	}
}

// What /run had is gone after a restart of the server. The next Apply brings it
// back with the same identity. scripts/acceptance/sftp/run.sh restarts between
// the two halves.
func TestReboot(t *testing.T) {
	half, at := os.Getenv("KS_TEST_SFTP_REBOOT"), "/var/lib/ks-sftp-reboot"
	if half == "" {
		t.Skip("needs a restart of the server")
	}
	l := &lab{T: t, dir: at, s: Server()}
	if half == "before" {
		if err := os.MkdirAll(at, 0755); err != nil {
			t.Fatal(err)
		}
		l.must("ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-f", at+"/key")
	} else if l.s.Active(t.Context()) {
		t.Fatal("the service came before its folders")
	}
	a := account("ks-reboot", siteA, 70001, l.public("key"), l.folder("a"))
	l.apply(a)
	id, err := l.s.Identity()
	if err != nil {
		t.Fatal(err)
	}
	l.works("key", "ks-reboot", "ls /uploads/own.txt")
	if half == "before" {
		l.write("/identity", id)
		return
	}
	if b, _ := os.ReadFile(at + "/identity"); string(b) != id {
		t.Fatal("another identity")
	}
	l.apply()
	if err = os.RemoveAll(at); err != nil {
		t.Fatal(err)
	}
}
