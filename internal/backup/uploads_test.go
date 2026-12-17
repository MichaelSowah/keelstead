// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package backup

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
)

// Change the source deterministically while writing the scratch copy.
type busyScratch struct {
	io.ReadWriteSeeker
	change func()
}

func (s busyScratch) Write(p []byte) (int, error) {
	n, err := s.ReadWriteSeeker.Write(p)
	s.change()
	return n, err
}

func TestUploadDuringCopy(t *testing.T) {
	for _, tc := range []string{"arrival", "shorter", "replace", "continuous", "deleted", "cancel"} {
		t.Run(tc, func(t *testing.T) {
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			root := t.TempDir()
			sub := filepath.Join(root, "photos")
			must(os.Mkdir(sub, 0700))
			file := filepath.Join(sub, "first")
			must(os.WriteFile(file, []byte("original"), 0640))
			dir, err := os.Open(root)
			must(err)
			defer dir.Close()
			scratch, err := os.CreateTemp(t.TempDir(), "copy")
			must(err)
			defer scratch.Close()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var out bytes.Buffer
			w := Writer{ctx: ctx, tar: tar.NewWriter(&out), names: map[string]bool{}}
			attempts := 0
			change := func() {
				attempts++
				if attempts > 1 && tc != "continuous" {
					return
				}
				switch tc {
				case "arrival":
					must(os.WriteFile(filepath.Join(sub, "new"), []byte("next"), 0600))
				case "shorter":
					must(os.WriteFile(file, []byte("ok"), 0640))
				case "replace":
					must(os.WriteFile(file+".new", []byte("replaced"), 0600))
					must(os.Rename(file+".new", file))
				case "continuous", "cancel":
					must(os.Truncate(file, int64(8+attempts)))
					if tc == "cancel" {
						cancel()
					}
				case "deleted":
					must(os.Remove(file))
				}
			}
			err = w.uploadDir("uploads", dir, busyScratch{scratch, change})
			if tc == "continuous" || tc == "deleted" || tc == "cancel" {
				want := errUploadChanged
				if tc == "deleted" {
					want = os.ErrNotExist
				}
				if tc == "cancel" {
					want = context.Canceled
				}
				if !errors.Is(err, want) || len(w.entries) != 2 || (tc == "continuous" && attempts != 3) {
					t.Fatalf("error %v, entries %d, copies %d", err, len(w.entries), attempts)
				}
				return
			}
			must(err)
			must(w.tar.Close())
			expected := map[string]string{"arrival": "original", "shorter": "ok", "replace": "replaced"}[tc]
			if attempts != map[string]int{"arrival": 1, "shorter": 2, "replace": 2}[tc] || len(w.entries) != 3 {
				t.Fatalf("copies %d, entries %v", attempts, w.entries)
			}
			tr := tar.NewReader(&out)
			for range 2 {
				_, err = tr.Next()
				must(err)
			}
			h, err := tr.Next()
			must(err)
			data, err := io.ReadAll(tr)
			must(err)
			if h.Name != "uploads/photos/first" || string(data) != expected || h.Size != int64(len(expected)) {
				t.Fatalf("wrong archived version %q: %q", h.Name, data)
			}
			if _, err = tr.Next(); err != io.EOF {
				t.Fatal("unexpected extra entry", err)
			}
		})
	}
}
