// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package tree

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func store(t *testing.T) string { return filepath.Join(t.TempDir(), "files") }

func file(d *Draft, name, text string) error {
	return d.File(name, strings.HasPrefix(name, "bin/"), int64(len(text)), strings.NewReader(text))
}

func project(t *testing.T, root, page string) string {
	t.Helper()
	d, err := Begin(root)
	check(t, err)
	check(t, file(d, "public/index.php", page))
	check(t, file(d, "bin/tool", "#!/bin/sh"))
	check(t, d.Link("public/storage", "../storage/app/public"))
	check(t, d.Folder("storage/app/public"))
	check(t, d.Folder("storage/app"))
	name, err := d.Publish(t.Context())
	check(t, err)
	return name
}

func TestPublishOnce(t *testing.T) {
	root := store(t)
	a, b := project(t, root, "one"), project(t, root, "two")
	if a == b || project(t, root, "one") != a {
		t.Fatal(a, b)
	}
	trees, drafts, err := Trees(root)
	if err != nil || len(trees) != 2 || len(drafts) != 0 {
		t.Fatal(trees, drafts, err)
	}
	l, err := Verify(t.Context(), root, a)
	check(t, err)
	if !l.HasFolder("storage/app/public") || !l.HasFolder(".") || l.HasFolder("public/storage") || l.HasFolder("bin/tool") || l.HasFolder("missing") || l.Bytes != 12 {
		t.Fatal(l)
	}
	dir, err := Dir(root, a)
	check(t, err)
	for name, want := range map[string]os.FileMode{"..": 0700, ".": 0755, "public": 0755, "storage/app/public": 0755, "public/index.php": 0444, "bin/tool": 0555, "../list.json": 0600} {
		if i, err := os.Lstat(filepath.Join(dir, name)); err != nil || i.Mode().Perm() != want {
			t.Error(name, i, err)
		}
	}
	for _, name := range []string{"", "..", a[:63], strings.ToUpper(a), a + "/app"} {
		if _, err = Dir(root, name); err == nil {
			t.Error("accepted", name)
		}
	}
	if _, err = Verify(t.Context(), root, strings.Repeat("0", 64)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
}

func TestDraftRefuses(t *testing.T) {
	for name, write := range map[string]func(*Draft) error{
		"above":           func(d *Draft) error { return file(d, "../x", "") },
		"absolute":        func(d *Draft) error { return file(d, "/etc/x", "") },
		"not clean":       func(d *Draft) error { return file(d, "a//b", "") },
		"dots":            func(d *Draft) error { return file(d, "a/../b", "") },
		"backslash":       func(d *Draft) error { return file(d, `a\b`, "") },
		"control":         func(d *Draft) error { return file(d, "a\nb", "") },
		"not text":        func(d *Draft) error { return file(d, "a\xff", "") },
		"too deep":        func(d *Draft) error { return d.Folder(strings.Repeat("a/", 32) + "a") },
		"long name":       func(d *Draft) error { return d.Folder(strings.Repeat("a", 256)) },
		"twice":           func(d *Draft) error { return errors.Join(file(d, "a", ""), file(d, "a", "")) },
		"capitals":        func(d *Draft) error { return errors.Join(file(d, "a/b", ""), file(d, "A/c", "")) },
		"file and folder": func(d *Draft) error { return errors.Join(file(d, "a", ""), file(d, "a/b", "")) },
		"link as folder":  func(d *Draft) error { return errors.Join(d.Folder("b"), d.Link("a", "b"), file(d, "a/x", "")) },
		"larger":          func(d *Draft) error { return d.File("a", false, 1, strings.NewReader("ab")) },
		"smaller":         func(d *Draft) error { return d.File("a", false, 3, strings.NewReader("ab")) },
		"too large":       func(d *Draft) error { return d.File("a", false, MaxBytes+1, strings.NewReader("ab")) },
		"link out":        func(d *Draft) error { return d.Link("a/b", "../../x") },
		"link absolute":   func(d *Draft) error { return d.Link("a", "/app/b") },
		"link up later":   func(d *Draft) error { return d.Link("a", "storage/x/../../b") },
	} {
		root := store(t)
		d, err := Begin(root)
		check(t, err)
		if write(d) == nil {
			t.Error("accepted:", name)
		}
		// Nothing after a refusal makes the draft good again.
		if _, err = d.Publish(t.Context()); err == nil {
			t.Error("published:", name)
		}
		check(t, d.Discard())
		if left, err := os.ReadDir(root); err != nil || len(left) != 0 {
			t.Error("left:", name, left, err)
		}
	}
	// A circle is only known when all links are there.
	d, err := Begin(store(t))
	check(t, err)
	check(t, errors.Join(d.Link("a", "b"), d.Link("b", "a")))
	if _, err = d.Publish(t.Context()); err == nil {
		t.Fatal("published links in a circle")
	}
}

func TestVerifyFindsChanges(t *testing.T) {
	for name, change := range map[string]func(dir string) error{
		"content": func(dir string) error {
			f := filepath.Join(dir, "public/index.php")
			return errors.Join(os.Chmod(f, 0644), os.WriteFile(f, []byte("bad"), 0644), os.Chmod(f, 0444))
		},
		"permission":  func(dir string) error { return os.Chmod(filepath.Join(dir, "public/index.php"), 0644) },
		"open folder": func(dir string) error { return os.Chmod(filepath.Join(dir, "public"), 0777) },
		"new file":    func(dir string) error { return os.WriteFile(filepath.Join(dir, "public/x.php"), nil, 0444) },
		"missing":     func(dir string) error { return os.Remove(filepath.Join(dir, "bin/tool")) },
		"empty folder": func(dir string) error {
			return os.Remove(filepath.Join(dir, "storage/app/public"))
		},
		"link": func(dir string) error {
			f := filepath.Join(dir, "public/storage")
			return errors.Join(os.Remove(f), os.Symlink("../bin", f))
		},
		"file is a link": func(dir string) error {
			f := filepath.Join(dir, "bin/tool")
			return errors.Join(os.Remove(f), os.Symlink("/bin/sh", f))
		},
		"second name": func(dir string) error {
			return os.Link(filepath.Join(dir, "bin/tool"), filepath.Join(dir, "../../../tool"))
		},
		"list":     func(dir string) error { return os.WriteFile(filepath.Join(dir, "../list.json"), []byte("{}"), 0600) },
		"no list":  func(dir string) error { return os.Remove(filepath.Join(dir, "../list.json")) },
		"open top": func(dir string) error { return os.Chmod(filepath.Dir(dir), 0755) },
	} {
		root := store(t)
		digest := project(t, root, "one")
		dir, err := Dir(root, digest)
		check(t, err)
		check(t, change(dir))
		if _, err = Verify(t.Context(), root, digest); err == nil {
			t.Error("not found:", name)
		}
		mounted, err := os.Open(filepath.Dir(dir))
		check(t, err)
		// The same files again replace it. A container can still have the old
		// ones open, so they are only moved away.
		d, err := Begin(root)
		check(t, err)
		check(t, errors.Join(file(d, "public/index.php", "one"), file(d, "bin/tool", "#!/bin/sh"), d.Link("public/storage", "../storage/app/public"), d.Folder("storage/app/public")))
		if again, err := d.Publish(t.Context()); err != nil || again != digest {
			t.Error("not replaced:", name, err)
		}
		if _, err = Verify(t.Context(), root, digest); err != nil {
			t.Error("still damaged:", name, err)
		}
		trees, drafts, err := Trees(root)
		if err != nil || len(trees) != 1 || len(drafts) != 0 {
			t.Error(name, trees, drafts, err)
		}
		old, err := Replaced(root)
		if err != nil || len(old) != 1 {
			t.Fatal(name, old, err)
		}
		was, _ := mounted.Stat()
		mounted.Close()
		if i, err := os.Stat(filepath.Join(root, old[0])); err != nil || !os.SameFile(i, was) || i.Mode().Perm() != 0700 {
			t.Error("removed the old files:", name, err)
		}
	}
}

// A stop in the middle of reading says nothing about the saved files.
func TestStopIsNoDamage(t *testing.T) {
	root := store(t)
	digest := project(t, root, "one")
	d, err := Begin(root)
	check(t, err)
	check(t, errors.Join(file(d, "public/index.php", "one"), file(d, "bin/tool", "#!/bin/sh"), d.Link("public/storage", "../storage/app/public"), d.Folder("storage/app/public")))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err = d.Publish(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if old, err := Replaced(root); err != nil || len(old) != 0 {
		t.Fatal(old, err)
	}
	if _, err = Verify(t.Context(), root, digest); err != nil {
		t.Fatal(err)
	}
}

// The same files were saved by somebody else while this draft was written, and
// then it was stopped. It must not take them for damaged.
func TestStopAfterWriting(t *testing.T) {
	root, real := store(t), flush
	defer func() { flush = real }()
	d, err := Begin(root)
	check(t, err)
	check(t, file(d, "index.php", "one"))
	ctx, cancel := context.WithCancel(t.Context())
	flush = func(dir *os.File) error {
		flush = real
		other, err := Begin(root)
		check(t, err)
		check(t, file(other, "index.php", "one"))
		_, err = other.Publish(t.Context())
		cancel()
		return err
	}
	if _, err = d.Publish(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	check(t, d.Discard())
	if trees, left, err := Trees(root); err != nil || len(trees) != 1 || len(left) != 0 {
		t.Fatal(trees, left, err)
	}
	if old, err := Replaced(root); err != nil || len(old) != 0 {
		t.Fatal("replaced good files", old, err)
	}
}

// Two preparations of the same files can end at the same moment.
func TestPublishTogether(t *testing.T) {
	root := store(t)
	var drafts []*Draft
	for range 8 {
		d, err := Begin(root)
		check(t, err)
		check(t, file(d, "index.php", "one"))
		drafts = append(drafts, d)
	}
	var all sync.WaitGroup
	for _, d := range drafts {
		all.Go(func() {
			if _, err := d.Publish(t.Context()); err != nil {
				t.Error(err)
			}
		})
	}
	all.Wait()
	if trees, left, err := Trees(root); err != nil || len(trees) != 1 || len(left) != 0 {
		t.Fatal(trees, left, err)
	}
	if old, err := Replaced(root); err != nil || len(old) != 0 {
		t.Fatal("replaced good files", old, err)
	}
}

// Everything is on the disk before the files get their name, with one request
// for all of them.
func TestPublishWritesOnce(t *testing.T) {
	root, real, calls := store(t), flush, 0
	defer func() { flush = real }()
	flush = func(f *os.File) error {
		calls++
		if _, err := os.Lstat(filepath.Join(f.Name(), listFile)); err != nil || !strings.HasPrefix(filepath.Base(f.Name()), draft) {
			t.Error("too early or too late", f.Name(), err)
		}
		return errors.New("disk failed")
	}
	d, err := Begin(root)
	check(t, err)
	check(t, errors.Join(file(d, "a", "a"), file(d, "b", "b")))
	if _, err = d.Publish(t.Context()); err == nil || calls != 1 {
		t.Fatal(calls, err)
	}
	if trees, _, err := Trees(root); err != nil || len(trees) != 0 {
		t.Fatal(trees, err)
	}
}

func TestSweep(t *testing.T) {
	root := store(t)
	check(t, Sweep(root)) // Nothing is there yet.
	open, err := Begin(root)
	check(t, err)
	check(t, file(open, "index.php", "one"))
	digest := project(t, root, "two")
	long := time.Now().Add(-time.Hour)
	for name, age := range map[string]time.Time{"stopped": long, "just made": time.Now()} {
		dir := filepath.Join(root, draft+name)
		check(t, os.MkdirAll(filepath.Join(dir, "app/a"), 0700))
		check(t, os.Chtimes(dir, age, age))
	}
	check(t, os.Symlink(t.TempDir(), filepath.Join(root, draft+"link")))
	check(t, os.Chtimes(open.dir, long, long))
	check(t, Sweep(root))
	_, left, err := Trees(root)
	slices.Sort(left)
	want := []string{filepath.Base(open.dir), draft + "just made", draft + "link"}
	slices.Sort(want)
	if err != nil || !slices.Equal(left, want) {
		t.Fatal(left, err)
	}
	// The one that somebody works on ends well, and so did the other project.
	_, err = open.Publish(t.Context())
	check(t, err)
	_, err = Verify(t.Context(), root, digest)
	check(t, err)
}

// A program that stops leaves a draft or a whole tree, never half a tree.
func TestStoppedPublish(t *testing.T) {
	root := store(t)
	d, err := Begin(root)
	check(t, err)
	check(t, file(d, "index.php", "one"))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err = d.Publish(ctx); err == nil {
		t.Fatal("published after a stop")
	}
	trees, drafts, err := Trees(root)
	if err != nil || len(trees) != 0 || len(drafts) != 1 {
		t.Fatal(trees, drafts, err)
	}
	if project(t, root, "one") == "" {
		t.Fatal("the draft is in the way")
	}
}

func TestVisitors(t *testing.T) {
	list := func(write func(*Draft) error) List {
		t.Helper()
		root := store(t)
		d, err := Begin(root)
		check(t, err)
		check(t, write(d))
		name, err := d.Publish(t.Context())
		check(t, err)
		l, err := Read(root, name)
		check(t, err)
		return l
	}
	laravel := list(func(d *Draft) error {
		return errors.Join(file(d, "public/index.php", ""), d.Folder("storage/app/public"), d.Folder("bootstrap/cache"), d.Folder("public/uploads"),
			d.Link("public/storage", "../storage/app/public"), d.Link("public/later", "../storage/later/x"), d.Link("public/build", "../dist"), d.Folder("dist"), d.Link("dist/again", "../public/storage"))
	})
	for _, c := range []struct {
		root     string
		writable []string
		want     []string
	}{
		{"public", []string{"storage", "bootstrap/cache"}, []string{"/build/again", "/later", "/storage"}},
		{"public", []string{"bootstrap/cache"}, nil},
		{"public", []string{"public/uploads"}, []string{"/uploads"}},
		{"public", []string{"storage/app/public/deep"}, nil},
		{".", []string{"storage"}, []string{"/dist/again", "/public/build/again", "/public/later", "/public/storage", "/storage"}},
	} {
		got, err := laravel.Visitors(c.root, c.writable)
		if err != nil || !reflect.DeepEqual(got, c.want) {
			t.Error(c.root, c.writable, got, err)
		}
	}
	// The site owns every link in a writable folder and can replace it.
	through := list(func(d *Draft) error {
		return errors.Join(d.Folder("storage"), d.Folder("lib/deep"), d.Folder("public"), d.Link("storage/out", "../lib"),
			d.Link("public/z", "../storage/out"), d.Link("public/y", "../storage/out/deep"), d.Link("public/x", "z/deep"), d.Link("public/lib", "../lib"))
	})
	if got, err := through.Visitors("public", []string{"storage"}); err != nil || !reflect.DeepEqual(got, []string{"/x", "/y", "/z"}) {
		t.Error(got, err)
	}
	for name, write := range map[string]func(*Draft) error{
		"a circle": func(d *Draft) error {
			return errors.Join(d.Folder("public/uploads"), d.Link("public/self", "."))
		},
		"a space": func(d *Draft) error { return errors.Join(d.Folder("uploads"), d.Link("public/my files", "../uploads")) },
		"a brace": func(d *Draft) error { return errors.Join(d.Folder("uploads"), d.Link("public/{x}", "../uploads")) },
		"a star":  func(d *Draft) error { return errors.Join(d.Folder("uploads"), d.Link("public/*", "../uploads")) },
	} {
		if got, err := list(write).Visitors("public", []string{"uploads", "public/uploads"}); err == nil {
			t.Error("accepted", name, got)
		}
	}
	// The server runs an index.php without its name in the address.
	for _, link := range []string{"index.php", "sub/index.php", "INDEX.PHP", "old.phtml", "a.php.txt", "run.php/files", "x.phar"} {
		l := list(func(d *Draft) error {
			return errors.Join(d.Folder("uploads"), d.Link("public/"+link, strings.Repeat("../", 1+strings.Count(link, "/"))+"uploads/x"))
		})
		if got, err := l.Visitors("public", []string{"uploads"}); err == nil || !strings.Contains(err.Error(), "could replace the program") {
			t.Error("accepted", link, got, err)
		}
	}
	php := list(func(d *Draft) error {
		return errors.Join(d.Folder("uploads"), d.Link("lib/index.php", "../uploads/x"), d.Link("public/lib", "../lib"), d.Link("public/phpinfo", "../uploads"))
	})
	if got, err := php.Visitors("public", []string{"uploads"}); err == nil || !strings.Contains(err.Error(), "could replace the program") {
		t.Error("accepted a program behind another link", got, err)
	}
	if got, err := php.Visitors("public", []string{"other"}); err != nil || got != nil {
		t.Error(got, err)
	}
	// A circle without a writable folder is harmless.
	calm := list(func(d *Draft) error {
		return errors.Join(d.Folder("storage"), d.Folder("public"), d.Link("public/self", "."))
	})
	if got, err := calm.Visitors("public", []string{"storage"}); err != nil || got != nil {
		t.Fatal(got, err)
	}
}

// The server in the image runs an index.php for every address without a file.
// It follows a link to a file, and a folder or another spelling does not count.
func TestStartFolders(t *testing.T) {
	root := store(t)
	d, err := Begin(root)
	check(t, err)
	check(t, errors.Join(file(d, "public/index.php", ""), file(d, "a/b/index.php", ""), file(d, "case/Index.php", ""), file(d, "page/index.html", ""),
		d.Folder("folder/index.php"), d.Folder("empty"), d.Link("web", "public"), d.Folder("linked"), d.Link("linked/index.php", "../public/index.php"),
		d.Folder("twice"), d.Link("twice/index.php", "../web/index.php"), d.Folder("through"), d.Link("through/index.php", "../folder"),
		d.Folder("lost"), d.Link("lost/index.php", "../storage/index.php")))
	name, err := d.Publish(t.Context())
	check(t, err)
	l, err := Read(root, name)
	check(t, err)
	if got, want := l.StartFolders(), []string{"linked", "public", "twice", "a/b"}; !reflect.DeepEqual(got, want) {
		t.Error(got)
	}
	l.Entries = append(l.Entries, Entry{Path: "index.php"})
	if got := l.StartFolders(); got[0] != "." || len(got) != 5 {
		t.Error(got)
	}
	if got := (List{}).StartFolders(); got == nil || len(got) != 0 {
		t.Error(got)
	}
}

// Signs that change the direction of a name make it look like another one.
// Names in other scripts and pictures need some signs that nobody sees.
func TestInvisibleCharacters(t *testing.T) {
	for _, name := range []string{"Größe/ñandú.php", "e\u0301.txt", "📦/👩\u200d💻.png", "❤\ufe0f.svg", "نمونه\u200cها.txt", "日本語.md", "a b.txt", "a\u00a0b.txt"} {
		if err := ValidName(name); err != nil {
			t.Error(err)
		}
	}
	for _, r := range []rune{0x202a, 0x202d, 0x202e, 0x2066, 0x2069, 0x200e, 0x200f, 0x061c} {
		if ValidName("a"+string(r)+"b") == nil || ValidName("src/vendor/a"+string(r)+"b") == nil || ValidName("vendor"+string(r)+"/a") == nil {
			t.Errorf("accepts %U", r)
		}
		// Nobody can change the files of a package.
		if err := ValidName("vendor/acme/tests/a" + string(r) + "b"); err != nil {
			t.Error(err)
		}
	}
	// Whoever shows a name replaces them, see archive.Shown.
	for _, r := range []rune{0xfeff, 0x00ad, 0x2060, 0x2028, 0x2029, 0xfff9, 0xe0001, 0xe0061} {
		if err := ValidName("a" + string(r) + "b"); err != nil {
			t.Error(err)
		}
	}
	for _, name := range []string{"vendor/a\x00b", "vendor/a\nb", "vendor/a\u0085b", "vendor/../a", `vendor/a\b`, "vendor/a\xffb"} {
		if ValidName(name) == nil {
			t.Errorf("accepts %q", name)
		}
	}
}
