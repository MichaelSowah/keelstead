// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package pybuild

import (
	"context"
	"path"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/tree"
)

// project makes a build of these files. A name that ends with == is an
// installed package with its programs.
func project(files map[string]string) *Build {
	all := fstest.MapFS{}
	var list tree.List
	dirs := map[string]bool{}
	add := func(name, text string) {
		for dir := path.Dir(name); dir != "." && !dirs[dir]; dir = path.Dir(dir) {
			dirs[dir] = true
			list.Entries = append(list.Entries, tree.Entry{Path: dir, Kind: tree.Folder})
		}
		all[name] = &fstest.MapFile{Data: []byte(text)}
		list.Entries = append(list.Entries, tree.Entry{Path: name, Bytes: int64(len(text))})
	}
	for name, text := range files {
		if pkg, ok := strings.CutSuffix(name, "=="); ok {
			add("python_packages/"+pkg+"-1.0.dist-info/METADATA", "")
			add("python_packages/"+strings.ToLower(pkg)+"/__init__.py", "")
			if text != "" {
				add("python_packages/bin/"+text, "")
			}
			continue
		}
		add(name, text)
	}
	slices.SortFunc(list.Entries, func(a, b tree.Entry) int { return strings.Compare(a.Path, b.Path) })
	return New(all, list)
}

const manage = "import os\ndef main():\n    os.environ.setdefault('DJANGO_SETTINGS_MODULE', '<name>')\n"

func TestLook(t *testing.T) {
	django := func(settings string, more map[string]string) map[string]string {
		m := map[string]string{"manage.py": strings.ReplaceAll(manage, "<name>", "shop.settings"), "shop/settings.py": settings, "shop/__init__.py": "", "shop/wsgi.py": "", "shop/asgi.py": "",
			"Django==": "django-admin", "gunicorn==": "gunicorn"}
		for k, v := range more {
			m[k] = v
		}
		return m
	}
	for name, c := range map[string]struct {
		files map[string]string
		want  Found
	}{
		"nothing": {map[string]string{"main.py": "print(1)"}, Found{}},
		"Django, as it starts": {django("DEBUG = True\n\nALLOWED_HOSTS = []\n", nil),
			Found{Framework: "Django", Start: []string{"gunicorn", "shop.wsgi", "--workers", "2"}, Migrate: "python manage.py migrate --noinput", AsksHosts: true, Debug: "shop/settings.py"}},
		"Django, ready": {django("DEBUG = env('DEBUG') # True\nALLOWED_HOSTS = os.environ['HOSTS'].split(',')\nSTATIC_ROOT = BASE_DIR / 'staticfiles'\nMEDIA_ROOT = os.path.join(BASE_DIR, 'data', 'media')\n", nil),
			Found{Framework: "Django", Start: []string{"gunicorn", "shop.wsgi", "--workers", "2"}, Migrate: "python manage.py migrate --noinput",
				Collect: "python manage.py collectstatic --noinput", Folders: []Folder{{"staticfiles", false}, {"data/media", true}}}},
		"names over several lines": {django("ALLOWED_HOSTS: list[str] = [\n    'shop.test',\n    \"www.shop.test\",\n]\nNAME = 'x'\n", nil),
			Found{Framework: "Django", Start: []string{"gunicorn", "shop.wsgi", "--workers", "2"}, Migrate: "python manage.py migrate --noinput", AsksHosts: true, Hosts: []string{"shop.test", "www.shop.test"}}},
		"settings in parts": {map[string]string{"manage.py": strings.ReplaceAll(manage, "<name>", "config.settings.production"), "config/settings/__init__.py": "", "config/asgi.py": "",
			"config/settings/base.py": "DEBUG = True\nALLOWED_HOSTS = []\nSTATIC_ROOT = BASE_DIR / 'public' / 'static'\n", "config/settings/production.py": "from .base import *\nDEBUG = False\nALLOWED_HOSTS = ['*']\n",
			"Django==": "", "uvicorn==": "uvicorn"},
			Found{Framework: "Django", Start: []string{"uvicorn", "config.asgi:application"}, Migrate: "python manage.py migrate --noinput", Collect: "python manage.py collectstatic --noinput", Folders: []Folder{{"public/static", false}}}},
		"a folder outside": {django("STATIC_ROOT = '/var/www/static'\nMEDIA_ROOT = BASE_DIR / '../media'\nSTATIC_ROOTS = BASE_DIR / 'x'\nALLOWED_HOSTS=['*']", nil),
			Found{Framework: "Django", Start: []string{"gunicorn", "shop.wsgi", "--workers", "2"}, Migrate: "python manage.py migrate --noinput"}},
		"FastAPI": {map[string]string{"app/main.py": "from fastapi import FastAPI\n\napi: FastAPI = FastAPI(title='x')\n", "FastAPI==": "", "uvicorn==": "uvicorn"},
			Found{Framework: "FastAPI", Start: []string{"uvicorn", "app.main:api"}}},
		"FastAPI in src": {map[string]string{"src/shop/main.py": "app = fastapi.FastAPI()\n", "FastAPI==": "", "uvicorn==": "uvicorn"},
			Found{Framework: "FastAPI", Start: []string{"uvicorn", "shop.main:app"}, Path: "/app/src"}},
		// Another package can bring the framework that the project does not use.
		"Flask beside FastAPI": {map[string]string{"app.py": "app = Flask(__name__)\n", "FastAPI==": "", "uvicorn==": "uvicorn", "Flask==": "flask", "gunicorn==": "gunicorn"},
			Found{Framework: "Flask", Start: []string{"gunicorn", "app:app", "--workers", "2"}}},
		"FastAPI beside Flask": {map[string]string{"main.py": "app = FastAPI()\n", "FastAPI==": "", "uvicorn==": "uvicorn", "Flask==": "flask", "gunicorn==": "gunicorn"},
			Found{Framework: "FastAPI", Start: []string{"uvicorn", "main:app"}}},
		"FastAPI without a server": {map[string]string{"main.py": "app = FastAPI()\n", "FastAPI==": ""}, Found{Framework: "FastAPI"}},
		"Flask":                    {map[string]string{"app.py": "app = Flask(__name__)\n", "Flask==": "flask", "gunicorn==": "gunicorn"}, Found{Framework: "Flask", Start: []string{"gunicorn", "app:app", "--workers", "2"}}},
		"Flask with a factory": {map[string]string{"shop/__init__.py": "def create_app():\n    app = Flask(__name__)\n    return app\n", "Flask==": "flask", "gunicorn==": "gunicorn"},
			Found{Framework: "Flask", Start: []string{"gunicorn", "shop:create_app()", "--workers", "2"}}},
	} {
		if got := project(c.files).Look(); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s:\n got %+v\nwant %+v", name, got, c.want)
		} else if got.Start != nil {
			if _, err := site.ParseStart(site.CommandLine(got.Start)); err != nil {
				t.Error(name, err)
			}
			loaded, _ := site.StartFiles(got.Start, site.ProjectFolder)
			for _, l := range loaded {
				if project(c.files).Find(l) == "" {
					t.Errorf("%s: %+v is not found", name, l)
				}
			}
		}
	}
}

func TestWanted(t *testing.T) {
	versions := []string{"3.14.11", "3.15.3", "3.13.18"}
	for _, c := range []struct{ file, text, want string }{
		{"", "", ""}, {".python-version", "3.13\n", "3.13.18"}, {".python-version", "# x\n3.15.1\n", "3.15.3"}, {".python-version", "pypy3.10\n", ""}, {".python-version", "3.9\n", ""},
		{"pyproject.toml", "[project]\nrequires-python = \">=3.12\"\n", "3.14.11"}, {"pyproject.toml", "requires-python='<3.14'", "3.13.18"},
		{"uv.lock", "version = 1\nrequires-python = \">=3.15\"\n", "3.15.3"}, {"pyproject.toml", "requires-python = '>=3.16'", ""},
	} {
		read := func(name string) []byte {
			if name == c.file {
				return []byte(c.text)
			}
			return nil
		}
		if got := Wanted(read, versions); got != c.want {
			t.Errorf("%q: %q", c.text, got)
		}
	}
}

func TestFindAndFiles(t *testing.T) {
	b := project(map[string]string{"main.py": "", "src/shop/web.py": "", "gunicorn==": "gunicorn", "db.sqlite3": "SQLite format 3\x00...", "data/a.db": "SQLite format 3\x00", "Thumbs.db": "other",
		"data/plugin.py": "", "data/x.txt": "", "python_packages/y.db": "SQLite format 3\x00"})
	for name, want := range map[string]string{"main": "main.py", "shop.web": "src/shop/web.py", "gunicorn": "python_packages/gunicorn/__init__.py", "nothing": "", "shop.nothing": "", "src": "src"} {
		if got := b.Find(site.Loaded{Name: name, Path: strings.ReplaceAll(name, ".", "/"), Dotted: true}); got != want {
			t.Errorf("%s: %q", name, got)
		}
	}
	if !b.Program("python") || !b.Program("gunicorn") || b.Program("celery") || b.Program("../../main.py") {
		t.Error("programs")
	}
	if got := b.Databases([]string{"data"}); !slices.Equal(got, []string{"db.sqlite3"}) {
		t.Error(got)
	}
	if got := b.Writes([]string{"data"}); !slices.Equal(got, []string{"data/plugin.py"}) {
		t.Error(got)
	}
	if b.Packages() != 1 {
		t.Error(b.Packages())
	}
}

func TestForeign(t *testing.T) {
	elf := func(machine byte) string {
		return "\x7fELF\x02\x01\x01" + strings.Repeat("\x00", 11) + string(rune(machine))
	}
	arm := "\x7fELF\x02\x01\x01" + strings.Repeat("\x00", 11) + "\xb7\x00"
	b := project(map[string]string{
		"python_packages/good/_x.cpython-314-aarch64-linux-gnu.so": arm, "python_packages/good.libs/libz.so": arm,
		"python_packages/any/_x.abi3.so": arm, "python_packages/old/_x.cpython-313-aarch64-linux-gnu.so": arm, "python_packages/old.libs/libz.so": arm,
		"python_packages/_one.cpython-314-aarch64-linux-gnu.so": arm, "python_packages/intel/_x.cpython-314-x86_64-linux-gnu.so": elf(0x3e) + "\x00",
		"python_packages/mac/_x.cpython-314-darwin.so": "\xcf\xfa\xed\xfe" + strings.Repeat("\x00", 20), "python_packages/win/_x.cp314-win_amd64.pyd": "MZ" + strings.Repeat("\x00", 20),
		"python_packages/alpine/_x.cpython-314-aarch64-linux-musl.so": arm, "python_packages/text/x.so": "INPUT(-lx)", "own/_x.cpython-313-aarch64-linux-gnu.so": arm,
	})
	got, err := b.Foreign(context.Background(), "arm64", "3.14")
	want := []Foreign{{"alpine", []string{"alpine"}}, {"intel", []string{"amd64"}}, {"mac", []string{"macos"}}, {"old", []string{"python-3.13"}},
		{"own/_x.cpython-313-aarch64-linux-gnu.so", []string{"python-3.13"}}, {"win", []string{"windows"}}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("%+v %v", got, err)
	}
}

// With PYTHONPATH among the variables, a module can be in any folder.
func TestFindAnywhere(t *testing.T) {
	b := project(map[string]string{"backend/shop/wsgi.py": "", "backend/web/__init__.py": "", "python_packages/x/inner.py": "", "a/shop/wsgi.py": "", "a/only.py": ""})
	b.Writable = []string{"a"} // A variable cannot name it.
	for name, want := range map[string]string{"shop.wsgi": "backend/shop/wsgi.py", "web": "backend/web/__init__.py", "inner": "", "only": "", "wsgi": "backend/shop/wsgi.py", "gone": ""} {
		l := site.Loaded{Name: name, Path: strings.ReplaceAll(name, ".", "/"), Dotted: true}
		if b.Anywhere = false; b.Find(l) != "" {
			t.Error(name, "is found without a variable")
		}
		if b.Anywhere = true; b.Find(l) != want {
			t.Errorf("%s: %q", name, b.Find(l))
		}
	}
}
