// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package backup

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/keelstead/keelstead/internal/site"
)

const keptSite = "22222222-2222-4222-8222-222222222222"

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// project makes a kept folder. A name that ends with a slash is a folder.
func project(t *testing.T, files map[string]string) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	check(t, err)
	for name, text := range files {
		at := filepath.Join(dir, name)
		check(t, os.MkdirAll(filepath.Dir(at), 0750))
		if strings.HasSuffix(name, "/") {
			check(t, os.MkdirAll(at, 0750))
		} else {
			check(t, os.WriteFile(at, []byte(text), 0640))
		}
	}
	return dir
}

type keptLab struct {
	t   *testing.T
	w   Writer
	out bytes.Buffer
	f   KeptFolder
}

func newKeptLab(t *testing.T, leave ...string) *keptLab {
	l := &keptLab{t: t, f: KeptFolder{Path: "storage/app", LeaveOut: leave}}
	l.w = Writer{ctx: t.Context(), tar: tar.NewWriter(&l.out), names: map[string]bool{}}
	return l
}

func (l *keptLab) save(dir string, change func()) error {
	scratch, err := os.CreateTemp(l.t.TempDir(), "copy")
	check(l.t, err)
	defer scratch.Close()
	if change == nil {
		return l.w.Kept(keptSite, &l.f, dir, l.t.TempDir())
	}
	return l.w.kept(keptSite, &l.f, dir, busyScratch{scratch, change})
}

// files reads the archive back.
func (l *keptLab) files() map[string]string {
	l.t.Helper()
	check(l.t, l.w.tar.Close())
	got := map[string]string{}
	tr := tar.NewReader(&l.out)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return got
		}
		check(l.t, err)
		name := strings.TrimPrefix(strings.TrimPrefix(h.Name, KeptMember(keptSite, l.f.Path)), "/")
		if h.Typeflag == tar.TypeDir {
			got[name+"/"] = ""
			continue
		}
		b, err := io.ReadAll(tr)
		check(l.t, err)
		got[name] = string(b)
	}
}

func equal(t *testing.T, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %+v\nwant %+v", got, want)
	}
}

func TestKeptFolder(t *testing.T) {
	outside := project(t, map[string]string{"secret": "of the server"})
	dir := project(t, map[string]string{"a.txt": "one", "photos/b.jpg": "two", "photos/empty/": "", "logs/app.log": "x", "logs2/app.log": "y", "framework/sessions/1": "z", "framework/keep": "k"})
	check(t, os.Symlink(filepath.Join(outside, "secret"), filepath.Join(dir, "photos/link")))
	check(t, os.Symlink(outside, filepath.Join(dir, "all")))
	check(t, unix.Mkfifo(filepath.Join(dir, "pipe"), 0600))
	check(t, os.WriteFile(filepath.Join(dir, "twin1"), []byte("t"), 0600))
	check(t, os.Link(filepath.Join(dir, "twin1"), filepath.Join(dir, "twin2")))
	// Something that is left out is not looked at, whatever it is.
	check(t, os.Symlink(outside, filepath.Join(dir, "gone")))
	l := newKeptLab(t, "logs", "framework/sessions", "gone")
	check(t, l.save(dir, nil))
	equal(t, l.files(), map[string]string{"/": "", "a.txt": "one", "photos/": "", "photos/b.jpg": "two", "photos/empty/": "", "logs2/": "", "logs2/app.log": "y", "framework/": "", "framework/keep": "k"})
	slices.SortFunc(l.f.Named, func(a, b Named) int { return strings.Compare(a.Path, b.Path) })
	equal(t, l.f.Named, []Named{{"all", NamedLink}, {"photos/link", NamedLink}, {"pipe", NamedSpecial}, {"twin1", NamedHardLink}, {"twin2", NamedHardLink}})
	equal(t, l.f.Count, 5)

	var sizes Sizes
	check(t, sizes.Kept(t.Context(), keptSite, l.f, dir))
	equal(t, []int64{sizes.Bytes(), sizes.Largest}, []int64{8, 3})
	if l.f.Count != 5 {
		t.Fatal("measuring named something")
	}
	if err := l.save(filepath.Join(dir, "all"), nil); err == nil {
		t.Fatal("a kept folder that is a link")
	}
}

// A file that changes never stops the backup.
func TestKeptFolderDuringCopy(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(file string, copies int) error
		copies int
		text   string
		named  []Named
	}{
		"a log": {func(file string, _ int) error {
			f, err := os.OpenFile(file, os.O_APPEND|os.O_WRONLY, 0)
			if err != nil {
				return err
			}
			_, err = f.WriteString("+")
			return errors.Join(err, f.Close())
		}, 3, "original++", []Named{{"sub/file", NamedChanged}}},
		"shorter once": {func(file string, copies int) error {
			if copies > 1 {
				return nil
			}
			return os.WriteFile(file, []byte("ok"), 0600)
		}, 2, "ok", nil},
		"replaced once": {func(file string, copies int) error {
			if copies > 1 {
				return nil
			}
			return errors.Join(os.WriteFile(file+".new", []byte("replaced"), 0600), os.Rename(file+".new", file))
		}, 2, "replaced", nil},
		"deleted":         {func(file string, _ int) error { return os.Remove(file) }, 1, "", nil},
		"becomes a link":  {func(file string, _ int) error { return errors.Join(os.Remove(file), os.Symlink("/etc/passwd", file)) }, 1, "", []Named{{"sub/file", NamedReplaced}}},
		"becomes a pipe":  {func(file string, _ int) error { return errors.Join(os.Remove(file), unix.Mkfifo(file, 0600)) }, 1, "", []Named{{"sub/file", NamedReplaced}}},
		"becomes a dir":   {func(file string, _ int) error { return errors.Join(os.Remove(file), os.Mkdir(file, 0700)) }, 1, "", []Named{{"sub/file", NamedReplaced}}},
		"another name":    {func(file string, copies int) error { return os.Link(file, fmt.Sprint(file, copies)) }, 1, "", []Named{{"sub/file", NamedReplaced}}},
		"its folder goes": {func(file string, _ int) error { return os.RemoveAll(filepath.Dir(file)) }, 1, "", nil},
	} {
		t.Run(name, func(t *testing.T) {
			dir := project(t, map[string]string{"sub/file": "original"})
			l := newKeptLab(t)
			copies := 0
			check(t, l.save(dir, func() {
				copies++
				check(t, tc.change(filepath.Join(dir, "sub/file"), copies))
			}))
			// New names that appear meanwhile are saved or wait for the next backup.
			l.f.Named = slices.DeleteFunc(l.f.Named, func(n Named) bool { return n.Path != "sub/file" })
			got := l.files()
			if copies != tc.copies || got["sub/file"] != tc.text || !slices.Equal(l.f.Named, tc.named) {
				t.Fatalf("copies %d, files %q, named %v", copies, got, l.f.Named)
			}
		})
	}
	t.Run("stopped", func(t *testing.T) {
		l := newKeptLab(t)
		ctx, cancel := context.WithCancel(t.Context())
		l.w.ctx = ctx
		dir := project(t, map[string]string{"sub/file": "original"})
		if err := l.save(dir, func() { cancel(); check(t, os.Truncate(filepath.Join(dir, "sub/file"), 1)) }); !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	})
}

// After many files that keep changing nobody waits for the next one.
func TestKeptFolderPatience(t *testing.T) {
	files := map[string]string{}
	for i := range patience + 10 {
		files[fmt.Sprint(i)] = "original"
	}
	dir := project(t, files)
	l := newKeptLab(t)
	copies := 0
	check(t, l.save(dir, func() {
		copies++
		for name := range files {
			_ = os.Truncate(filepath.Join(dir, name), int64(9+copies))
		}
	}))
	if want := 3*patience + 10; copies != want || l.f.Count != patience+10 || len(l.f.Named) != keptNamed {
		t.Fatal(copies, l.f.Count, len(l.f.Named))
	}
}

// Both kinds are counted on their own, and one never hides the names of the
// other.
func TestKeptFolderCounts(t *testing.T) {
	f := KeptFolder{Path: "storage"}
	for i := range 30 {
		f.name(fmt.Sprint("log", i), NamedChanged)
	}
	for i := range 25 {
		f.name(fmt.Sprint("link", i), []string{NamedLink, NamedReplaced}[i%2])
	}
	if f.Count != 55 || f.Changed != 30 || len(f.Named) != 40 || f.Named[19].Path != "log19" || f.Named[20].Path != "link0" || f.Named[0].Text() == f.Named[21].Text() {
		t.Fatalf("%+v", f)
	}
}

func TestKeptFolderLimits(t *testing.T) {
	deep := strings.Repeat("d/", keptDepth+3)
	dir := project(t, map[string]string{deep: "", "x": "y"})
	l := newKeptLab(t)
	check(t, l.save(dir, nil))
	last := strings.TrimSuffix(strings.Repeat("d/", keptDepth), "/")
	equal(t, l.f.Named, []Named{{last, NamedDeep}})
	files := l.files()
	if len(files) != keptDepth+1 {
		t.Fatal(len(files))
	}

	long := strings.Repeat(strings.Repeat("n", 200)+"/", 16)
	dir = project(t, nil)
	at, err := os.OpenRoot(dir)
	check(t, err)
	defer at.Close()
	made := ""
	for part := range strings.SplitSeq(strings.TrimSuffix(long, "/"), "/") {
		made = filepath.Join(made, part)
		check(t, at.Mkdir(made, 0700))
	}
	l = newKeptLab(t)
	check(t, l.save(dir, nil))
	if l.f.Count != 1 || l.f.Named[0].Reason != NamedDeep {
		t.Fatal(l.f)
	}

	if runtime.GOOS == "linux" {
		dir = project(t, map[string]string{"bad\xff": "x", "good": "y"})
		l = newKeptLab(t)
		check(t, l.save(dir, nil))
		equal(t, l.f.Named, []Named{{"bad?", NamedName}})
		equal(t, l.files(), map[string]string{"/": "", "good": "y"})
	}

	// All kept folders of an archive share the limits, also what is only named.
	dir = project(t, map[string]string{"a": "", "b": ""})
	check(t, os.Symlink("a", filepath.Join(dir, "c")))
	text := 0
	for _, name := range []string{"", "/a", "/b", "/c"} {
		text += entryText(KeptMember(keptSite, "storage/app") + name)
	}
	for name, full := range map[string]size{"entries": {files: keptEntries - 4}, "names": {text: keptText - text - 1}} {
		for more := range 2 {
			l = newKeptLab(t)
			l.w.sizes.add("other", "x", full.files+more, full.text+more, 0)
			if err := l.save(dir, nil); (err != nil) != (more == 1) || err != nil && !errors.Is(err, ErrKeptMany) {
				t.Error(name, more, err)
			}
			// What others have does not stop the look at one folder.
			var sizes Sizes
			sizes.add("other", "x", full.files+more, full.text+more, 0)
			check(t, sizes.Kept(t.Context(), keptSite, l.f, dir))
			if err := sizes.Check(); (err != nil) != (more == 1) {
				t.Error(name, more, err)
			}
			sizes = Sizes{}
			sizes.add(keptSite, "x", full.files+more, full.text+more, 0)
			if err := sizes.Kept(t.Context(), keptSite, l.f, dir); (err != nil) != (more == 1) {
				t.Error(name, more, err)
			}
		}
	}
}

// The system can list a name twice while the site renames files.
func TestKeptFolderListsANameTwice(t *testing.T) {
	name := project(t, map[string]string{"a": "one", "b/c": "two"})
	l := newKeptLab(t)
	check(t, l.save(name, nil))
	dir, err := os.Open(name)
	check(t, err)
	defer dir.Close()
	scratch, err := os.CreateTemp(t.TempDir(), "copy")
	check(t, err)
	defer scratch.Close()
	var st unix.Stat_t
	check(t, unix.Fstat(int(dir.Fd()), &st))
	k := keptWalk{ctx: t.Context(), f: &l.f, sizes: &Sizes{}, dev: uint64(st.Dev), out: &l.w, prefix: KeptMember(keptSite, l.f.Path), scratch: scratch}
	check(t, k.child(dir, "a", "a", 1))
	check(t, k.child(dir, "b", "b", 1))
	equal(t, l.files(), map[string]string{"/": "", "a": "one", "b/": "", "b/c": "two"})
	equal(t, l.f.Count, 0)
}

// The estimate is never smaller than what the manifest takes.
func TestKeptFolderText(t *testing.T) {
	for _, name := range []string{"", "plain", `"<&>\`, "\x01\x02", "ü語", "\u2028"} {
		member := KeptMember(keptSite, "storage") + "/" + name
		w := Writer{ctx: t.Context(), tar: tar.NewWriter(io.Discard), names: map[string]bool{}}
		check(t, w.JSON("x", Entry{Name: member, UID: math.MaxUint32, GID: math.MaxUint32, Mode: 0777, Size: math.MaxInt64, SHA256: strings.Repeat("a", 64), Holes: true}))
		if got, counted := int(w.entries[0].Size)+1, entryText(member); got > counted {
			t.Errorf("%q takes %d, counted %d", name, got, counted)
		}
	}
}

func TestKeptFolderNeedsRoom(t *testing.T) {
	dir := project(t, map[string]string{"a": strings.Repeat("x", 1<<20)})
	l := newKeptLab(t)
	l.w.ctx = WithCapacityProbe(t.Context(), func(string) (Capacity, error) {
		return Capacity{Device: 1, Total: 10 << 30, Available: 1<<30 + 1<<16}, nil
	})
	if err := l.save(dir, nil); !errors.Is(err, ErrSpace) {
		t.Fatal(err)
	}
}

func TestKeptFoldersOfAnArchive(t *testing.T) {
	root := KeptMember(keptSite, "storage/app")
	if root != "sites/"+keptSite+"/kept/storage+app" {
		t.Fatal(root)
	}
	dir := func(name string) Entry { return Entry{Name: name, Directory: true} }
	file := func(name string) Entry { return Entry{Name: name} }
	folder := KeptFolder{Path: "storage/app"}
	good := []Entry{dir(root), file(root + "/a"), dir(root + "/b"), file(root + "/b/c"), file("sites/" + keptSite + "/records.json")}
	run := func(list []KeptFolder, entries ...Entry) error {
		m := Manifest{Environments: []Environment{{Site: site.Site{ID: keptSite}, Kept: list}}}
		return m.checkKept(entries)
	}
	check(t, run([]KeptFolder{folder}, good...))
	check(t, run(nil, good[4]))
	other := strings.ReplaceAll(keptSite, "2", "3")
	for name, err := range map[string]error{
		"not on the list": run(nil, good...),
		"another site":    run([]KeptFolder{folder}, append(slices.Clone(good), dir(KeptMember(other, "storage/app")))...),
		"another folder":  run([]KeptFolder{folder}, append(slices.Clone(good), dir(KeptMember(keptSite, "storage")))...),
		"missing":         run([]KeptFolder{folder}, good[4]),
		"twice":           run([]KeptFolder{folder, folder}, good...),
		"a file":          run([]KeptFolder{folder}, file(root)),
		"no folder":       run([]KeptFolder{folder}, dir(root), file(root+"/b/c")),
		"below a file":    run([]KeptFolder{folder}, dir(root), file(root+"/b"), file(root+"/b/c")),
		"only the store":  run([]KeptFolder{folder}, append(slices.Clone(good), dir("sites/"+keptSite+"/kept"))...),
		"a bad path":      run([]KeptFolder{{Path: "../x"}}, dir(KeptMember(keptSite, "../x"))),
		"the project":     run([]KeptFolder{{Path: "."}}, dir(KeptMember(keptSite, "."))),
		"a bad leave-out": run([]KeptFolder{{Path: "storage/app", LeaveOut: []string{"/x"}}}, good...),
		"many named":      run([]KeptFolder{{Path: "storage/app", Named: []Named{{"a", "link"}}}}, good...),
		"many changed":    run([]KeptFolder{{Path: "storage/app", Count: 1, Changed: 2}}, good...),
		"a long path":     run([]KeptFolder{folder}, dir(root), file(root+"/"+strings.Repeat("x", keptPath+1))),
	} {
		if err == nil {
			t.Error("accepted", name)
		}
	}
	var deep []Entry
	at := root
	for range keptDepth + 1 {
		deep = append(deep, dir(at))
		at += "/d"
	}
	check(t, run([]KeptFolder{folder}, deep...))
	if run([]KeptFolder{folder}, append(deep, dir(at))...) == nil {
		t.Error("accepted a deep folder")
	}
}

// Every file that the limit promises has its place, also with a usual path.
func TestKeptLimitsFit(t *testing.T) {
	name := KeptMember(keptSite, "storage/app") + "/" + strings.Repeat("p", 80)
	if keptEntries*entryText(name) > keptText || keptText > maxManifest-(16<<20) || keptEntries+1000 > maxEntries {
		t.Fatal("the limits do not fit into an archive")
	}
	// Uploads and other files count too, and an archive fails at the first one
	// that is too many.
	for text, ok := range map[int]bool{maxManifest - 8<<20 - entryText("a"): true, maxManifest - 8<<20: false} {
		w := Writer{ctx: t.Context(), tar: tar.NewWriter(io.Discard), names: map[string]bool{}, text: text}
		if err := w.Bytes("a", nil); (err == nil) != ok || err != nil && !errors.Is(err, errMany) {
			t.Error(text, err)
		}
	}
}

func TestBlame(t *testing.T) {
	var s Sizes
	s.add("small", "storage", 1, 100, 10)
	s.add("wide", "a", keptEntries/2, 100, 10)
	s.add("wide", "b", keptEntries/2-1, 100, 20)
	s.add("heavy", "storage", 3, 100, 5<<20)
	s.add("heavy", "", 4, 100, 9<<20)
	equal(t, s.kept, size{keptEntries + 3, 400, 40 + 5<<20})
	for name, tc := range map[string]struct {
		err    error
		id     string
		folder string
	}{
		"entries": {s.Check(), "wide", "a"},
		"space":   {fmt.Errorf("x: %w", ErrSpace), "heavy", ""},
		"other":   {io.ErrUnexpectedEOF, "", ""},
		"disk":    {errors.Join(ErrSpace, unix.EIO), "", ""},
	} {
		var b *Blame
		err := s.Blame(tc.err)
		if errors.As(err, &b) != (tc.id != "") || !errors.Is(err, tc.err) || b != nil && (b.SiteID != tc.id || b.Folder != tc.folder) {
			t.Error(name, err)
		}
	}
	if err := (&Sizes{}).Blame(ErrSpace); err != ErrSpace {
		t.Fatal(err)
	}
}

// The key of a server is public, so anybody can write an archive for it. What
// its names say must not fill the log.
func TestUnpackCutsNames(t *testing.T) {
	var b bytes.Buffer
	w := Writer{ctx: t.Context(), tar: tar.NewWriter(&b), names: map[string]bool{}}
	const site = "sites/" + keptSite + "/uploads"
	check(t, errors.Join(w.Bytes("host/inventory.db", nil), w.Bytes("host/keelstead.yaml", nil)))
	check(t, w.add(Entry{Name: site, Directory: true, Mode: 0700}, nil))
	check(t, w.add(Entry{Name: site + "/" + strings.Repeat("x", 900<<10), Mode: 0600}, strings.NewReader("")))
	m := Manifest{Format: 1, Schema: 1, KeyVersion: 1, ID: "33333333-3333-4333-8333-333333333333", ServerID: keptSite, Scope: "host", Started: time.Now(), Completed: time.Now(), Entries: w.entries}
	check(t, w.JSON("manifest.json", m))
	check(t, w.tar.Close())
	_, _, err := Unpack(t.Context(), &b, m.ID, t.TempDir())
	if !errors.Is(err, unix.ENAMETOOLONG) || len(err.Error()) > 500 {
		t.Fatal(err)
	}
}
