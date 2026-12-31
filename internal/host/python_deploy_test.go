// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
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
			if p.Project == nil || p.Project.Python != "3.14" || p.TargetCode == nil || p.TargetCode.Python != "3.14" || p.TargetCode.Start != "gunicorn app:app" || !slices.Contains(p.Supplied, "DATABASE_URL") {
				t.Fatalf("%+v %+v", p, p.TargetCode)
			}
			out := x.Execute(t.Context(), j, r, func() bool { return true })
			if out != (agent.Result{State: agent.Success, Info: "complete"}) || x.Recover(j) != out {
				t.Fatal(out, x.Recover(j))
			}
			s := x.made(t, id)
			if s.Revision != 1 || s.Active.Folder != "" || s.Active.Tree.StartLine() != "gunicorn app:app" || s.MemoryLimit() != 256 || s.Active.Image != labPythonImages()[1].Image {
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
			address := envValue(t, x.docker.env, "DATABASE_URL")
			if engine == site.PostgreSQL && !strings.HasPrefix(address, "postgres://") || engine == site.MySQL && !strings.Contains(address, "@unix(/") {
				t.Fatal("another address")
			}
		})
	}
}
