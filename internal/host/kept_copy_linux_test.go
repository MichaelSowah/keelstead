// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
)

// A kept folder of production goes to a new staging copy as uploads do: while
// production is stopped, without the left-out subfolders, and with no link. The
// first version of staging then keeps the data.
func TestKeptFolderCopy(t *testing.T) {
	if os.Getenv("KS_ISOLATED_GUEST") != "1" || os.Geteuid() != 0 {
		t.Skip("disposable Linux guest only")
	}
	old, point, budget := checkUploadWriters, uploadCheckpoint, copyReview
	t.Cleanup(func() { checkUploadWriters, uploadCheckpoint, copyReview = old, point, budget })
	checkUploadWriters = func(context.Context, string, string, string, string, string) error { return nil }
	in := management.Selection{Path: "storage"}
	if root := os.Getenv("KS_KEPT_CHILD"); root != "" {
		m := SiteManager{host: layout{root + "/etc", root + "/state", root + "/log", root + "/run", root + "/srv/sites"}, supported: func() error { return nil }}
		var input struct {
			J agent.Job
			R agent.Request
		}
		must(t, json.Unmarshal([]byte(os.Getenv("KS_INPUT")), &input))
		uploadCheckpoint = func(p string) {
			if p == os.Getenv("KS_POINT") {
				killCrashChild()
			}
		}
		t.Fatal(m.Execute(t.Context(), input.J, input.R, func() bool { return true }))
	}
	for _, tc := range []string{"success", "link", "a folder that is a link", "hard link", "socket", "changed", "swapped", "link in a left-out folder", "copy", "file-created", "published", "slow and good", "slow and wrong"} {
		t.Run(tc, func(t *testing.T) {
			h := newFilesLab(t)
			prod := h.deploy(commitOf(t, h.SiteManager, "one"))
			applyDeployment(t, h.SiteManager, prod, management.SaveFolders, management.Selection{Folders: []management.WritableFolder{keptRow("storage", "logs", "framework/cache"), versionRow("bootstrap/cache")}})
			b, err := h.CloneBaseline(prod.Domain, stageTarget, prod.Revision, "")
			must(t, err)
			st, err := h.AllocateStaging(t.Context(), prod.Domain, stageTarget, b.ID)
			must(t, err)
			must(t, h.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
				list, err := db.Folders(st.ID)
				if len(list) != 2 || list[1].Made || !slices.Equal(list[1].LeaveOut, []string{"logs", "framework/cache"}) {
					t.Fatal("the copy has another list", list)
				}
				return err
			}))
			review := func(in management.Selection) error {
				_, _, err := h.ManagementDeployment(t.Context(), st.ID, copyAction, in)
				return err
			}
			// The review looks at the folder before anybody stops production.
			look := func(refusal, path string) {
				t.Helper()
				p, _, err := h.ManagementDeployment(t.Context(), st.ID, copyAction, in)
				if err != nil || p.Copy == nil || p.Copy.Refusal != refusal || p.Copy.Path != path || management.Refused(p) != refusal {
					t.Fatalf("%+v %v, expected %s", p.Copy, err, refusal)
				}
			}
			look("writable_running", "")
			live := filepath.Join(h.host.sites, prod.ApplicationID, prod.ID, keptFolders, "storage")
			must(t, os.Symlink("/etc", filepath.Join(live, "way\nout")))
			look("writable_link", "way?out")
			must(t, os.Remove(filepath.Join(live, "way\nout")))
			sent := in
			sent.ReviewedPlan = strings.Repeat("a", 64)
			if review(sent) == nil {
				t.Fatal("production runs")
			}
			must(t, h.Lifecycle(t.Context(), prod.Domain, "stop", prod.Revision))
			look("", "")
			if review(management.Selection{Path: "bootstrap/cache"}) == nil || review(management.Selection{Path: "logs"}) == nil || review(management.Selection{}) == nil {
				t.Fatal("copied something else")
			}
			labSQL(t, h.SiteManager, "UPDATE site_folders SET listed=0 WHERE path='storage' AND site_id='"+prod.ID+"'")
			if review(in) == nil {
				t.Fatal("copied a folder that production no longer has")
			}
			labSQL(t, h.SiteManager, "UPDATE site_folders SET listed=1 WHERE path='storage' AND site_id='"+prod.ID+"'")
			src := filepath.Join(h.host.sites, prod.ApplicationID, prod.ID, keptFolders, "storage")
			dst := filepath.Join(h.host.sites, st.ApplicationID, st.ID, keptFolders, "storage")
			outside := filepath.Join(filepath.Dir(h.host.sites), "outside")
			must(t, os.Mkdir(outside, 0755))
			must(t, os.WriteFile(filepath.Join(outside, "secret"), []byte("secret"), 0644))
			write := func(name, text string) {
				t.Helper()
				path := filepath.Join(src, name)
				must(t, os.MkdirAll(filepath.Dir(path), 0755))
				must(t, os.WriteFile(path, []byte(text), 0644))
				for path != src {
					must(t, os.Lchown(path, siteUser, siteGroup))
					path = filepath.Dir(path)
				}
			}
			write("app/public/photo.jpg", "live")
			write("logs/laravel.log", "private")
			write("framework/cache/data/x", "private")
			write("framework/sessions/one", "session")
			hostile := func(name, target string) {
				must(t, os.Symlink(target, filepath.Join(src, name)))
				must(t, os.Lchown(filepath.Join(src, name), siteUser, siteGroup))
			}
			switch tc {
			case "link", "slow and wrong":
				hostile("app/way", filepath.Join(outside, "secret"))
			case "a folder that is a link":
				hostile("app/way", outside)
			case "link in a left-out folder":
				hostile("logs/way", outside)
			case "hard link":
				must(t, os.Link(filepath.Join(src, "app/public/photo.jpg"), filepath.Join(src, "second")))
			case "socket":
				must(t, syscall.Mkfifo(filepath.Join(src, "pipe"), 0600))
				must(t, os.Chown(filepath.Join(src, "pipe"), siteUser, siteGroup))
			}
			wrong := map[string]string{"link": "writable_link: app/way", "a folder that is a link": "writable_link: app/way", "hard link": "writable_hard_link: ", "socket": "writable_special: pipe",
				"slow and wrong": "writable_link: app/way", "changed": "writable_changed: app/public/photo.jpg", "swapped": "writable_"}[tc]
			if code, path, _ := strings.Cut(wrong, ": "); path != "" && tc != "changed" && tc != "slow and wrong" {
				look(code, path)
			}
			if tc == "slow and good" || tc == "slow and wrong" {
				// The look does not get through, at whatever try. The owner can go on.
				copyReview = 0
				defer func() { copyReview = budget }()
				for range 3 {
					p, _, err := h.ManagementDeployment(t.Context(), st.ID, copyAction, in)
					if err != nil || p.Copy == nil || !p.Copy.Unfinished || management.Refused(p) != "" {
						t.Fatalf("%+v %v", p.Copy, err)
					}
				}
			}
			j, r := reviewDeployment(t, h.SiteManager, st, copyAction, in)
			r.Selection.StageDomain = prod.Domain
			uploadCheckpoint = func(p string) {
				switch {
				case tc == "slow and wrong" && p == "copy":
					t.Error("copied before it had looked at everything")
				case tc == "changed" && p == "verify":
					write("app/public/photo.jpg", "edit")
				case tc == "swapped" && p == "file-created":
					// The rest of the tree becomes a link while root reads it.
					for _, name := range []string{"app", "framework"} {
						if err := os.Rename(filepath.Join(src, name), filepath.Join(filepath.Dir(h.host.sites), "aside-"+name)); err == nil {
							hostile(name, outside)
						}
					}
				}
			}
			good := tc == "success" || tc == "slow and good" || tc == "link in a left-out folder"
			if tc == "copy" || tc == "file-created" || tc == "published" {
				data, err := json.Marshal(struct {
					J agent.Job
					R agent.Request
				}{j, r})
				must(t, err)
				child := exec.Command(os.Args[0], "-test.run=^TestKeptFolderCopy$")
				child.Env = append(os.Environ(), "KS_KEPT_CHILD="+filepath.Dir(h.host.data), "KS_POINT="+tc, "KS_INPUT="+string(data))
				out, err := child.CombinedOutput()
				if err == nil || child.ProcessState.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
					t.Fatalf("not killed: %v %s", err, out)
				}
				if h.Recover(j).State != agent.Review {
					t.Fatal("crash result")
				}
				// The same copy again, also over one that has no record.
				uploadCheckpoint = func(string) {}
				j, r = reviewDeployment(t, h.SiteManager, st, copyAction, in)
				r.Selection.StageDomain = prod.Domain
				good = true
			}
			res := h.Execute(t.Context(), j, r, func() bool { return true })
			if good != (res.State == agent.Success) || !good && !strings.HasPrefix(res.Info, wrong) {
				t.Fatal(res)
			}
			if left, err := filepath.Glob(filepath.Join(filepath.Dir(filepath.Dir(dst)), ".upload-*")); err != nil || len(left) != 0 {
				t.Fatal("left", left, err)
			}
			if !good {
				if _, err = os.Lstat(dst); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("published", err)
				}
				return
			}
			var names []string
			must(t, filepath.WalkDir(dst, func(path string, d os.DirEntry, err error) error {
				if err == nil && !d.IsDir() {
					names = append(names, strings.TrimPrefix(path, dst+"/"))
				}
				return err
			}))
			if !slices.Equal(names, []string{"app/public/photo.jpg", "app/seed.txt", "framework/sessions/one"}) {
				t.Fatal(names)
			}
			if review(in) == nil {
				t.Fatal("would replace the data of staging")
			}
			// The first version adds what is missing and leaves the data alone.
			must(t, h.Lifecycle(t.Context(), prod.Domain, "start", h.now().Revision))
			must(t, h.Authorize(stageTarget, stageRepo))
			stage := &filesLab{h.setupHost, t, stageTarget}
			c, err := stage.launch(commitOf(t, h.SiteManager, "one"))
			must(t, err)
			if got := stage.mount(c, "/app/storage"); got != dst || string(read(t, filepath.Join(dst, "app/public/photo.jpg"))) != "live" {
				t.Fatal(got)
			}
			must(t, os.WriteFile(filepath.Join(dst, "app/public/photo.jpg"), []byte("stage"), 0600))
			if string(read(t, filepath.Join(src, "app/public/photo.jpg"))) != "live" {
				t.Fatal("shared with production")
			}
		})
	}
}
