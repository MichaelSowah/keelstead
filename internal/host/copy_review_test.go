// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/management"
)

// Before production stops, the review names the first thing that would stop the
// copy, and where it is.
func TestReviewCopy(t *testing.T) {
	user, group := siteUser, siteGroup
	t.Cleanup(func() { siteUser, siteGroup = user, group })
	siteUser, siteGroup = os.Geteuid(), os.Getegid()
	limits := copyLimits{entries: 6, depth: 3, bytes: 100, time: time.Hour}
	look := func(ctx context.Context, top string) management.FolderCopy {
		t.Helper()
		dir, err := os.Open(top)
		must(t, err)
		defer dir.Close()
		got, err := reviewCopy(ctx, limits, dir, top, []string{"logs", "framework/cache"})
		must(t, err)
		return got
	}
	folder := func() string {
		top := t.TempDir()
		for name, text := range map[string]string{"app/a": "four", "framework/b": "", "framework/cache/x": strings.Repeat("x", 200), "logs/x": "x"} {
			must(t, os.MkdirAll(filepath.Join(top, filepath.Dir(name)), 0755))
			must(t, os.WriteFile(filepath.Join(top, name), []byte(text), 0644))
		}
		must(t, os.Symlink("/", filepath.Join(top, "logs/way")))
		return top
	}
	if got := look(t.Context(), folder()); got != (management.FolderCopy{Entries: 4, Bytes: 4}) {
		t.Fatalf("%+v", got)
	}
	for want, change := range map[string]func(string) error{
		"writable_link app/l 0 0":      func(top string) error { return os.Symlink("a", filepath.Join(top, "app/l")) },
		"writable_hard_link app/ 0 0":  func(top string) error { return os.Link(filepath.Join(top, "app/a"), filepath.Join(top, "app/a2")) },
		"writable_special app/p?q 0 0": func(top string) error { return unix.Mkfifo(filepath.Join(top, "app/p\u202eq"), 0600) },
		"writable_deep app/1/2/3 0 0":  func(top string) error { return os.MkdirAll(filepath.Join(top, "app/1/2/3"), 0755) },
		"writable_large  100 0":        func(top string) error { return os.WriteFile(filepath.Join(top, "big"), make([]byte, 97), 0644) },
		"writable_entries  6 0": func(top string) (err error) {
			for i := range 3 {
				err = os.WriteFile(filepath.Join(top, fmt.Sprint(i)), nil, 0644)
			}
			return
		},
	} {
		top := folder()
		must(t, change(top))
		got := look(t.Context(), top)
		if strings.HasPrefix(got.Path, "app/a") {
			got.Path = "app/" // Both names are the same file.
		}
		if text := fmt.Sprint(got.Refusal, " ", got.Path, " ", got.Limit, " ", got.Found); text != want {
			t.Errorf("%q, expected %q", text, want)
		}
	}
	siteUser++
	if got := look(t.Context(), folder()); got.Refusal != "writable_owner" || got.Path == "" {
		t.Errorf("%+v", got)
	}
	siteUser--
	full := backup.WithCapacityProbe(t.Context(), func(string) (backup.Capacity, error) {
		return backup.Capacity{Total: 40 << 30, Available: 2<<30 + 1000}, nil
	})
	if got := look(full, folder()); got.Refusal != "writable_space" || got.Limit != 1000 || got.Found != 4+5*8192 {
		t.Errorf("%+v", got)
	}
	budget := copyReview
	t.Cleanup(func() { copyReview = budget })
	copyReview = 0
	if got := look(t.Context(), folder()); got.Refusal != "" || !got.Unfinished {
		t.Errorf("%+v", got)
	}
	copyReview = budget
	if got := look(t.Context(), folder()); got.Unfinished {
		t.Errorf("%+v", got)
	}
}

// Holes need no room in the copy, but the copy reads them, so they count for how
// much one can have.
func TestReviewCopyWithHoles(t *testing.T) {
	user := siteUser
	t.Cleanup(func() { siteUser = user })
	siteUser = os.Geteuid()
	top := t.TempDir()
	f, err := os.Create(filepath.Join(top, "big"))
	must(t, err)
	must(t, f.Truncate(1<<30))
	must(t, f.Close())
	ctx := backup.WithCapacityProbe(t.Context(), func(string) (backup.Capacity, error) {
		return backup.Capacity{Device: 1, Total: 10 << 30, Available: 1<<30 + 1<<20}, nil
	})
	for most, want := range map[int64]string{1 << 30: "", 1<<30 - 1: "writable_large"} {
		dir, err := os.Open(top)
		must(t, err)
		got, err := reviewCopy(ctx, copyLimits{entries: 6, depth: 3, bytes: most, time: time.Hour}, dir, top, nil)
		must(t, errors.Join(err, dir.Close()))
		if got.Refusal != want || got.Bytes != 1<<30 {
			t.Errorf("%d %+v", most, got)
		}
	}
}
