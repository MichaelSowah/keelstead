// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	"filippo.io/age"
)

type brokenPipe struct{}

func (brokenPipe) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func TestPullRecovery(t *testing.T) {
	l, o, id := sandbox(t)
	o.RecoveryDir = ""
	offline := func(string) error { t.Fatal("attempted to use a mount"); return nil }
	first, err := l.initialize(o, offline)
	must(t, err)
	if !first.Pending || first.Export != "" || !errors.Is(l.inspect(), ErrPending) {
		t.Fatal("expected pending confirmation")
	}
	if _, err = l.recovery("status", "", io.Discard); !errors.Is(err, ErrPending) {
		t.Fatal("missing pending status")
	}
	if _, err = l.recovery("export", "", brokenPipe{}); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatal("transfer failure lost")
	}
	var file bytes.Buffer
	_, err = l.recovery("export", "", &file)
	must(t, err)
	reader, err := age.Decrypt(bytes.NewReader(file.Bytes()), id)
	must(t, err)
	key, err := io.ReadAll(reader)
	must(t, err)
	if !bytes.Equal(key, read(t, l.key())) || bytes.Contains(file.Bytes(), key) {
		t.Fatal("unexpected recovery key")
	}
	for _, bad := range []string{"", strings.Repeat("a", 64), "invalid"} {
		if _, err = l.recovery("confirm", bad, io.Discard); err == nil {
			t.Fatal("accepted wrong checksum")
		}
	}
	before := read(t, l.database())
	again, err := l.initialize(Options{}, offline)
	must(t, err)
	if !again.Pending || !again.Existing || again.ID != first.ID || !bytes.Equal(before, read(t, l.database())) {
		t.Fatal("repeat init changed pending export")
	}
	var retry bytes.Buffer
	_, err = l.recovery("export", "", &retry)
	must(t, err)
	if !bytes.Equal(file.Bytes(), retry.Bytes()) {
		t.Fatal("changed ciphertext on retry")
	}
	_, err = l.recovery("confirm", fmt.Sprintf("%x", sha256.Sum256(file.Bytes())), io.Discard)
	must(t, err)
	must(t, l.inspect())
	if _, err = l.recovery("export", "", io.Discard); err == nil {
		t.Fatal("export still available")
	}
	msg, err := l.recovery("status", "", io.Discard)
	must(t, err)
	if !strings.Contains(msg, "confirmed") {
		t.Fatal("wrong status")
	}
	again, err = l.initialize(Options{}, offline)
	must(t, err)
	if again.Pending || !again.Existing {
		t.Fatal("reopened confirmation")
	}
}
