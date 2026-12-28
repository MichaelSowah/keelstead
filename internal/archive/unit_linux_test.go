// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package archive

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/keelstead/keelstead/internal/tree"
)

// Runs in a lab where the package is installed: the same archives, read by the
// helper that systemd starts.
func TestInstalledHelper(t *testing.T) {
	if os.Getenv("KS_TEST_ARCHIVE_UNIT") == "" {
		t.Skip("needs the installed unit")
	}
	unpack := func(format byte, data []byte) (Result, error) {
		c, err := Connect(t.Context())
		check(t, err)
		root := t.TempDir()
		d, err := tree.Begin(filepath.Join(root, "files"))
		check(t, err)
		defer d.Discard()
		return Unpack(t.Context(), c, bytes.NewReader(data), Options{Format: format, Size: int64(len(data)), Writable: []string{"storage"}, Begin: func(Plan) (Sink, error) { return d, nil }})
	}
	for _, h := range hostileArchives(t) {
		if _, err := unpack(h.format, h.data); Reason(err) == nil || *Reason(err) != h.want {
			t.Errorf("%s: %v", h.name, err)
		}
	}
	// The largest archive, and two at once.
	big := strings.Repeat("\x00", 90<<20)
	stored := storedZIP(t, big, uint64(len(big)))
	var wait sync.WaitGroup
	for range 2 {
		wait.Go(func() {
			if res, err := unpack(ZIP, stored); err != nil || res.Bytes != int64(len(big)) {
				t.Error(res.Bytes, err)
			}
		})
	}
	wait.Wait()
	// What an attacker would try from inside, done by the unit itself.
	if err := Serve(strings.NewReader(""), io.Discard); err == nil {
		t.Fatal("ran as root")
	}
}
