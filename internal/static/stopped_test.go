// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package static

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/site"
)

// killed ends the process at one of the places where Publish looks whether it
// should go on: before each file of the first look, the copy and the last check.
type killed struct {
	context.Context
	left int
}

func (k *killed) Err() error {
	if k.left--; k.left == 0 {
		os.Exit(7)
	}
	return nil
}

const stoppedID = "5b236508-44c4-4abe-bb3a-7abed22cee92"

func TestPublishKilled(t *testing.T) {
	if at := os.Getenv("KEELSTEAD_TEST_KILL_AT"); at != "" {
		n, _ := strconv.Atoi(at)
		if _, err := Publish(&killed{context.Background(), n}, os.Getenv("KEELSTEAD_TEST_ROOT"), stoppedID, os.Getenv("KEELSTEAD_TEST_SOURCE"), site.UploadRule, func(Manifest) error { return nil }, false); err != nil {
			t.Fatal(err)
		}
		return
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(dir, "src")
	for name, text := range map[string]string{"index.html": "start", "about.html": "about", "assets/a.js": strings.Repeat("a", 100_000), "assets/b.css": "b"} {
		path := filepath.Join(src, name)
		if err = errors.Join(os.MkdirAll(filepath.Dir(path), 0755), os.WriteFile(path, []byte(text), 0644)); err != nil {
			t.Fatal(err)
		}
	}
	copies := 0
	for n := 1; ; n++ {
		root := filepath.Join(dir, fmt.Sprint("root", n))
		cmd := exec.Command(os.Args[0], "-test.run=^TestPublishKilled$")
		cmd.Env = append(os.Environ(), "KEELSTEAD_TEST_KILL_AT="+strconv.Itoa(n), "KEELSTEAD_TEST_ROOT="+root, "KEELSTEAD_TEST_SOURCE="+src)
		out, err := cmd.CombinedOutput()
		var exit *exec.ExitError
		if err != nil && (!errors.As(err, &exit) || exit.ExitCode() != 7) {
			t.Fatal(n, err, string(out))
		}
		finished := err == nil
		entries, err := os.ReadDir(filepath.Join(root, stoppedID))
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		for _, e := range entries {
			// Nothing that is not complete has the name of a version.
			if finished != !Leftover(e.Name(), []string{e.Name()}) {
				t.Fatal(n, e.Name(), finished)
			}
			if !finished {
				copies++
			}
		}
		// The same files again, with what the stop left still there.
		m, err := Publish(t.Context(), root, stoppedID, src, site.UploadRule, func(Manifest) error { return nil }, false)
		if err != nil {
			t.Fatal(n, err)
		}
		if err = TakeAway(root, stoppedID, []string{m.Digest()}); err == nil {
			err = DeleteAway(root, t.Context().Err)
		}
		if _, e := Verify(t.Context(), root, stoppedID, m.Digest(), site.UploadRule); e != nil || err != nil {
			t.Fatal(n, err, e)
		}
		if left, err := os.ReadDir(filepath.Join(root, stoppedID)); err != nil || len(left) != 1 {
			t.Fatal(n, left, err)
		}
		if left, err := os.ReadDir(root); err != nil || len(left) != 1 {
			t.Fatal(n, left, err)
		}
		if finished {
			if copies < 5 {
				t.Fatal("too few stops in the copy:", copies)
			}
			t.Log(n-1, "stops,", copies, "of them left a copy")
			return
		}
	}
}

// A removed version is gone with one rename, and only what is left over goes.
func TestTakeAway(t *testing.T) {
	root := t.TempDir()
	id := uuid.NewString()
	one, two := strings.Repeat("1", 64), strings.Repeat("2", 64)
	for _, name := range []string{one, two, ".publish-1", "other"} {
		if err := os.MkdirAll(filepath.Join(root, id, name, "public"), 0755); err != nil {
			t.Fatal(err)
		}
	}
	if TakeAway(root, "../"+id, []string{two}) == nil {
		t.Fatal("left the store")
	}
	if err := errors.Join(TakeAway(root, uuid.NewString(), nil), TakeAway(root, id, []string{two}), TakeAway(root, id, []string{two})); err != nil {
		t.Fatal(err)
	}
	names := func(dir string) (list []string) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			list = append(list, e.Name())
		}
		return list
	}
	if got := fmt.Sprint(names(filepath.Join(root, id))); got != fmt.Sprint([]string{two, "other"}) || len(names(root)) != 3 {
		t.Fatal(got, names(root))
	}
	// A clean-up that has to end leaves the rest for the next one.
	stop := errors.New("stop")
	if err := DeleteAway(root, func() error { return stop }); !errors.Is(err, stop) || len(names(root)) != 3 {
		t.Fatal(err)
	}
	if err := DeleteAway(root, t.Context().Err); err != nil || len(names(root)) != 1 {
		t.Fatal(err, names(root))
	}
}
