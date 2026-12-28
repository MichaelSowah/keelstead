// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"

	"github.com/keelstead/keelstead/internal/host"
)

// The program goes on when the SSH connection is gone, also if it prints a step.
func TestCIGoesOnWithoutItsConnection(t *testing.T) {
	const fixture = "KEELSTEAD_LOST_CONNECTION"
	if path := os.Getenv(fixture); path != "" {
		defer withoutConnection()()
		for range 3 {
			_, _ = os.Stderr.WriteString("a step\n")
			_, _ = os.Stdout.WriteString("an answer\n")
		}
		if err := os.WriteFile(path, nil, 0600); err != nil {
			t.Fatal(err)
		}
		return
	}
	path := filepath.Join(t.TempDir(), "done")
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	read.Close()
	defer write.Close()
	cmd := exec.Command(os.Args[0], "-test.run=^"+t.Name()+"$")
	cmd.Env = append(os.Environ(), fixture+"="+path)
	cmd.Stdout, cmd.Stderr = write, write
	_ = cmd.Run() // The test program cannot print its result either.
	if _, err = os.Stat(path); err != nil {
		t.Fatal(err)
	}
}

func TestCIRequest(t *testing.T) {
	image := "ghcr.io/demo/api@sha256:" + strings.Repeat("a", 64)
	n, ref, err := ciRequest("deploy 7 " + image)
	if err != nil || n != 7 || ref != image {
		t.Fatal(n, ref, err)
	}
	for _, v := range []string{"", "site run", "deploy 0 ghcr.io/demo/api:tag", "deploy -1 " + image, "deploy 00 " + image, "deploy 0 " + image + " extra", "deploy 0 " + image + "\n", "deploy  0 " + image, "deploy 0 other.test " + image} {
		if _, _, err := ciRequest(v); err == nil {
			t.Fatal(v)
		}
	}
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	key, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	line := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key)))
	got, actor, err := ciKey(strings.NewReader(line + " runner\n"))
	if err != nil || got != line || len(actor) != 64 {
		t.Fatal(err)
	}
	for _, v := range []string{"invalid", line + "\n" + line, "restrict " + line, strings.Repeat("x", 4097)} {
		if _, _, err = ciKey(strings.NewReader(v)); err == nil {
			t.Fatal("unexpected key")
		}
	}
}

func TestCIFilesRequest(t *testing.T) {
	commit, sum := strings.Repeat("c", 40), strings.Repeat("a", 64)
	for _, commit := range []string{commit, sum} {
		want := host.CIRequest{Revision: 7, Commit: commit, Size: 100, SHA256: sum}
		if got, ok := ciFilesRequest("deploy-files 7 " + commit + " 100 " + sum); !ok || got != want {
			t.Fatal(got, ok)
		}
	}
	for _, v := range []string{"deploy-files", "deploy-files 7 " + commit + " 100", "deploy-files -1 " + commit + " 100 " + sum, "deploy-files 07 " + commit + " 100 " + sum,
		"deploy-files 7 main 100 " + sum, "deploy-files 7 " + strings.ToUpper(commit) + " 100 " + sum, "deploy-files 7 " + commit + " 0 " + sum, "deploy-files 7 " + commit + " -5 " + sum,
		"deploy-files 7 " + commit + " +5 " + sum, "deploy-files 7 " + commit + " 0x10 " + sum, "deploy-files 7 " + commit + " 99999999999999999999 " + sum,
		"deploy-files 7 " + commit + " 100 " + sum[1:], "deploy-files 7 " + commit + " 100 " + sum + " x", "deploy-files 7 " + commit + " 100 " + sum + "\n", "deploy 7 " + commit + " 100 " + sum} {
		if got, ok := ciFilesRequest(v); ok {
			t.Fatal(v, got)
		}
	}
}

// Nothing that a stolen key can send gets past the first look, whatever the
// line in root's file says.
func TestCIReceiveRefusesBeforeItOpensAnything(t *testing.T) {
	id, key := "11111111-1111-4111-8111-111111111111", strings.Repeat("a", 64)
	image := "ghcr.io/demo/api@sha256:" + key
	run := func(raw string, args ...string) (int, string) {
		t.Helper()
		t.Setenv("SSH_ORIGINAL_COMMAND", raw)
		var out, errs strings.Builder
		code := ciCommand(append([]string{"receive"}, args...), strings.NewReader(""), &out, &errs, host.SiteManager{})
		if out.Len() != 0 {
			t.Fatal(out.String())
		}
		return code, errs.String()
	}
	for _, args := range [][]string{
		{}, {id}, {id, key, "x"}, {key, id}, {id, strings.ToUpper(key)}, {id, key[1:]}, {"../" + id, key}, {id, "--public"},
		{"shop.test", id, "public"}, {"shop.test", "x", "public", key}, {"shop.test", id, "public", key, "x"},
	} {
		if code, said := run("status", args...); code != 2 || said != "Invalid CI operation.\n" {
			t.Fatal(args, code, said)
		}
	}
	for _, raw := range []string{
		"", "bash", "sh -c id", "status; id", "status\nid", " status", "STATUS", "deploy", "deploy 1", "deploy 1 " + image + "; id", "deploy 1 $(id)", "deploy 1 `id`",
		"deploy 1 --help", "deploy 01 " + image, "deploy 1 " + image + "\x00", "deploy-files 1", "deploy-files 1 main 5 " + key, "deploy-files 1 " + key + " 5 " + key + "; id", "site delete shop.test", "ci remove", "env", "scp -t /", "internal-sftp",
		"rsync --server . /", strings.Repeat("deploy ", 1<<14), "deploy 1 " + strings.Repeat("a", 1<<16),
	} {
		if strings.Contains(raw, "\x00") {
			continue // The environment cannot hold it.
		}
		for _, args := range [][]string{{id, key}, {"shop.test", id, "public", key}} {
			if code, said := run(raw, args...); code != 2 || said != "Invalid CI operation.\n" {
				t.Fatalf("%.40q: %d %s", raw, code, said)
			}
		}
	}
}

func TestCIInstallInput(t *testing.T) {
	for _, args := range [][]string{
		{"install", "shop.test"}, {"install", "shop.test", "ssh-ed25519 AAAA"}, {"remove", "shop.test"},
		{"install", "shop.test", "--key="}, {"install", "shop.test", "--key=SHA256:" + strings.Repeat("a", 43)},
		{"install", "shop.test", "--key=ssh-ed25519 AAAA\nssh-ed25519 BBBB"}, {"remove", "shop.test", "--key=x"}, {"remove", "shop.test", "--key=SHA256:x"},
	} {
		var out, errs strings.Builder
		if code := ciCommand(args, strings.NewReader(""), &out, &errs, host.SiteManager{}); code == 0 || out.Len() != 0 || errs.Len() == 0 {
			t.Fatal(args, code, out.String(), errs.String())
		}
	}
}
