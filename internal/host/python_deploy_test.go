// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/tree"
)

func labGoImages() []engine.OwnImage {
	return []engine.OwnImage{{Go: true, Version: "13", Image: "ghcr.io/keelstead/go@sha256:" + strings.Repeat("9", 64)}}
}

func programForm(kind string, c management.FileCheck) *management.Setup {
	root := "."
	f := &management.Setup{Type: kind, Access: "public", Domain: "shop.test", Port: 8000, Health: "/", Folder: &root, Memory: 256, Prepared: c.ID, Start: c.Command, Database: true, Daily: "02:00",
		Variables: []management.SetupVariable{{Name: "SECRET_KEY", Value: setupPassword, Secret: true}}}
	if kind == "python" {
		f.Python, f.Groups = c.Python, c.Groups
	}
	return f
}

func TestSetupPythonFromFiles(t *testing.T) {
	for _, engine := range []string{site.PostgreSQL, site.MySQL} {
		t.Run(engine, func(t *testing.T) {
			x := newPythonCheckLab(t)
			c := x.check(t, with(flask, map[string]string{".python-version": "gone"}), management.CheckInput{Groups: []string{"web"}, Writable: []management.WritableFolder{{Path: "data", Kind: management.KeptFolder}}})
			if c.State != "ready" {
				t.Fatalf("%+v", c.Refusal)
			}
			form := programForm("python", c)
			form.DatabaseEngine, form.Writable = engine, []management.WritableFolder{{Path: "data", Kind: management.KeptFolder}}
			form.Commands = &site.CommandSet{Migration: &site.Command{Text: "flask db upgrade", Limit: 5}}
			id := uuid.NewString()
			p, j, r := x.review(t, id, "setup", form)
			if p.Project == nil || p.Project.Python != "3.14" || p.TargetCode == nil || p.TargetCode.Python != "3.14" || p.TargetCode.Start != "gunicorn app:app --workers 2" || !slices.Contains(p.Supplied, "DATABASE_URL") {
				t.Fatalf("%+v %+v", p, p.TargetCode)
			}
			out := x.Execute(t.Context(), j, r, func() bool { return true })
			if out != (agent.Result{State: agent.Success, Info: "complete"}) || x.Recover(j) != out {
				t.Fatal(out, x.Recover(j))
			}
			s := x.made(t, id)
			if s.Revision != 1 || s.Active.Folder != "" || s.Active.Tree.StartLine() != "gunicorn app:app --workers 2" || s.MemoryLimit() != 256 || s.Active.Image != labPythonImages()[0].Image {
				t.Fatalf("%+v", s)
			}
			list, err := s.Active.SavedContents()
			must(t, err)
			if want := []string{"HOST=0.0.0.0", "PORT=8000", "UVICORN_HOST=0.0.0.0", "UVICORN_PORT=8000"}; !slices.Equal(list.Values, want) {
				t.Fatal(list.Values)
			}
			address := envValue(t, x.docker.env, "DATABASE_URL")
			if want := map[string]string{site.PostgreSQL: "postgresql://", site.MySQL: "mysql://"}[engine]; !strings.HasPrefix(address, want) {
				t.Fatal("another address")
			}
			// The groups stay with the site, for its next deployment.
			db, err := inventory.Open(x.host.database(), true)
			must(t, err)
			defer db.Close()
			groups, err := db.PackageGroups(s.ID)
			if must(t, err); !slices.Equal(groups, []string{"web"}) {
				t.Fatal(groups)
			}
		})
	}
}

func TestSetupPythonRefusals(t *testing.T) {
	x := newPythonCheckLab(t)
	for name, c := range map[string]struct {
		code   string
		change func(*management.Setup)
	}{
		"as checked":                 {"", func(*management.Setup) {}},
		"another version":            {"prepared_changed", func(f *management.Setup) { f.Python = "3.13" }},
		"other groups":               {"prepared_changed", func(f *management.Setup) { f.Groups = []string{"web"} }},
		"a module that is not there": {"module_missing", func(f *management.Setup) { f.Start = "gunicorn shop:app" }},
		"packages from the uploads":  {string(site.ProgramSetting), func(f *management.Setup) { f.Variables[0].Name, f.Variables[0].Value = "PYTHONPATH", "/uploads" }},
	} {
		form := programForm("python", x.check(t, with(flask, map[string]string{".python-version": "gone"}), management.CheckInput{}))
		form.Environment = uuid.NewString()
		c.change(form)
		if _, _, err := x.ManagementDeployment(t.Context(), form.Environment, "setup", management.Selection{Draft: uuid.NewString(), Setup: form}); c.code == "" && err != nil || c.code != "" && (err == nil || planCode(err) != c.code) {
			t.Error(name, err)
		}
	}
}

func TestSetupProgramFromFiles(t *testing.T) {
	made, _ := programs(t, "linux/"+runtime.GOARCH)
	for _, engine := range []string{site.PostgreSQL, site.MySQL} {
		t.Run(engine, func(t *testing.T) {
			x := sourceLabAt(t, 38)
			x.tools.goImages = labGoImages
			c := x.checked(t, "", management.CheckInput{Type: "go", Source: "files", Upload: x.upload(t, zipFiles(t, map[string]string{"api": made[0], "a.html": ""}))})
			if c.State != "ready" {
				t.Fatalf("%+v", c.Refusal)
			}
			form := programForm("go", c)
			form.DatabaseEngine = engine
			id := uuid.NewString()
			p, j, r := x.review(t, id, "setup", form)
			if p.Project == nil || p.TargetCode == nil || p.TargetCode.Start != "./api" || !slices.Contains(p.Supplied, "DATABASE_URL") {
				t.Fatalf("%+v %+v", p, p.TargetCode)
			}
			out := x.Execute(t.Context(), j, r, func() bool { return true })
			if out != (agent.Result{State: agent.Success, Info: "complete"}) {
				t.Fatal(out)
			}
			s := x.made(t, id)
			if s.Revision != 1 || !s.GoClients || s.Active.Tree.StartLine() != "./api" || s.Active.Image != labGoImages()[0].Image {
				t.Fatalf("%+v", s)
			}
			if page, err := x.ManagementFiles(t.Context(), id); err != nil || page.Start != "./api" || !slices.Equal(page.Programs, c.Programs) || len(page.Programs) != 1 {
				t.Fatalf("%v %+v", err, page)
			}
			address := envValue(t, x.docker.env, "DATABASE_URL")
			if engine == site.PostgreSQL && !strings.HasPrefix(address, "postgres://") || engine == site.MySQL && !strings.Contains(address, "@unix(/") {
				t.Fatal("another address")
			}
		})
	}
}

// The program that installs packages is missing after an upgrade without it.
func TestUVHealth(t *testing.T) {
	at := filepath.Join(t.TempDir(), "uv")
	for _, make := range []func(){func() {}, func() { must(t, os.WriteFile(at, []byte("another"), 0o755)) }} {
		make()
		if c := uvHealth(at); !errors.Is(c.Err, ErrPackageWarning) || !strings.Contains(c.Err.Error(), pythonMissing) {
			t.Error(c)
		}
		if c := wordpressHealth(at); !errors.Is(c.Err, ErrPackageWarning) || !strings.Contains(c.Err.Error(), wordpressMissing) {
			t.Error(c)
		}
	}
}

// Only a site with PYTHONPATH can have its code in any folder.
func TestPythonPath(t *testing.T) {
	moved := with(flask, map[string]string{".python-version": "gone", "app.py": "gone", "backend/app.py": flask["app.py"]})
	for name, state := range map[string]string{"PYTHONPATH": "ready", "OTHER": "failed"} {
		x := newPythonCheckLab(t)
		id := uuid.NewString()
		form := programForm("python", x.check(t, with(flask, map[string]string{".python-version": "gone"}), management.CheckInput{}))
		form.Variables = append(form.Variables, management.SetupVariable{Name: name, Value: "/app/backend"})
		if _, out := x.run(t, id, "setup", form); out.State != agent.Success {
			t.Fatal(out)
		}
		s := x.made(t, id)
		x.domain = s.Domain
		c := x.checked(t, id, management.CheckInput{Source: "files", Upload: x.upload(t, zipFiles(t, moved))})
		if c.State != state || state == "failed" && c.Refusal.Code != moduleMissing {
			t.Fatalf("%s: %+v %+v", name, c, c.Refusal)
		}
		if state == "failed" {
			continue
		}
		j, r := reviewDeployment(t, x.SiteManager, s, "update", management.Selection{Prepared: c.ID})
		if out := x.Execute(t.Context(), j, r, func() bool { return true }); out.State != agent.Success {
			t.Fatal(out)
		}
	}
}

// Settings change the command or the version for the files that are online.
// Another Python installs the packages again, and rollback brings back the old
// ones.
func TestPythonSettings(t *testing.T) {
	x := newPythonCheckLab(t)
	id := uuid.NewString()
	if _, out := x.run(t, id, "setup", programForm("python", x.check(t, with(flask, map[string]string{".python-version": "gone"}), management.CheckInput{}))); out.State != agent.Success {
		t.Fatal(out)
	}
	first := x.made(t, id)
	x.domain = first.Domain
	online := func(in management.CheckInput) management.FileCheck {
		t.Helper()
		in.Source = "online"
		c := x.checked(t, id, in)
		if c.State != "ready" {
			t.Fatalf("%+v", c.Refusal)
		}
		return c
	}
	deploy := func(c management.FileCheck) (management.DeploymentPlan, site.Site) {
		t.Helper()
		in := management.Selection{Prepared: c.ID}
		p, _, err := x.ManagementDeployment(t.Context(), id, "update", in)
		must(t, err)
		j, r := reviewDeployment(t, x.SiteManager, x.made(t, id), "update", in)
		if out := x.Execute(t.Context(), j, r, func() bool { return true }); out.State != agent.Success {
			t.Fatal(out)
		}
		return p, x.made(t, id)
	}
	// The same packages, so nothing is installed.
	asked := len(x.asked)
	p, s := deploy(online(management.CheckInput{Start: "gunicorn --threads 4 app:app"}))
	if p.StartChange == nil || !slices.Contains(management.Requires(p), "password") || s.Active.Tree.Files != first.Active.Tree.Files || len(x.asked) != asked {
		t.Fatalf("%+v %d", p, len(x.asked)-asked)
	}
	// A new writable folder needs other files, with the same packages.
	c := online(management.CheckInput{Writable: []management.WritableFolder{{Path: "data", Kind: management.KeptFolder}}})
	all, err := x.host.checks()
	must(t, err)
	at := slices.IndexFunc(all, func(o checkFile) bool { return o.rec.View.ID == c.ID })
	list, err := tree.Read(x.host.treeRoot(), all[at].rec.Files)
	if must(t, err); len(x.asked) != asked || !list.HasFolder("data") || !list.Installed || len(pythonPackages(list)) != 2 || c.Packages.State != "installed" || c.Packages.Count != 2 || c.Packages.List != "requirements.txt" {
		t.Fatalf("%+v %+v", c.Packages, list)
	}
	// Another version.
	x.packages["flask-3.1.dist-info/METADATA"] = "for 3.15"
	c = online(management.CheckInput{Python: "3.15"})
	if len(x.asked) != asked+1 || x.asked[asked].Image.Python != "3.15" || c.Command != "gunicorn --threads 4 app:app" {
		t.Fatalf("%+v %+v", c, x.asked)
	}
	x.docker.runtime = "Python 3.15.2"
	p, s = deploy(c)
	if p.CurrentPython != "3.14" || p.TargetCode.Python != "3.15" || p.StartChange != nil || s.Active.Tree.Files == first.Active.Tree.Files || s.Active.Image != labPythonImages()[1].Image {
		t.Fatalf("%+v %+v", p, s.Active)
	}
	page, err := x.ManagementFiles(t.Context(), id)
	if must(t, err); page.PythonVersion != "3.15" || !slices.Equal(page.Python, []string{"3.14", "3.15", "3.13"}) || page.Programs != nil {
		t.Fatalf("%+v", page)
	}
	x.docker.runtime = "Python 3.14.2"
	must(t, x.Rollback(t.Context(), s.Domain, s.Revision))
	if got := x.made(t, id).Active; got.Tree.Files != first.Active.Tree.Files || got.Image != labPythonImages()[0].Image {
		t.Fatalf("%+v", got)
	}
}
