// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"filippo.io/age"
	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/vault"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func sandbox(t *testing.T) (layout, Options, *age.HybridIdentity) {
	t.Helper()
	root := t.TempDir()
	id, err := age.GenerateHybridIdentity()
	must(t, err)
	dir := t.TempDir()
	must(t, os.Chmod(dir, 0700))
	return layout{root + "/etc", root + "/state", root + "/log", root + "/run", root + "/srv/sites"}, Options{id.Recipient().String(), dir}, id
}

func testMount(dir string) error { return private(dir, true) }
func read(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	must(t, err)
	return b
}

func TestInitRepeatAndRecovery(t *testing.T) {
	l, o, id := sandbox(t)
	result, err := l.initialize(o, testMount)
	must(t, err)
	_, err = uuid.Parse(result.ID)
	must(t, err)
	for _, file := range []string{l.database(), l.settings(), l.key(), result.Export} {
		must(t, private(file, false))
	}
	key := read(t, l.key())
	export := read(t, result.Export)
	if bytes.Contains(export, key) {
		t.Fatal("plaintext recovery key")
	}
	store, err := inventory.Open(l.database(), false)
	must(t, err)
	scope := vault.Scope{Site: uuid.NewString(), Environment: uuid.NewString(), Name: "db-password"}
	fixture := []byte("fixture never written in plaintext")
	must(t, store.PutSecret(key, scope, fixture))
	before, err := store.Server()
	must(t, err)
	if before.Step != "complete" || len(before.Pending) != 0 {
		t.Fatal("job incomplete")
	}
	must(t, store.Close())
	snapshot := read(t, l.database())
	if bytes.Contains(snapshot, key) || bytes.Contains(snapshot, fixture) {
		t.Fatal("sensitive bytes in inventory")
	}
	// The recovery mount can be offline for diagnostics and repeat initialization.
	must(t, os.Remove(result.Export))
	must(t, os.Remove(o.RecoveryDir))
	must(t, os.Remove(l.run))
	must(t, l.directories(false))
	must(t, l.inspect())
	again, err := l.initialize(Options{}, testMount)
	must(t, err)
	if !again.Existing || again.ID != result.ID || again.Export != "" || !bytes.Equal(key, read(t, l.key())) || !bytes.Equal(snapshot, read(t, l.database())) {
		t.Fatal("repeat initialization changed state")
	}
	// Use only an inventory copy, the exported ciphertext and a separate age identity.
	other, err := age.GenerateHybridIdentity()
	must(t, err)
	if _, err = age.Decrypt(bytes.NewReader(export), other); err == nil {
		t.Fatal("wrong recovery identity accepted")
	}
	stream, err := age.Decrypt(bytes.NewReader(export), id)
	must(t, err)
	recovered, err := io.ReadAll(stream)
	must(t, err)
	path := filepath.Join(t.TempDir(), "copy.db")
	must(t, os.WriteFile(path, snapshot, 0600))
	copyDB, err := inventory.Open(path, true)
	must(t, err)
	defer copyDB.Close()
	got, err := copyDB.Secret(recovered, scope)
	must(t, err)
	if !bytes.Equal(got, fixture) {
		t.Fatal("recovered value differs")
	}
}

func TestResumeAfterExport(t *testing.T) {
	l, o, _ := sandbox(t)
	must(t, l.directories(true))
	must(t, l.start(o))
	s, err := inventory.Open(l.database(), false)
	must(t, err)
	h, err := s.Server()
	must(t, err)
	must(t, l.stage(s, h))
	h, err = s.Server()
	must(t, err)
	must(t, s.Close())
	if h.Step != "exporting" || len(h.Pending) == 0 {
		t.Fatal("expected durable export step")
	}
	path := filepath.Join(o.RecoveryDir, "keelstead-"+h.ID+"-v2.age")
	must(t, writeNew(path, []byte("existing")))
	if _, err = l.initialize(o, testMount); err == nil || string(read(t, path)) != "existing" {
		t.Fatal("unexpected file overwritten")
	}
	must(t, os.Remove(path))
	must(t, writeNew(path, h.Pending))
	if err = l.inspect(); err == nil {
		t.Fatal("doctor accepted incomplete job")
	}
	result, err := l.initialize(Options{}, testMount)
	must(t, err)
	if result.ID != h.ID || !bytes.Equal(read(t, path), h.Pending) {
		t.Fatal("new server or export on retry")
	}
	must(t, l.inspect())
}

func TestFailClosed(t *testing.T) {
	for _, tc := range []struct {
		name   string
		damage func(layout) error
	}{
		{"missing-key", func(l layout) error { return os.Remove(l.key()) }},
		{"missing-inventory", func(l layout) error { return os.Remove(l.database()) }},
		{"wrong-key", func(l layout) error { return os.WriteFile(l.key(), vault.Generate(), 0600) }},
		{"readable-key", func(l layout) error { return os.Chmod(l.key(), 0644) }},
		{"unsafe-dir", func(l layout) error { return os.Chmod(l.config, 0777) }},
		{"altered-settings", func(l layout) error { return os.WriteFile(l.settings(), []byte("unrelated"), 0600) }},
		{"symlink", func(l layout) error {
			if err := os.Remove(l.key()); err != nil {
				return err
			}
			return os.Symlink(l.settings(), l.key())
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l, o, _ := sandbox(t)
			_, err := l.initialize(o, testMount)
			must(t, err)
			must(t, tc.damage(l))
			if _, err = l.initialize(o, testMount); err == nil {
				t.Fatal("accepted damaged state")
			}
			if l.directories(false) == nil && l.inspect() == nil {
				t.Fatal("diagnostics passed")
			}
		})
	}
}

func TestLockAndInvalidDestination(t *testing.T) {
	l, o, _ := sandbox(t)
	for _, bad := range []Options{{}, {Recipient: "private material", RecoveryDir: o.RecoveryDir}, o} {
		if _, err := l.initialize(bad, checkDestination); err == nil {
			t.Fatal("accepted invalid setup")
		}
	}
	if _, err := os.Stat(l.data); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("unexpected write")
	}
	must(t, l.directories(true))
	f, err := lock(l.data)
	must(t, err)
	if _, err = l.initialize(o, testMount); err == nil {
		t.Fatal("concurrent writer allowed")
	}
	must(t, f.Close())
	_, err = l.initialize(o, testMount)
	must(t, err)
	_, other, _ := sandbox(t)
	if _, err = l.initialize(other, testMount); err == nil {
		t.Fatal("changed recovery settings accepted")
	}
}

func TestPlatform(t *testing.T) {
	if !ubuntu24("ID=ubuntu\nVERSION_ID=\"24.04\"\n") || ubuntu24("ID=debian\nVERSION_ID=24.04") || ubuntu24("ID=ubuntu\nVERSION_ID=22.04") {
		t.Fatal("platform selection")
	}
}

func TestLostMountDuringInit(t *testing.T) {
	l, o, _ := sandbox(t)
	offline := errors.New("mount went offline")
	check := func(dir string) error {
		if _, err := os.Stat(l.key()); err == nil {
			return offline
		}
		return testMount(dir)
	}
	result, err := l.initialize(o, check)
	if !errors.Is(err, offline) {
		t.Fatalf("expected interrupted export, got %v", err)
	}
	entries, err := os.ReadDir(o.RecoveryDir)
	must(t, err)
	if len(entries) != 0 {
		t.Fatal("wrote to unmounted storage")
	}
	key := read(t, l.key())
	resumed, err := l.initialize(Options{}, testMount)
	must(t, err)
	if resumed.ID != result.ID || !bytes.Equal(key, read(t, l.key())) {
		t.Fatal("lost the original identity or key")
	}
	if err = writeNew(resumed.Export, []byte("different")); err == nil {
		t.Fatal("replaced an existing file")
	}
	must(t, l.inspect())
}

func TestDoctorOnMissingState(t *testing.T) {
	l, _, _ := sandbox(t)
	if err := l.inspect(); err == nil {
		t.Fatal("accepted missing database")
	}
	if _, err := os.Stat(l.data); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("created state during diagnostics")
	}
}
