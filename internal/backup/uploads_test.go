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
	"strings"
	"testing"

	"golang.org/x/sys/unix"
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
			var named KeptFolder
			err = w.uploads("uploads", &named, root, busyScratch{scratch, change})
			if tc == "cancel" {
				if !errors.Is(err, context.Canceled) || len(w.entries) != 2 {
					t.Fatalf("error %v, entries %d", err, len(w.entries))
				}
				return
			}
			must(err)
			// The backup goes on without a file that is gone, and names one that
			// never stops changing.
			if want := map[string]int{"continuous": 1}[tc]; named.Count != want || named.Changed != want {
				t.Fatalf("named %+v", named)
			}
			if tc == "deleted" {
				if len(w.entries) != 2 {
					t.Fatal(w.entries)
				}
				return
			}
			must(w.tar.Close())
			expected := map[string]string{"arrival": "original", "shorter": "ok", "replace": "replaced", "continuous": "original\x00\x00"}[tc]
			if attempts != map[string]int{"arrival": 1, "shorter": 2, "replace": 2, "continuous": 3}[tc] || len(w.entries) != 3 {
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

// One odd entry never stops a backup. It is named, and everything else is there.
func TestUploadsNameWhatIsNotSaved(t *testing.T) {
	root := t.TempDir()
	deep := filepath.Join(root, strings.Repeat("d/", 60))
	check(t, os.MkdirAll(deep, 0700))
	for name, text := range map[string]string{"good": "one", "a\nb": "two", "twice": "three"} {
		check(t, os.WriteFile(filepath.Join(root, name), []byte(text), 0600))
	}
	check(t, os.WriteFile(filepath.Join(deep, "last"), []byte("four"), 0600))
	check(t, os.Link(filepath.Join(root, "twice"), filepath.Join(root, "again")))
	check(t, os.Symlink("/etc/passwd", filepath.Join(root, "link")))
	check(t, unix.Mkfifo(filepath.Join(root, "pipe"), 0600))
	var out bytes.Buffer
	w := Writer{ctx: t.Context(), tar: tar.NewWriter(&out), names: map[string]bool{}}
	var named KeptFolder
	check(t, w.Uploads("sites/"+keptSite+"/uploads", &named, root, t.TempDir()))
	reasons := map[string]string{}
	for _, n := range named.Named {
		reasons[n.Path] = n.Reason
	}
	equal(t, reasons, map[string]string{"twice": NamedHardLink, "again": NamedHardLink, "link": NamedLink, "pipe": NamedSpecial})
	if named.Count != 4 || !w.names["sites/"+keptSite+"/uploads/"+strings.Repeat("d/", 60)+"last"] || !w.names["sites/"+keptSite+"/uploads/a\nb"] {
		t.Fatal(named, w.names)
	}
}
