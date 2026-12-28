// SPDX-License-Identifier: AGPL-3.0-only
package host

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/keelstead/keelstead/internal/backup"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

func TestPrivateUploads(t *testing.T) {
	if os.Getenv("KS_ISOLATED_GUEST") != "1" || os.Geteuid() != 0 {
		t.Skip("disposable Linux guest only")
	}
	old, point := checkUploadWriters, uploadCheckpoint
	defer func() { checkUploadWriters, uploadCheckpoint = old, point }()
	checkUploadWriters = func(context.Context, string, string, string, string, string) error { return nil }
	if root := os.Getenv("KS_UPLOAD_CHILD"); root != "" {
		l := layout{root + "/etc", root + "/state", root + "/log", root + "/run", root + "/srv/sites"}
		m := SiteManager{host: l, supported: func() error { return nil }}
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
	for _, tc := range []string{"success", "rewrite", "late", "addition", "link", "hardlink", "fifo", "oversize", "full", "deep", "copy", "publish", "published", "file-created", "directory-created", "retry"} {
		t.Run(tc, func(t *testing.T) {
			ctx := t.Context()
			m, d := deploymentLab(t)
			m.connect = func() (candidateEngine, error) { return &processDocker{stageDocker: &stageDocker{testDocker: d}}, nil }
			s, e := m.Create(site.Spec{Domain: stageSource, Type: "docker", Health: "/", Port: 8080})
			must(t, e)
			must(t, m.EnableUploads(s.Domain))
			must(t, m.Authorize(s.Domain, stageRepo))
			c, e := m.Launch(ctx, s.Domain, sourceImage, 0)
			must(t, e)
			must(t, m.Activate(ctx, s.Domain, c.ID, "local", 0))
			s, e = m.recorded(s.Domain)
			must(t, e)
			b, e := m.CloneBaseline(s.Domain, stageTarget, s.Revision, "")
			must(t, e)
			st, e := m.AllocateStaging(ctx, s.Domain, stageTarget, b.ID)
			must(t, e)
			if _, _, e = m.ManagementDeployment(ctx, st.ID, copyAction, management.Selection{}); e == nil {
				t.Fatal("running production")
			}
			must(t, m.Lifecycle(ctx, s.Domain, "stop", s.Revision))
			src, e := m.host.uploadDir(s, false, uploadUID)
			must(t, e)
			dst, e := m.host.uploadDir(st, false, uploadUID)
			must(t, e)
			write := func(path, data string) {
				must(t, os.WriteFile(path, []byte(data), 0600))
				must(t, os.Chown(path, uploadUID, uploadUID))
			}
			write(src+"/file", "live")
			if tc == "link" {
				must(t, os.Symlink("file", src+"/link"))
			}
			switch tc {
			case "directory-created":
				must(t, os.Mkdir(src+"/dir", 0700))
				must(t, os.Chown(src+"/dir", uploadUID, uploadUID))
			case "hardlink":
				must(t, os.Link(src+"/file", src+"/another"))
			case "fifo":
				must(t, syscall.Mkfifo(src+"/pipe", 0600))
				must(t, os.Chown(src+"/pipe", uploadUID, uploadUID))
			case "oversize":
				must(t, os.Truncate(src+"/file", uploadBytes+1))
			case "deep":
				n := src
				for range uploadDepth + 1 {
					n += "/d"
					must(t, os.Mkdir(n, 0700))
					must(t, os.Chown(n, uploadUID, uploadUID))
				}
			}
			j, r := reviewDeployment(t, m, st, copyAction, management.Selection{})
			r.Selection.StageDomain = s.Domain
			if tc == "full" {
				ctx = backup.WithCapacityProbe(ctx, func(string) (backup.Capacity, error) {
					return backup.Capacity{Total: 40 << 30, Available: 2 << 30}, nil
				})
			}
			uploadCheckpoint = func(p string) {
				if p == "copy" && tc == "success" {
					race, cancel := context.WithTimeout(ctx, time.Second)
					defer cancel()
					if _, err := m.Launch(race, st.Domain, sourceImage, st.Revision); !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "site reserved by background work") {
						t.Fatal("racing launch", err)
					}
				}
				if tc == "late" && p == "publish" {
					write(src+"/file", "edit")
				}
				if p != "verify" {
					return
				}
				reserved, e := m.host.reservations(ctx)
				must(t, e)
				if !reserved.has(s.Domain) || !reserved.has(st.Domain) {
					t.Fatal("reservation")
				}
				if tc == "rewrite" {
					write(src+"/file", "edit")
				}
				if tc == "addition" {
					write(src+"/added", "edit")
				}
			}
			created := strings.HasSuffix(tc, "-created") || tc == "retry"
			if created || tc == "copy" || tc == "publish" || tc == "published" {
				data, e := json.Marshal(struct {
					J agent.Job
					R agent.Request
				}{j, r})
				must(t, e)
				child := exec.Command(os.Args[0], "-test.run=^TestPrivateUploads$")
				point := tc
				if tc == "retry" {
					point = "file-created"
				}
				child.Env = append(os.Environ(), "KS_UPLOAD_CHILD="+filepath.Dir(m.host.data), "KS_POINT="+point, "KS_INPUT="+string(data))
				out, e := child.CombinedOutput()
				if e == nil || child.ProcessState.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
					t.Fatalf("not killed: %v %s", e, out)
				}
				held, e := m.host.reservations(ctx)
				must(t, e)
				if !held.has(s.Domain) || !held.has(st.Domain) {
					t.Fatal("lost reservations")
				}
				if created {
					scratch, e := filepath.Glob(filepath.Dir(dst) + "/.upload-" + j.ID + "-*")
					if e != nil || len(scratch) != 1 {
						t.Fatal(scratch, e)
					}
					name := "file"
					if tc == "directory-created" {
						name = "dir"
					}
					path := filepath.Join(scratch[0], name)
					info, e := os.Lstat(path)
					must(t, e)
					if info.Sys().(*syscall.Stat_t).Uid != 0 || info.IsDir() != (name == "dir") {
						t.Fatal("missed pre-chown window")
					}
					f, e := os.Open(path)
					must(t, e)
					_, e = uploadStat(f)
					f.Close()
					if e == nil {
						t.Fatal("live validation accepted root")
					}
					if tc == "retry" {
						must(t, os.Chown(path, 123, 123))
						if m.Recover(j).State != agent.Review || m.CanAcknowledge(j) == nil {
							t.Fatal("foreign owner accepted")
						}
						must(t, os.Chown(path, 0, 0))
						must(t, os.Link(path, path+"-alias"))
						if m.CanAcknowledge(j) == nil {
							t.Fatal("hardlink accepted")
						}
						must(t, os.Remove(path+"-alias"))
						must(t, os.Symlink(src+"/file", path+"-alias"))
						if m.CanAcknowledge(j) == nil {
							t.Fatal("symlink accepted")
						}
						must(t, os.Remove(path+"-alias"))
						must(t, m.CanAcknowledge(j))
					}
				}
				if m.Recover(j).State != agent.Review || m.Recover(j).State != agent.Review {
					t.Fatal("crash result")
				}
			} else {
				res := m.Execute(ctx, j, r, func() bool { return true })
				if tc == "full" && res.Info != "storage" {
					t.Fatal(res)
				}
				if (tc == "success") != (res.State == agent.Success) || res.State == agent.Review {
					t.Fatal(res)
				}
			}
			held, e := m.host.reservations(ctx)
			must(t, e)
			if held.has(s.Domain) || held.has(st.Domain) {
				t.Fatal("stuck reservations")
			}
			matches, e := filepath.Glob(filepath.Dir(dst) + "/.upload-*")
			must(t, e)
			if len(matches) != 0 {
				t.Fatal("scratch left")
			}
			if created {
				if data, e := os.ReadFile(src + "/file"); e != nil || string(data) != "live" {
					t.Fatal("source touched", e)
				}
				start, cancel := context.WithTimeout(ctx, 5*time.Second)
				defer cancel()
				current, e := m.recorded(s.Domain)
				must(t, e)
				must(t, m.Lifecycle(start, s.Domain, "start", current.Revision))
			}
			if tc == "success" || tc == "published" {
				data, e := os.ReadFile(dst + "/file")
				must(t, e)
				if string(data) != "live" {
					t.Fatal("bytes")
				}
				write(dst+"/file", "next")
				data, e = os.ReadFile(src + "/file")
				must(t, e)
				if string(data) != "live" {
					t.Fatal("shared")
				}
			} else if files, e := os.ReadDir(dst); e != nil || len(files) > 0 {
				t.Fatal(files, e)
			}
		})
	}
}

func TestUploadWalkLimits(t *testing.T) {
	if os.Getenv("KS_ISOLATED_GUEST") != "1" || os.Geteuid() != 0 {
		t.Skip("disposable Linux guest only")
	}
	path := filepath.Join(t.TempDir(), "entry")
	must(t, os.WriteFile(path, []byte("q"), 0600))
	must(t, os.Chown(path, uploadUID, uploadUID))
	f, e := os.Open(path)
	must(t, e)
	defer f.Close()
	each := func(string, uploadEntry) error { return nil }
	w := uploadWalk{ctx: t.Context(), limits: uploadLimits, bytes: uploadBytes - 1, buf: make([]byte, 1), each: each}
	// One root and 9,999 prior entries. Entry 10,000 is allowed.
	w.entries = uploadCount
	must(t, w.visit(f, nil, "last", uploadDepth))
	if w.bytes != uploadBytes {
		t.Fatal("size")
	}
	w.bytes = 0
	if !errors.Is(w.visit(f, nil, "extra", 1), errUpload) {
		t.Fatal("entry limit")
	}
	w.entries = 0
	ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()
	w.ctx = ctx
	if !errors.Is(w.visit(f, nil, "late", 1), errUpload) {
		t.Fatal("time limit")
	}
}

// The site can remove a folder while it is copied. That is a change, and the
// owner hears it as one.
func TestUploadWalkGoneFolder(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("root only")
	}
	path := filepath.Join(t.TempDir(), "photos")
	must(t, os.Mkdir(path, 0700))
	must(t, os.Chown(path, uploadUID, uploadUID))
	f, err := os.Open(path)
	must(t, err)
	defer f.Close()
	must(t, os.Remove(path))
	w := uploadWalk{ctx: t.Context(), limits: uploadLimits, buf: make([]byte, 1), each: func(string, uploadEntry) error { return nil }}
	err = w.visit(f, nil, "photos", 1)
	if got := copyFailure(err); got != string(site.FoldersChanged)+": photos" {
		t.Fatal(got, err)
	}
}
