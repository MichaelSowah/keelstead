// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/keelstead/keelstead/internal/management"
)

// TestSFTPServer uses the real service with a real SSH client, from the first
// account of a site to its final deletion. For a throwaway machine only.
func TestSFTPServer(t *testing.T) {
	if os.Getenv("KS_TEST_SFTP") != "1" {
		t.Skip("needs a throwaway server")
	}
	x := newDiskLab(t)
	dir := t.TempDir()
	run := func(stdin, name string, args ...string) (string, error) {
		c := exec.Command(name, args...)
		c.Stdin = strings.NewReader(stdin)
		out, err := c.CombinedOutput()
		return string(out), err
	}
	_, err := run("", "ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-f", dir+"/key")
	must(t, err)
	must(t, os.WriteFile(dir+"/photo.txt", []byte("photo"), 0644))
	must(t, os.Chmod(dir+"/photo.txt", 0644)) // Also with a strict umask. The client sends this mode.
	options := []string{"-F", "/dev/null", "-i", dir + "/key", "-o", "IdentitiesOnly=yes", "-o", "StrictHostKeyChecking=no", "-o", "UserKnownHostsFile=/dev/null", "-o", "BatchMode=yes", "-o", "LogLevel=ERROR", "-P", "2222"}
	client := func(lines string) (string, error) {
		return run(lines+"\n", "sftp", append(append([]string{"-b", "-"}, options...), "ks-media@127.0.0.1")...)
	}
	works := func(lines string) {
		t.Helper()
		if out, err := client(lines); err != nil {
			t.Fatal(out, err)
		}
	}
	refused := func() {
		t.Helper()
		if out, err := client("ls"); err == nil {
			t.Fatal(out)
		}
	}
	normal := string(read(t, "/etc/ssh/sshd_config"))
	in := management.SFTPInput{Username: "ks-media", Label: "Laptop", Home: "/uploads", PublicKey: string(read(t, dir+"/key.pub"))}
	add := func(op string, in management.SFTPInput) {
		t.Helper()
		applyDeployment(t, x.SiteManager, x.now(), op, management.Selection{SFTP: &in})
	}
	add(management.AddSFTP, in)
	works("put " + dir + "/photo.txt\nchmod 777 /uploads\nput " + dir + "/photo.txt /storage/a.txt")
	x.reads(x.uploads+"/photo.txt", "photo")
	x.reads(x.kept+"/a.txt", "photo")
	if x.list(x.place("uploads"))["photo.txt"].Mode != "0640" {
		t.Fatalf("%+v", x.list(x.place("uploads")))
	}
	_, err = x.syncSFTP(t.Context())
	must(t, err)
	if st, err := os.Stat(x.uploads); err != nil || st.Mode().Perm() != 0700 {
		t.Fatal(st.Mode(), err)
	}
	time.Sleep(time.Second) // The journal needs a moment.
	x.countLogins(t.Context())
	page, err := x.ManagementSFTP(t.Context(), x.id)
	if err != nil || len(page.Rows) != 1 || page.Rows[0].LastUsed == "" || page.Rows[0].Problem != "" || page.Problem != "" || !strings.HasPrefix(page.Fingerprint, "SHA256:") {
		t.Fatalf("%+v %v", page, err)
	}

	// Somebody is connected when the folder is replaced.
	c := exec.Command("sftp", append(options, "ks-media@127.0.0.1")...)
	typed, err := c.StdinPipe()
	must(t, err)
	must(t, c.Start())
	ended := make(chan error, 1)
	go func() { ended <- c.Wait() }()
	time.Sleep(time.Second)
	done, err := x.holdFiles(t.Context(), holdStaging, x.now())
	must(t, err)
	refused()
	_, _ = io.WriteString(typed, "ls\n")
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("the connection goes on")
	}
	must(t, os.Rename(x.uploads, x.uploads+".old"))
	must(t, os.Mkdir(x.uploads, 0700))
	must(t, os.Chown(x.uploads, siteUser, -1))
	done()
	_, err = x.syncSFTP(t.Context())
	must(t, err)
	works("put " + dir + "/photo.txt new.txt")
	x.reads(x.uploads+"/new.txt", "photo")
	must(t, os.RemoveAll(x.uploads+".old"))

	must(t, x.ManagementSFTPChange(t.Context(), x.id, management.StopSFTP, management.SFTPInput{Username: "ks-media"}))
	refused()
	add(management.StartSFTP, management.SFTPInput{Username: "ks-media"})
	works("ls")
	if string(read(t, "/etc/ssh/sshd_config")) != normal {
		t.Fatal("the normal SSH has other settings")
	}

	must(t, x.Delete(t.Context(), x.domain, Confirmation(x.now())))
	refused()
	_, err = x.syncSFTP(t.Context())
	must(t, err)
	r, _, _ := openBackup(t, x.SiteManager, x.key, "")
	purge := crashPurger(x.SiteManager)
	purge.readers.uploadUID = siteUser
	p, err := purge.check(t.Context(), x.id, r.ID)
	must(t, err)
	state, err := purge.confirm(t.Context(), x.id, p.Token, approvePurge)
	if err != nil || state.Finished == "" {
		t.Fatal(state, err)
	}
	if out, err := run("", "getent", "passwd", "ks-media"); err == nil {
		t.Fatal(out)
	}
	if x.sftp().Active(t.Context()) {
		t.Fatal("the service runs without an account")
	}
}
