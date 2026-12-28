// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/tree"
)

// newPHPLab has a private site for files on schema 34.
func newPHPLab(t *testing.T) *filesLab {
	t.Helper()
	ownFolders(t)
	h := &filesLab{setupHostLab(t, 34), t, "store.test"}
	_, err := h.Create(site.Spec{Domain: h.domain, Type: "php", Health: "/", Port: 8080})
	must(t, err)
	must(t, h.Authorize(h.domain, stageRepo))
	return h
}

func otherPHP(threads int) *site.PHPSettings {
	v := site.DefaultPHP()
	v.Threads, v.ScriptMemory, v.UploadLimit, v.PostLimit = threads, 128, 20, 21
	v.Directives = []site.Directive{{Name: "date.timezone", Value: "Africa/Accra"}}
	return &v
}

func choosing(v *site.PHPSettings) management.Selection {
	return management.Selection{PHP: v, Restart: true}
}

// ini is the file that a version gives its containers, or empty.
func (h *filesLab) ini(c site.Candidate) string {
	h.t.Helper()
	dir := h.mount(c, "/keelstead/php")
	if dir == "" {
		return ""
	}
	return string(read(h.t, filepath.Join(dir, "keelstead.ini")))
}

func TestPHPSettingsOfAVersion(t *testing.T) {
	h := newPHPLab(t)
	made := 0
	h.tools.fileCommands = func(context.Context, *inventory.Store, fileRun) error { made++; return nil }
	one := commitOf(t, h.SiteManager, "one")
	one.Tree.Commands = cacheCommands
	first := h.deploy(one)
	// Without saved settings the containers are the same as before schema 34.
	list, err := first.Active.SavedContents()
	must(t, err)
	if len(list.Mounts) != 3 || !slices.Equal(list.Values, []string{site.VisitorVariable + "=/storage /storage/*"}) || made != 1 {
		t.Fatalf("%+v %d", list, made)
	}

	next := otherPHP(4)
	p, _, err := h.ManagementDeployment(t.Context(), first.ID, "runtime", choosing(next))
	must(t, err)
	if !reflect.DeepEqual(p.PHP, &management.PHPReview{Current: site.DefaultPHP(), Next: *next, Memory: 48 + 128 + 4*128 + 32, Limit: 256}) || !p.Restarts || len(management.Requires(p)) != 0 || p.Set != 0 || p.Migrate {
		t.Fatalf("%+v", p)
	}
	s := applyDeployment(t, h.SiteManager, first, "runtime", choosing(next))
	if s.Revision != 2 || s.Active.Tree.Files != one.Tree.Files || s.Active.Tree.PHP != next.Encode() || s.MemoryMiB != first.MemoryMiB {
		t.Fatal(s)
	}
	if text := h.ini(s.Active); !strings.HasPrefix(text, "memory_limit=128M\n") || !strings.Contains(text, "upload_max_filesize=20M\npost_max_size=21M\nupload_tmp_dir=/keelstead/tmp\n") || !strings.HasSuffix(text, "date.timezone=\"Africa/Accra\"\n") {
		t.Fatal(text)
	}
	list, err = s.Active.SavedContents()
	must(t, err)
	if !list.Sets("PHP_INI_SCAN_DIR") || !slices.Contains(list.Values, "FRANKENPHP_CONFIG=num_threads 4") {
		t.Fatal(list.Values)
	}
	for _, m := range list.Mounts {
		if m.Target == "/keelstead/php" && m.Writable || m.Target == "/keelstead/tmp" && (!m.Writable || !strings.Contains(m.Source, s.Active.ID)) {
			t.Fatal(m)
		}
	}
	// Its folders were made again by the commands, and its data stayed.
	cache := func(c site.Candidate) string { return h.mount(c, "/app/bootstrap/cache") }
	if made != 2 || cache(s.Active) == cache(first.Active) || h.mount(s.Active, "/app/storage") != h.mount(first.Active, "/app/storage") {
		t.Fatal(made, list.Mounts)
	}
	// A command, a worker and a cron job get what the version has.
	seen := &commandSite{setupDocker: h.docker}
	connect := h.connect
	h.connect = func() (candidateEngine, error) { return seen, nil }
	if _, err = h.Run(t.Context(), h.domain, RunOptions{Args: []string{"php", "-v"}}, io.Discard); err != nil || seen.tree != s.Active.Tree {
		t.Fatal(err, seen.tree)
	}
	h.connect = connect

	// New files and another PHP version keep the settings. A version that waits
	// is still found again.
	two := commitOf(t, h.SiteManager, "two")
	two.Image = stageRepo + "@" + secondDigest
	waiting, err := h.launch(two)
	must(t, err)
	if again, err := h.launch(two); err != nil || again.ID != waiting.ID {
		t.Fatal("made a second one", err)
	}
	must(t, h.Activate(t.Context(), h.domain, waiting.ID, "local", 2))
	if s = h.now(); s.Active.Tree.PHP != next.Encode() || h.ini(s.Active) == "" {
		t.Fatal(s.Active.Tree.PHP)
	}
	// Only the settings make this another release, so a rollback finds it.
	s = applyDeployment(t, h.SiteManager, s, "runtime", choosing(otherPHP(1)))
	must(t, h.SetMemory(h.domain, 300))
	plan, _, err := h.ManagementRollback(t.Context(), s.ID)
	must(t, err)
	if !plan.Eligible || plan.TargetRevision != 3 || !reflect.DeepEqual(plan.PHP, &management.PHPReview{Current: *otherPHP(1), Next: *next, Memory: 720, Limit: 300}) {
		t.Fatalf("%+v %+v", plan, plan.PHP)
	}
	must(t, h.Rollback(t.Context(), h.domain, 4))
	if s = h.now(); s.Active.Tree.PHP != next.Encode() || s.Active.Tree.Files != two.Tree.Files {
		t.Fatal(s.Active.Tree)
	}
	d, err := h.ManagementRelease(t.Context(), s.ID, 1)
	must(t, err)
	if defaults := site.DefaultPHP(); !reflect.DeepEqual(d.PHP, &defaults) {
		t.Fatalf("%+v", d.PHP)
	}
	if d, err = h.ManagementRelease(t.Context(), s.ID, 5); err != nil || !reflect.DeepEqual(d.PHP, next) {
		t.Fatalf("%+v %v", d.PHP, err)
	}
	// The way back to a version without settings leads to the image's own.
	must(t, h.withInventory(true, func(db *inventory.Store, _ inventory.Server) error {
		old, _, err := db.Deployment(s, 1)
		must(t, err)
		c, err := h.launchPrivate(t.Context(), db, s, old.Release(), 5, "")
		if err != nil || c.Tree.PHP != "" || h.ini(c) != "" || cache(c) != cache(first.Active) {
			t.Fatal(c.Tree, err)
		}
		return nil
	}))
}

// A command that creates files can read every setting, also one that no
// variable shows.
func TestPHPSettingsMakeTheFoldersAgain(t *testing.T) {
	h := newPHPLab(t)
	made := 0
	h.tools.fileCommands = func(context.Context, *inventory.Store, fileRun) error { made++; return nil }
	one := commitOf(t, h.SiteManager, "one")
	one.Tree.Commands = cacheCommands
	s := applyDeployment(t, h.SiteManager, h.deploy(one), "runtime", choosing(otherPHP(4)))
	more := otherPHP(4)
	more.ScriptMemory++
	next := applyDeployment(t, h.SiteManager, s, "runtime", choosing(more))
	const cache = "/app/bootstrap/cache"
	if made != 3 || h.mount(next.Active, cache) == h.mount(s.Active, cache) {
		t.Fatal("kept the folders of other settings", made)
	}
}

func TestPHPSettingsRefused(t *testing.T) {
	h := newPHPLab(t)
	other := h.with(t, "plain.test")
	s := h.deploy(commitOf(t, h.SiteManager, "one"))
	in := choosing(otherPHP(4))
	reviews := folderReviews{t, h.SiteManager}
	image, err := h.recorded(other)
	must(t, err)
	reviews.refused(image, "runtime", in, "php_image")
	if err = h.ChangePHP(t.Context(), other, *in.PHP, 0); !errors.Is(err, site.PHPImage) {
		t.Fatal(err)
	}
	both := in
	both.Memory = 512
	reviews.refused(s, "runtime", both, "invalid")
	later := in
	later.Restart = false
	reviews.refused(s, "runtime", later, "invalid")
	bad := *in.PHP
	bad.Directives = []site.Directive{{Name: "auto_prepend_file", Value: "/app/x"}}
	if err = h.ChangePHP(t.Context(), h.domain, bad, 0); err == nil || h.now().Revision != 1 {
		t.Fatal(err)
	}
	if _, _, err = h.ManagementDeployment(t.Context(), s.ID, "runtime", choosing(&bad)); err == nil {
		t.Fatal("reviewed a forbidden directive")
	}
	if err = h.ChangePHP(t.Context(), h.domain, *in.PHP, 7); err == nil {
		t.Fatal("changed another revision")
	}
	// More uploads need room on the disk. Fewer never do.
	full := lowSpace(t.Context())
	if _, _, err = h.ManagementDeployment(full, s.ID, "runtime", in); !errors.Is(err, agent.Refusal("insufficient_storage")) {
		t.Fatal(err)
	}
	creates := h.docker.creates
	if err = h.ChangePHP(full, h.domain, *in.PHP, 0); !errors.Is(err, backup.ErrSpace) || h.docker.creates != creates {
		t.Fatal(err)
	}
	// 4 threads with 21 MiB each, besides the reserve of the disk.
	for free, want := range map[uint64]error{84 << 20: nil, 84<<20 - 1: agent.Refusal("insufficient_storage")} {
		ctx := backup.WithCapacityProbe(t.Context(), func(string) (backup.Capacity, error) {
			return backup.Capacity{Total: 10 << 30, Available: 1<<30 + free}, nil
		})
		if _, _, err = h.ManagementDeployment(ctx, s.ID, "runtime", in); !errors.Is(err, want) {
			t.Fatal(free, err)
		}
		if want != nil {
			if err = h.ChangePHP(ctx, h.domain, *in.PHP, 0); !errors.Is(err, backup.ErrSpace) || h.docker.creates != creates {
				t.Fatal("the job started without room", err)
			}
		}
	}
	fewer := site.DefaultPHP()
	fewer.Threads = 1
	if _, _, err = h.ManagementDeployment(full, s.ID, "runtime", choosing(&fewer)); err != nil {
		t.Fatal(err)
	}
	s = applyDeployment(t, h.SiteManager, s, "runtime", in)

	// No variable of the site can replace the file or the threads.
	for _, name := range []string{"PHP_INI_SCAN_DIR", "PHPRC", "FRANKENPHP_CONFIG", "SERVER_ROOT", "CADDY_GLOBAL_OPTIONS"} {
		if _, err = h.ChangeSettings(h.domain, map[string]site.Setting{name: {Value: "/app"}}); !errors.Is(err, site.FolderSetting) {
			t.Error(name, err)
		}
		value := "/app"
		form := management.Selection{Name: name, Kind: "setting", Mode: "add", Value: &value, Draft: "test"}
		if _, _, err = h.ManagementDeployment(t.Context(), s.ID, "env-set", form); !errors.Is(err, agent.Refusal(site.FolderSetting)) {
			t.Error(name, err)
		}
	}
	// Another memory limit shows the estimate again.
	for _, tc := range []struct {
		op string
		in management.Selection
	}{{"runtime", management.Selection{Memory: 700}}, {"memory", management.Selection{Memory: 700}}} {
		p, _, err := h.ManagementDeployment(t.Context(), s.ID, tc.op, tc.in)
		must(t, err)
		if !reflect.DeepEqual(p.PHP, &management.PHPReview{Current: *in.PHP, Next: *in.PHP, Memory: 720, Limit: 700}) {
			t.Fatalf("%s %+v", tc.op, p.PHP)
		}
	}
	if p, _, err := h.ManagementDeployment(t.Context(), s.ID, "runtime", management.Selection{Grace: 20}); err != nil || p.PHP != nil {
		t.Fatal(p.PHP, err)
	}
	// The form has the values of the version online.
	out, err := h.ManagementSettings(t.Context(), s.ID)
	must(t, err)
	row := out.Runtime.PHP.Rows
	if row["threads"].Active != 4 || row["uploadLimit"].Active != 20 || !row["threads"].Editable || out.Runtime.PHP.SiteMemory != 256 {
		data, _ := json.Marshal(out.Runtime.PHP)
		t.Fatal(string(data))
	}
	if out, err = h.ManagementSettings(t.Context(), image.ID); err != nil || out.Runtime.PHP.Reason != "image" || out.Runtime.PHP.Rows != nil {
		t.Fatal(out.Runtime.PHP, err)
	}
}

// Settings that stop the server or the application leave the old version, its
// settings and its folders as they are.
func TestPHPSettingsThatStopTheStart(t *testing.T) {
	h := newPHPLab(t)
	s := h.deploy(commitOf(t, h.SiteManager, "one"))
	s = applyDeployment(t, h.SiteManager, s, "runtime", choosing(otherPHP(4)))
	stops := otherPHP(4)
	stops.Directives = []site.Directive{{Name: "opcache.memory_consumption", Value: 16}, {Name: "opcache.interned_strings_buffer", Value: 64}}
	j, r := reviewDeployment(t, h.SiteManager, s, "runtime", choosing(stops))
	h.docker.starting = func() error { return errors.New("exited: Insufficient shared memory") }
	out := h.Execute(brief(t), j, r, func() bool { return true })
	if out != (agent.Result{State: agent.Failed, Info: "restart_failed"}) || h.Recover(j) != out {
		t.Fatal(out, h.Recover(j))
	}
	h.docker.starting = nil
	after := h.now()
	if after.Active != s.Active || after.Revision != s.Revision || after.Candidate.Open() || h.ini(after.Active) != h.ini(s.Active) {
		t.Fatal(after)
	}
	// The next deployment has the settings that work.
	if s = h.deploy(commitOf(t, h.SiteManager, "two")); s.Active.Tree.PHP != otherPHP(4).Encode() {
		t.Fatal(s.Active.Tree.PHP)
	}
}

// On schema 33 a site from files goes on as before, and the form says why its
// settings wait.
func TestPHPSettingsNeedTheUpgrade(t *testing.T) {
	h := newFilesLab(t)
	s := h.deploy(commitOf(t, h.SiteManager, "one"))
	folderReviews{t, h.SiteManager}.refused(s, "runtime", choosing(otherPHP(4)), "php_upgrade")
	if err := h.ChangePHP(t.Context(), h.domain, *otherPHP(4), 0); !errors.Is(err, site.PHPUpgrade) {
		t.Fatal(err)
	}
	out, err := h.ManagementSettings(t.Context(), s.ID)
	must(t, err)
	if m := out.Runtime.PHP; m.Reason != "upgrade_required" || m.UpgradeCommand == "" || m.Rows["threads"].Active != 2 || m.Rows["threads"].Editable {
		t.Fatalf("%+v", m)
	}
	s = applyDeployment(t, h.SiteManager, s, "runtime", management.Selection{Memory: 512, Restart: true})
	if s.Revision != 2 || h.ini(s.Active) != "" {
		t.Fatal(s)
	}
}

// Staging starts with the settings of production, tests others, and brings them
// along. The code is the same, so no command runs.
func TestPHPSettingsInStaging(t *testing.T) {
	ownFolders(t)
	h, prod := commandsLabAt(t, 34)
	h.tools.partial = true
	lab, stage := &filesLab{h, t, prod.Domain}, &filesLab{h, t, stageTarget}
	one := commitOf(t, h.SiteManager, "one")
	app, err := tree.Dir(h.host.treeRoot(), one.Tree.Files)
	must(t, err)
	// The lab sets up sites from images. Make this one a site from files.
	labSQL(t, h.SiteManager, "INSERT INTO release_files(job_id,files,folders,commands,origin,revision,key,contents) VALUES('"+prod.Active.ID+"','"+one.Tree.Files+"','"+one.Tree.Folders+"','','zip','','"+strings.Repeat("a", 64)+"','"+
		site.Contents{Mounts: []site.Mount{{Source: app, Target: "/app"}}}.Encode()+"')")
	prod = applyDeployment(t, h.SiteManager, lab.now(), "runtime", choosing(otherPHP(4)))

	in := management.Selection{StageDomain: stageTarget}
	prod = applyDeployment(t, h.SiteManager, prod, "stage-prepare", in)
	facts, err := h.ManagementStaging(t.Context(), prod.ID)
	must(t, err)
	in.Baseline = facts.BaselineID
	prod = applyDeployment(t, h.SiteManager, prod, "stage-create", in)
	st := applyDeployment(t, h.SiteManager, stage.now(), "stage-approve-repository", management.Selection{Repository: prod.Repository})
	st = h.stageLaunch(t, st, updateDigest)
	st = applyDeployment(t, h.SiteManager, st, "stage-activate", onStage(st))
	if st.Active.Tree.PHP != otherPHP(4).Encode() || stage.ini(st.Active) != lab.ini(prod.Active) {
		t.Fatal(st.Active.Tree.PHP)
	}
	st = applyDeployment(t, h.SiteManager, st, "stage-runtime", choosing(otherPHP(8)))
	if st.Active.Tree.PHP != otherPHP(8).Encode() || lab.now().Active != prod.Active {
		t.Fatal(st.Active.Tree.PHP)
	}
	h.docker.deploy.started = nil
	// 8 threads with 21 MiB each need more than the 4 threads online.
	room := func(free uint64) context.Context {
		return backup.WithCapacityProbe(t.Context(), func(string) (backup.Capacity, error) {
			return backup.Capacity{Total: 10 << 30, Available: 1<<30 + free}, nil
		})
	}
	if _, _, err = h.ManagementDeployment(room(168<<20-1), prod.ID, "stage-promote", management.Selection{}); !errors.Is(err, agent.Refusal("insufficient_storage")) {
		t.Fatal(err)
	}
	p, _, err := h.ManagementDeployment(room(168<<20), prod.ID, "stage-promote", management.Selection{})
	must(t, err)
	if len(p.Commands) != 0 || p.PHP == nil || p.PHP.Current.Threads != 4 || p.PHP.Next.Threads != 8 || p.PHP.Memory != 48+128+8*128+32 || p.PHP.Limit != prod.MemoryLimit() {
		t.Fatalf("%+v %+v", p.CommandReview, p.PHP)
	}
	j, r := reviewDeployment(t, h.SiteManager, prod, "stage-promote", management.Selection{})
	if out := h.Execute(t.Context(), j, r, func() bool { return true }); out.State != agent.Success || len(h.docker.deploy.started) != 0 {
		t.Fatal(out, h.docker.deploy.started)
	}
	if now := lab.now(); now.Active.Tree.PHP != otherPHP(8).Encode() || !strings.Contains(now.Active.Tree.Contents, "num_threads 8") {
		t.Fatal(now.Active.Tree)
	}
}

// The settings are part of each version in a backup of the server.
func TestPHPSettingsInABackup(t *testing.T) {
	h := newPHPLab(t)
	h.deploy(commitOf(t, h.SiteManager, "one"))
	s := applyDeployment(t, h.SiteManager, h.now(), "runtime", choosing(otherPHP(4)))
	r, _, data := openBackup(t, h.SiteManager, h.key, "")
	target, run := restoreFixture(t, h.SiteManager, r.ID, data)
	plan, err := run("")
	must(t, err)
	_, err = run(plan.Confirmation)
	must(t, err)
	back, err := target.recorded(h.domain)
	must(t, err)
	if back.Active.Tree.PHP != s.Active.Tree.PHP {
		t.Fatal(back.Active.Tree.PHP)
	}
	must(t, target.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
		first, _, err := db.Deployment(back, 1)
		if err == nil && first.Tree.PHP != "" {
			t.Fatal(first.Tree.PHP)
		}
		return err
	}))
}

// What an upload left when the container was ended is gone at the next start.
// The folder itself stays, because the container has it.
func TestUploadFolderIsEmptyAtAStart(t *testing.T) {
	h := newPHPLab(t)
	h.deploy(commitOf(t, h.SiteManager, "one"))
	s := applyDeployment(t, h.SiteManager, h.now(), "runtime", choosing(otherPHP(4)))
	tmp := h.mount(s.Active, "/keelstead/tmp")
	before, err := os.Stat(tmp)
	must(t, err)
	outside := filepath.Join(t.TempDir(), "kept")
	must(t, os.WriteFile(outside, nil, 0600))
	fill := func() {
		must(t, os.WriteFile(filepath.Join(tmp, "phpHalf"), []byte("x"), 0600))
		must(t, os.MkdirAll(filepath.Join(tmp, "a/b"), 0700))
		must(t, os.Symlink(filepath.Dir(outside), filepath.Join(tmp, "link")))
	}
	fill()
	must(t, h.Lifecycle(t.Context(), h.domain, "stop", 0))
	must(t, h.Lifecycle(t.Context(), h.domain, "start", 0))
	after, err := os.Stat(tmp)
	must(t, err)
	if left, err := os.ReadDir(tmp); err != nil || len(left) != 0 || !os.SameFile(before, after) {
		t.Fatal(left, err)
	}
	if _, err = os.Stat(outside); err != nil {
		t.Fatal("followed a link", err)
	}
	// A start of a site that runs leaves the uploads under way alone.
	fill()
	must(t, h.Lifecycle(t.Context(), h.domain, "start", 0))
	if left, err := os.ReadDir(tmp); err != nil || len(left) != 3 {
		t.Fatal(left, err)
	}
}

// A version that brings more room for uploads needs it on the disk. One that
// needs no more than now is never refused.
func TestUploadRoomOfAnotherVersion(t *testing.T) {
	h := newPHPLab(t)
	h.deploy(commitOf(t, h.SiteManager, "one")) // No settings, no folder.
	applyDeployment(t, h.SiteManager, h.now(), "runtime", choosing(otherPHP(4)))
	small := otherPHP(1)
	small.UploadLimit, small.PostLimit = 1, 2
	s := applyDeployment(t, h.SiteManager, h.now(), "runtime", choosing(small))
	with := func(free uint64) context.Context {
		return backup.WithCapacityProbe(t.Context(), func(string) (backup.Capacity, error) {
			return backup.Capacity{Total: 10 << 30, Available: 1<<30 + free}, nil
		})
	}
	p, _, err := h.ManagementRollback(with(84<<20-1), s.ID)
	if err != nil || p.Eligible || p.Refusal != "insufficient_storage" || p.Digest != "" {
		t.Fatalf("%+v %v", p, err)
	}
	if p, _, err = h.ManagementRollback(with(84<<20), s.ID); err != nil || !p.Eligible {
		t.Fatalf("%+v %v", p, err)
	}
	// The way back to less, or to the same, is open on a full disk.
	must(t, h.Rollback(t.Context(), h.domain, s.Revision))
	s = applyDeployment(t, h.SiteManager, h.now(), "runtime", choosing(otherPHP(8)))
	if p, _, err = h.ManagementRollback(lowSpace(t.Context()), s.ID); err != nil || !p.Eligible {
		t.Fatalf("%+v %v", p, err)
	}
	same := otherPHP(8)
	same.ScriptMemory = 100
	s = applyDeployment(t, h.SiteManager, s, "runtime", choosing(same))
	if p, _, err = h.ManagementRollback(lowSpace(t.Context()), s.ID); err != nil || !p.Eligible {
		t.Fatalf("%+v %v", p, err)
	}
}

// A version without settings has no folder on the disk, so it needs no room.
func TestUploadRoomWithoutSettings(t *testing.T) {
	h := newPHPLab(t)
	h.deploy(commitOf(t, h.SiteManager, "one"))
	small := otherPHP(1)
	small.UploadLimit, small.PostLimit = 1, 2
	s := applyDeployment(t, h.SiteManager, h.now(), "runtime", choosing(small))
	if p, _, err := h.ManagementRollback(lowSpace(t.Context()), s.ID); err != nil || !p.Eligible {
		t.Fatalf("%+v %v", p, err)
	}
}
