// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/routing"
	"github.com/keelstead/keelstead/internal/sshkeys"
)

// sshdLab is a real SSH service with the real program. It writes to the places
// of a real server, so it runs only in a throwaway container, started by
// scripts/acceptance/ci-keys.sh.
type sshdLab struct {
	*ciTest
	dir string
}

func startSSHD(t *testing.T) *sshdLab {
	t.Helper()
	if os.Getenv("KEELSTEAD_SSHD_LAB") != "1" {
		t.Skip("needs scripts/acceptance/ci-keys.sh")
	}
	if inventory.NewestVersion < inventory.CISchemaVersion {
		t.Fatal("build this test with -tags standin33")
	}
	const file = "/root/.ssh/authorized_keys"
	for _, path := range []string{file, production.data, production.config} {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Fatal("not a fresh container:", path)
		}
	}
	command(t, "", "ssh-keygen", "-A")
	must(t, os.MkdirAll("/run/sshd", 0755))
	must(t, os.WriteFile("/etc/ssh/sshd_config.d/lab.conf", []byte("Port 2222\nListenAddress 127.0.0.1\nPermitRootLogin prohibit-password\n"), 0644))
	must(t, os.MkdirAll("/root/.ssh", 0700))
	service := exec.Command("/usr/sbin/sshd", "-D", "-e")
	var log bytes.Buffer
	service.Stdout, service.Stderr = &log, &log
	must(t, service.Start())
	t.Cleanup(func() {
		service.Process.Kill()
		service.Wait()
		if t.Failed() {
			t.Log(log.String())
		}
	})
	for i := 0; ; i++ {
		if c, err := net.Dial("tcp", "127.0.0.1:2222"); err == nil {
			c.Close()
			break
		} else if i == 50 {
			t.Fatal(err)
		}
		time.Sleep(100 * time.Millisecond)
	}
	_, o, _ := sandbox(t)
	must(t, os.MkdirAll(filepath.Dir(filepath.Dir(production.sites)), 0755))
	_, err := production.initialize(o, testMount)
	must(t, err)
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(200) }))
	t.Cleanup(web.Close)
	d := &testDocker{port: uint16(web.Listener.Addr().(*net.TCPAddr).Port)}
	m := SiteManager{host: production, supported: Supported, services: func() []Check { return nil }, connect: func() (candidateEngine, error) { return d, nil },
		router: &testRoutes{file: routing.Config{File: []byte(routing.Bootstrap)}}, tools: siteTools{address: func() string { return "127.0.0.1" }}}
	return &sshdLab{&ciTest{SiteManager: m, engine: d, file: file}, t.TempDir()}
}

func command(t *testing.T, input, name string, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), name, args...)
	cmd.Stdin = strings.NewReader(input)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s %s: %v\n%s", name, args, err, out)
	}
	return string(out)
}

// key makes a pair as a person does, and returns its private file.
func (l *sshdLab) key(t *testing.T, name string) (string, sshkeys.Key) {
	t.Helper()
	path := filepath.Join(l.dir, name)
	command(t, "", "ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-C", "ci", "-f", path)
	k, err := sshkeys.Parse(read(t, path+".pub"))
	must(t, err)
	return path, k
}

// ssh connects as GitHub does: with one key, and only to the known server.
func (l *sshdLab) ssh(t *testing.T, key, input string, args ...string) (string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	base := []string{"-F", "none", "-p", "2222", "-o", "BatchMode=yes", "-o", "IdentitiesOnly=yes", "-o", "StrictHostKeyChecking=yes", "-o", "UserKnownHostsFile=" + l.dir + "/hosts", "-i", key}
	cmd := exec.CommandContext(ctx, "ssh", append(base, args...)...)
	cmd.Stdin = strings.NewReader(input)
	cmd.WaitDelay = time.Second
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func TestCIKeyAgainstARealSSHService(t *testing.T) {
	l := startSSHD(t)
	const program = "/usr/local/bin/keelstead"
	const to = "root@127.0.0.1"
	s, other := l.online(t, "shop.test", "local"), l.online(t, "other.test", "local")

	// Root's own key and a comment are there before, without a last newline.
	adminKey, admin := l.key(t, "admin")
	before := "# keys of the team\n\n" + admin.Line + " me@laptop"
	must(t, os.WriteFile(l.file, []byte(before), 0600))

	p := l.page(t, s)
	hosts := ""
	for _, v := range p.Values {
		if v.Name == "DEPLOY_KNOWN_HOSTS" {
			hosts = v.Value
		}
	}
	if p.SSH != "" || p.Port != 2222 || !strings.HasPrefix(hosts, "[127.0.0.1]:2222 ssh-ed25519 ") {
		t.Fatal(p.SSH, p.Port, hosts)
	}
	must(t, os.WriteFile(l.dir+"/hosts", []byte(hosts+"\n"), 0600))
	if out, err := l.ssh(t, adminKey, "", to, "id"); err != nil || !strings.Contains(out, "uid=0") {
		t.Fatal("the lab itself does not work", out, err)
	}

	path, k := l.key(t, "github")
	p = l.change(t, s, management.CIAddKey, management.CIInput{Name: "github", PublicKey: string(read(t, path+".pub"))})
	if out, err := l.ssh(t, path, "", to, "status"); err == nil || !strings.Contains(out, "Permission denied") {
		t.Fatal("works before the installation", out)
	}
	// The command that the page shows, as root pastes it.
	command(t, "", "sh", "-c", strings.Replace(p.Keys[0].Install, "keelstead", program, 1))
	line := sshkeys.Restricted(s.ID, k) + "\n"
	if got := string(read(t, l.file)); got != before+"\n"+line {
		t.Fatal(got)
	}
	status := func(key string) string {
		t.Helper()
		out, err := l.ssh(t, key, "", to, "status")
		if err != nil {
			t.Fatal(out, err)
		}
		return out
	}
	if out := status(path); !strings.Contains(out, `"revision":1`) || !strings.Contains(out, ciImage("a")) {
		t.Fatal(out)
	}
	if out, err := l.ssh(t, adminKey, "", to, "id"); err != nil || !strings.Contains(out, "uid=0") {
		t.Fatal("root's own key stopped working", out, err)
	}

	// Everything else that the key could try. Each attempt runs the one program
	// or nothing at all.
	stolen := func(what string, want string, input string, args ...string) {
		t.Helper()
		out, err := l.ssh(t, path, input, args...)
		if err == nil || !strings.Contains(out, want) || strings.Contains(out, "uid=") || strings.Contains(out, "root:") || strings.Contains(out, "PWNED") {
			t.Errorf("%s: %v\n%s", what, err, out)
		}
	}
	const invalid = "Invalid CI operation."
	stolen("login", invalid, "id\n", to)
	stolen("terminal", "PTY allocation request failed", "id\n", "-tt", to)
	stolen("terminal with a command", "PTY allocation request failed", "", "-tt", to, "bash -i")
	for _, raw := range []string{"id", "bash -c id", "status; id", "status && id", "status | id", "$(id)", "`id`", "status\nid", "cat /etc/shadow", "scp -f /etc/shadow", "/usr/lib/openssh/sftp-server", program + " site list",
		"ci receive " + other.ID + " " + k.Fingerprint, "deploy 1 " + ciImage("b") + ";id", "deploy 0 --help"} {
		stolen(raw, invalid, "", to, raw)
	}
	// The service keeps the message of a subsystem, but not the exit code.
	stolen("a file service", "", "", "-s", to, "sftp")
	if out, err := l.ssh(t, path, "", "-s", to, "sftp"); err == nil || err.Error() != "exit status 2" {
		t.Error("another program answered", out, err)
	}
	stolen("another user", "Permission denied", "", "nobody@127.0.0.1", "status")
	must(t, os.WriteFile("/root/.ssh/rc", []byte("echo PWNED >> "+l.dir+"/rc\n"), 0755))
	must(t, os.WriteFile("/root/.ssh/environment", []byte("SSH_ORIGINAL_COMMAND=id\n"), 0600))
	stolen("variables", invalid, "", "-o", "SetEnv=LC_ALL=x KEELSTEAD_DATA=/tmp LD_PRELOAD=/tmp/x.so", to, "id")
	status(path)
	if _, err := os.Lstat(l.dir + "/rc"); !os.IsNotExist(err) {
		t.Error("a login script ran")
	}

	// Tunnels. The service here answers on a port that only this server sees.
	inside := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("INSIDE")) }))
	defer inside.Close()
	target := strings.TrimPrefix(inside.URL, "http://")
	for _, c := range []struct {
		name string
		key  string
		args []string
		open bool
	}{
		{"-W with root's key", adminKey, []string{"-W", target, to}, true},
		{"-W", path, []string{"-W", target, to}, false},
	} {
		out, _ := l.ssh(t, c.key, "GET / HTTP/1.0\r\n\r\n", c.args...)
		if strings.Contains(out, "INSIDE") != c.open {
			t.Errorf("%s: %s", c.name, out)
		}
	}
	stolen("a port of the server", "forwarding failed", "", "-N", "-o", "ExitOnForwardFailure=yes", "-R", "127.0.0.1:2323:"+target, to)
	stolen("a socket of the server", "forwarding failed", "", "-N", "-o", "ExitOnForwardFailure=yes", "-R", l.dir+"/sock:"+target, to)
	for _, unix := range []string{"/run/docker.sock", "/run/keelstead/agent.sock"} {
		stolen("the socket "+unix, "", "GET / HTTP/1.0\r\n\r\n", "-W", unix, to)
	}
	stolen("a network", "", "", "-N", "-w", "any", "-o", "ExitOnForwardFailure=yes", to)
	// The service says itself what the line allows: only its command, and no
	// agent, port, terminal, login script or X11.
	if out, _ := l.ssh(t, path, "", "-v", "-A", "-X", to, "status"); !strings.Contains(out, "key options: command\n") && !strings.Contains(out, "key options: command\r\n") {
		t.Error(out)
	}

	// The same key can never get a second line, also not for another site.
	if out, err := exec.Command(program, "ci", "install", other.Domain, "--key="+k.Line).CombinedOutput(); err == nil {
		t.Fatal(string(out))
	}

	// Stop in the dashboard: the next request is refused, with a clear reason.
	l.change(t, s, management.CIStopKey, management.CIInput{ID: k.Fingerprint})
	for _, raw := range []string{"status", "deploy 1 " + ciImage("b")} {
		stolen("stopped "+raw, "stopped_key: This key was stopped in Keelstead.", "", to, raw)
	}
	applyDeployment(t, l.SiteManager, s, management.AllowCI, management.Selection{CIKey: k.Fingerprint})
	status(path)

	// Remove, by the command of the page, and the line comes back by hand.
	command(t, "", "sh", "-c", strings.Replace(l.page(t, s).Keys[0].Remove, "keelstead", program, 1))
	if got := string(read(t, l.file)); got != before+"\n" {
		t.Fatal(got)
	}
	stolen("removed", "Permission denied", "", to, "status")
	l.appendLine(t, line)
	stolen("removed and back", "stopped_key", "", to, "status")

	// A line from before this version, written by hand and never used.
	oldPath, old := l.key(t, "old")
	oldLine := command(t, old.Line, program, "ci", "key", s.Domain, "--local")
	if oldLine != oldLineOf(oldGrant(s, "local", old), old) {
		t.Fatal(oldLine)
	}
	l.appendLine(t, oldLine)
	if keyState(l.page(t, s), old) != "old" || !strings.Contains(status(oldPath), `"revision":1`) {
		t.Fatal("an old line changed")
	}
	l.change(t, s, management.CIStopKey, management.CIInput{ID: old.Fingerprint})
	if out, err := l.ssh(t, oldPath, "", to, "status"); err == nil || !strings.Contains(out, "stopped_key") {
		t.Fatal(out)
	}
}

// The real answers of sshd -T for settings under which a key cannot work.
func TestRealSSHSettings(t *testing.T) {
	if os.Getenv("KEELSTEAD_SSHD_LAB") != "1" {
		t.Skip("needs scripts/acceptance/ci-keys.sh")
	}
	command(t, "", "ssh-keygen", "-A")
	// As after a start of the server, before the first connection.
	must(t, os.Remove("/run/sshd"))
	defer syscall.Umask(syscall.Umask(0077))
	const conf = "/etc/ssh/sshd_config.d/00-case.conf"
	defer os.Remove(conf)
	service := sshkeys.Root()
	// The first question makes the folder that the service names. Any other
	// failure makes nothing.
	must(t, os.WriteFile(conf, []byte("Port nonsense\n"), 0644))
	service.Look(t.Context())
	if _, err := os.Lstat("/run/sshd"); !os.IsNotExist(err) {
		t.Fatal("made a folder for another failure", err)
	}
	// Whatever the settings refuse, a line from before stays in sight.
	const file = "/root/.ssh/authorized_keys"
	k := ciTestKey(t)
	line := oldLineOf(Grant{Domain: "shop.test", SiteID: uuid.NewString(), Mode: "local", Actor: k.Fingerprint}, k)
	must(t, os.MkdirAll(filepath.Dir(file), 0700))
	must(t, os.WriteFile(file, []byte(line), 0600))
	for _, c := range []struct{ config, want string }{
		{"", ""},
		{"PermitRootLogin no", "root_login"},
		{"PermitRootLogin forced-commands-only", ""},
		{"PubkeyAuthentication no", "root_login"},
		{"AuthorizedKeysCommand /usr/bin/true\nAuthorizedKeysCommandUser nobody", "keys_program"},
		{"DenyUsers root", "root_login"},
		{"AllowUsers someone", "root_login"},
		{"AllowGroups sudo", "root_login"},
		{"AllowUsers someone root", ""},
		{"ForceCommand /usr/bin/true", "root_login"},
		{"AuthenticationMethods publickey,password", "root_login"},
		{"Match User root\n PermitRootLogin no", "root_login"},
		{"PermitRootLogin no\nMatch User root\n PermitRootLogin prohibit-password", ""},
		{"Match Address 10.0.0.0/8\n PermitRootLogin yes\nMatch Address *,!10.0.0.0/8\n PermitRootLogin no", "root_login"},
		{"AuthorizedKeysFile none", "root_login"},
		{"AcceptEnv COLORTERM NO_COLOR", ""},
		{"AcceptEnv LC_ALL GODEBUG", "accept_env"},
		{"AcceptEnv *", "accept_env"},
		{"Match User root\n AcceptEnv HTTPS_PROXY", "accept_env"},
		{"AuthorizedKeysFile /etc/ssh/keys/%u", ""},
		{"Port nonsense", "ssh_unavailable"},
	} {
		must(t, os.WriteFile(conf, []byte(c.config+"\n"), 0644))
		look := service.Look(t.Context())
		if got := sshProblem(look.Problem); got != c.want {
			t.Errorf("%q: %q, want %q", c.config, got, c.want)
		}
		if elsewhere := strings.Contains(c.config, "/etc/ssh/keys"); (len(look.Entries) == 0) != elsewhere {
			t.Errorf("%q: %v", c.config, look.Entries)
		}
	}
	if info, err := os.Lstat("/run/sshd"); err != nil || info.Mode() != os.ModeDir|0755 {
		t.Error("not the folder that the service makes itself", info, err)
	}
}
