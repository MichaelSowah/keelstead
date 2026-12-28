// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

func keptRow(path string, leave ...string) management.WritableFolder {
	return management.WritableFolder{Path: path, Kind: management.KeptFolder, LeaveOut: append([]string{}, leave...)}
}

func versionRow(path string) management.WritableFolder {
	return management.WritableFolder{Path: path, Kind: management.VersionFolder, LeaveOut: []string{}}
}

func (h *filesLab) folders() management.FolderState {
	h.t.Helper()
	state, err := h.ManagementFolders(h.t.Context(), h.now().ID)
	must(h.t, err)
	return state
}

func refusedWith(t *testing.T, err error, code string) {
	t.Helper()
	var got agent.Refusal
	if !errors.As(err, &got) || string(got) != code {
		t.Fatalf("%v, expected %s", err, code)
	}
}

// The list of folders is saved with one confirmation and used with the next
// version. The data of a folder that left it stays, and goes with the password
// once no version can need it.
func TestFolderPage(t *testing.T) {
	h := newFilesLab(t)
	s := h.deploy(commitOf(t, h.SiteManager, "one"))
	state := h.folders()
	if state.Root != "public" || len(state.Folders) != 2 || state.Folders[0].Path != "bootstrap/cache" || state.Folders[0].Kind != "version" || state.Folders[0].Public ||
		state.Folders[1].Path != "storage" || state.Folders[1].Kind != "kept" || !state.Folders[1].Public || !state.Folders[1].Used || state.Unused == nil || len(state.Unused) != 0 {
		t.Fatalf("%+v", state)
	}
	if n := state.Folders[1].Bytes; n == nil || *n < 1 {
		t.Fatal(n)
	}
	send := func(op string, in management.Selection) error {
		t.Helper()
		_, _, err := h.ManagementDeployment(t.Context(), s.ID, op, in)
		return err
	}
	for code, rows := range map[string][]management.WritableFolder{
		"writable_nested":  {keptRow("storage"), versionRow("storage/app")},
		"writable_served":  {keptRow("public")},
		"writable_vendor":  {keptRow("vendor/x")},
		"writable_invalid": {keptRow("storage", "../x")},
		"writable_file":    {keptRow("public/index.php/x")},
	} {
		refusedWith(t, send(management.SaveFolders, management.Selection{Folders: rows}), code)
	}
	refusedWith(t, send(management.SaveFolders, management.Selection{Folders: []management.WritableFolder{keptRow("public/storage")}}), "writable_file")
	refusedWith(t, send(management.DeleteFolder, management.Selection{Path: "storage"}), "writable_used")
	refusedWith(t, send(management.DeleteFolder, management.Selection{Path: "bootstrap/cache"}), "not_found")

	in := management.Selection{Folders: []management.WritableFolder{versionRow("bootstrap/cache"), keptRow("public/media", "cache")}}
	p, _, err := h.ManagementDeployment(t.Context(), s.ID, management.SaveFolders, in)
	must(t, err)
	if len(management.Requires(p)) != 0 || len(p.Folders) != 2 || !p.Folders[1].Public || len(p.Unused) != 1 || p.Unused[0].Path != "storage" {
		t.Fatalf("%+v %+v", p.Folders, p.Unused)
	}
	j, r := reviewDeployment(t, h.SiteManager, s, management.SaveFolders, in)
	first, a := reviewDeployment(t, h.SiteManager, s, management.SaveFolders, management.Selection{Folders: []management.WritableFolder{}})
	if out := h.Execute(t.Context(), j, r, func() bool { return true }); out != (agent.Result{State: agent.Success, Info: "complete"}) || h.Recover(j) != out {
		t.Fatal(out)
	}
	if out := h.Execute(t.Context(), first, a, func() bool { return true }); out.Info != "stale_plan" {
		t.Fatal("replaced a list that nobody saw", out)
	}
	if h.now().Active.Tree != s.Active.Tree {
		t.Fatal("changed the version that is online")
	}
	state = h.folders()
	if len(state.Folders) != 2 || state.Folders[1].Path != "public/media" || state.Folders[1].Used || *state.Folders[1].Bytes != 0 || !slices.Equal(state.Folders[1].LeaveOut, []string{"cache"}) ||
		len(state.Unused) != 1 || state.Unused[0].Path != "storage" || !state.Unused[0].Used || *state.Unused[0].Bytes < 1 {
		t.Fatalf("%+v", state)
	}
	must(t, h.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
		folders, commands, err := nextTree(db, h.now())
		if err != nil || commands != "" || folders != site.EncodeFolders([]site.Folder{{Path: "bootstrap/cache"}, {Path: "public/media", Kept: true}}) {
			t.Error(folders, commands, err)
		}
		return nil
	}))

	// It is needed by the version online, then by the one before it.
	drop := management.Selection{Path: "storage"}
	refusedWith(t, send(management.DeleteFolder, drop), "writable_used")
	cache := []site.Folder{{Path: "bootstrap/cache"}}
	h.deploy(commitOf(t, h.SiteManager, "two", cache...))
	refusedWith(t, send(management.DeleteFolder, drop), "writable_used")
	h.deploy(commitOf(t, h.SiteManager, "three", cache...))
	// By one that waits.
	waiting, err := h.launch(commitOf(t, h.SiteManager, "one"))
	must(t, err)
	refusedWith(t, send(management.DeleteFolder, drop), "writable_used")
	must(t, h.Discard(h.domain, waiting.ID))
	// And by a cron job of the first version that still runs.
	kept := filepath.Join(h.host.sites, s.ID, s.ID, keptFolders)
	h.docker.mounts = []string{filepath.Join(kept, "storage")}
	refusedWith(t, send(management.DeleteFolder, drop), "writable_used")
	h.docker.mounts = nil

	// Hostile links inside: only the links go.
	outside := filepath.Join(filepath.Dir(h.host.sites), "outside")
	must(t, os.Mkdir(outside, 0700))
	must(t, os.WriteFile(filepath.Join(outside, "secret"), []byte("x"), 0600))
	must(t, os.Symlink(outside, filepath.Join(kept, "storage", "app", "way")))
	must(t, os.Symlink("../../..", filepath.Join(kept, "storage", "up")))
	s = h.now()
	p, _, err = h.ManagementDeployment(t.Context(), s.ID, management.DeleteFolder, drop)
	must(t, err)
	if !slices.Equal(management.Requires(p), []string{"password"}) || len(p.Unused) != 1 || p.Unused[0].Bytes == nil {
		t.Fatalf("%+v", p.Unused)
	}
	j, r = reviewDeployment(t, h.SiteManager, s, management.DeleteFolder, drop)
	// It cannot be used again in the meantime without a new review.
	applyDeployment(t, h.SiteManager, s, management.SaveFolders, management.Selection{Folders: []management.WritableFolder{keptRow("storage")}})
	if out := h.Execute(t.Context(), j, r, func() bool { return true }); out.State != agent.Failed || out.Info != "writable_used" {
		t.Fatal(out)
	}
	applyDeployment(t, h.SiteManager, s, management.SaveFolders, management.Selection{Folders: []management.WritableFolder{versionRow("bootstrap/cache")}})
	j, r = reviewDeployment(t, h.SiteManager, s, management.DeleteFolder, drop)
	if out := h.Execute(t.Context(), j, r, func() bool { return true }); out != (agent.Result{State: agent.Success, Info: "complete"}) || h.Recover(j) != out {
		t.Fatal(out)
	}
	if left, err := os.ReadDir(kept); err != nil || len(left) != 0 {
		t.Fatal(left, err)
	}
	if string(read(t, filepath.Join(outside, "secret"))) != "x" || len(h.folders().Unused) != 0 {
		t.Fatal(h.folders().Unused)
	}
	refusedWith(t, send(management.DeleteFolder, drop), "not_found")
}

// The program stops after the data moved away. The same deletion ends it, or the
// next start of the agent removes what is left.
func TestFolderDeletionStops(t *testing.T) {
	h := newFilesLab(t)
	h.deploy(commitOf(t, h.SiteManager, "one"))
	cache := []site.Folder{{Path: "bootstrap/cache"}}
	h.deploy(commitOf(t, h.SiteManager, "two", cache...))
	s := h.deploy(commitOf(t, h.SiteManager, "three", cache...))
	applyDeployment(t, h.SiteManager, s, management.SaveFolders, management.Selection{Folders: []management.WritableFolder{versionRow("bootstrap/cache")}})
	kept := filepath.Join(h.host.sites, s.ID, s.ID, keptFolders)
	must(t, os.Rename(filepath.Join(kept, "storage"), filepath.Join(kept, unmade+"left")))
	applyDeployment(t, h.SiteManager, s, management.DeleteFolder, management.Selection{Path: "storage"})
	if state := h.folders(); len(state.Unused) != 0 || state.Folders[0].Bytes == nil {
		t.Fatalf("still listed, or no size: %+v", state)
	}
	// After a restore nobody knows where the folders of the version are.
	labSQL(t, h.SiteManager, "UPDATE release_files SET key='',contents=''")
	if state := h.folders(); len(state.Folders) != 1 || state.Folders[0].Bytes != nil {
		t.Fatalf("%+v", state)
	}
	h.sweepAtStart(t.Context())
	if left, err := os.ReadDir(kept); err != nil || len(left) != 0 {
		t.Fatal(left, err)
	}
}

// The form says that a version that waits needs a folder, before anything is
// saved or runs.
func TestSaveFoldersWhileAVersionWaits(t *testing.T) {
	h := newFilesLab(t)
	s := h.now()
	rows := func(path string) management.Selection {
		return management.Selection{Folders: []management.WritableFolder{keptRow(path)}}
	}
	applyDeployment(t, h.SiteManager, s, management.SaveFolders, rows("media"))
	waiting, err := h.launch(commitOf(t, h.SiteManager, "one"))
	must(t, err)
	s = h.now()
	_, _, err = h.ManagementDeployment(t.Context(), s.ID, management.SaveFolders, rows("storage/app"))
	refusedWith(t, err, "writable_waiting")
	applyDeployment(t, h.SiteManager, s, management.SaveFolders, rows("uploads"))
	must(t, h.Discard(h.domain, waiting.ID))
	applyDeployment(t, h.SiteManager, h.now(), management.SaveFolders, rows("storage/app"))
}

// A site from images has no such page, and neither has an older inventory.
func TestFolderPageOfOthers(t *testing.T) {
	h, s := commandsLabAt(t, 33)
	state, err := h.ManagementFolders(t.Context(), s.ID)
	if err != nil || state.Reason != "files_image" || state.Folders == nil || state.Upgrade != "" {
		t.Fatalf("%+v %v", state, err)
	}
	_, _, err = h.ManagementDeployment(t.Context(), s.ID, management.SaveFolders, management.Selection{Folders: []management.WritableFolder{keptRow("storage")}})
	refusedWith(t, err, "files_image")
	old := setupHostLab(t, 32)
	_, err = old.Create(site.Spec{Domain: "new.test", Type: "php", Health: "/", Port: 8080})
	must(t, err)
	s, err = old.recorded("new.test")
	must(t, err)
	if state, err = old.ManagementFolders(t.Context(), s.ID); err != nil || state.Reason != "files_upgrade" || state.Upgrade != "keelstead inventory upgrade --to=33" {
		t.Fatalf("%+v %v", state, err)
	}
}

// A site changes its folder while root measures it. No link ever leads the count
// out of the folder.
func TestFolderBytesFollowNoLink(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	outside, dir := filepath.Join(base, "outside"), filepath.Join(base, "kept")
	must(t, os.MkdirAll(filepath.Join(outside, "deep"), 0700))
	must(t, os.WriteFile(filepath.Join(outside, "deep", "big"), []byte(strings.Repeat("x", 8<<20)), 0600))
	must(t, os.MkdirAll(filepath.Join(dir, "a", "deep"), 0700))
	must(t, os.WriteFile(filepath.Join(dir, "a", "deep", "small"), []byte("x"), 0600))
	must(t, os.Symlink(outside, filepath.Join(dir, "link")))
	must(t, os.Symlink(filepath.Join(outside, "deep", "big"), filepath.Join(dir, "file")))
	n, err := folderBytes(t.Context(), dir)
	if err != nil || n < 1 || n > 1<<20 {
		t.Fatal(n, err)
	}
	// Another name is no second file.
	must(t, os.Link(filepath.Join(dir, "a", "deep", "small"), filepath.Join(dir, "again")))
	must(t, os.Link(filepath.Join(dir, "a", "deep", "small"), filepath.Join(dir, "a", "third")))
	if again, err := folderBytes(t.Context(), dir); err != nil || again != n {
		t.Fatal("counted twice", again, n, err)
	}
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		a, aside := filepath.Join(dir, "a"), filepath.Join(base, "aside")
		for {
			select {
			case <-stop:
				return
			default:
			}
			_ = os.Rename(a, aside)
			_ = os.Symlink(outside, a)
			_ = os.Remove(a)
			_ = os.Rename(aside, a)
		}
	}()
	for range 3000 {
		if n, err := folderBytes(t.Context(), dir); err == nil && n > 1<<20 {
			t.Error("counted files outside of the folder", n)
			break
		}
	}
	close(stop)
	<-done
	// Nobody waits for a folder that is too large.
	ctx, cancel := context.WithTimeout(t.Context(), time.Nanosecond)
	defer cancel()
	if got := measured(ctx, time.Second, dir); got[0] != nil {
		t.Fatal(*got[0])
	}
	deep := dir
	for range measureDepth + 2 {
		deep += "/d"
	}
	must(t, os.MkdirAll(deep, 0700))
	if got := measured(t.Context(), time.Second, dir, filepath.Join(base, "missing"), ""); got[0] != nil || got[1] == nil || *got[1] != 0 || got[2] != nil {
		t.Fatal(got)
	}
}

// Nor does it lead root out of the folder while it adds what a new version
// needs, also below a folder that was just made.
func TestAddFoldersWhileTheyMove(t *testing.T) {
	ownFolders(t)
	base, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	outside, dir, aside := filepath.Join(base, "outside"), filepath.Join(base, "kept"), filepath.Join(base, "aside")
	for _, d := range []string{outside, dir} {
		must(t, os.Mkdir(d, 0755))
	}
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			// Each folder on the way becomes a link and goes away again.
			for _, way := range []string{"a", "a/b", "a/b/c"} {
				way = filepath.Join(dir, way)
				if os.Rename(way, aside) == nil {
					_ = os.Symlink(outside, way)
					if i%2 == 0 {
						_ = os.Remove(way)
						_ = os.Rename(aside, way)
					} else {
						_ = os.RemoveAll(aside)
						_ = os.Remove(way)
					}
				}
			}
		}
	}()
	added := 0
	for range 4000 {
		root, err := os.Open(dir)
		must(t, err)
		if addFolder(root, []string{"a", "b", "c", "d"}) == nil {
			added++
		}
		root.Close()
	}
	close(stop)
	<-done
	if left, err := os.ReadDir(outside); err != nil || len(left) != 0 || added == 0 {
		t.Fatal(left, err, added)
	}
	info, err := os.Stat(outside)
	if err != nil || info.Mode().Perm() != 0755 {
		t.Fatal(info, err)
	}
}
