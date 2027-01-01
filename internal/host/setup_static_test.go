// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/static"
)

// form is what the Add site page sends for checked files.
func (x *staticCheckLab) form(c management.FileCheck, domain string) *management.Setup {
	folder, spa, access := c.Public[0].Path, c.Public[0].SPA, "public"
	if site.PreviewHost(domain) {
		access = "private"
	}
	return &management.Setup{Type: "static", Access: access, Domain: domain, Health: "/", Prepared: c.ID, Folder: &folder, SPA: &spa}
}

// setUp creates a static site as the page does.
func (x *staticCheckLab) setUp(t *testing.T, domain string, files map[string]string) site.Site {
	t.Helper()
	id := uuid.NewString()
	if _, out := x.run(t, id, "setup", x.form(x.zipped(t, "", files), domain)); out.State != agent.Success {
		t.Fatal(out)
	}
	s, err := x.recorded(domain)
	must(t, err)
	return s
}

// published reads one file of the version online.
func (x *staticCheckLab) published(t *testing.T, s site.Site, name string) string {
	t.Helper()
	dir, err := static.Directory(x.host.publicRoot(), s.ID, s.Active.Digest)
	must(t, err)
	_, err = static.Verify(t.Context(), x.host.publicRoot(), s.ID, s.Active.Digest, site.UploadRule)
	must(t, err)
	data, err := os.ReadFile(filepath.Join(dir, "public", name))
	if os.IsNotExist(err) {
		return ""
	}
	must(t, err)
	return string(data)
}

const previewName = "site-3f9a1c20.localhost"

func TestStaticSetup(t *testing.T) {
	x := newStaticCheckLab(t)
	c := x.zipped(t, "", viteProject)
	id, form := uuid.NewString(), x.form(c, "new.test")
	form.Daily = "02:00"
	p, j, r := x.review(t, id, "setup", form)
	if strings.Join(p.Stages, " ") != "register check online schedule" || p.Type != "static" || p.Repository != "" || p.Memory != 0 || p.Release != c.Public[0].Digest || len(management.Requires(p)) != 0 ||
		*p.Folder != "dist" || *p.Static != (management.StaticAnswers{Index: "index.html", SPA: true}) || p.CurrentStatic != nil || p.Project == nil || p.Project.ID != c.ID ||
		!reflect.DeepEqual(p.TargetCode, &management.Code{Files: c.Public[0].Digest, Origin: "zip", Revision: p.TargetCode.Revision, Name: p.TargetCode.Name, Folder: "dist"}) {
		t.Fatalf("%+v", p)
	}
	out := x.Execute(t.Context(), j, r, func() bool { return true })
	if got, next := x.stages(t, j, out); out.State != agent.Success || got != "register=done check=done online=done schedule=done" || next != "" {
		t.Fatal(out, got, next)
	}
	if back := x.Recover(j); back != out {
		t.Fatal("another answer after a restart", back)
	}
	s, err := x.recorded("new.test")
	must(t, err)
	want := site.Static{Rule: site.UploadRule, Index: "index.html", SPA: true, Clean: true, Origin: "zip", Revision: s.Active.Static.Revision, Name: s.Active.Static.Name, Folder: "dist"}
	if s.ID != id || s.Revision != 1 || s.Candidate.Open() || s.Private || s.Active.Static != want || s.Active.Digest != c.Public[0].Digest || s.Active.Folder != "" {
		t.Fatalf("%+v", s)
	}
	// Only the chosen folder is published.
	if x.published(t, s, "assets/a.js") != "x" || x.published(t, s, "package.json")+x.published(t, s, ".htaccess") != "" {
		t.Fatal("other files")
	}
	if !strings.Contains(string(x.routes.file.File), "new.test") {
		t.Fatal("no address")
	}
	if raw := string(read(t, filepath.Join(x.units, "keelstead-backup-"+id+".timer"))); !strings.Contains(raw, "02:00:00 UTC") {
		t.Fatal(raw)
	}
	if again, _, err := x.ManagementDeployment(t.Context(), uuid.NewString(), "setup", management.Selection{Draft: uuid.NewString(), Setup: form}); refusedAs(err) == "" {
		t.Fatalf("the same name twice %+v", again)
	}

	// Another site can have the same files.
	other := x.setUp(t, "other.test", viteProject)
	if other.Active.Digest != s.Active.Digest || other.ID == s.ID {
		t.Fatalf("%+v", other.Active)
	}
}

func TestStaticSetupPrivate(t *testing.T) {
	x := newStaticCheckLab(t)
	x.hub.Repo("acme/site", false)
	x.hub.Push("acme/site", "one", map[string]string{"site/docs/index.html": "one", "site/docs/404.html": "gone"})
	c := x.checked(t, "", management.CheckInput{Type: "static", Source: "git", Repository: "acme/site", Folder: "site"})
	id := uuid.NewString()
	if _, out := x.run(t, id, "setup", x.form(c, previewName)); out.State != agent.Success {
		t.Fatal(out)
	}
	s, err := x.recorded(previewName)
	must(t, err)
	if !s.Private || s.Mode != "local" || s.Active.Static.Origin != "github" || s.Active.Static.Missing != site.MissingPage || s.Active.Static.Revision != c.Commit.ID {
		t.Fatalf("%+v", s)
	}
	// The next check finds its repository, branch and folder.
	page, err := x.ManagementFiles(t.Context(), id)
	must(t, err)
	if page.Source != (site.Source{Repository: "acme/site", Branch: "main", Folder: "site"}) {
		t.Fatalf("%+v", page.Source)
	}
	must(t, x.privateFiles(t.Context(), s))
}

func TestStaticSetupRefusals(t *testing.T) {
	x := newStaticCheckLab(t)
	c := x.zipped(t, "", viteProject)
	ask := func(change func(*management.Setup)) error {
		form := x.form(c, "new.test")
		id := uuid.NewString()
		form.Environment = id
		change(form)
		_, _, err := x.ManagementDeployment(t.Context(), id, "setup", management.Selection{Draft: uuid.NewString(), Setup: form})
		return err
	}
	folder := "src"
	for name, v := range map[string]struct {
		change func(*management.Setup)
		code   string
	}{
		"another folder": {func(f *management.Setup) { f.Folder = &folder }, "folder_missing"},
		"another check":  {func(f *management.Setup) { f.Prepared = uuid.NewString() }, "prepared_changed"},
	} {
		if got := refusedAs(ask(v.change)); got != v.code {
			t.Errorf("%s: %q", name, got)
		}
	}
	// Files of a PHP project were checked for something else.
	must(t, ask(func(*management.Setup) {}))
	php := x.checked(t, "", management.CheckInput{Source: "files", Upload: x.upload(t, zipFiles(t, map[string]string{"public/index.php": "x"}))})
	if php.State != "ready" {
		t.Fatalf("%+v", php.Refusal)
	}
	if got := refusedAs(ask(func(f *management.Setup) { f.Prepared = php.ID })); got != "folder_missing" {
		t.Error("files of a PHP check", got)
	}
	form := x.form(c, "shop.test")
	form.Type, form.Preset, form.SPA, form.Port, form.Memory, form.Environment = "php", management.GenericPHP, nil, 8080, 512, uuid.NewString()
	if _, _, err := x.ManagementDeployment(t.Context(), form.Environment, "setup", management.Selection{Draft: uuid.NewString(), Setup: form}); refusedAs(err) != "prepared_changed" {
		t.Error("a PHP site with static files", err)
	}
}

// A setup that stopped goes on, with the same files or with others.
func TestStaticSetupContinue(t *testing.T) {
	x := newStaticCheckLab(t)
	stop := func(domain string) string {
		t.Helper()
		c, id := x.zipped(t, "", viteProject), uuid.NewString()
		// The store takes nothing for this site.
		blocked := filepath.Join(x.host.publicRoot(), id)
		must(t, os.MkdirAll(x.host.publicRoot(), 0755))
		must(t, os.WriteFile(blocked, nil, 0600))
		j, out := x.run(t, id, "setup", x.form(c, domain))
		if got, next := x.stages(t, j, out); out.State != agent.Failed || !strings.HasPrefix(got, "register=done check=failed:") || next != "continue" {
			t.Fatal(out, got, next)
		}
		must(t, os.Remove(blocked))
		return id
	}
	id := stop("one.test")
	must(t, x.cleanVersions(t.Context())) // The site still needs its files.
	if j, out := x.run(t, id, "setup-continue", nil); out.State != agent.Success {
		got, _ := x.stages(t, j, out)
		t.Fatal(out, got)
	}
	s, err := x.recorded("one.test")
	must(t, err)
	if s.Revision != 1 || !s.Active.Static.SPA || x.published(t, s, "assets/a.js") != "x" {
		t.Fatalf("%+v", s.Active)
	}

	id = stop("two.test")
	c := x.zipped(t, id, map[string]string{"index.html": "x", "docs/index.html": "y"})
	docs, spa := "docs", false
	for _, bad := range []*management.Setup{{Port: 80}, {Prepared: c.ID, Start: "node a.js"}, {Prepared: c.ID, Writable: []management.WritableFolder{}}, {Prepared: c.ID}} {
		if _, _, err := x.ManagementDeployment(t.Context(), id, "setup-continue", management.Selection{Draft: uuid.NewString(), Setup: bad}); err == nil {
			t.Errorf("took %+v", bad)
		}
	}
	p, _, _ := x.review(t, id, "setup-continue", &management.Setup{Prepared: c.ID, Folder: &docs, SPA: &spa})
	if p.Release != c.Public[1].Digest || *p.Folder != "docs" || p.Static.SPA || p.TargetCode.Folder != "docs" {
		t.Fatalf("%+v", p)
	}
	if _, out := x.run(t, id, "setup-continue", &management.Setup{Prepared: c.ID, Folder: &docs, SPA: &spa}); out.State != agent.Success {
		t.Fatal(out)
	}
	if s, err = x.recorded("two.test"); err != nil || x.published(t, s, "index.html") != "y" || s.Active.Static.SPA || s.Active.Static.Folder != "docs" {
		t.Fatalf("%+v %v", s.Active, err)
	}
}

// The process can end after each stage began. Continue finishes the site.
func TestStaticSetupStopped(t *testing.T) {
	for _, stage := range []string{"online", "schedule"} {
		x := newStaticCheckLab(t)
		c, id := x.zipped(t, "", viteProject), uuid.NewString()
		form := x.form(c, "new.test")
		form.Daily = "02:00"
		_, j, r := x.review(t, id, "setup", form)
		switch stage {
		case "online":
			x.routes.reject = func() { panic("killed") }
		case "schedule":
			x.ctl = func() error { panic("killed") }
		}
		func() {
			defer func() {
				if recover() != "killed" {
					t.Fatal(stage, "not killed")
				}
			}()
			x.Execute(t.Context(), j, r, func() bool { return true })
		}()
		x.routes.reject, x.ctl = nil, nil
		out := x.Recover(j)
		if out != (agent.Result{State: agent.Failed, Info: "setup_interrupted"}) {
			t.Fatal(stage, out)
		}
		if got, next := x.stages(t, j, out); !strings.Contains(got, stage+"=failed:setup_interrupted") || next != "continue" {
			t.Fatal(got, next)
		}
		if _, out = x.run(t, id, "setup-continue", nil); out.State != agent.Success {
			t.Fatal(stage, out)
		}
		if s, err := x.recorded("new.test"); err != nil || s.Revision != 1 || x.published(t, s, "assets/a.js") != "x" {
			t.Fatal(stage, err)
		}
	}
}

// The process can also end while it copies sent files into the store. The same
// files go online afterwards, and what it left is gone with the next clean-up.
func TestStaticCopyStopped(t *testing.T) {
	l := newStaticLab(t, 37)
	s := l.register("one.test", false)
	sent := SentFiles{Tree: l.sent(map[string]string{"index.html": "one", "a/b.html": "two", "c.html": "three"}), Origin: "zip"}
	func() {
		defer func() {
			if recover() != "killed" {
				t.Fatal("not killed")
			}
		}()
		_, _ = l.PrepareRelease(diesCopying{t.Context(), filepath.Join(l.host.publicRoot(), s.ID)}, "one.test", DirectRelease{Kind: "static", Sent: &sent})
	}()
	if now := l.site("one.test"); now.Candidate.Open() || !slices.Equal(l.names(s), []string{".publish-left"}) {
		t.Fatal(now.Candidate, l.names(s))
	}
	s = l.online("one.test", DirectRelease{Sent: &sent})
	if s.Revision != 1 || l.checkFiles(t.Context(), s, s.Active) != nil {
		t.Fatalf("%+v", s)
	}
}

// diesCopying ends the process while files are copied into the store of a site.
// A panic still cleans up behind itself, and a real end does not, so it keeps a
// copy of what was there. Only the copying counts: database/sql also asks, from
// a goroutine of its own, and a panic there would end all tests.
type diesCopying struct {
	context.Context
	dir string
}

func (c diesCopying) Err() error {
	var pcs [8]uintptr
	frames := runtime.CallersFrames(pcs[:runtime.Callers(2, pcs[:])])
	copying := false
	for more := true; more && !copying; {
		var f runtime.Frame
		f, more = frames.Next()
		copying = strings.Contains(f.Function, "/internal/static.")
	}
	if !copying {
		return c.Context.Err()
	}
	half, _ := filepath.Glob(filepath.Join(c.dir, ".publish-*", "public", "*"))
	if len(half) > 0 {
		from := filepath.Dir(filepath.Dir(half[0]))
		if err := os.CopyFS(filepath.Join(c.dir, ".publish-left"), os.DirFS(from)); err != nil {
			panic(err)
		}
		panic("killed")
	}
	return c.Context.Err()
}
