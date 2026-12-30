// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package sftp

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// The agent runs with a strict umask, and the account must get into each of
// these folders. A folder that was there keeps its mode.
func TestOpenFolders(t *testing.T) {
	// Umask is process-wide. Keep this test sequential.
	defer syscall.Umask(syscall.Umask(0077))
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := openFolders(dir, "media/storage/app"); err != nil {
			t.Fatal(err)
		}
	}
	for name, want := range map[string]os.FileMode{"": 0700, "media": 0755, "media/storage": 0755, "media/storage/app": 0755} {
		info, err := os.Lstat(filepath.Join(dir, name))
		if err != nil || !info.IsDir() || info.Mode().Perm() != want {
			t.Errorf("%q: %v %v", name, info.Mode(), err)
		}
	}
}

func TestLogins(t *testing.T) {
	got := logins(`1767000000.100200 host sshd[10]: Accepted publickey for media from 10.0.0.1 port 1 ssh2: ED25519 SHA256:a
1767000100.100200 host sshd[11]: Accepted publickey for media from 10.0.0.1 port 1 ssh2: ED25519 SHA256:a
1767000050.100200 host sshd[11]: Accepted publickey for media from 10.0.0.1 port 1 ssh2: ED25519 SHA256:a
1767000200.100200 host sshd[12]: Invalid user Accepted publickey for shop from 10.0.0.1 port 1
1767000200.100200 host sshd[12]: error: Accepted publickey for shop from 10.0.0.1
1767000300 host sshd[13]: Accepted publickey for shop-2 from ::1 port 1 ssh2: RSA SHA256:b
-- No entries --
`)
	if len(got) != 2 || !got["media"].Equal(time.Unix(1767000100, 0)) || !got["shop-2"].Equal(time.Unix(1767000300, 0)) {
		t.Fatal(got)
	}
}

func TestPeople(t *testing.T) {
	got := people("root:x:0:0:root:/root:/bin/bash\nbroken\nmedia:x:70001:70001:Keelstead SFTP of site a:/h:/usr/sbin/nologin\n+::::::\n")
	if len(got) != 2 || got[1] != (person{"media", "Keelstead SFTP of site a", "/h", "/usr/sbin/nologin", 70001, 70001}) {
		t.Fatalf("%+v", got)
	}
	ranges := "ubuntu:69990:20\nbroken:a:b\n\nother:100000:65536\n"
	for n, want := range map[int]bool{69989: false, 69990: true, 70009: true, 70010: false, 100000: true, 165536: false} {
		if inRanges(ranges, n) != want {
			t.Error(n)
		}
	}
}

// A process of one account is never taken for that of another.
func TestTitled(t *testing.T) {
	for title, want := range map[string]bool{
		"sshd: media [priv]": true, "sshd: media@internal-sftp\x00\x00": true, "sshd: media@notty": true, "sshd: media": true, "sshd: media [net]": true,
		"sshd-session: media [priv]": true, "sshd-session: media@internal-sftp": true, "sshd-session: media-2": false,
		"sshd: media-2 [priv]": false, "sshd: unknown [priv]": false, "sshd: /usr/sbin/sshd -D -e -f x [listener] 0 of 20-60 startups": false,
		"sshd: [accepted]": false, "": false, "vim sshd: media": false,
	} {
		if titled([]byte(title), "media") != want {
			t.Errorf("%q", title)
		}
	}
}

func TestSettings(t *testing.T) {
	text := settings("/etc/x", "/run/x")
	for _, want := range []string{"\nUsePAM no\n", "\nPasswordAuthentication no\n", "\nDisableForwarding yes\n", "\nPermitTTY no\n", "\nPermitRootLogin no\n", "\nChrootDirectory /run/x/%u\n", "\nAuthorizedKeysFile /etc/x/keys/%u\n", "\nForceCommand internal-sftp "} {
		if !strings.Contains(text, want) {
			t.Errorf("no %q", want)
		}
	}
	if strings.Contains(text, "%!") {
		t.Fatal(text)
	}
}
