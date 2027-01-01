// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"golang.org/x/sys/unix"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/sitefiles"
)

// diskLab is an online site from files with uploads.
type diskLab struct {
	*filesLab
	id, uploads, kept string
}

func newDiskLab(t *testing.T) *diskLab {
	t.Helper()
	return diskLabAt(t, 35)
}

func diskLabAt(t *testing.T, schema int) *diskLab {
	t.Helper()
	ownFolders(t)
	h := &filesLab{setupHostLab(t, schema), t, "store.test"}
	useFiles(h.setupHost)
	_, err := h.Create(site.Spec{Domain: h.domain, Type: "php", Health: "/", Port: 8080})
	must(t, err)
	must(t, h.Authorize(h.domain, stageRepo))
	must(t, h.writeSite(h.domain, func(db *inventory.Store, s site.Site) error { return h.ensureUploads(db, &s, siteUser) }))
	s := h.deploy(commitOf(t, h.SiteManager, "one"))
	x := &diskLab{filesLab: h, id: s.ID}
	own := filepath.Join(h.host.sites, s.ApplicationID, s.ID)
	x.uploads, x.kept = own+"/uploads", own+"/kept/storage"
	x.disks().base = context.Background() // The agent of this lab has ended.
	t.Cleanup(func() { x.disks().pending.Wait() })
	return x
}

// useFiles works without the installed helper, unless a machine has one.
func useFiles(h *setupHost) {
	if os.Getenv("KS_TEST_FILES_UNIT") == "" {
		h.tools.files = sitefiles.Local
	}
}

func (x *diskLab) ask(verb string, in management.DiskInput, out any) error {
	x.t.Helper()
	a, err := x.ManagementDisk(x.t.Context(), x.id, verb, in)
	if err != nil || out == nil {
		return err
	}
	raw, err := json.Marshal(a.Value)
	must(x.t, err)
	must(x.t, json.Unmarshal(raw, out))
	return nil
}

func (x *diskLab) place(kind string) string {
	x.t.Helper()
	var s management.DiskState
	must(x.t, x.ask(management.DiskPlaces, management.DiskInput{}, &s))
	for _, p := range s.Places {
		if p.Kind == kind {
			return p.ID
		}
	}
	x.t.Fatal("no place", kind, s)
	return ""
}

func (x *diskLab) list(id string) map[string]management.DiskItem {
	x.t.Helper()
	var p management.DiskPage
	must(x.t, x.ask(management.DiskList, management.DiskInput{ID: id}, &p))
	out := map[string]management.DiskItem{}
	for _, i := range p.Items {
		out[i.Name] = i
	}
	return out
}

func (x *diskLab) trash() []management.TrashItem {
	x.t.Helper()
	var p management.TrashPage
	must(x.t, x.ask(management.DiskTrashed, management.DiskInput{}, &p))
	return p.Items
}

func (x *diskLab) write(name, text string) {
	x.t.Helper()
	must(x.t, os.MkdirAll(filepath.Dir(name), 0750))
	must(x.t, os.WriteFile(name, []byte(text), 0640))
	x.owns(filepath.Dir(name))
}

// owns gives the site what a test made below a folder, and the folder.
func (x *diskLab) owns(dir string) {
	x.t.Helper()
	if !strings.HasPrefix(dir, x.uploads) && !strings.HasPrefix(dir, x.kept) {
		return
	}
	for up := dir; up != x.uploads && up != x.kept; up = filepath.Dir(up) {
		must(x.t, os.Lchown(up, siteUser, siteGroup))
	}
	must(x.t, filepath.WalkDir(dir, func(name string, _ os.DirEntry, err error) error {
		if err != nil || name == x.uploads {
			return err
		}
		return os.Lchown(name, siteUser, siteGroup)
	}))
}

func (x *diskLab) reads(name, want string) {
	x.t.Helper()
	got, err := os.ReadFile(name)
	if err != nil || string(got) != want {
		x.t.Fatalf("%s: %q, %v, expected %q", name, got, err, want)
	}
}

func codeOf(err error) string {
	var known *management.CheckRefusal
	var code agent.Refusal
	if errors.As(err, &known) {
		return known.Code
	} else if errors.As(err, &code) {
		return string(code)
	}
	return fmt.Sprint(err)
}

func refusedDisk(t *testing.T, err error, code string) {
	t.Helper()
	if codeOf(err) != code {
		t.Fatalf("%v, expected %s", err, code)
	}
}

func (x *diskLab) upload(in management.DiskInput, data []byte) (task management.DiskTask, err error) {
	x.t.Helper()
	in.Size = int64(len(data))
	if err = x.ask(management.DiskUpload, in, &task); err != nil {
		return
	}
	for n := int64(0); len(data) > 0; n++ {
		piece := data[:min(len(data), management.PieceSize)]
		if _, err = x.ManagementDiskPiece(x.t.Context(), x.id, task.ID, n, piece); err != nil {
			return
		}
		data = data[len(piece):]
	}
	err = x.ask(management.DiskFinish, management.DiskInput{Task: task.ID}, &task)
	return
}

func (x *diskLab) wait(id string) management.DiskTask {
	x.t.Helper()
	for until := time.Now().Add(20 * time.Second); time.Now().Before(until); time.Sleep(5 * time.Millisecond) {
		var l management.DiskTaskList
		must(x.t, x.ask(management.DiskTasks, management.DiskInput{}, &l))
		for _, t := range l.Items {
			if t.ID == id && t.State != "running" {
				return t
			}
		}
	}
	x.t.Fatal("the task does not end")
	return management.DiskTask{}
}

func TestDiskPlaces(t *testing.T) {
	x := newDiskLab(t)
	var s management.DiskState
	must(t, x.ask(management.DiskPlaces, management.DiskInput{}, &s))
	var got []string
	for _, p := range s.Places {
		got = append(got, fmt.Sprint(p.Kind, " ", p.Path, " ", p.Writable))
	}
	if fmt.Sprint(got) != "[uploads  true version bootstrap/cache false kept storage true release  false]" && fmt.Sprint(got) != "[uploads  true kept storage true version bootstrap/cache false release  false]" || s.Image || s.UploadsOff || s.Busy != "" {
		t.Fatal(got, s)
	}
	if files := x.list(x.place("release")); files["public"].Kind != "folder" || files["public"].Owner == "" {
		t.Fatal(files)
	}
	if files := x.list(x.place("version")); files["base.php"].Kind != "text" {
		t.Fatal(files)
	}
	// A release and a folder of one version only show their files.
	release := x.list(x.place("release"))["public"].ID
	version := x.list(x.place("version"))["base.php"].ID
	for _, id := range []string{release, version} {
		refusedDisk(t, x.ask(management.DiskRename, management.DiskInput{ID: id, Name: "x"}, nil), "read_only")
		refusedDisk(t, x.ask(management.DiskTrash, management.DiskInput{IDs: []string{id}}, nil), "read_only")
		refusedDisk(t, x.ask(management.DiskMode, management.DiskInput{IDs: []string{id}, Mode: "0777"}, nil), "read_only")
	}
	refusedDisk(t, x.ask(management.DiskCreate, management.DiskInput{To: release, Name: "x", Kind: "folder"}, nil), "read_only")
	// Nobody changes a top folder.
	for _, verb := range []string{management.DiskTrash, management.DiskMove, management.DiskMode} {
		refusedDisk(t, x.ask(verb, management.DiskInput{IDs: []string{x.place("uploads")}, To: x.place("kept"), Mode: "0777"}, nil), "read_only")
	}
	var d management.DiskDirectories
	must(t, x.ask(management.DiskFolders, management.DiskInput{}, &d))
	if fmt.Sprint(d.Directories) != "[. bootstrap bootstrap/cache public storage storage/app storage/framework storage/framework/views storage/framework/views/one]" {
		t.Fatal(d)
	}
	// Ids that nobody got from a list.
	p := diskPlace{kind: placeUploads}
	for id, code := range map[string]string{"": "invalid", "!": "invalid", p.id("../x"): "invalid", p.id("/etc"): "invalid", diskPlace{kind: placeKept, path: "none"}.id(""): "folder_gone", p.id("none"): "not_found"} {
		refusedDisk(t, x.ask(management.DiskList, management.DiskInput{ID: id}, nil), code)
	}
}

// Every name that the editor of the page knows opens there. A static site has
// little else.
func TestDiskKinds(t *testing.T) {
	for kind, names := range map[string]string{
		"text": `index.html INDEX.HTM about.xhtml site.webmanifest logo.svg feed.rss feed.atom robots.txt app.js app.mts app.cts a.php a.php8 a.phtml a.tsx a.vue a.twig
			a.scss a.less a.json composer.lock a.yaml a.markdown a.md a.sql a.xml .env .env.local .htaccess LICENSE CNAME _headers _redirects`,
		"image": "a.png a.JPG", "archive": "a.zip", "binary": "a.woff2 a.pdf a.wasm a.ico html",
	} {
		for _, name := range strings.Fields(names) {
			if got := diskKind(sitefiles.Entry{Name: []byte(name), Kind: sitefiles.File}); got != kind {
				t.Errorf("%s is %s, not %s", name, got, kind)
			}
		}
	}
}

// What a page needs besides one folder: where files can go, what it remembered,
// and the text of an earlier version.
func TestDiskLookups(t *testing.T) {
	x := newDiskLab(t)
	uploads := x.place("uploads")
	for i := range 230 {
		x.write(fmt.Sprintf("%s/many/%03d/a.txt", x.uploads, i), "a")
	}
	x.write(x.uploads+"/note.txt", "one")
	var to management.DiskTargetList
	must(t, x.ask(management.DiskTargets, management.DiskInput{}, &to))
	var paths []string
	for _, f := range to.Folders {
		paths = append(paths, f.Path)
	}
	if to.Truncated || !slices.IsSorted(paths) || fmt.Sprint(paths[:7]) != "[/storage /storage/app /storage/framework /storage/framework/views /storage/framework/views/one /uploads /uploads/many]" || len(paths) != 237 || paths[236] != "/uploads/many/229" {
		t.Fatal(len(paths), paths[:7], to.Truncated)
	}
	if to.Folders[5].ID != uploads || len(x.list(to.Folders[236].ID)) != 1 {
		t.Fatal(to.Folders[5])
	}

	note, public := x.list(uploads)["note.txt"], x.list(x.place("release"))["public"]
	p := diskPlace{kind: placeUploads}
	var found management.DiskFound
	must(t, x.ask(management.DiskLook, management.DiskInput{IDs: []string{public.ID, p.id("gone.txt"), "!", p.id("many/007/a.txt"), note.ID, uploads}}, &found))
	if len(found.Items) != 3 || found.Items[0].Name != "a.txt" || found.Items[0].Path != "/uploads/many/007" || found.Items[1].Version != note.Version || found.Items[2].Path != "/release" {
		t.Fatal(found)
	}

	_, err := x.upload(management.DiskInput{To: uploads, ID: note.ID, Version: note.Version, How: "edit"}, []byte("two"))
	must(t, err)
	x.write(x.uploads+"/zero.txt", "a\x00b")
	must(t, x.ask(management.DiskTrash, management.DiskInput{IDs: []string{p.id("zero.txt"), p.id("many")}}, nil))
	texts := map[string]string{}
	for _, item := range x.trash() {
		var old management.DiskOldText
		must(t, x.ask(management.DiskOld, management.DiskInput{ID: item.ID}, &old))
		texts[item.Name] = "none"
		if old.Text != nil {
			texts[item.Name] = *old.Text
		}
	}
	if fmt.Sprint(texts) != "map[many:none note.txt:one zero.txt:none]" {
		t.Fatal(texts)
	}
	for _, id := range []string{uuid.NewString(), "../kept", note.ID} {
		refusedDisk(t, x.ask(management.DiskOld, management.DiskInput{ID: id}, nil), "not_found")
	}
}

func TestDiskDailyWork(t *testing.T) {
	x := newDiskLab(t)
	uploads, kept := x.place("uploads"), x.place("kept")
	var dir, file management.DiskItem
	must(t, x.ask(management.DiskCreate, management.DiskInput{To: uploads, Name: "photos", Kind: "folder"}, &dir))
	must(t, x.ask(management.DiskCreate, management.DiskInput{To: dir.ID, Name: "note.txt", Kind: "file"}, &file))
	refusedDisk(t, x.ask(management.DiskCreate, management.DiskInput{To: dir.ID, Name: "note.txt", Kind: "file"}, nil), "name_taken")
	for _, name := range []string{"", ".", "..", "a/b", `a\b`, " a", "a\nb", strings.Repeat("a", 256)} {
		refusedDisk(t, x.ask(management.DiskCreate, management.DiskInput{To: dir.ID, Name: name, Kind: "file"}, nil), "invalid")
		refusedDisk(t, x.ask(management.DiskRename, management.DiskInput{ID: file.ID, Name: name}, nil), "invalid")
	}
	if file.Kind != "text" || file.Mode != "0640" || dir.Mode != "0750" || file.Parent != dir.ID {
		t.Fatal(file, dir)
	}
	must(t, x.ask(management.DiskRename, management.DiskInput{ID: file.ID, Name: "read me.txt"}, &file))
	var c management.DiskChange
	must(t, x.ask(management.DiskMode, management.DiskInput{IDs: []string{file.ID, dir.ID}, Mode: "0750"}, &c))
	var p management.DiskPage
	must(t, x.ask(management.DiskList, management.DiskInput{ID: dir.ID, Folders: true}, &p))
	if len(p.Items) != 0 || len(p.Path) != 2 || p.Path[1].Name != "photos" {
		t.Fatal(p)
	}
	if c.Changed != 2 {
		t.Fatal(c)
	}
	refusedDisk(t, x.ask(management.DiskMode, management.DiskInput{IDs: []string{dir.ID}, Mode: "0640"}, nil), "invalid")
	// Move to another place, where the name exists, and into itself.
	x.write(x.kept+"/read me.txt", "other")
	must(t, x.ask(management.DiskMove, management.DiskInput{IDs: []string{file.ID}, To: kept}, &c))
	if c.Items[0].Name != "read me.txt (1)" {
		t.Fatal(c)
	}
	refusedDisk(t, x.ask(management.DiskMove, management.DiskInput{IDs: []string{dir.ID}, To: dir.ID}, nil), "inside_itself")
	x.reads(x.kept+"/read me.txt", "other")
	// A name with a line break and other bytes can be renamed and moved.
	x.write(x.uploads+"/line\nbreak", "x")
	odd := x.list(uploads)["line�break"]
	must(t, x.ask(management.DiskRename, management.DiskInput{ID: odd.ID, Name: "good"}, nil))
	x.reads(x.uploads+"/good", "x")
	// Links and pipes are shown and not opened.
	must(t, os.Symlink("/etc/passwd", x.uploads+"/link"))
	must(t, unix.Mkfifo(x.uploads+"/pipe", 0600))
	for _, name := range []string{"link", "pipe"} {
		i := x.list(uploads)[name]
		if i.Kind != "special" {
			t.Fatal(i)
		}
		refusedDisk(t, x.ask(management.DiskOpen, management.DiskInput{ID: i.ID}, nil), "special_file")
	}
	// What is no picture does not become one through its name.
	x.write(x.uploads+"/a.png", "<script>")
	x.write(x.uploads+"/b.png", "\x89PNG\r\n\x1a\n\x00")
	var f management.DiskFile
	must(t, x.ask(management.DiskOpen, management.DiskInput{ID: x.list(uploads)["a.png"].ID}, &f))
	if f.Picture != "" || f.Text == nil {
		t.Fatal(f)
	}
	f = management.DiskFile{}
	must(t, x.ask(management.DiskOpen, management.DiskInput{ID: x.list(uploads)["b.png"].ID}, &f))
	if f.Picture != "image/png" || f.Text != nil {
		t.Fatal(f)
	}
}

func TestDiskTrash(t *testing.T) {
	x := newDiskLab(t)
	uploads := x.place("uploads")
	x.write(x.uploads+"/a/b/one.txt", "one")
	x.write(x.uploads+"/two.txt", "two")
	x.write(x.kept+"/three.txt", "three")
	var c management.DiskChange
	ids := []string{x.list(uploads)["a"].ID, x.list(uploads)["two.txt"].ID, x.list(x.place("kept"))["three.txt"].ID, diskPlace{kind: placeUploads}.id("none")}
	must(t, x.ask(management.DiskTrash, management.DiskInput{IDs: ids}, &c))
	if c.Changed != 3 || len(c.Refused) != 1 || c.Refused[0].Code != "not_found" {
		t.Fatal(c)
	}
	list := x.trash()
	if len(list) != 3 {
		t.Fatal(list)
	}
	byName := map[string]management.TrashItem{}
	for _, i := range list {
		byName[i.Name] = i
	}
	if byName["a"].Size != 3 || byName["a"].Kind != "folder" || byName["a"].OldPath != "/uploads/a" || byName["three.txt"].OldPath != "/storage/three.txt" || byName["two.txt"].Reason != "deleted" {
		t.Fatal(byName)
	}
	// The name is taken meanwhile, and a folder is gone.
	x.write(x.uploads+"/two.txt", "new")
	must(t, x.ask(management.DiskRestore, management.DiskInput{IDs: []string{byName["two.txt"].ID, byName["three.txt"].ID, byName["a"].ID}}, &c))
	x.reads(x.uploads+"/two.txt (1)", "two")
	x.reads(x.uploads+"/a/b/one.txt", "one")
	x.reads(x.kept+"/three.txt", "three")
	one := x.list(x.list(x.list(uploads)["a"].ID)["b"].ID)["one.txt"].ID
	must(t, x.ask(management.DiskTrash, management.DiskInput{IDs: []string{one}}, nil))
	must(t, os.RemoveAll(x.uploads+"/a"))
	must(t, x.ask(management.DiskRestore, management.DiskInput{IDs: []string{x.trash()[0].ID}}, nil))
	x.reads(x.uploads+"/one.txt", "one")
	// Delete for good.
	x.write(x.uploads+"/a/x", "x")
	for _, name := range []string{"a", "one.txt", "two.txt"} {
		must(t, x.ask(management.DiskTrash, management.DiskInput{IDs: []string{x.list(uploads)[name].ID}}, nil))
	}
	must(t, x.ask(management.DiskDelete, management.DiskInput{IDs: []string{x.trash()[0].ID}}, nil))
	must(t, x.ask(management.DiskEmpty, management.DiskInput{}, nil))
	if len(x.trash()) != 0 {
		t.Fatal(x.trash())
	}
	must(t, x.host.removeAway(t.Context(), time.Second))
	left, err := os.ReadDir(filepath.Dir(x.uploads) + "/trash")
	if err != nil || len(left) != 0 {
		t.Fatal(left, err)
	}
}

func TestDiskUpload(t *testing.T) {
	x := newDiskLab(t)
	uploads := x.place("uploads")
	big := bytes.Repeat([]byte("0123456789"), 25000)
	task, err := x.upload(management.DiskInput{To: uploads, Name: "big.bin", How: "new"}, big)
	must(t, err)
	if task.State != "done" || task.Item == nil || task.Item.Size != int64(len(big)) || task.Done != task.Bytes {
		t.Fatal(task)
	}
	x.reads(x.uploads+"/big.bin", string(big))
	_, err = x.upload(management.DiskInput{To: uploads, Name: "big.bin", How: "new"}, []byte("x"))
	refusedDisk(t, err, "name_taken")
	task, err = x.upload(management.DiskInput{To: uploads, Name: "big.bin", How: "both"}, nil)
	must(t, err)
	if task.Item.Name != "big.bin (1)" {
		t.Fatal(task)
	}
	must(t, os.Chmod(x.uploads+"/big.bin", 0604))
	_, err = x.upload(management.DiskInput{To: uploads, Name: "big.bin", How: "replace"}, []byte("small"))
	must(t, err)
	x.reads(x.uploads+"/big.bin", "small")
	if st, _ := os.Stat(x.uploads + "/big.bin"); st.Mode().Perm() != 0604 {
		t.Fatal(st.Mode())
	}
	if l := x.trash(); len(l) != 1 || l[0].Reason != "replaced" || l[0].Size != int64(len(big)) {
		t.Fatal(l)
	}
	// Never over a link or a folder.
	must(t, os.Symlink("/etc/passwd", x.uploads+"/link"))
	_, err = x.upload(management.DiskInput{To: uploads, Name: "link", How: "replace"}, []byte("x"))
	refusedDisk(t, err, "special_file")
	// Pieces in the wrong order or size, and one that comes again.
	must(t, x.ask(management.DiskUpload, management.DiskInput{To: uploads, Name: "n", How: "new", Size: management.PieceSize + 1}, &task))
	send := func(n int64, data []byte) error {
		_, err := x.ManagementDiskPiece(t.Context(), x.id, task.ID, n, data)
		return err
	}
	full := make([]byte, management.PieceSize)
	refusedDisk(t, send(1, []byte("x")), "piece_order")
	refusedDisk(t, send(0, []byte("x")), "wrong_size")
	must(t, send(0, full))
	refusedDisk(t, x.ask(management.DiskFinish, management.DiskInput{Task: task.ID}, nil), "piece_order")
	must(t, send(0, full))
	must(t, send(1, []byte("x")))
	refusedDisk(t, send(2, []byte("x")), "piece_order")
	must(t, x.ask(management.DiskCancel, management.DiskInput{Task: task.ID}, &task))
	if task.State != "cancelled" {
		t.Fatal(task)
	}
	refusedDisk(t, send(1, []byte("x")), "not_found")
	refusedDisk(t, x.ask(management.DiskUpload, management.DiskInput{To: uploads, Name: "n", How: "new", Size: management.MaxDiskFile + 1}, nil), "too_large")
	if _, err = x.ManagementDiskPiece(t.Context(), task.ID, task.ID, 0, full); codeOf(err) != "not_found" {
		t.Fatal("another site has this upload")
	}
	// Nobody sends anything more.
	must(t, x.ask(management.DiskUpload, management.DiskInput{To: uploads, Name: "n", How: "new", Size: 1}, &task))
	x.disks().forget(time.Now().Add(diskIdle + time.Second))
	if got := x.wait(task.ID); got.State != "cancelled" {
		t.Fatal(got)
	}
	left, err := filepath.Glob(filepath.Dir(x.uploads) + "/trash/work-*")
	if err != nil || len(left) != 0 {
		t.Fatal(left, err)
	}
}

// The top folder is not the only one, and a name can start with a dot.
func TestDiskBelowTheTop(t *testing.T) {
	x := newDiskLab(t)
	p := diskPlace{kind: placeUploads}
	for _, dir := range []string{"photos", "photos/2026", ".well-known", ".well-known/deep"} {
		x.write(x.uploads+"/"+dir+"/note.txt", "one")
		_, err := x.upload(management.DiskInput{To: p.id(dir), Name: "new.txt", How: "new"}, []byte("new"))
		must(t, err)
		x.reads(x.uploads+"/"+dir+"/new.txt", "new")
		note := x.list(p.id(dir))["note.txt"]
		_, err = x.upload(management.DiskInput{To: note.Parent, ID: note.ID, Version: note.Version, How: "edit"}, []byte("two"))
		must(t, err)
		x.reads(x.uploads+"/"+dir+"/note.txt", "two")
	}
	x.write(x.uploads+"/.cache/a.txt", "a")
	x.write(x.uploads+"/cache/b.txt", "b")
	var task management.DiskTask
	must(t, x.ask(management.DiskCompress, management.DiskInput{IDs: []string{p.id(".cache/a.txt")}, To: p.id(".cache"), Name: "z.zip"}, &task))
	x.wait(task.ID)
	must(t, x.ask(management.DiskExtract, management.DiskInput{ID: p.id(".cache/z.zip")}, &task))
	if task = x.wait(task.ID); task.State != "done" || task.Folder != p.id(".cache") {
		t.Fatalf("%+v", task)
	}
	x.reads(x.uploads+"/.cache/z/a.txt", "a")
}

func TestDiskEdit(t *testing.T) {
	x := newDiskLab(t)
	uploads := x.place("uploads")
	x.write(x.uploads+"/note.txt", "one")
	var f management.DiskFile
	open := func() {
		t.Helper()
		must(t, x.ask(management.DiskOpen, management.DiskInput{ID: x.list(uploads)["note.txt"].ID}, &f))
	}
	open()
	if *f.Text != "one" {
		t.Fatal(f)
	}
	save := func(text string) error {
		_, err := x.upload(management.DiskInput{To: uploads, ID: f.Item.ID, Version: f.Item.Version, How: "edit"}, []byte(text))
		return err
	}
	must(t, save("two"))
	x.reads(x.uploads+"/note.txt", "two")
	refusedDisk(t, save("three"), "file_changed") // The page still has the first one.
	open()
	x.write(x.uploads+"/note.txt", "site!")
	refusedDisk(t, save("three"), "file_changed")
	x.reads(x.uploads+"/note.txt", "site!")
	if l := x.trash(); len(l) != 1 || l[0].Reason != "edited" {
		t.Fatal(l)
	}
	// The site writes while the text is on its way.
	open()
	diskCheckpoint = func(at string) error {
		if at == "linked" {
			x.write(x.uploads+"/note.txt", "late")
		}
		return nil
	}
	defer func() { diskCheckpoint = func(string) error { return nil } }()
	refusedDisk(t, save("three"), "file_changed")
	x.reads(x.uploads+"/note.txt", "late")
	if l := x.trash(); len(l) != 1 {
		t.Fatal(l)
	}
}

func TestDiskWork(t *testing.T) {
	x := newDiskLab(t)
	uploads, kept := x.place("uploads"), x.place("kept")
	x.write(x.uploads+"/a/b/one.txt", "one")
	x.write(x.kept+"/two.txt", "two")
	must(t, os.Symlink("/etc/passwd", x.uploads+"/a/link"))
	begin := func(verb string, in management.DiskInput) management.DiskTask {
		t.Helper()
		var task management.DiskTask
		must(t, x.ask(verb, in, &task))
		return x.wait(task.ID)
	}
	a := x.list(uploads)["a"].ID
	if task := begin(management.DiskCopy, management.DiskInput{IDs: []string{a}, To: uploads}); task.State != "done" || task.Item.Name != "a (1)" || task.Skipped != 1 {
		t.Fatal(task)
	}
	if task := begin(management.DiskCopy, management.DiskInput{IDs: []string{a}, To: a}); task.State != "done" {
		t.Fatal(task)
	}
	x.reads(x.uploads+"/a/a/b/one.txt", "one")
	// From a release, and from two places into one ZIP.
	release := x.list(x.place("release"))["public"].ID
	two := x.list(kept)["two.txt"].ID
	if task := begin(management.DiskCompress, management.DiskInput{IDs: []string{a, two, release}, To: uploads, Name: "all.zip"}); task.State != "done" || task.Item.Name != "all.zip" || task.Item.Kind != "archive" {
		t.Fatal(task)
	}
	if task := begin(management.DiskExtract, management.DiskInput{ID: x.list(uploads)["all.zip"].ID}); task.State != "done" || task.Item.Name != "all" {
		t.Fatal(task, task.Refusal)
	}
	x.reads(x.uploads+"/all/a/b/one.txt", "one")
	x.reads(x.uploads+"/all/two.txt", "two")
	x.reads(x.uploads+"/all/public/index.php", "one")
	x.write(x.uploads+"/bad.zip", "x")
	if task := begin(management.DiskExtract, management.DiskInput{ID: x.list(uploads)["bad.zip"].ID}); task.State != "failed" || task.Refusal.Code != "bad_archive" {
		t.Fatal(task)
	}
	left, err := filepath.Glob(filepath.Dir(x.uploads) + "/trash/work-*")
	if err != nil || len(left) != 0 {
		t.Fatal(left, err)
	}
	var l management.DiskTaskList
	must(t, x.ask(management.DiskClear, management.DiskInput{}, &l))
	if len(l.Items) != 0 {
		t.Fatal(l)
	}
}

// While something needs the files alone, nothing changes them, and reading works.
func TestDiskWaits(t *testing.T) {
	x := newDiskLab(t)
	uploads := x.place("uploads")
	done, err := x.holdFiles(t.Context(), holdStaging, x.now())
	must(t, err)
	err = x.ask(management.DiskCreate, management.DiskInput{To: uploads, Name: "x", Kind: "file"}, nil)
	var r *management.CheckRefusal
	if !errors.As(err, &r) || r.Code != "files_busy" || r.Reason != holdStaging {
		t.Fatal(err)
	}
	var s management.DiskState
	must(t, x.ask(management.DiskPlaces, management.DiskInput{}, &s))
	if x.list(uploads); s.Busy != holdStaging {
		t.Fatal(s)
	}
	done()
	must(t, x.ask(management.DiskCreate, management.DiskInput{To: uploads, Name: "x", Kind: "file"}, nil))
	// A copy that goes on keeps the other one waiting.
	held := make(chan struct{})
	diskCheckpoint = func(at string) error {
		if at == "made" {
			<-held
		}
		return nil
	}
	old := holdTime
	holdTime = 200 * time.Millisecond
	defer func() { diskCheckpoint, holdTime = func(string) error { return nil }, old }()
	var task management.DiskTask
	must(t, x.ask(management.DiskCopy, management.DiskInput{IDs: []string{x.list(uploads)["x"].ID}, To: uploads}, &task))
	_, err = x.holdFiles(t.Context(), holdStaging, x.now())
	gone := x.Delete(t.Context(), x.domain, Confirmation(x.now()))
	close(held)
	if !errors.Is(err, errFilesBusy) || !errors.Is(gone, errFilesBusy) {
		t.Fatal(err, gone)
	}
	x.wait(task.ID)
	done, err = x.holdFiles(t.Context(), holdStaging, x.now())
	must(t, err)
	done()
}

// Files never take the space that backups need.
func TestDiskFull(t *testing.T) {
	x := newDiskLab(t)
	uploads := x.place("uploads")
	x.write(x.uploads+"/a/big.txt", strings.Repeat("x", 5000))
	full := backup.WithCapacityProbe(t.Context(), func(string) (backup.Capacity, error) {
		return backup.Capacity{Total: 100 << 30, Available: 5<<30 + 4000}, nil
	})
	_, err := x.ManagementDisk(full, x.id, management.DiskUpload, management.DiskInput{To: uploads, Name: "n", How: "new", Size: 5000})
	var r *management.CheckRefusal
	if !errors.As(err, &r) || r.Code != "disk_full" || r.Limit != 4000 || r.Found != 5000 {
		t.Fatal(err)
	}
	x.disks().base = full
	var task management.DiskTask
	must(t, x.ask(management.DiskCopy, management.DiskInput{IDs: []string{x.list(uploads)["a"].ID}, To: uploads}, &task))
	if task = x.wait(task.ID); task.State != "failed" || task.Refusal.Code != "disk_full" || len(x.list(uploads)) != 1 {
		t.Fatal(task, x.list(uploads))
	}
}

// After a stop at any point every file is in one of its two places, and the
// trash shows exactly what is there.
func TestDiskStops(t *testing.T) {
	stop := errors.New("stop")
	for _, at := range []string{"recorded", "linked", "moved"} {
		for _, act := range []string{"trash", "restore", "delete", "replace"} {
			t.Run(act+" "+at, func(t *testing.T) {
				x := newDiskLab(t)
				uploads := x.place("uploads")
				x.write(x.uploads+"/f.txt", "old")
				if act == "restore" || act == "delete" {
					must(t, x.ask(management.DiskTrash, management.DiskInput{IDs: []string{x.list(uploads)["f.txt"].ID}}, nil))
				}
				reached := false
				diskCheckpoint = func(now string) error {
					if now == at {
						reached = true
						return stop
					}
					return nil
				}
				var err error
				switch act {
				case "trash":
					err = x.ask(management.DiskTrash, management.DiskInput{IDs: []string{x.list(uploads)["f.txt"].ID}}, nil)
				case "restore":
					err = x.ask(management.DiskRestore, management.DiskInput{IDs: []string{x.trash()[0].ID}}, nil)
				case "delete":
					err = x.ask(management.DiskEmpty, management.DiskInput{}, nil)
				case "replace":
					_, err = x.upload(management.DiskInput{To: uploads, Name: "f.txt", How: "replace"}, []byte("new"))
				}
				diskCheckpoint = func(string) error { return nil }
				if reached != (err != nil) {
					t.Fatal(reached, err)
				}
				x.settleDisks(t.Context(), time.Now())
				text, err := os.ReadFile(x.uploads + "/f.txt")
				files, trash := string(text), x.trash()
				switch {
				case act == "delete" && errors.Is(err, os.ErrNotExist) && len(trash) == 0:
				case act == "replace" && files == "new" && len(trash) == 1 && trash[0].Reason == "replaced":
				case files == "old" && len(trash) == 0 && (reached || act == "restore"):
				case act == "trash" && errors.Is(err, os.ErrNotExist) && len(trash) == 1:
				default:
					t.Fatal(files, err, trash)
				}
				names, err := os.ReadDir(filepath.Dir(x.uploads) + "/trash")
				if n := slices.DeleteFunc(names, func(e os.DirEntry) bool { return strings.HasPrefix(e.Name(), away) }); err != nil && !errors.Is(err, os.ErrNotExist) || len(n) != len(trash) {
					t.Fatal(names, trash)
				}
				if len(trash) == 1 {
					must(t, x.ask(management.DiskRestore, management.DiskInput{IDs: []string{trash[0].ID}}, nil))
				}
			})
		}
	}
}

func TestDiskTrashEnds(t *testing.T) {
	x := newDiskLab(t)
	x.write(x.uploads+"/f.txt", "old")
	must(t, x.ask(management.DiskTrash, management.DiskInput{IDs: []string{x.list(x.place("uploads"))["f.txt"].ID}}, nil))
	dir := filepath.Dir(x.uploads) + "/trash/"
	x.write(dir+"0c7a62f5-31f4-4d6c-9f3b-0d5b6a7c8d9e", "from before a restore")
	x.settleDisks(t.Context(), time.Now().Add(29*24*time.Hour))
	if names, _ := os.ReadDir(dir); len(x.trash()) != 1 || len(names) != 2 {
		t.Fatal(x.trash(), names)
	}
	x.settleDisks(t.Context(), time.Now().Add(31*24*time.Hour))
	if names, _ := os.ReadDir(dir); len(x.trash()) != 0 || len(names) != 0 {
		t.Fatal(x.trash(), names)
	}
}

// The site can swap a file for a folder just before it goes to the trash.
func TestDiskTrashSwapped(t *testing.T) {
	x := newDiskLab(t)
	p := diskPlace{kind: placeUploads}
	swapped := func(name string) {
		t.Helper()
		x.write(x.uploads+"/"+name, "file")
		diskCheckpoint = func(at string) error {
			if at == "recorded" {
				must(t, os.Remove(x.uploads+"/"+name))
				x.write(x.uploads+"/"+name+"/inside.txt", "folder")
			}
			return nil
		}
		defer func() { diskCheckpoint = func(string) error { return nil } }()
		must(t, x.ask(management.DiskTrash, management.DiskInput{IDs: []string{p.id(name)}}, nil))
	}
	swapped("a")
	must(t, x.ask(management.DiskEmpty, management.DiskInput{}, nil))
	swapped("b")
	x.write(x.uploads+"/c", "file")
	must(t, x.ask(management.DiskTrash, management.DiskInput{IDs: []string{p.id("c")}}, nil))
	x.settleDisks(t.Context(), time.Now().Add(31*24*time.Hour))
	if l := x.trash(); len(l) != 0 {
		t.Fatal(l)
	}
}

func TestDiskBeforeTheUpgrade(t *testing.T) {
	h := newFilesLab(t)
	useFiles(h.setupHost)
	s := h.deploy(commitOf(t, h.SiteManager, "one"))
	a, err := h.ManagementDisk(t.Context(), s.ID, management.DiskPlaces, management.DiskInput{})
	must(t, err)
	state := a.Value.(management.DiskState)
	if state.UpgradeCommand == "" || !state.UploadsOff {
		t.Fatal(state)
	}
	_, err = h.ManagementDisk(context.Background(), s.ID, management.DiskCreate, management.DiskInput{To: state.Places[0].ID, Name: "x", Kind: "file"})
	refusedDisk(t, err, "upgrade_required")
}

func TestFilesHealth(t *testing.T) {
	if list := setupHostLab(t, 34).filesHealth(errors.New("inactive")); len(list) != 0 {
		t.Fatal("asks for a helper that this server cannot use yet", list)
	}
	if ready, err := setupHostLab(t, 34).schema35(); err != nil || ready {
		t.Fatal("doctor would say more than before the upgrade", ready, err)
	}
	h := setupHostLab(t, 35)
	if list := h.filesHealth(nil); len(list) != 1 || list[0].Err != nil {
		t.Fatal(list)
	}
	if list := h.filesHealth(errors.New("inactive")); len(list) != 1 || !errors.Is(list[0].Err, ErrFilesWarning) || !strings.Contains(list[0].Err.Error(), sitefiles.HelperCommand) {
		t.Fatal(list)
	}
}

// What a large folder costs. Only the acceptance on a real server reads it.
func TestDiskLarge(t *testing.T) {
	n, _ := strconv.Atoi(os.Getenv("KS_TEST_FILES_COUNT"))
	if n == 0 {
		t.Skip("needs KS_TEST_FILES_COUNT")
	}
	x := newDiskLab(t)
	uploads := x.place("uploads")
	must(t, os.MkdirAll(x.uploads+"/many", 0750))
	text := bytes.Repeat([]byte("0123456789abcdef"), 1024)
	for i := range n {
		must(t, os.WriteFile(fmt.Sprintf("%s/many/photo-%05d.txt", x.uploads, i), text, 0640))
	}
	x.owns(x.uploads + "/many")
	many := x.list(uploads)["many"].ID
	timed := func(what string, fn func()) {
		t.Helper()
		start := time.Now()
		fn()
		t.Logf("%s: %d ms for %d files of 16 KiB", what, time.Since(start).Milliseconds(), n)
	}
	timed("list", func() { x.list(many) })
	timed("search", func() {
		must(t, x.ask(management.DiskList, management.DiskInput{ID: uploads, Query: "photo-0999"}, nil))
	})
	run := func(verb string, in management.DiskInput) {
		t.Helper()
		var task management.DiskTask
		must(t, x.ask(verb, in, &task))
		if task = x.wait(task.ID); task.State != "done" {
			t.Fatal(verb, task, task.Refusal)
		}
	}
	// One more entry than n is the folder itself.
	timed("copy", func() { run(management.DiskCopy, management.DiskInput{IDs: []string{many}, To: uploads}) })
	timed("compress", func() {
		run(management.DiskCompress, management.DiskInput{IDs: []string{many}, To: uploads, Name: "many.zip"})
	})
	timed("extract", func() {
		run(management.DiskExtract, management.DiskInput{ID: x.list(uploads)["many.zip"].ID})
	})
	timed("trash", func() { must(t, x.ask(management.DiskTrash, management.DiskInput{IDs: []string{many}}, nil)) })
	timed("empty", func() { must(t, x.ask(management.DiskEmpty, management.DiskInput{}, nil)) })
}
