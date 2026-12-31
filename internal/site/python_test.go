// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package site

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

// The names of what each command loads, as a path without the ending. A star
// marks a module, and a slash at the end a folder.
func TestPythonFiles(t *testing.T) {
	for line, want := range map[string]string{
		"gunicorn shop.wsgi --workers 2":                                "shop/wsgi*",
		"gunicorn --workers 2 --worker-class a.b.Worker shop.wsgi:app":  "shop/wsgi*",
		"gunicorn --preload shop.wsgi":                                  "shop/wsgi*",
		"gunicorn -b 0.0.0.0:8000 -c conf/gunicorn.py app:create_app()": "conf/gunicorn.py app*",
		"gunicorn -c python:conf.web app:app":                           "conf/web* app*",
		"gunicorn --chdir src app:app":                                  "src/ src/app*",
		"gunicorn --chdir=/uploads app:app":                             "/uploads/ /uploads/app*",
		"uvicorn main:app --app-dir src --env-file prod.env":            "src/ src/prod.env src/main*",
		"python -m uvicorn main:app":                                    "main*",
		"python3.14 -um shop.jobs --once":                               "shop/jobs*",
		"python manage.py migrate --noinput":                            "manage.py",
		"python -X dev -W ignore -u jobs/run.py a.b:c":                  "jobs/run.py",
		"/usr/local/bin/python3 manage.py":                              "manage.py",
		"python_packages/bin/gunicorn app:app":                          "python_packages/bin/gunicorn app*",
		"celery -A shop worker --loglevel info":                         "shop*",
		"celery --app=shop.tasks:app beat":                              "shop/tasks*",
		"flask --app web run":                                           "web*",
		"fastapi run web/main.py":                                       "web/main.py",
		"waitress-serve --port 80 shop.wsgi:application":                "shop/wsgi*",
		"./api --config data/a.json":                                    "api",
		// argparse also takes the beginning of an option, and a value without a space.
		"gunicorn --conf conf/a.py --chd src app:app": "src/ src/conf/a.py src/app*",
		"gunicorn -cconf/a.py app:app":                "conf/a.py app*",
		"gunicorn --env A=b app:app":                  "app*",
		"celery -A shop worker -c 2":                  "shop*",
		"celery -Ashop worker":                        "shop*",
		"celery -A shop --config shop.conf worker":    "shop* shop/conf*",
		"gunicorn --bind 0.0.0.0:80 --access-logfile - --error-logfile - shop.wsgi:application": "shop/wsgi*",
		"gunicorn -w2 -b0.0.0.0:80 data.app:app":                                                "data/app*",
		"gunicorn --pre data.app:app":                                                           "data/app*",
		"gunicorn -Rc conf/a.py shop.wsgi":                                                      "conf/a.py shop/wsgi*",
		"gunicorn -RDcconf/a.py shop.wsgi":                                                      "conf/a.py shop/wsgi*",
		"fastapi run main.py":                                                                   "main.py",
		"flask --app app.py run":                                                                "app.py",
		"flask --app data/app:create run":                                                       "data/app*",
		"bin/worker":                                                                            "bin/worker",
	} {
		words, err := ParseStart(line)
		if err != nil {
			t.Fatal(line, err)
		}
		list, err := StartFiles(words, ProjectFolder)
		var got []string
		for _, l := range list {
			got = append(got, l.Path+map[bool]string{true: "*"}[l.Dotted]+map[bool]string{true: "/"}[l.Folder])
		}
		if err != nil || strings.Join(got, " ") != want {
			t.Errorf("%s: %q, want %q: %v", line, got, want, err)
		}
	}
	for _, line := range []string{"python -c 'import a'", "python .", "python -", "python", "python -m", "tool serve"} {
		words, err := CommandWords(line)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = StartFiles(words, ProjectFolder); err != FoldersUnclear {
			t.Error(line, err)
		}
	}
}

func TestPythonStart(t *testing.T) {
	for line, want := range map[string]error{
		"uv run main.py": StartPackage, "poetry run gunicorn a:b": StartPackage, "pip install a": StartPackage, "python -m pip install a": StartPackage,
		"sh run.sh": StartShell, "gunicorn app:app": nil, "python -m uvicorn main:app": nil,
	} {
		if _, err := ParseStart(line); err != want {
			t.Errorf("%s: %v, want %v", line, err, want)
		}
	}
	for _, c := range []struct {
		line, folder string
		want         error
	}{
		{"gunicorn shop.wsgi", "media", nil},
		{"gunicorn shop.wsgi", "shop", FoldersStart},
		{"gunicorn shop.wsgi", "Shop", FoldersStart},
		{"gunicorn shop.wsgi", "shop/uploads", nil},
		{"gunicorn -c data/conf.py shop.wsgi", "data", FoldersStart},
		{"gunicorn --chdir data shop.wsgi", "data", FoldersStart},
		{"gunicorn --access-logfile logs/a.log shop.wsgi", "logs", nil},
		{"python manage.py runserver", "data", nil},
		{"python data/manage.py", "data", FoldersStart},
		{"gunicorn shop.wsgi", "python_packages", FoldersModules},
		{"gunicorn shop.wsgi", "a/python_packages/b", FoldersModules},
		{"./api", "bin", nil},
		{"bin/api", "bin", FoldersStart},
		{"python -c 'import a'", "data", FoldersUnclear},
	} {
		words, _ := ParseStart(c.line)
		if err := ValidStartFolders([]Folder{{Path: c.folder}}, words, ProjectFolder); err != c.want {
			t.Errorf("%s with %s: %v, want %v", c.line, c.folder, err, c.want)
		}
	}
	// Everybody can write there, also without a folder of its own.
	for _, line := range []string{"python /uploads/a.py", "gunicorn --chdir /uploads a:b", "gunicorn -c /tmp/a.py a:b", "/uploads/api"} {
		words, _ := ParseStart(line)
		if err := ValidStartFolders(nil, words, ProjectFolder); err != FoldersStart {
			t.Error(line, err)
		}
	}
}

func TestProgramVariables(t *testing.T) {
	c := Candidate{Tree: Tree{Files: "a", Start: EncodeStart([]string{"./api"}), Folders: EncodeFolders([]Folder{{Path: "data"}})}}
	python, golang := Spec{Type: "python", Port: 3000}, Spec{Type: "go", Port: 3000}
	for value, want := range map[string][2]bool{ // Refused for Python and for Go.
		"PYTHONPATH=/app/src":        {},
		"PYTHONPATH=src:data":        {true, false},
		"PYTHONPATH=/app/data/x":     {true, false},
		"PYTHONPATH=/uploads":        {true, false},
		"PYTHONPATH=/":               {true, false},
		"PYTHONHOME=/tmp":            {true, false},
		"PYTHONSTARTUP=data/a.py":    {true, false},
		"PYTHONPATH=":                {},
		"LD_PRELOAD=/uploads/a.so":   {true, true},
		"LD_LIBRARY_PATH=/app/data":  {true, true},
		"PATH=/usr/local/bin:/bin":   {},
		"PATH=/app/data/bin:/bin":    {true, true},
		"OPENSSL_CONF=/uploads/a":    {true, true},
		"NODE_OPTIONS=-r /uploads/a": {},
		"MEDIA_ROOT=/app/data":       {},
		// These are options of the servers.
		"GUNICORN_CMD_ARGS=--workers 2 --config 'data/a.py'": {true, false},
		"GUNICORN_CMD_ARGS=--workers 2 --config conf/a.py":   {},
		"GUNICORN_CMD_ARGS=--chdir=/uploads":                 {true, false},
		"GUNICORN_CMD_ARGS=--pythonpath src,data":            {true, false},
		"GUNICORN_CMD_ARGS=--config 'data/a.py":              {true, false},
		"GUNICORN_CMD_ARGS=":                                 {},
		"UVICORN_APP_DIR=data":                               {true, false},
		"UVICORN_ENV_FILE=/uploads/env":                      {true, false},
		"UVICORN_LOG_CONFIG=data/log.yaml":                   {true, false},
		"UVICORN_LOG_LEVEL=debug":                            {},
		"FLASK_APP=data/app.py":                              {true, false},
		"FLASK_APP=data.app:create()":                        {true, false},
		"FLASK_APP=shop":                                     {},
		"FLASK_APP=data/app":                                 {true, false},
		"DJANGO_SETTINGS_MODULE=data.settings":               {true, false},
		"DJANGO_SETTINGS_MODULE=shop.settings":               {},
		"CELERY_CONFIG_MODULE=data.conf":                     {true, false},
		"FLASK_ENV_FILE=data/env":                            {true, false},
		"PYTHONNOUSERSITE=":                                  {true, false},
		"PYTHONNOUSERSITE=1":                                 {},
	} {
		for i, s := range []Spec{python, golang} {
			if err := s.TakesVariables(c, []string{"A=b", value}); errors.Is(err, ProgramSetting) != want[i] || !want[i] && err != nil {
				t.Errorf("%s on %s: %v", value, s.Type, err)
			}
		}
	}
	names := []string{"PORT", "HOST", "HOSTNAME", "UVICORN_HOST", "UVICORN_PORT", "GOMEMLIMIT", "PYTHONUNBUFFERED"}
	for s, want := range map[Spec][]string{python: {"PORT", "HOST", "UVICORN_HOST", "UVICORN_PORT"}, golang: {"PORT", "HOST"}, {Type: "node"}: {"PORT", "HOST", "HOSTNAME"}} {
		var got []string
		for _, name := range names {
			if s.Reserves(c, name) {
				got = append(got, name)
			}
			if s.Reserves(Candidate{Image: "a"}, name) {
				t.Error("an image of", s.Type, "cannot set", name)
			}
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: %q", s.Type, got)
		}
		if s.Port == 0 {
			continue
		}
		for _, v := range s.StartAddition().Values {
			if name, value, _ := strings.Cut(v, "="); !slices.Contains(want, name) || value != "3000" && value != "0.0.0.0" {
				t.Error(s.Type, v)
			}
		}
		if n := len(s.StartAddition().Values); n != len(want) {
			t.Error(s.Type, n)
		}
	}
	if name, value := golang.MemoryOption(256); name != "GOMEMLIMIT" || value != "230MiB" {
		t.Error(name, value)
	}
	if name, _ := python.MemoryOption(256); name != "" {
		t.Error(name)
	}
}

func TestClients(t *testing.T) {
	pg, my := Database{ID: "a", Name: "shop", Engine: PostgreSQL}, Database{ID: "a", Name: "shop", Engine: MySQL}
	for _, c := range []struct {
		site   Site
		pg, my string // The whole address, or empty if there is none.
	}{
		{Site{Spec: Spec{Type: "python"}}, "postgresql://shop:p1@/" + pg.Physical() + "?host=%2Fvar%2Frun%2Fpostgresql", "mysql://shop:p1@localhost:3306/" + my.Physical() + "?unix_socket=/var/run/mysqld/mysqld.sock"},
		{Site{Spec: Spec{Type: "go"}, GoClients: true}, "postgres://shop:p1@/" + pg.Physical() + "?host=%2Fvar%2Frun%2Fpostgresql", "shop:p1@unix(/var/run/mysqld/mysqld.sock)/" + my.Physical()},
		// A site from an image keeps what it had before schema 38.
		{Site{Spec: Spec{Type: "go"}}, "", "mysql://shop:p1@localhost:3306/" + my.Physical() + "?unix_socket=/var/run/mysqld/mysqld.sock"},
	} {
		for _, d := range []Database{pg, my} {
			want := c.pg
			if d.MySQL() {
				want = c.my
			}
			if names := c.site.ConnectionNames(d.Engine, nil); (len(names) > 0) != (want != "") {
				t.Error(c.site.Type, d.Engine, names)
			}
			if got := d.Connection(c.site.Clients(), "shop", "p1"); want != "" && (got[0] != "DATABASE_URL="+want || got[1] != "DB_URL="+want) {
				t.Errorf("%s: %s, want %s", c.site.Type, got[0], want)
			}
		}
	}
}
