// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"filippo.io/age"
	"io"
	"os"
	"testing"

	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/vault"
)

func TestRetainedKey(t *testing.T) {
	for _, version := range []int{1, 2} {
		l, o, id := sandbox(t)
		must(t, l.directories(true))
		must(t, l.start(o))
		db, err := inventory.Open(l.database(), false)
		must(t, err)
		h, err := db.Server()
		must(t, err)
		must(t, db.Close())
		must(t, writeNew(l.settings(), config(h.ID, version)))
		r, err := l.initialize(o, testMount)
		must(t, err)
		m := SiteManager{host: l, supported: func() error { return nil }}
		_, err = m.Create(site.Spec{Domain: "recovery.test", Type: "go", Port: 8080, Health: "/"})
		must(t, err)
		for _, value := range []string{"old", "current"} {
			_, err = m.ChangeSettings("recovery.test", map[string]site.Setting{"TEST": {Value: value, Secret: true}})
			must(t, err)
		}
		_, manifest, _ := openBackup(t, m, id, "")
		if manifest.KeyVersion != version {
			t.Fatal("key version mismatch")
		}
		stream, err := age.Decrypt(bytes.NewReader(read(t, r.Export)), id)
		must(t, err)
		key, err := io.ReadAll(stream)
		must(t, err)
		path := t.TempDir() + "/snapshot.db"
		data := read(t, l.database())
		must(t, os.WriteFile(path, data, 0600))
		count, err := VerifyRecovery(path, version, bytes.NewReader(key))
		must(t, err)
		if count != 2 || !bytes.Equal(data, read(t, path)) {
			t.Fatal("historical settings not verified or snapshot changed")
		}
		for _, bad := range [][]byte{key[:31], append(bytes.Clone(key), 0), vault.Generate()} {
			if _, err = VerifyRecovery(path, version, bytes.NewReader(bad)); err == nil {
				t.Fatal("wrong key accepted")
			}
		}
		if _, err = VerifyRecovery(path, 3-version, bytes.NewReader(key)); err == nil {
			t.Fatal("wrong version accepted")
		}
	}
}
