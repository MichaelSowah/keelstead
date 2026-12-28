// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package tree

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

func saved(t *testing.T, root, name string) []byte {
	t.Helper()
	l, err := Read(root, name)
	check(t, err)
	var b bytes.Buffer
	check(t, Save(t.Context(), root, name, &b))
	if int64(b.Len()) != l.StreamSize() {
		t.Fatal("another size than announced", b.Len(), l.StreamSize())
	}
	return b.Bytes()
}

func TestSaveAndLoad(t *testing.T) {
	root := store(t)
	name := project(t, root, "one")
	d, err := Begin(root)
	check(t, err)
	check(t, file(d, "vendor/autoload.php", "one"))
	d.Installed()
	made, err := d.Publish(t.Context())
	check(t, err)
	for _, name := range []string{name, made} {
		saveAndLoad(t, root, name)
	}
	if l, err := Read(root, made); err != nil || !l.Installed {
		t.Fatal(l, err)
	}
}

func saveAndLoad(t *testing.T, root, name string) {
	t.Helper()
	other := store(t)
	data := saved(t, root, name)
	if !bytes.Equal(data, saved(t, root, name)) {
		t.Fatal("two copies differ")
	}
	l, err := Check(t.Context(), bytes.NewReader(data), name)
	check(t, err)
	if _, err = os.Lstat(other); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("a check wrote something")
	}
	for i := range 3 { // The second one finds it there, the third one damaged.
		if i == 2 {
			check(t, os.Chmod(filepath.Join(other, name, "app"), 0700))
		}
		check(t, Load(t.Context(), other, bytes.NewReader(data), name))
		back, err := Verify(t.Context(), other, name)
		if err != nil || !reflect.DeepEqual(back, l) {
			t.Fatal(back, err)
		}
	}
	if !bytes.Equal(data, saved(t, other, name)) {
		t.Fatal("a copy of the copy differs")
	}
}

// A backup never keeps files that are not the ones that were checked.
func TestSaveRefusesChanges(t *testing.T) {
	for change, do := range map[string]func(app string) error{
		"content": func(app string) error {
			return errors.Join(os.Chmod(app+"/public/index.php", 0600), os.WriteFile(app+"/public/index.php", []byte("two"), 0600), os.Chmod(app+"/public/index.php", 0444))
		},
		"longer": func(app string) error {
			return errors.Join(os.Chmod(app+"/public/index.php", 0600), os.WriteFile(app+"/public/index.php", []byte("one more"), 0600), os.Chmod(app+"/public/index.php", 0444))
		},
		"missing":     func(app string) error { return os.Remove(app + "/bin/tool") },
		"permissions": func(app string) error { return os.Chmod(app+"/bin/tool", 0444) },
		"link out": func(app string) error {
			return errors.Join(os.Remove(app+"/bin/tool"), os.Symlink("/bin/sh", app+"/bin/tool"))
		},
	} {
		root := store(t)
		name := project(t, root, "one")
		check(t, do(filepath.Join(root, name, "app")))
		if err := Save(t.Context(), root, name, new(bytes.Buffer)); err == nil {
			t.Error("saved:", change)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	root := store(t)
	if err := Save(ctx, root, project(t, root, "one"), new(bytes.Buffer)); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

// The stream comes from an archive. Whatever it says, nothing outside of the
// store is written, and nothing is published under a wrong name.
func TestLoadRefuses(t *testing.T) {
	root := store(t)
	name := project(t, root, "one")
	good := saved(t, root, name)
	first := bytes.IndexByte(good, '\n') + 1
	sum := func(s string) string {
		d, err := Begin(store(t))
		check(t, err)
		defer d.Discard()
		check(t, file(d, "x", s))
		return d.list.Entries[0].SHA256
	}
	made := func(body string, entries ...Entry) (string, []byte) {
		l := List{Entries: entries}
		for _, e := range entries {
			l.Bytes += e.Bytes
		}
		b, _ := json.Marshal(l)
		return l.Digest(), append(append(b, '\n'), body...)
	}
	x := func(p string) Entry { return Entry{Path: p, Bytes: 1, SHA256: sum("x")} }
	swapped := bytes.Clone(good)
	swapped[len(swapped)-1] ^= 1
	type stream struct {
		name string
		data []byte
	}
	of := func(name string, data []byte) stream { return stream{name, data} }
	for what, s := range map[string]stream{
		"empty":          {name, nil},
		"other name":     {strings.Repeat("0", 64), good},
		"no name":        {"../x", good},
		"changed file":   {name, swapped},
		"short":          {name, good[:len(good)-1]},
		"only the list":  {name, good[:first]},
		"no end of list": {name, good[:first-1]},
		"longer":         {name, append(bytes.Clone(good), 'x')},
		"other form":     {name, append([]byte(" "), good...)},
		"above":          of(made("x", x("../x"))),
		"absolute":       of(made("x", x("/etc/x"))),
		"twice":          of(made("xx", x("a"), x("a"))),
		"capitals":       of(made("xx", x("A"), x("a"))),
		"unsorted":       of(made("xx", x("b"), x("a"))),
		"no folder":      of(made("x", x("a/b"))),
		"file as folder": of(made("xx", x("a"), x("a/b"))),
		"link out":       of(made("", Entry{Path: "a", Kind: Link, Target: "../x"})),
		"link absolute":  of(made("", Entry{Path: "a", Kind: Link, Target: "/etc"})),
		"circle":         of(made("", Entry{Path: "a", Kind: Link, Target: "b"}, Entry{Path: "b", Kind: Link, Target: "a"})),
		"through a link": of(made("x", Entry{Path: "a", Kind: Link, Target: "."}, x("a/b"))),
		"device":         of(made("", Entry{Path: "a", Kind: "device"})),
		"negative":       of(made("", Entry{Path: "a", Bytes: -1, SHA256: sum("x")})),
		"too large":      of(made("", Entry{Path: "a", Bytes: MaxBytes + 1, SHA256: sum("x")})),
		"overflow":       of(made("", Entry{Path: "a", Bytes: 1 << 62, SHA256: sum("x")}, Entry{Path: "b", Bytes: 1 << 62, SHA256: sum("x")})),
	} {
		if _, err := Check(t.Context(), bytes.NewReader(s.data), s.name); err == nil {
			t.Error("checked:", what)
		}
		other := store(t)
		if err := Load(t.Context(), other, bytes.NewReader(s.data), s.name); err == nil {
			t.Error("loaded:", what)
		}
		if left, _ := os.ReadDir(other); len(left) != 0 {
			t.Error("left:", what, left)
		}
	}
}

type endless struct{ read int }

func (e *endless) Read(p []byte) (int, error) {
	if e.read += len(p); e.read > 2*listSize {
		return 0, io.EOF
	}
	return len(p), nil
}

func TestLongList(t *testing.T) {
	src := &endless{}
	if _, err := Check(t.Context(), src, strings.Repeat("0", 64)); err == nil || src.read > listSize+1<<20 {
		t.Fatal("read on without an end", src.read, err)
	}
}

// A list costs little memory until it is known to be a small one.
func TestForgedListInMemory(t *testing.T) {
	sum := func(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }
	lists := map[string]string{
		"empty entries": `{"Entries":[` + strings.Repeat("{},", (listSize-100)/3) + `{}],"Bytes":0}`,
		"no entries":    `{"Entries":[` + strings.Repeat("null,", (listSize-100)/5) + `null],"Bytes":0}`,
	}
	for what, line := range lists {
		for name, known := range map[string]string{"its name": sum(line), "another name": sum("x")} {
			var before, after runtime.MemStats
			src := strings.NewReader(line + "\n")
			runtime.ReadMemStats(&before)
			_, err := ReadList(src, known)
			runtime.ReadMemStats(&after)
			// All of it together, so the peak was lower.
			if got := (after.TotalAlloc - before.TotalAlloc) >> 20; err == nil || got > 200 {
				t.Error(what, name, got, "MiB", err)
			}
		}
	}
	// As many as there can be are still read.
	var l List
	for i := range MaxFiles {
		l.Entries = append(l.Entries, Entry{Path: fmt.Sprintf("%05d,[{}", i), Kind: Folder})
	}
	if _, err := ReadList(bytes.NewReader(append(l.encode(), '\n')), l.Digest()); err != nil {
		t.Fatal(err)
	}
}

// What somebody reads is not removed, and a removed one cannot be held.
func TestHold(t *testing.T) {
	root := store(t)
	name := project(t, root, "one")
	one, err := Hold(t.Context(), root, name)
	check(t, err)
	two, err := Hold(t.Context(), root, name)
	check(t, err)
	one()
	if gone, err := TakeAway(root, name); err != nil || gone {
		t.Fatal("removed while a backup reads it", err)
	}
	if _, err = Verify(t.Context(), root, name); err != nil {
		t.Fatal(err)
	}
	two()
	if gone, err := TakeAway(root, name); err != nil || !gone {
		t.Fatal(gone, err)
	}
	if trees, _, err := Trees(root); err != nil || len(trees) != 0 {
		t.Fatal(trees, err)
	}
	if _, err = Hold(t.Context(), root, name); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	if gone, err := TakeAway(root, name); err != nil || gone {
		t.Fatal(gone, err)
	}
	// Whoever waits for one that is being removed gets nothing.
	name = project(t, root, "one")
	f, err := locked(filepath.Join(root, name), true)
	check(t, err)
	time.AfterFunc(100*time.Millisecond, func() { os.RemoveAll(filepath.Join(root, name)); f.Close() })
	if _, err = Hold(t.Context(), root, name); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
}
