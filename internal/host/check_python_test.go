// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"maps"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/installer"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/tree"
	"github.com/keelstead/keelstead/internal/wheel"
)

func labPythonImages() (all []engine.OwnImage) {
	for i, v := range []string{"3.13", "3.14", "3.15"} {
		all = append(all, engine.OwnImage{Python: v, Version: v + ".2", Image: "ghcr.io/keelstead/python@sha256:" + strings.Repeat(string(rune('a'+i)), 64)})
	}
	return all
}

// pythonCheckLab installs what packages says, in place of uv. asked is what the
// installer got.
type pythonCheckLab struct {
	*sourceLab
	packages map[string]string
	refusal  *installer.Refusal
	asked    []packageRequest
}

func newPythonCheckLab(t *testing.T) *pythonCheckLab {
	t.Helper()
	x := &pythonCheckLab{sourceLab: sourceLabAt(t, 38), packages: map[string]string{"flask-3.1.dist-info/METADATA": "", "flask/__init__.py": "", "gunicorn-23.0.dist-info/METADATA": "", "gunicorn/__init__.py": "", "bin/gunicorn": "#!/usr/local/bin/python3\n"}}
	x.tools.pythonImages = labPythonImages
	x.docker.runtime = "Python 3.14.2"
	x.tools.packages.install = func(_ context.Context, d *tree.Draft, in packageRequest, step func(string)) (r packageReport, err error) {
		x.asked = append(x.asked, in)
		if x.refusal != nil {
			return r, x.refusal
		}
		must(t, d.Folder("python_packages"))
		folders := map[string]bool{}
		for _, name := range slices.Sorted(maps.Keys(x.packages)) {
			parts := strings.Split(name, "/")
			for i := 1; i < len(parts); i++ {
				if dir := "python_packages/" + strings.Join(parts[:i], "/"); !folders[dir] {
					folders[dir] = true
					must(t, d.Folder(dir))
				}
			}
			must(t, d.File("python_packages/"+name, false, int64(len(x.packages[name])), strings.NewReader(x.packages[name])))
		}
		return packageReport{Count: 2, List: "requirements.txt", Unpinned: true}, nil
	}
	return x
}

func (x *pythonCheckLab) check(t *testing.T, files map[string]string, in management.CheckInput) management.FileCheck {
	t.Helper()
	in.Type, in.Source, in.Upload = "python", "files", x.upload(t, zipFiles(t, files))
	return x.checked(t, "", in)
}

var flask = map[string]string{"app.py": "from flask import Flask\napp = Flask(__name__)\n", "requirements.txt": "flask\ngunicorn\n", "migrations/versions/1_a.py": "", "data/a.txt": "",
	".venv/bin/python": "", "venv/x.py": "", "__pycache__/app.cpython-312.pyc": "", ".env": "SECRET=1", ".python-version": "3.13\n"}

func with(files, more map[string]string) map[string]string {
	out := maps.Clone(files)
	maps.Copy(out, more)
	maps.DeleteFunc(out, func(_, text string) bool { return text == "gone" })
	return out
}

func TestPythonCheck(t *testing.T) {
	x := newPythonCheckLab(t)
	c := x.check(t, flask, management.CheckInput{Groups: []string{"web"}})
	if c.State != "ready" || c.Refusal != nil || c.Python != "3.13" || c.Node != "" || c.PHP != "" || !slices.Equal(c.Groups, []string{"web"}) || c.Command != "gunicorn app:app" || c.Detected.Start != c.Command || c.Detected.Framework != "flask" || c.Detected.Python != "3.13" ||
		c.Packages == nil || c.Packages.State != "installed" || c.Packages.Count != 2 || c.Packages.List != "requirements.txt" || states(c) != "get:done unpack:done packages:done" {
		t.Fatalf("%+v %+v %+v", c, c.Refusal, c.Detected)
	}
	if len(x.asked) != 1 || x.asked[0].Image != labPythonImages()[0] || !slices.Equal(x.asked[0].Groups, []string{"web"}) {
		t.Fatalf("%+v", x.asked)
	}
	left := noticeOf(c, "left_out")
	slices.Sort(left)
	if !slices.Equal(left, []string{".env", ".venv", "__pycache__", "venv"}) || !slices.Equal(noticeOf(c, "unpinned"), []string{"requirements.txt"}) {
		t.Fatalf("%+v", c.Notices)
	}
	if !slices.Contains(c.Migrations, "migrations/versions/1_a.py") || slices.ContainsFunc(c.Folders.Folders, inPackages) || !slices.Contains(c.Folders.Folders, "data") {
		t.Fatal(c.Migrations, c.Folders)
	}
	// A version that somebody chose counts more than the one of the project.
	if c = x.check(t, flask, management.CheckInput{Python: "3.15"}); c.State != "ready" || c.Python != "3.15" || x.asked[1].Image.Python != "3.15" || len(c.Groups) != 0 {
		t.Fatalf("%+v %+v", c, x.asked)
	}
	// Nobody asks for one.
	if c = x.check(t, with(flask, map[string]string{".python-version": "gone"}), management.CheckInput{}); c.Python != defaultPython {
		t.Fatalf("%+v", c)
	}
}

func TestDjangoCheck(t *testing.T) {
	x := newPythonCheckLab(t)
	x.packages = map[string]string{"django-5.2.dist-info/METADATA": "", "django/__init__.py": "", "gunicorn-23.0.dist-info/METADATA": "", "gunicorn/__init__.py": "", "bin/gunicorn": ""}
	settings := "from pathlib import Path\nBASE_DIR = Path(__file__).resolve().parent.parent\nDEBUG = True\nALLOWED_HOSTS = []\nSTATIC_ROOT = BASE_DIR / 'staticfiles'\nMEDIA_ROOT = BASE_DIR / 'media'\n"
	c := x.check(t, map[string]string{"manage.py": "import os\ndef main():\n    os.environ.setdefault('DJANGO_SETTINGS_MODULE', 'shop.settings')\n", "shop/settings.py": settings, "shop/__init__.py": "", "shop/wsgi.py": "", "requirements.txt": "django\ngunicorn",
		"shop/migrations/__init__.py": "", "shop/migrations/0001_initial.py": ""}, management.CheckInput{})
	d := c.Detected
	if c.State != "ready" || d.Framework != "django" || c.Command != "gunicorn shop.wsgi" && c.Command != "gunicorn shop.wsgi:application" || d.Migration == nil || d.Migration.Text != "python manage.py migrate --noinput" || len(d.Commands) != 1 || d.Commands[0].Text != "python manage.py collectstatic --noinput" {
		t.Fatalf("%+v %+v %+v", c, c.Refusal, d)
	}
	var folders []string
	for _, f := range d.Writable {
		folders = append(folders, f.Path+" "+f.Kind)
	}
	if !slices.Equal(folders, []string{"staticfiles " + management.VersionFolder, "media " + management.KeptFolder}) {
		t.Fatal(folders)
	}
	if !slices.Equal(c.Migrations, []string{"shop/migrations/0001_initial.py"}) || !slices.Equal(noticeOf(c, "debug"), []string{"shop/settings.py"}) || !slices.Equal(noticeOf(c, "allowed_hosts"), []string{"ALLOWED_HOSTS"}) {
		t.Fatalf("%v %+v", c.Migrations, c.Notices)
	}
	// The form gets these folders filled in, so they are there.
	if l, err := tree.Read(x.host.treeRoot(), x.oneTree(t)); err != nil || !l.HasFolder("staticfiles") || !l.HasFolder("media") {
		t.Fatal(l.Entries, err)
	}
}

func TestAnswersFor(t *testing.T) {
	for _, c := range []struct {
		hosts  string
		domain string
		want   bool
	}{{"shop.test", "shop.test", true}, {"SHOP.test", "shop.test", true}, {".shop.test", "shop.test", true}, {".shop.test", "www.shop.test", true}, {"shop.test", "www.shop.test", false},
		{".op.test", "shop.test", false}, {"localhost", "shop.test", false}, {"shop.test", "", false}, {".", "shop.test", false}} {
		if got := answersFor([]string{"other.test", c.hosts}, c.domain); got != c.want {
			t.Error(c, got)
		}
	}
}

func TestPythonCheckRefusals(t *testing.T) {
	x := newPythonCheckLab(t)
	writable := func(name string) []management.WritableFolder {
		return []management.WritableFolder{{Path: name, Kind: management.VersionFolder}}
	}
	good := maps.Clone(x.packages)
	for name, c := range map[string]struct {
		files, packages map[string]string
		in              management.CheckInput
		code, entry     string
		pkgs            []management.BuildPackage
	}{
		"good":                 {flask, good, management.CheckInput{Start: "gunicorn app:app", Writable: writable("data")}, "", "", nil},
		"a part of Python":     {flask, good, management.CheckInput{Start: "python -m http.server"}, "", "", nil},
		"no list":              {with(flask, map[string]string{"requirements.txt": "gone"}), good, management.CheckInput{}, "package_list_missing", "", nil},
		"no such program":      {flask, good, management.CheckInput{Start: "uvicorn app:app"}, "module_missing", "uvicorn", nil},
		"no such module":       {flask, good, management.CheckInput{Start: "gunicorn main:app"}, "module_missing", "main", nil},
		"no such file":         {flask, good, management.CheckInput{Start: "python run.py"}, "module_missing", "run.py", nil},
		"a writable module":    {flask, good, management.CheckInput{Start: "gunicorn migrations.a:app", Writable: writable("migrations")}, "module_missing", "migrations.a", nil},
		"in a writable folder": {with(flask, map[string]string{"data/app.py": ""}), good, management.CheckInput{Start: "python data/app.py", Writable: writable("data")}, "writable_start", "", nil},
		"a link to one":        {with(flask, map[string]string{"data/app.py": "", "run.py": "-> data/app.py"}), good, management.CheckInput{Start: "python run.py", Writable: writable("data")}, "writable_start", "", nil},
		"the packages":         {flask, good, management.CheckInput{Start: "gunicorn app:app", Writable: writable("python_packages/flask")}, "writable_modules", "", nil},
	} {
		x.packages = c.packages
		before := x.trees(t)
		got := x.check(t, c.files, c.in)
		if c.code == "" {
			if got.State != "ready" {
				t.Errorf("%s: %+v", name, got.Refusal)
			}
			continue
		}
		if r := got.Refusal; got.State != "failed" || r == nil || r.Code != c.code || r.Entry != c.entry || !reflect.DeepEqual(r.Packages, c.pkgs) {
			t.Errorf("%s: %+v", name, got.Refusal)
		}
		for _, left := range x.trees(t) {
			if !slices.Contains(before, left) {
				t.Error(name, "left its files", left)
			}
		}
	}
	x.refusal = &installer.Refusal{Code: "wheel_missing", Packages: []installer.Named{{Name: "psycopg2", Use: "psycopg2-binary"}, {Name: "x"}}}
	got := x.check(t, flask, management.CheckInput{})
	if r := got.Refusal; r == nil || r.Code != "wheel_missing" || !reflect.DeepEqual(r.Packages, []management.BuildPackage{{Name: "psycopg2", Use: "psycopg2-binary"}, {Name: "x"}}) {
		t.Errorf("%+v", got.Refusal)
	}
}

// A project that brings its packages is not touched, and gets the version that
// they were made for.
func TestSentPythonPackages(t *testing.T) {
	x := newPythonCheckLab(t)
	machine := map[string]string{"arm64": "aarch64", "amd64": "x86_64"}[runtime.GOARCH]
	elf := "\x7fELF\x02\x01\x01" + strings.Repeat("\x00", 11) + map[string]string{"arm64": "\xb7\x00", "amd64": "\x3e\x00"}[runtime.GOARCH]
	sent := with(flask, map[string]string{"python_packages/x/_x.cpython-315-" + machine + "-linux-gnu.so": elf, "python_packages/x-1.0.dist-info/METADATA": "", "python_packages/x/__pycache__/a.pyc": "", "requirements.txt": "gone",
		"python_packages/gunicorn/__init__.py": "", "python_packages/bin/gunicorn": "", "python_packages/flask/__init__.py": "", "python_packages/Flask-3.1.dist-info/METADATA": ""})
	c := x.check(t, sent, management.CheckInput{})
	if c.State != "ready" || len(x.asked) != 0 || c.Python != "3.15" || c.Packages == nil || c.Packages.State != "sent" || c.Packages.Count != 2 {
		t.Fatalf("%+v %+v", c, c.Refusal)
	}
	if l, err := tree.Read(x.host.treeRoot(), x.oneTree(t)); err != nil || !slices.ContainsFunc(l.Entries, func(e tree.Entry) bool { return e.Path == "python_packages/x/__pycache__/a.pyc" }) {
		t.Fatal("something is missing", err)
	}
	c = x.check(t, sent, management.CheckInput{Python: "3.14"})
	if r := c.Refusal; r == nil || r.Code != wrongPlatform || !reflect.DeepEqual(r.Packages, []management.BuildPackage{{Name: "x", Systems: []string{"python-3.15"}}}) {
		t.Fatalf("%+v", c.Refusal)
	}
}

func TestPythonCheckNeedsItsOwnFields(t *testing.T) {
	x := newPythonCheckLab(t)
	id := x.upload(t, zipFiles(t, flask))
	for _, in := range []management.CheckInput{{Node: "26"}, {PHP: "8.5"}, {Python: "3.12"}, {Start: "uv run app.py"}, {Start: "pip install x"}, {Groups: []string{"-x"}}} {
		in.Type, in.Source, in.Upload = "python", "files", id
		_, err := x.ManagementCheckBegin(t.Context(), "", in)
		var code agent.Refusal
		if !errors.As(err, &code) || code == "unavailable" {
			t.Error(in, err)
		}
	}
	x.tools.pythonImages = func() []engine.OwnImage { return nil }
	if _, err := x.ManagementCheckBegin(t.Context(), "", management.CheckInput{Type: "python", Source: "files", Upload: id}); !errors.Is(err, agent.Refusal("no_python_image")) {
		t.Error("a Python site without a published image", err)
	}
}

func TestChangedPackages(t *testing.T) {
	list := func(names ...string) (l tree.List) {
		for _, n := range names {
			l.Entries = append(l.Entries, tree.Entry{Path: n, Kind: tree.Folder})
		}
		return l
	}
	old := pythonPackages(list("python_packages/Flask_SQLAlchemy-3.1.dist-info", "python_packages/a-1.dist-info", "python_packages/gone-1.dist-info", "x-1.dist-info", "python_packages/a/b-1.dist-info"))
	if want := map[string]string{wheel.Normal("flask-sqlalchemy"): "3.1", "a": "1", "gone": "1"}; !maps.Equal(old, want) {
		t.Fatal(old)
	}
	if n := changedPackages(old, pythonPackages(list("python_packages/flask_sqlalchemy-3.1.dist-info", "python_packages/a-2.dist-info", "python_packages/new-1.dist-info"))); n != 3 {
		t.Fatal(n)
	}
}
