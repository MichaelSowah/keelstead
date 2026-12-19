// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"testing"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/testutil"
)

// Opt in explicitly: setup writes 5 GB of real files in the temporary
// directory. Only the same descriptor walk and hash pass as --check is timed.
func BenchmarkPurgeUploadHash(b *testing.B) {
	testutil.RequireInspector(b)
	if os.Getenv("KEELSTEAD_BENCH_PURGE_UPLOADS") != "1" {
		b.Skip("set KEELSTEAD_BENCH_PURGE_UPLOADS=1 with at least 6 GB free")
	}
	root, err := filepath.EvalSymlinks(b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	l := layout{sites: filepath.Join(root, "srv", "sites")}
	state := inventory.PurgeState{ID: uuid.NewString(), Target: uuid.NewString()}
	dir := filepath.Join(l.sites, state.Target, state.Target, "uploads")
	if err := os.MkdirAll(dir, 0700); err != nil {
		b.Fatal(err)
	}
	const count, size = 100_000, 50_000
	buf := make([]byte, size)
	src := rand.NewChaCha8([32]byte{})
	for i := range count {
		if _, err := src.Read(buf); err != nil {
			b.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("%05d", i)), buf, 0600); err != nil {
			b.Fatal(err)
		}
	}
	b.SetBytes(count * size)
	for b.Loop() {
		files := purgeFiles{collect: true, digests: make(purgeDigests)}
		if err := files.scanRoots(b.Context(), l, state.Target, state); err != nil {
			b.Fatal(err)
		}
		if len(files.digests) != count+2 {
			b.Fatal("missing entries", len(files.digests))
		}
	}
}
