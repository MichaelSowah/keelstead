// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestJournalResume(t *testing.T) {
	_, o, _ := sandbox(t)
	dir := t.TempDir()
	must(t, os.Chmod(dir, 0700))
	var calls []string
	fail := true
	steps := []phase{
		{"repo", "repo", func() error { calls = append(calls, "repo"); return nil }},
		{"packages", "packages", func() error {
			calls = append(calls, "packages")
			j, err := loadJournal(dir)
			must(t, err)
			if j.Phase != "packages" || j.Options != o {
				t.Fatal("missing durable intent")
			}
			if fail {
				return errors.New("unavailable")
			}
			return nil
		}},
		{"init", "init", func() error { calls = append(calls, "init"); return nil }},
	}
	err := apply(dir, installJournal{Options: o}, steps, io.Discard)
	if err == nil {
		t.Fatal("failed phase marked as successful")
	}
	fail = false
	for range 2 {
		j, err := loadJournal(dir)
		must(t, err)
		must(t, apply(dir, j, steps, io.Discard))
	}
	if strings.Join(calls, " ") != "repo packages packages init" {
		t.Fatalf("wrong resume order %v", calls)
	}
	must(t, os.WriteFile(filepath.Join(dir, "install.json"), []byte("bad"), 0600))
	if _, err = loadJournal(dir); err == nil {
		t.Fatal("ignored broken journal")
	}
}

func TestServiceFailureBlocksInitialization(t *testing.T) {
	_, o, _ := sandbox(t)
	dir := t.TempDir()
	must(t, os.Chmod(dir, 0700))
	failure := errors.New("inactive")
	var initialized bool
	phases := []phase{
		{"services", "start", func() error {
			return activateServices(func() error { return nil }, func() []Check {
				return []Check{{"Docker Engine", nil}, {"Caddy", failure}, {"PostgreSQL", nil}}
			})
		}},
		{"initialize", "init", func() error { initialized = true; return nil }},
	}
	err := apply(dir, installJournal{Options: o}, phases, io.Discard)
	if !errors.Is(err, failure) || !strings.Contains(err.Error(), "Caddy") || initialized {
		t.Fatalf("expected to stop at Caddy, got %v, initialized=%v", err, initialized)
	}
	j, err := loadJournal(dir)
	must(t, err)
	if j.Phase != "services" {
		t.Fatalf("unexpected phase %q", j.Phase)
	}
	failure = nil
	must(t, apply(dir, j, phases, io.Discard))
	if !initialized {
		t.Fatal("did not initialize after successful retry")
	}
}

func TestManagedDirectoryRestrictiveUmask(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "caddy")
	path := filepath.Join(dir, "Caddyfile")
	data := []byte("config")
	// Umask is process-wide. Keep this test sequential.
	defer syscall.Umask(syscall.Umask(0077))
	must(t, managedFile(path, data))
	for name, want := range map[string]os.FileMode{dir: 0755, path: 0644} {
		info, err := os.Stat(name)
		must(t, err)
		if info.Mode().Perm() != want {
			t.Fatalf("%s: got %o, want %o", name, info.Mode().Perm(), want)
		}
	}
	must(t, os.Chmod(dir, 0700))
	must(t, managedFile(path, data))
	info, err := os.Stat(dir)
	must(t, err)
	if info.Mode().Perm() != 0700 {
		t.Fatal("changed existing directory permissions")
	}
}

func TestManagedFile(t *testing.T) {
	dir := t.TempDir()
	must(t, os.Chmod(dir, 0700))
	path := filepath.Join(dir, "test")
	data := []byte("first")
	must(t, managedFile(path, data))
	must(t, managedFile(path, data))
	if managedFile(path, []byte("replacement")) == nil || !bytes.Equal(read(t, path), data) {
		t.Fatal("changed existing configuration")
	}
	must(t, os.Symlink(path, path+"-link"))
	if managedFile(path+"-link", data) == nil {
		t.Fatal("followed symlink")
	}
}

func TestInstallConfig(t *testing.T) {
	_, o, _ := sandbox(t)
	path := filepath.Join(t.TempDir(), "install.yaml")
	good := "recipient: " + o.Recipient + "\n"
	must(t, os.WriteFile(path, []byte(good), 0600))
	parsed, err := ParseInstallConfig(path)
	must(t, err)
	if parsed.Recipient != o.Recipient || parsed.RecoveryDir != "" {
		t.Fatal("wrong config")
	}
	for _, bad := range []string{"", good + "private_key: private-input\n", good + "---\n" + good, good + good, "recipient: private-input", good + "recovery_dir: relative"} {
		must(t, os.WriteFile(path, []byte(bad), 0600))
		if _, err = ParseInstallConfig(path); err == nil || strings.Contains(err.Error(), "private-input") {
			t.Fatal("unsafe config handling")
		}
	}
}

func TestConflictPolicy(t *testing.T) {
	const list = "bash installed\nnginx installed\npostgresql-16 installed\ndocker-ce installed\ncontainerd.io installed\ncaddy installed\nmysql-server-8.0 installed\n"
	if got := conflictingPackages(list, false); len(got) != 6 {
		t.Fatalf("missing conflict %v", got)
	}
	if got := conflictingPackages(list, true); strings.Join(got, " ") != "nginx mysql-server-8.0" {
		t.Fatalf("unexpected resume %v", got)
	}
}

func TestLocalPortConflicts(t *testing.T) {
	const table = "sl local_address rem_address st\n0: 0100007F:0050 00000000:0000 0A\n1: 0100007F:01BB 00000000:0000 01\n2: 0100007F:0016 00000000:0000 0A\n3: 00000000000000000000000000000000:1538 00000000:0000 0A\n"
	if got := strings.Join(occupiedPorts(table), ","); got != "local TCP port 80,local TCP port 5432" {
		t.Fatalf("unexpected conflict %s", got)
	}
}

func TestVerifyManagedDoesNotRepair(t *testing.T) {
	dir := t.TempDir()
	must(t, os.Chmod(dir, 0700))
	path := filepath.Join(dir, "source")
	data := []byte("source definition")
	want := fmt.Sprintf("%x", sha256.Sum256(data))
	must(t, managedFile(path, data))
	must(t, verifyManaged(path, want))
	must(t, os.WriteFile(path, []byte("changed"), 0644))
	if verifyManaged(path, want) == nil || string(read(t, path)) != "changed" {
		t.Fatal("did not preserve operator changes")
	}
}

func TestPreviewAndConflictDoNotCreateJournal(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "installer")
	conflict := errors.New("existing service")
	cancel := errors.New("declined")
	abort := func(bool) (string, error) {
		t.Fatal("unexpected prompt")
		return "", cancel
	}
	ready := func(string) error { return nil }
	var preview bytes.Buffer
	must(t, installAt(dir, Options{}, true, &preview, abort, ready))
	if !strings.Contains(preview.String(), "Docker Engine") || !strings.Contains(preview.String(), "PostgreSQL 16") {
		t.Fatal("incomplete plan")
	}
	// The whole effect of the Linux setting, with its limits.
	for _, part := range []string{"net.ipv4.tcp_migrate_req", "whole server", "HTTP/1.1 connection can still be dropped", "shares a port between several listeners"} {
		if !strings.Contains(preview.String(), part) {
			t.Error("the plan does not mention:", part)
		}
	}
	err := installAt(dir, Options{}, false, io.Discard, abort, func(string) error { return conflict })
	if !errors.Is(err, conflict) {
		t.Fatal("conflict ignored")
	}
	err = installAt(dir, Options{}, false, io.Discard, func(bool) (string, error) { return "", cancel }, ready)
	if !errors.Is(err, cancel) {
		t.Fatal("cancellation ignored")
	}
	if _, err = os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("unexpected journal")
	}
}

func TestBridgePreview(t *testing.T) {
	var out bytes.Buffer
	must(t, NetworkProtection(&out, false))
	if !strings.Contains(out.String(), `iifname "ks-app-*" drop`) || strings.Contains(out.String(), "flush ruleset") || !strings.Contains(bridgeUnit, "Before=docker.service") {
		t.Fatal("incorrect policy scope")
	}
	// The preview names the setting, and stays a file that nft accepts.
	_, extra, _ := strings.Cut(out.String(), bridgeRules)
	if !strings.Contains(extra, "net.ipv4.tcp_migrate_req = 1") || !strings.Contains(extra, reloadPath) {
		t.Fatal("setting missing from the preview")
	}
	for line := range strings.Lines(extra) {
		if !strings.HasPrefix(line, "#") {
			t.Fatalf("preview is no longer a rules file: %q", line)
		}
	}
}

func TestApplyBridgeDoesNotRestartDockerDependency(t *testing.T) {
	for _, tc := range []struct {
		active bool
		want   string
	}{
		{false, "/usr/bin/systemctl start keelstead-network.service"},
		{true, "/usr/sbin/nft -f " + policyPath},
	} {
		var calls []string
		must(t, applyBridge(io.Discard, tc.active, func(_ io.Writer, path string, args ...string) error {
			calls = append(calls, path+" "+strings.Join(args, " "))
			return nil
		}))
		if len(calls) != 1 || calls[0] != tc.want {
			t.Fatal(calls)
		}
	}
}
