// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package sitefiles

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func refused(t *testing.T, err error, code, reason string) {
	t.Helper()
	var r *Refusal
	if !errors.As(err, &r) || r.Code != code || r.Reason != reason {
		t.Fatalf("%v, expected %s %s", err, code, reason)
	}
}

// lab is a site folder beside a secret, and an empty folder for new things.
type lab struct {
	*Session
	t          *testing.T
	root, made string
}

func newLab(t *testing.T) *lab {
	base := t.TempDir()
	x := &lab{t: t, root: base + "/uploads", made: base + "/made"}
	check(t, os.Mkdir(x.root, 0700))
	check(t, os.Mkdir(x.made, 0700))
	check(t, os.WriteFile(base+"/secret", []byte("secret"), 0600))
	x.open()
	return x
}

func (x *lab) open() {
	var places []Place
	for _, dir := range []string{x.root, x.made} {
		f, err := os.Open(dir)
		check(x.t, err)
		defer f.Close()
		places = append(places, Place{Dir: f})
	}
	var err error
	x.Session, err = Local(places...)
	check(x.t, err)
	x.t.Cleanup(func() { x.Close() })
}

func (x *lab) put(files map[string]string) {
	x.t.Helper()
	for name, text := range files {
		at := filepath.Join(x.root, name)
		check(x.t, os.MkdirAll(filepath.Dir(at), 0750))
		check(x.t, os.WriteFile(at, []byte(text), 0640))
	}
}

func tree(t *testing.T, root string) (out []string) {
	t.Helper()
	check(t, filepath.WalkDir(root, func(at string, d fs.DirEntry, err error) error {
		if err != nil || at == root {
			return err
		}
		info, err := d.Info()
		check(t, err)
		line := fmt.Sprintf("%s %04o", strings.TrimPrefix(at, root+"/"), info.Mode().Perm())
		if d.Type().IsRegular() {
			data, _ := os.ReadFile(at)
			line += " " + string(data)
		}
		out = append(out, line)
		return nil
	}))
	return
}

func names2(l List) (out []string) {
	for _, e := range l.Entries {
		name := string(e.Name)
		if e.Path != nil {
			name = string(e.Path)
		}
		out = append(out, name+" "+e.Kind)
	}
	return
}

func TestListAndSearch(t *testing.T) {
	x := newLab(t)
	x.put(map[string]string{"b.txt": "12", "A.txt": "1", "media/one/photo.png": "", "media/two.png": "", "line\nbreak": ""})
	check(t, os.Symlink("/etc", x.root+"/link"))
	check(t, unix.Mkfifo(x.root+"/pipe", 0600))
	l, err := x.List(t.Context(), Query{})
	check(t, err)
	want := "[media folder A.txt file b.txt file line\nbreak file link special pipe special]"
	if got := fmt.Sprint(names2(l)); got != want || l.Total != 6 || l.Cut || l.Entries[0].Items != 2 || l.Entries[1].Version == "" {
		t.Fatalf("%s %+v", got, l)
	}
	l, err = x.List(t.Context(), Query{Sort: "size", Down: true, From: 1})
	check(t, err)
	if string(l.Entries[0].Name) != "b.txt" || string(l.Entries[1].Name) != "A.txt" {
		t.Fatal(names2(l))
	}
	l, err = x.List(t.Context(), Query{Text: "PNG"})
	check(t, err)
	if got := fmt.Sprint(names2(l)); got != "[media/one/photo.png file media/two.png file]" {
		t.Fatal(got)
	}
	l, err = x.List(t.Context(), Query{Folders: true})
	check(t, err)
	if len(l.Entries) != 1 {
		t.Fatal(names2(l))
	}
	for i := range 250 {
		x.put(map[string]string{fmt.Sprintf("many/%03d", i): ""})
	}
	l, err = x.List(t.Context(), Query{Path: "many", From: Page})
	check(t, err)
	if len(l.Entries) != 50 || l.Total != 250 || string(l.Entries[0].Name) != "200" {
		t.Fatal(len(l.Entries), l.Total)
	}
	_, err = x.List(t.Context(), Query{Path: "link"})
	refused(t, err, NotFolder, "")
	_, err = x.List(t.Context(), Query{Path: "none"})
	refused(t, err, NotFound, "")
}

// Whatever a site puts in the way, no request leaves the folder.
func TestNothingLeadsOut(t *testing.T) {
	x := newLab(t)
	x.put(map[string]string{"own": "1", "dir/file": "2"})
	check(t, os.Symlink("../secret", x.root+"/file"))
	check(t, os.Symlink("..", x.root+"/up"))
	check(t, unix.Mkfifo(x.root+"/pipe", 0600))
	ctx := t.Context()
	for _, path := range []string{"../secret", "/etc/passwd", "dir/../../secret", "a//b", ".", "own\x00", "up/secret", "file", strings.Repeat("a/", 3000) + "b", "pipe", ""} {
		_, data, err := x.Read(ctx, path, "", 0, 100)
		if err == nil || data != nil {
			t.Fatalf("read %q: %q", path, data)
		}
		for name, err := range map[string]error{
			"folder": x.NewFolder(ctx, path), "file": x.NewFile(ctx, path), "folders": x.Folders(ctx, path+"/new"), "mode": x.SetMode(ctx, path, 0777), "write": x.Write(ctx, path+"/x", 0, nil),
		} {
			if err == nil {
				t.Fatal(name, path)
			}
		}
		if _, err = x.Copy(ctx, Batch{Paths: []string{path}, Names: []string{"x"}, Room: 1 << 20}); err == nil {
			t.Fatal("copied", path)
		}
		if _, err = x.Unzip(ctx, Batch{Room: 1 << 20}, path, "x"); err == nil {
			t.Fatal("unpacked", path)
		}
	}
	if st, err := os.Stat(filepath.Dir(x.root) + "/secret"); err != nil || st.Mode().Perm() != 0600 {
		t.Fatal("the secret was touched")
	}
	_, err := x.Copy(ctx, Batch{Paths: []string{"own"}, Names: []string{"../x"}, Room: 1 << 20})
	refused(t, err, Invalid, "")
}

func TestReadTextAndMode(t *testing.T) {
	x := newLab(t)
	x.put(map[string]string{"note.txt": "one\r\ntwo ä", "data": "a\x00b", "latin": "\xff", "empty": "", "large": strings.Repeat("a", MaxText+1), "dir/x": ""})
	ctx := t.Context()
	e, data, err := x.Text(ctx, "note.txt")
	check(t, err)
	if string(data) != "one\r\ntwo ä" || e.Version == "" {
		t.Fatalf("%q", data)
	}
	for name, code := range map[string]string{"data": NotText, "latin": NotText, "large": TooLarge, "none": NotFound} {
		if _, _, err = x.Text(ctx, name); CodeOf(err) != code {
			t.Fatal(name, err)
		}
	}
	_, data, err = x.Text(ctx, "empty")
	check(t, err)
	_, data, err = x.Read(ctx, "note.txt", e.Version, 3, 4)
	check(t, err)
	if string(data) != "\r\ntw" {
		t.Fatalf("%q", data)
	}
	x.put(map[string]string{"note.txt": "changed"})
	_, _, err = x.Read(ctx, "note.txt", e.Version, 0, 4)
	refused(t, err, Changed, "")
	check(t, x.SetMode(ctx, "note.txt", 0600))
	check(t, x.SetMode(ctx, "dir", 0755))
	for name, mode := range map[string]uint32{"note.txt": 0400, "dir": 0600, "data": 04640} {
		if x.SetMode(ctx, name, mode) == nil {
			t.Fatal(name)
		}
	}
	// Nobody can read this one any more. Its owner can repair it here.
	check(t, os.Chmod(x.root+"/data", 0))
	check(t, x.SetMode(ctx, "data", 0640))
	if st, _ := os.Stat(x.root + "/data"); st.Mode().Perm() != 0640 {
		t.Fatal(st.Mode())
	}
}

func TestWrite(t *testing.T) {
	x := newLab(t)
	ctx := t.Context()
	check(t, x.Write(ctx, "new", 0, []byte("abcd")))
	check(t, x.Write(ctx, "new", 4, []byte("ef")))
	check(t, x.Write(ctx, "new", 4, []byte("efgh"))) // The answer was lost.
	refused(t, x.Write(ctx, "new", 100, []byte("x")), PieceOrder, "")
	check(t, x.End(ctx, "new"))
	if got := fmt.Sprint(tree(t, x.made)); got != "[new 0640 abcdefgh]" {
		t.Fatal(got)
	}
}

func TestCopyAndZip(t *testing.T) {
	x := newLab(t)
	odd := "a\nb"
	if runtime.GOOS == "linux" {
		odd = "a\xffb"
	}
	x.put(map[string]string{"site/index.php": "hello", "site/run": "sh", "site/" + odd: "odd"})
	check(t, os.Chmod(x.root+"/site/run", 0750))
	check(t, os.Mkdir(x.root+"/site/closed", 0500))
	check(t, os.Symlink("/etc/passwd", x.root+"/site/link"))
	check(t, unix.Mkfifo(x.root+"/site/pipe", 0600))
	ctx := t.Context()
	d, err := x.Copy(ctx, Batch{Paths: []string{"site", "site/index.php"}, Names: []string{"site (1)", "index.php"}, Room: 1 << 20})
	check(t, err)
	want := fmt.Sprintf("[index.php 0640 hello site (1) 0750 site (1)/%s 0640 odd site (1)/closed 0700 site (1)/index.php 0640 hello site (1)/run 0750 sh]", odd)
	if got := fmt.Sprint(tree(t, x.made)); got != want || d != (Done{Files: 4, Skipped: 2, Bytes: 15}) {
		t.Fatal(got, d)
	}
	d, err = x.Zip(ctx, Batch{Paths: []string{"site"}, Names: []string{"site"}, Room: 1 << 20}, "site.zip")
	check(t, err)
	if d.Files != 3 || d.Skipped != 2 {
		t.Fatal(d)
	}
	check(t, os.Rename(x.made+"/site.zip", x.root+"/site.zip"))
	check(t, os.RemoveAll(x.made+"/site (1)"))
	check(t, os.Remove(x.made+"/index.php"))
	_, err = x.Unzip(ctx, Batch{Room: 1 << 20}, "site.zip", "new")
	check(t, err)
	want = fmt.Sprintf("[new 0750 new/site 0750 new/site/%s 0640 odd new/site/closed 0750 new/site/index.php 0640 hello new/site/run 0750 sh]", odd)
	if got := fmt.Sprint(tree(t, x.made)); got != want {
		t.Fatal(got)
	}
}

func TestWorkHasLimits(t *testing.T) {
	x := newLab(t)
	ctx := t.Context()
	x.put(map[string]string{"a": "12345", strings.Repeat("d/", MaxLevels+1) + "x": ""})
	f, err := os.Create(x.root + "/huge")
	check(t, err)
	check(t, f.Truncate(MaxBytes+1))
	check(t, f.Close())
	for name, want := range map[string][2]string{"a": {DiskFull, ""}, "huge": {TooLarge, ManyBytes}, "d": {TooLarge, ManyLevels}} {
		_, err := x.Copy(ctx, Batch{Paths: []string{name}, Names: []string{"x"}, Room: 4})
		refused(t, err, want[0], want[1])
	}
	for i := range MaxEntries {
		check(t, os.MkdirAll(x.root+"/many", 0700))
		check(t, os.WriteFile(fmt.Sprintf("%s/many/%d", x.root, i), nil, 0600))
	}
	_, err = x.Zip(ctx, Batch{Paths: []string{"many"}, Names: []string{"many"}, Room: 1 << 30}, "x.zip")
	refused(t, err, TooLarge, ManyEntries)
}

func (x *lab) archive(edit func(*zip.Writer)) {
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	edit(z)
	check(x.t, z.Close())
	check(x.t, os.WriteFile(x.root+"/a.zip", b.Bytes(), 0600))
}

func TestUnzipRefusesTheWholeArchive(t *testing.T) {
	x := newLab(t)
	add := func(names ...string) func(*zip.Writer) {
		return func(z *zip.Writer) {
			for _, n := range names {
				w, err := z.Create(n)
				check(t, err)
				if !strings.HasSuffix(n, "/") {
					fmt.Fprint(w, "text")
				}
			}
		}
	}
	for name, c := range map[string]struct {
		edit   func(*zip.Writer)
		reason string
	}{
		"up":     {add("ok", "../secret"), BadPath},
		"root":   {add("/etc/x"), BadPath},
		"twice":  {add("a", "a"), BadPath},
		"both":   {add("a", "a/b"), BadPath},
		"slash":  {add(`a\b`), BadPath},
		"middle": {add("a/../../b"), BadPath},
		"link": {func(z *zip.Writer) {
			h := &zip.FileHeader{Name: "link"}
			h.SetMode(os.ModeSymlink | 0777)
			w, err := z.CreateHeader(h)
			check(t, err)
			fmt.Fprint(w, "/etc/passwd")
		}, BadLink},
		"small": {func(z *zip.Writer) {
			var b bytes.Buffer
			b.Write(make([]byte, 100))
			w, err := z.CreateRaw(&zip.FileHeader{Name: "lies", CompressedSize64: 100, UncompressedSize64: 5, Method: zip.Store})
			check(t, err)
			_, _ = w.Write(b.Bytes())
		}, BadSize},
		"locked": {func(z *zip.Writer) {
			w, err := z.CreateRaw(&zip.FileHeader{Name: "locked", Flags: 1, CompressedSize64: 1, UncompressedSize64: 1})
			check(t, err)
			_, _ = w.Write([]byte("x"))
		}, BadPassword},
	} {
		t.Run(name, func(t *testing.T) {
			x.archive(c.edit)
			_, err := x.Unzip(t.Context(), Batch{Room: 1 << 20}, "a.zip", "new")
			refused(t, err, BadArchive, c.reason)
			check(t, os.RemoveAll(x.made+"/new"))
		})
	}
	x.put(map[string]string{"a.zip": "no archive"})
	_, err := x.Unzip(t.Context(), Batch{Room: 1 << 20}, "a.zip", "new")
	refused(t, err, BadArchive, BadFormat)
	// A megabyte of zeros takes a thousand bytes.
	x.archive(func(z *zip.Writer) {
		w, err := z.Create("bomb")
		check(t, err)
		_, _ = w.Write(make([]byte, 1<<20))
	})
	_, err = x.Unzip(t.Context(), Batch{Room: 1 << 19}, "a.zip", "new")
	refused(t, err, DiskFull, "")
	x.archive(func(z *zip.Writer) {
		for i := range MaxEntries + 1 {
			_, _ = z.Create(fmt.Sprint(i))
		}
	})
	_, err = x.Unzip(t.Context(), Batch{Room: 1 << 30}, "a.zip", "new")
	refused(t, err, TooLarge, ManyEntries)
	if got := tree(t, filepath.Dir(x.root)); strings.Contains(fmt.Sprint(got), "passwd") {
		t.Fatal(got)
	}
}

// A site can swap a folder and a link all the time while something is copied.
func TestCopyWhileEverythingMoves(t *testing.T) {
	x := newLab(t)
	base := filepath.Dir(x.root)
	check(t, os.Mkdir(base+"/other", 0700))
	check(t, os.WriteFile(base+"/other/file", []byte("secret"), 0600))
	x.put(map[string]string{"in/dir/file": "own"})
	check(t, os.Symlink(base+"/other", x.root+"/link"))
	stop := make(chan struct{})
	ended := make(chan struct{})
	began := time.Now()
	go func() {
		defer close(ended)
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			_ = os.Rename(x.root+"/in/dir", x.root+"/aside")
			_ = os.Rename(x.root+"/link", x.root+"/in/dir")
			_ = os.Rename(x.root+"/in/dir", x.root+"/link")
			_ = os.Rename(x.root+"/aside", x.root+"/in/dir")
			if i%2 == 0 {
				// A copy on a slow disk can need more than a millisecond.
				time.Sleep(max(time.Millisecond, (time.Since(began)-time.Second)/20))
			}
		}
	}()
	copied := false
	for i := 0; time.Since(began) < time.Second || !copied && time.Since(began) < 30*time.Second; i++ {
		_, _ = x.Copy(t.Context(), Batch{Paths: []string{"in"}, Names: []string{fmt.Sprint(i)}, Room: 1 << 20})
		if _, data, err := x.Read(t.Context(), "in/dir/file", "", 0, 10); err == nil && string(data) != "own" {
			t.Fatalf("read %q", data)
		}
		if !copied {
			data, err := os.ReadFile(fmt.Sprintf("%s/%d/dir/file", x.made, i))
			copied = err == nil && string(data) == "own"
		}
	}
	close(stop)
	<-ended
	got := fmt.Sprint(tree(t, x.made))
	if strings.Contains(got, "secret") {
		t.Fatal("copied from outside")
	}
	if !strings.Contains(got, "own") {
		t.Fatal("nothing was copied")
	}
}
