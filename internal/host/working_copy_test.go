// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/tree"
)

// workingLab is a static site that is online, with the page Files and SFTP.
type workingLab struct {
	*staticCheckLab
	t    *testing.T
	f    *fakeSFTP
	id   string
	copy string
}

var smallSite = map[string]string{"index.html": "one", "css/a.css": "a", "404.html": "gone"}

func newWorkingLab(t *testing.T) *workingLab {
	t.Helper()
	ownFolders(t)
	x := &workingLab{staticCheckLab: newStaticCheckLab(t), t: t, f: &fakeSFTP{}}
	useFiles(x.setupHost)
	x.tools.sftp = x.f
	s := x.setUp(t, "one.test", smallSite)
	x.id, x.copy = s.ID, filepath.Join(x.host.sites, s.ApplicationID, s.ID, "working/copy/files")
	x.disks().base = context.Background()
	t.Cleanup(func() { x.disks().pending.Wait() })
	return x
}

func (x *workingLab) now() site.Site {
	x.t.Helper()
	s, err := x.recorded("one.test")
	must(x.t, err)
	return s
}

func (x *workingLab) ask(verb string, in management.DiskInput, out any) error {
	x.t.Helper()
	a, err := x.ManagementDisk(x.t.Context(), x.id, verb, in)
	if err != nil || out == nil {
		return err
	}
	raw, err := json.Marshal(a.Value)
	must(x.t, err)
	return json.Unmarshal(raw, out)
}

func (x *workingLab) state(want string) (c management.WorkingCopy) {
	x.t.Helper()
	must(x.t, x.ask(management.DiskWorking, management.DiskInput{}, &c))
	if c.State != want || c.Online != x.now().Revision {
		x.t.Fatalf("%+v, expected %s", c, want)
	}
	return c
}

func (x *workingLab) write(name, text string) {
	x.t.Helper()
	at := filepath.Join(x.copy, name)
	must(x.t, os.MkdirAll(filepath.Dir(at), 0750))
	must(x.t, os.WriteFile(at, []byte(text), 0640))
}

func (x *workingLab) check() management.FileCheck {
	x.t.Helper()
	return x.checked(x.t, x.id, management.CheckInput{Source: management.SourceWorking})
}

// online puts a version there that did not come from the copy.
func (x *workingLab) online(text string) {
	x.t.Helper()
	applyDeployment(x.t, x.SiteManager, x.now(), "update", chosen(x.zipped(x.t, x.id, map[string]string{"index.html": text})))
}

func TestWorkingCopy(t *testing.T) {
	x := newWorkingLab(t)
	var places management.DiskState
	must(t, x.ask(management.DiskPlaces, management.DiskInput{}, &places))
	if !places.Editable || len(places.Places) != 1 || places.Places[0].Writable {
		t.Fatalf("%+v", places)
	}
	x.state(management.WorkingNone)
	if _, err := x.ManagementCheckBegin(t.Context(), x.id, management.CheckInput{Source: management.SourceWorking}); err != nil {
		t.Fatal(err)
	}
	x.work().pending.Wait() // Refused in the check, because there is none.

	must(t, x.ask(management.DiskEdit, management.DiskInput{}, nil))
	x.state(management.WorkingSame)
	must(t, x.ask(management.DiskPlaces, management.DiskInput{}, &places))
	if len(places.Places) != 2 || places.Places[0].Kind != "working" || !places.Places[0].Writable || places.Places[1].Kind != "release" {
		t.Fatalf("%+v", places)
	}
	var list management.DiskPage
	must(t, x.ask(management.DiskList, management.DiskInput{ID: places.Places[0].ID}, &list))
	if len(list.Items) != 3 || list.Path[0].Name != "Working copy" {
		t.Fatalf("%+v", list)
	}

	// Visitors see nothing until somebody publishes.
	x.write("index.html", "edited")
	x.write("new/page.html", "new")
	x.write(".DS_Store", "x")
	must(t, os.Remove(filepath.Join(x.copy, "css/a.css")))
	x.state(management.WorkingChanged)
	if x.published(t, x.now(), "index.html") != "one" || x.now().Revision != 1 {
		t.Fatal("online already")
	}
	must(t, x.ask(management.DiskEdit, management.DiskInput{}, nil)) // Never replaces what is there.
	x.state(management.WorkingChanged)

	c := x.check()
	if c.State != "ready" || c.File != editedName || len(c.Public) != 1 || c.Public[0].Path != "." || states(c) != "get:skipped unpack:done packages:done" ||
		!slices.Equal(noticeOf(c, "left_out"), []string{".DS_Store"}) || noticeOf(c, "replaces_newer") != nil || c.Files != 3 {
		t.Fatalf("%+v %+v", c, c.Refusal)
	}
	s := applyDeployment(t, x.SiteManager, x.now(), "update", chosen(c))
	if from := s.Active.Static; s.Revision != 2 || from.Origin != site.EditedOrigin || from.Name != "" || x.published(t, s, "index.html") != "edited" || x.published(t, s, "new/page.html") != "new" || x.published(t, s, "css/a.css") != "" {
		t.Fatalf("%+v", s.Active)
	}
	if got := x.state(management.WorkingSame); got.Revision != 2 {
		t.Fatalf("%+v", got)
	}

	// Going back brings exactly what was there. Nothing in the copy waited to be
	// published, so it goes along.
	must(t, x.Rollback(t.Context(), "one.test", 2))
	if s = x.now(); x.published(t, s, "index.html") != "one" || x.published(t, s, "css/a.css") != "a" {
		t.Fatalf("%+v", s.Active)
	}
	x.state(management.WorkingSame)
	if string(read(t, filepath.Join(x.copy, "index.html"))) != "one" {
		t.Fatal("still the version before")
	}
	x.write("css/a.css", "b")
	x.state(management.WorkingChanged)
	must(t, x.ask(management.DiskReset, management.DiskInput{}, nil))
	x.state(management.WorkingSame)
	if string(read(t, filepath.Join(x.copy, "css/a.css"))) != "a" {
		t.Fatal("not the version online")
	}
}

// The same names and sizes with other contents are other files, so an earlier
// check never stands for them.
func TestWorkingCopyCheckedAgain(t *testing.T) {
	x := newWorkingLab(t)
	must(t, x.ask(management.DiskEdit, management.DiskInput{}, nil))
	x.write("index.html", "two")
	first := x.check()
	x.write("index.html", "six")
	second := x.check()
	if first.State != "ready" || second.State != "ready" || first.Public[0].Digest == second.Public[0].Digest {
		t.Fatalf("%+v %+v", first, second)
	}
	if s := applyDeployment(t, x.SiteManager, x.now(), "update", chosen(second)); x.published(t, s, "index.html") != "six" {
		t.Fatal("other files")
	}
}

func TestWorkingCopyFollows(t *testing.T) {
	x := newWorkingLab(t)
	x.do(management.AddSFTP, account("web", "Laptop", workingHome, 0))
	before := x.f.sees("web")
	if !strings.Contains(before, " /site ") || !strings.Contains(before, " /site=") {
		t.Fatal(before)
	}
	// Nobody changed it, so the next version comes by itself.
	x.online("two")
	x.f.ended = nil
	x.followAll(t.Context())
	if got := string(read(t, filepath.Join(x.copy, "index.html"))); got != "two" || !slices.Contains(x.f.ended, "web") {
		t.Fatal(got, x.f.ended)
	}
	_, err := x.syncSFTP(t.Context())
	must(t, err)
	if now := x.f.sees("web"); now == "" || now == before {
		t.Fatal("an account sees the old folder", now)
	}
	// With a change it stays, and both the page and the check say so.
	x.write("index.html", "mine")
	x.online("three")
	x.f.ended = nil
	x.followAll(t.Context())
	x.followAll(t.Context())
	if got := x.state(management.WorkingOutdated); got.Revision != 2 || got.Online != 3 || string(read(t, filepath.Join(x.copy, "index.html"))) != "mine" || len(x.f.ended) != 0 {
		t.Fatalf("%+v %v", got, x.f.ended)
	}
	c := x.check()
	if !slices.Equal(noticeOf(c, "replaces_newer"), []string{"r3"}) {
		t.Fatalf("%+v", c.Notices)
	}
	applyDeployment(t, x.SiteManager, x.now(), "update", chosen(c))
	if got := x.state(management.WorkingSame); got.Revision != 4 {
		t.Fatalf("%+v", got)
	}
}

func (x *workingLab) do(op string, in management.SFTPInput) {
	x.t.Helper()
	applyDeployment(x.t, x.SiteManager, x.now(), op, management.Selection{SFTP: &in})
}

func TestWorkingCopyRefusals(t *testing.T) {
	x := newWorkingLab(t)
	must(t, x.ask(management.DiskEdit, management.DiskInput{}, nil))
	for name, v := range map[string]struct {
		change func(at string) error
		code   string
		entry  string
	}{
		"a program":     {func(at string) error { return os.WriteFile(at+"/a.php", nil, 0640) }, "static_program", "a.php"},
		"a link":        {func(at string) error { return os.Symlink("/etc/passwd", at+"/a.txt") }, "static_link", "a.txt"},
		"no start page": {func(at string) error { return os.Remove(at + "/index.html") }, "static_project", ""},
		"nothing":       {func(at string) error { return errors.Join(os.RemoveAll(at), os.Mkdir(at, 0700)) }, "archive_refused", ""},
		"a second name": {func(at string) error { return os.Link(at+"/index.html", at+"/b.html") }, "", ""},
	} {
		must(t, x.ask(management.DiskReset, management.DiskInput{}, nil))
		must(t, v.change(x.copy))
		c := x.check()
		if c.State != "failed" || c.Refusal == nil || v.code != "" && c.Refusal.Code != v.code || c.Refusal.Entry != v.entry {
			t.Errorf("%s: %s %+v", name, c.State, c.Refusal)
		}
		if got := x.state(management.WorkingChanged); v.code == "static_program" && got.Entry != "a.php" {
			t.Errorf("%s: %+v", name, got)
		}
	}
	if x.now().Revision != 1 || len(x.trees(t)) != 1 {
		t.Fatal("something was kept", x.trees(t))
	}
	// Other sites have none.
	if _, err := x.ManagementCheckBegin(t.Context(), "", management.CheckInput{Type: "static", Source: management.SourceWorking}); err == nil {
		t.Fatal("a new site")
	}
	_, err := x.Create(site.Spec{Domain: "api.test", Type: "proxy", Health: "/"})
	must(t, err)
	api, err := x.recorded("api.test")
	must(t, err)
	if _, err = x.ManagementDisk(t.Context(), api.ID, management.DiskEdit, management.DiskInput{}); refusedAs(err) != "invalid" {
		t.Fatal(err)
	}
}

// Before inventory 37 the page only reads, as in v0.5.1.
func TestWorkingCopyNeedsUpgrade(t *testing.T) {
	x := sourceLabAt(t, 36)
	useFiles(x.setupHost)
	x.tools.sftp = &fakeSFTP{}
	dir := t.TempDir()
	must(t, os.WriteFile(dir+"/index.html", []byte("old"), 0644))
	_, err := x.Create(site.Spec{Domain: "old.test", Type: "static", Health: "/"})
	must(t, err)
	s, err := x.recorded("old.test")
	must(t, err)
	if _, err = x.ManagementDisk(t.Context(), s.ID, management.DiskEdit, management.DiskInput{}); codeOf(err) != "upgrade_required" {
		t.Fatal(err)
	}
	page, err := x.ManagementSFTP(t.Context(), s.ID)
	if err != nil || page.UpgradeCommand == "" {
		t.Fatalf("%+v %v", page, err)
	}
}

// A stop at any moment leaves a complete copy or none, and the next request
// makes what is missing.
func TestWorkingCopyStopped(t *testing.T) {
	x := newWorkingLab(t)
	must(t, x.ask(management.DiskEdit, management.DiskInput{}, nil))
	parent := filepath.Dir(filepath.Dir(x.copy))
	must(t, os.Rename(filepath.Join(parent, "copy"), filepath.Join(parent, away+"old")))
	must(t, os.Mkdir(filepath.Join(parent, unmade+"half"), 0700))
	x.state(management.WorkingNone)
	must(t, x.ask(management.DiskEdit, management.DiskInput{}, nil))
	x.state(management.WorkingSame)
	must(t, x.host.removeAway(t.Context(), time.Minute))
	left, err := os.ReadDir(parent)
	if err != nil || len(left) != 1 || left[0].Name() != "copy" {
		t.Fatal(left, err)
	}
}

func TestWorkingCopyTrash(t *testing.T) {
	x := newWorkingLab(t)
	must(t, x.ask(management.DiskEdit, management.DiskInput{}, nil))
	p := diskPlace{kind: placeWorking}
	must(t, x.ask(management.DiskTrash, management.DiskInput{IDs: []string{p.id("css/a.css")}}, nil))
	x.state(management.WorkingChanged)
	var page management.TrashPage
	must(t, x.ask(management.DiskTrashed, management.DiskInput{}, &page))
	if len(page.Items) != 1 || page.Items[0].OldPath != "/site/css/a.css" {
		t.Fatalf("%+v", page)
	}
	must(t, x.ask(management.DiskRestore, management.DiskInput{IDs: []string{page.Items[0].ID}}, nil))
	x.state(management.WorkingSame)
	release := diskPlace{kind: placeRelease}
	if err := x.ask(management.DiskTrash, management.DiskInput{IDs: []string{release.id("index.html")}}, nil); refusedAs(err) != "read_only" {
		t.Fatal(err)
	}
}

func TestWorkingCopyGoesWithTheSite(t *testing.T) {
	x := newWorkingLab(t)
	x.do(management.AddSFTP, account("web", "Laptop", workingHome, 0))
	x.write("index.html", "nobody has saved this")
	if _, _, plain := openBackup(t, x.SiteManager, x.key, ""); bytes.Contains(plain, []byte("nobody has saved this")) || !bytes.Contains(plain, []byte("gone")) {
		t.Fatal("the backup has the working copy, or not the version online")
	}
	must(t, x.Delete(t.Context(), "one.test", Confirmation(x.now())))
	if !slices.Contains(x.f.ended, "web") {
		t.Fatal("still connected")
	}
	r, _, _ := openBackup(t, x.SiteManager, x.key, "")
	purge := crashPurger(x.SiteManager)
	purge.readers.uploadUID = siteUser
	p, err := purge.check(t.Context(), x.id, r.ID)
	must(t, err)
	if text := strings.Join(p.Remaining, "\n"); !strings.Contains(text, "its working copy, which no backup has") {
		t.Fatal(text)
	}
	state, err := purge.confirm(t.Context(), x.id, p.Token, approvePurge)
	if err != nil || state.Finished == "" {
		t.Fatal(state, err)
	}
	if _, err = os.Lstat(x.copy); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	must(t, x.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
		rows, err := db.SFTPAccounts("")
		if len(rows) != 0 {
			t.Fatal(rows)
		}
		return err
	}))
}

// What publishing leaves out is somebody's work too, so no newer version takes
// it away. The files that a file manager drops everywhere are not.
func TestWorkingCopyKeepsWhatIsLeftOut(t *testing.T) {
	x := newWorkingLab(t)
	must(t, x.ask(management.DiskEdit, management.DiskInput{}, nil))
	x.write(".drafts/next.html", "work")
	x.write("node_modules/x/y.js", "z")
	x.state(management.WorkingSame) // Visitors would get the same files.
	x.online("two")
	x.followAll(t.Context())
	if got := x.state(management.WorkingOutdated); got.Revision != 1 || string(read(t, filepath.Join(x.copy, ".drafts/next.html"))) != "work" {
		t.Fatalf("%+v", got)
	}
	must(t, x.ask(management.DiskReset, management.DiskInput{}, nil))
	x.write(".DS_Store", "x")
	x.write("css/._a.css", "x")
	x.online("three")
	x.followAll(t.Context())
	if got := x.state(management.WorkingSame); got.Revision != 3 || string(read(t, filepath.Join(x.copy, "index.html"))) != "three" {
		t.Fatalf("%+v", got)
	}
	// Only files are such leftovers. A folder with one of these names can hold work.
	x.write("css/.DS_Store/next.html", "work")
	x.online("four")
	x.followAll(t.Context())
	if x.state(management.WorkingOutdated); string(read(t, filepath.Join(x.copy, "css/.DS_Store/next.html"))) != "work" {
		t.Fatal("work is gone")
	}
}

// The review says which version loses its place. So a check from before that
// version cannot be deployed any more.
func TestWorkingCopyCheckOfAnEarlierVersion(t *testing.T) {
	x := newWorkingLab(t)
	must(t, x.ask(management.DiskEdit, management.DiskInput{}, nil))
	x.write("index.html", "mine")
	c := x.check()
	x.online("two")
	in := chosen(c)
	if _, _, err := x.ManagementDeployment(t.Context(), x.id, "update", in); refusedAs(err) != "prepared_changed" {
		t.Fatal(err)
	}
	if v, err := x.ManagementCheck(t.Context(), c.ID); err != nil || v.Changed != "prepared_changed" {
		t.Fatalf("%+v %v", v, err)
	}
	if c = x.check(); !slices.Equal(noticeOf(c, "replaces_newer"), []string{"r2"}) {
		t.Fatalf("%+v", c.Notices)
	}
	applyDeployment(t, x.SiteManager, x.now(), "update", chosen(c))
}

// A version that came from the copy is not a newer one, also if somebody goes on
// at once.
func TestWorkingCopyGoesOnAfterPublishing(t *testing.T) {
	x := newWorkingLab(t)
	must(t, x.ask(management.DiskEdit, management.DiskInput{}, nil))
	x.write("index.html", "mine")
	c := x.check()
	applyDeployment(t, x.SiteManager, x.now(), "update", chosen(c))
	x.write("index.html", "mine again")
	x.followAll(t.Context())
	if got := x.state(management.WorkingChanged); got.Revision != 2 {
		t.Fatalf("%+v", got)
	}
	if c = x.check(); noticeOf(c, "replaces_newer") != nil {
		t.Fatalf("%+v", c.Notices)
	}
	// One from elsewhere still is.
	x.online("three")
	if c = x.check(); !slices.Equal(noticeOf(c, "replaces_newer"), []string{"r3"}) {
		t.Fatalf("%+v", c.Notices)
	}
}

// Going back to a version that came from the copy is a change like any other: a
// copy without changes follows, and one with changes says that it replaces it.
func TestWorkingCopyAfterRollback(t *testing.T) {
	x := newWorkingLab(t)
	must(t, x.ask(management.DiskEdit, management.DiskInput{}, nil))
	publish := func(text string) {
		x.write("index.html", text)
		applyDeployment(t, x.SiteManager, x.now(), "update", chosen(x.check()))
		x.followAll(t.Context())
		x.state(management.WorkingSame)
	}
	publish("first")
	publish("second")
	must(t, x.Rollback(t.Context(), "one.test", x.now().Revision))
	x.followAll(t.Context())
	if x.state(management.WorkingSame); string(read(t, filepath.Join(x.copy, "index.html"))) != "first" {
		t.Fatal("the copy kept the version before the rollback")
	}
	publish("third")
	x.write("index.html", "fourth")
	must(t, x.Rollback(t.Context(), "one.test", x.now().Revision))
	x.followAll(t.Context())
	x.state(management.WorkingOutdated)
	if c := x.check(); len(noticeOf(c, "replaces_newer")) != 1 || string(read(t, filepath.Join(x.copy, "index.html"))) != "fourth" {
		t.Fatalf("%+v", c.Notices)
	}
}

// A stop between two renames leaves no copy. It comes back by itself, because an
// account may wait for it.
func TestWorkingCopyComesBack(t *testing.T) {
	x := newWorkingLab(t)
	x.followAll(t.Context())
	x.state(management.WorkingNone) // Nobody asked for one yet.
	x.do(management.AddSFTP, account("web", "Laptop", workingHome, 0))
	parent := filepath.Dir(filepath.Dir(x.copy))
	must(t, os.Rename(filepath.Join(parent, "copy"), filepath.Join(parent, away+"old")))
	x.followAll(t.Context())
	x.state(management.WorkingSame)
}

// A first copy that could not be made is not one that a stop took away.
func TestWorkingCopyThatNeverWas(t *testing.T) {
	x := newWorkingLab(t)
	release := filepath.Join(x.host.publicRoot(), x.id, x.now().Active.Digest)
	must(t, os.Rename(release, release+"x"))
	if err := x.ask(management.DiskEdit, management.DiskInput{}, nil); err == nil {
		t.Fatal("made a copy of nothing")
	}
	must(t, os.Rename(release+"x", release))
	x.followAll(t.Context())
	x.state(management.WorkingNone)
	// The same if it fails once some files are there.
	page := filepath.Join(release, "public/index.html")
	must(t, errors.Join(os.Chmod(page, 0600), os.WriteFile(page, []byte("two"), 0600)))
	if err := x.ask(management.DiskEdit, management.DiskInput{}, nil); err == nil {
		t.Fatal("made a copy of other files")
	}
	must(t, os.WriteFile(page, []byte("one"), 0600))
	x.followAll(t.Context())
	x.state(management.WorkingNone)
}

// Reading a copy that takes too long is tried once for each version.
func TestWorkingCopyTooSlow(t *testing.T) {
	x := newWorkingLab(t)
	must(t, x.ask(management.DiskEdit, management.DiskInput{}, nil))
	x.online("two")
	was := compareTime
	t.Cleanup(func() { compareTime = was })
	compareTime = 0
	x.followAll(t.Context())
	compareTime = was
	x.followAll(t.Context())
	if string(read(t, filepath.Join(x.copy, "index.html"))) != "one" {
		t.Fatal("tried again")
	}
	x.state(management.WorkingSame) // Somebody who looks at the page still gets the answer.
}

func TestWorkingCopyTooLarge(t *testing.T) {
	x := newWorkingLab(t)
	must(t, x.ask(management.DiskEdit, management.DiskInput{}, nil))
	x.write("film.mp4", "")
	must(t, os.Truncate(filepath.Join(x.copy, "film.mp4"), 1<<30+1)) // A sparse file.
	if c := x.check(); c.Refusal == nil || c.Refusal.Code != "too_large" || c.Refusal.Limit != tree.MaxBytes {
		t.Fatalf("%+v", c.Refusal)
	}
}
