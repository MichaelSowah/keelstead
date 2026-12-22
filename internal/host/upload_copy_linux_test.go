// SPDX-License-Identifier: AGPL-3.0-only
package host

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"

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
	for _, tc := range []string{"success", "rewrite", "late", "addition", "link", "copy", "publish", "published"} {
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
			j, r := reviewDeployment(t, m, st, copyAction, management.Selection{})
			r.Selection.StageDomain = s.Domain
			uploadCheckpoint = func(p string) {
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
			if tc == "copy" || tc == "publish" || tc == "published" {
				data, e := json.Marshal(struct {
					J agent.Job
					R agent.Request
				}{j, r})
				must(t, e)
				child := exec.Command(os.Args[0], "-test.run=^TestPrivateUploads$")
				child.Env = append(os.Environ(), "KS_UPLOAD_CHILD="+filepath.Dir(m.host.data), "KS_POINT="+tc, "KS_INPUT="+string(data))
				out, e := child.CombinedOutput()
				if e == nil || child.ProcessState.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
					t.Fatalf("not killed: %v %s", e, out)
				}
				held, e := m.host.reservations(ctx)
				must(t, e)
				if !held.has(s.Domain) || !held.has(st.Domain) {
					t.Fatal("lost reservations")
				}
				if m.Recover(j).State != agent.Review || m.Recover(j).State != agent.Review {
					t.Fatal("crash result")
				}
			} else {
				res := m.Execute(ctx, j, r, func() bool { return true })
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
