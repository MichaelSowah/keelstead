// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package templates

import (
	"archive/zip"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

var (
	pythonShop = Python{Domain: "shop.example", Version: "3.14.11", Processor: "arm64"}
	goShop     = Go{Domain: "shop.example", Main: "./cmd/api", Program: "bin/api", Processor: runtime.GOARCH}
)

// Each small image of packaging/python needs the complete one of its version.
func TestPythonImagesFitTheBases(t *testing.T) {
	raw, err := os.ReadFile("../packaging/python/bases.txt")
	if err != nil {
		t.Fatal(err)
	}
	found := 0
	for line := range strings.Lines(string(raw)) {
		base := strings.Fields(line)
		if len(base) != 3 || base[0] == "#" {
			continue
		}
		found++
		ok := false
		for key := range PythonImages {
			version, processor, _ := strings.Cut(key, "/")
			ok = ok || strings.HasPrefix(version, base[0]+".") && processor == base[1] && strings.Contains(string(raw), version)
		}
		if !ok {
			t.Error("no complete image for", line)
		}
	}
	if found != 6 || found != len(PythonImages) {
		t.Error(found, "bases")
	}
}

func parsed(t *testing.T, text string, ok bool) (w workflow) {
	t.Helper()
	if err := yaml.Unmarshal([]byte(text), &w); !ok || err != nil {
		t.Fatal(ok, err, text)
	}
	php, _ := phpShop.Workflow()
	_, one, _ := strings.Cut(php, "\n  deploy:")
	if _, two, _ := strings.Cut(text, "\n  deploy:"); one != two || one == "" {
		t.Fatal("another deployment")
	}
	for _, name := range []string{"@DOMAIN@", "@BRANCH@", "@REF@", "@FOLDER@", "@GROUPS@", "@RUNNER@", "@VERSION@", "@DIGEST@", "@UV@", "@PACK@", "@MAIN@", "@PROGRAM@", "@PROCESSOR@", "@PATH@"} {
		if strings.Contains(text, name) {
			t.Error("not filled in:", name)
		}
	}
	return w
}

func TestPythonWorkflow(t *testing.T) {
	text, ok := pythonShop.Workflow()
	if w := parsed(t, text, ok); w.Env["APP_DIR"] != "." || w.Env["PACKAGE_GROUPS"] != "" || w.Jobs["build"].RunsOn != "ubuntu-24.04-arm" || w.Jobs["deploy"].RunsOn != "ubuntu-24.04" || !strings.Contains(text, PythonImages["3.14.11/arm64"]) || !strings.Contains(text, UV) {
		t.Fatalf("%+v", w)
	}
	v := pythonShop
	v.Folder, v.Groups, v.Processor, v.Branch = "apps/shop", []string{"web", "prod-only"}, "amd64", "live"
	text, ok = v.Workflow()
	if w := parsed(t, text, ok); w.Env["APP_DIR"] != "apps/shop" || w.Env["PACKAGE_GROUPS"] != "web prod-only" || w.Jobs["build"].RunsOn != "ubuntu-24.04" || !strings.Contains(text, "refs/heads/live") {
		t.Fatalf("%+v", w)
	}
	for i, change := range []func(*Python){
		func(v *Python) { v.Domain = "shop.example'" }, func(v *Python) { v.Version = "3.14.0" }, func(v *Python) { v.Processor = "riscv64" }, func(v *Python) { v.Folder = "../a" },
		func(v *Python) { v.Groups = []string{"a b"} }, func(v *Python) { v.Groups = []string{"--index"} }, func(v *Python) { v.Groups = []string{"x'"} }, func(v *Python) { v.Branch = "a'b" },
	} {
		v := pythonShop
		if change(&v); func() bool { _, ok := v.Workflow(); return ok }() {
			t.Error("accepted", i)
		}
	}
}

func TestGoWorkflow(t *testing.T) {
	text, ok := goShop.Workflow()
	if w := parsed(t, text, ok); w.Env["MAIN_PACKAGE"] != "./cmd/api" || w.Env["PROGRAM"] != "bin/api" || strings.TrimSpace(w.Env["PACK"]) != "" || w.Jobs["build"].RunsOn != "ubuntu-24.04" {
		t.Fatalf("%+v", w)
	}
	v := goShop
	v.Main, v.Program, v.Pack = ".", "api", []string{"templates", "static/"}
	text, ok = v.Workflow()
	if w := parsed(t, text, ok); w.Env["MAIN_PACKAGE"] != "." || w.Env["PACK"] != "templates\nstatic/\n" {
		t.Fatalf("%+v", w)
	}
	for i, change := range []func(*Go){
		func(v *Go) { v.Domain = "a b" }, func(v *Go) { v.Main = "" }, func(v *Go) { v.Main = "../x" }, func(v *Go) { v.Main = "/x" }, func(v *Go) { v.Main = "-x" }, func(v *Go) { v.Main = "./a'" }, func(v *Go) { v.Program = "" },
		func(v *Go) { v.Program = "../api" }, func(v *Go) { v.Program = "bin/" }, func(v *Go) { v.Processor = "386" }, func(v *Go) { v.Pack = []string{"../x"} }, func(v *Go) { v.Branch = "a'b" },
	} {
		v := goShop
		if change(&v); func() bool { _, ok := v.Workflow(); return ok }() {
			t.Error("accepted", i)
		}
	}
}

// committed is a folder with these files in one commit, and one that is not.
func committed(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, text := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0644); err != nil {
			t.Fatal(err)
		}
	}
	git := exec.Command("bash", "-c", `git init -q && git add -A && git -c user.name=x -c user.email=x@example.com -c commit.gpgsign=false commit -qm x && echo local > not-committed.txt`)
	git.Dir, git.Env = dir, append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null")
	if out, err := git.CombinedOutput(); err != nil {
		t.Fatal(string(out))
	}
	return dir
}

// packedBy runs a build step and returns the names in its archive.
func packedBy(t *testing.T, run, dir, bin string, env ...string) (names []string, said string, err error) {
	t.Helper()
	if exec.Command("touch", "-d", "@0", filepath.Join(bin, "x")).Run() != nil {
		tool(t, bin, "touch", `/usr/bin/touch -h -t 198001010000 "${@:4}"`) // As for PHP.
	}
	cmd := exec.Command("bash", "-e", "-c", run)
	cmd.Dir = dir
	cmd.Env = append(append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"), "GITHUB_WORKSPACE="+dir, "TMPDIR="+t.TempDir()), env...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return nil, string(out), err
	}
	z, err := zip.OpenReader(dir + "/release.zip")
	if err != nil {
		t.Fatal(err, string(out))
	}
	defer z.Close()
	for _, f := range z.File {
		names = append(names, f.Name)
	}
	slices.Sort(names)
	return names, string(out), nil
}

func needs(t *testing.T, names ...string) {
	t.Helper()
	for _, name := range names {
		if _, err := exec.LookPath(name); err != nil {
			t.Skip("needs", name)
		}
	}
}

// The build step runs here with a docker that notes what it should run, and
// writes what uv would.
func TestPythonBuildStep(t *testing.T) {
	needs(t, "bash", "git", "zip")
	text, _ := pythonShop.Workflow()
	run := script(t, text, "build")
	build := func(t *testing.T, files map[string]string, groups, fail string) (names, ran []string, said string, err error) {
		t.Helper()
		dir, bin := committed(t, files), t.TempDir()
		tool(t, bin, "docker", `case $1 in create|rm) exit;; cp) echo > "$3"; exit;; esac
shift
while [[ $1 == -* ]]; do case $1 in --rm) shift;; -v) [[ $2 != *:/app ]] || at=${2%:/app}; shift 2;; -w) in=${2#/app/}; shift 2;; --entrypoint) program=$2; shift 2;; -e) [[ $2 != UV_INDEX ]] || echo private >> "$RAN"; shift 2;; *) shift 2;; esac; done
shift
cd "$at/$in"
if [[ $program == python3 ]]; then printf -- '--extra\nweb\n'; echo "$(basename "$at") groups ${*:3}" >> "$RAN"; exit; fi
line="$program $*"
echo "$(basename "$at") $line" >> "$RAN"
if [[ $line == *"$FAIL"* ]]; then exit "$CODE"; fi
case $line in
  *"--target python_packages"*) mkdir python_packages/flask; echo x > python_packages/flask/__init__.py; echo x > python_packages/.lock; test -f .keelstead-packages.txt || [[ $line != *keelstead* ]];;
  *"uv export"*) echo flask > .keelstead-packages.txt;;
  *pytest) echo x > written-by-a-test; mkdir .pytest_cache;;
esac`)
		if fail == "" {
			fail = "never"
		}
		code := "1"
		if name, five := strings.CutSuffix(fail, " 5"); five {
			fail, code = name, "5"
		}
		names, said, err = packedBy(t, run, dir, bin, "RAN="+bin+"/ran", "FAIL="+fail, "CODE="+code, "APP_DIR=.", "PACKAGE_GROUPS="+groups, "PYTHON_IMAGE=python", "UV_IMAGE=uv", "UV_INDEX=secret")
		raw, _ := os.ReadFile(bin + "/ran")
		for line := range strings.Lines(string(raw)) {
			if line = strings.TrimSpace(line); line != "private" {
				ran = append(ran, line)
			}
		}
		if len(ran) > 0 && !strings.Contains(string(raw), "private\n") {
			t.Error("uv does not get the address of private packages")
		}
		return names, ran, said, err
	}
	sent := []string{"app.py", "python_packages/", "python_packages/flask/", "python_packages/flask/__init__.py"}
	const target = "release uv pip install --target python_packages -r "
	for _, c := range []struct {
		name, groups, fail string
		files              map[string]string
		ran                []string
		says               string
	}{
		{"requirements", "", "", map[string]string{"requirements.txt": "flask"}, []string{target + "requirements.txt"}, "nothing was tested"},
		{"with tests", "", "", map[string]string{"requirements.txt": "flask", "requirements-dev.txt": "pytest"},
			[]string{target + "requirements.txt", "tests uv venv --clear .venv", "tests uv pip install --python .venv/bin/python -r requirements.txt -r requirements-dev.txt", "tests .venv/bin/python -m pytest"}, ""},
		{"no test found", "", "pytest 5", map[string]string{"requirements.txt": "pytest"},
			[]string{target + "requirements.txt", "tests uv venv --clear .venv", "tests uv pip install --python .venv/bin/python -r requirements.txt", "tests .venv/bin/python -m pytest"}, "pytest found no tests"},
		{"uv", "web", "", map[string]string{"uv.lock": "pytest", "pyproject.toml": "x", "requirements.txt": "old"},
			[]string{"release groups uv.lock web", "release uv export --frozen --no-dev --no-emit-project --no-editable --no-header --quiet --extra web --output-file .keelstead-packages.txt",
				target + ".keelstead-packages.txt --no-deps", "tests uv sync --frozen --extra web", "tests .venv/bin/python -m pytest"}, ""},
		{"pylock", "web", "", map[string]string{"pylock.toml": "x"}, []string{"release groups pylock.toml web", target + "pylock.toml --extra web"}, ""},
		{"pylock with tests", "web", "", map[string]string{"pylock.toml": "x", "requirements-dev.txt": "pytest"},
			[]string{"release groups pylock.toml web", target + "pylock.toml --extra web", "tests uv venv --clear .venv", "tests uv pip install --python .venv/bin/python -r pylock.toml --extra web",
				"tests uv pip install --python .venv/bin/python -r requirements-dev.txt", "tests .venv/bin/python -m pytest"}, ""},
		{"its own packages", "", "", map[string]string{"requirements.txt": "x", "python_packages/flask/__init__.py": "x"}, nil, "no packages were installed"},
	} {
		c.files["app.py"] = "x"
		names, ran, said, err := build(t, c.files, c.groups, c.fail)
		want := slices.Clone(sent)
		for name := range c.files {
			if !slices.Contains(want, name) {
				want = append(want, name)
			}
		}
		slices.Sort(want)
		if err != nil || !slices.Equal(names, want) || !slices.Equal(ran, c.ran) || !strings.Contains(said, c.says) {
			t.Errorf("%s: %v\n%q\n%q\n%q\n%s", c.name, err, names, want, ran, said)
		}
	}
	for _, c := range []struct {
		name, groups, fail string
		files              map[string]string
		says               string
	}{
		{"no list", "", "", map[string]string{"app.py": "x"}, "::error::There is no list of packages."},
		{"groups without a lock", "web", "", map[string]string{"requirements.txt": "x"}, "::error::Only a project with uv.lock"},
		{"a package fails", "", "--target", map[string]string{"requirements.txt": "x"}, ""},
		{"a test fails", "", "pytest", map[string]string{"requirements.txt": "pytest"}, "::error::The tests failed."},
	} {
		if _, _, said, err := build(t, c.files, c.groups, c.fail); err == nil || !strings.Contains(said, c.says) {
			t.Errorf("%s: %v\n%s", c.name, err, said)
		}
	}
}

// The step for Go runs as it is.
func TestGoBuildStep(t *testing.T) {
	needs(t, "bash", "git", "zip", "go", "realpath")
	text, _ := goShop.Workflow()
	run := script(t, text, "build")
	project := map[string]string{"go.mod": "module example.com/shop\ngo 1.26\n", "cmd/api/main.go": "package main\nfunc main() {}\n", "shop.go": "package shop\n",
		"shop_test.go": "package shop\nimport (\"os\"; \"testing\")\nfunc TestA(t *testing.T) { os.WriteFile(\"templates/written\", nil, 0644) }\n", "templates/a.html": "x", "static/b.css": "x"}
	build := func(t *testing.T, change map[string]string, main, program, pack string) ([]string, string, error) {
		t.Helper()
		files := map[string]string{}
		for _, m := range []map[string]string{project, change} {
			for name, text := range m {
				files[name] = text
			}
		}
		dir := committed(t, files)
		names, said, err := packedBy(t, run, dir, t.TempDir(), "APP_DIR=.", "MAIN_PACKAGE="+main, "PROGRAM="+program, "PACK="+pack, "SERVER="+runtime.GOARCH, "GOWORK=off", "GOFLAGS=")
		if err == nil {
			z, e := zip.OpenReader(dir + "/release.zip")
			if e != nil {
				t.Fatal(e)
			}
			defer z.Close()
			f, e := z.Open(program)
			if e != nil {
				t.Fatal(e)
			}
			defer f.Close()
			if head, e := io.ReadAll(io.LimitReader(f, 4)); e != nil || string(head) != "\x7fELF" {
				t.Errorf("%q %v", head, e)
			}
		}
		return names, said, err
	}
	for _, c := range []struct {
		main, program, pack string
		want                []string
	}{
		{"./cmd/api", "bin/api", "", []string{"bin/", "bin/api"}},
		{"./cmd/api", "api", "templates\nstatic/b.css\n", []string{"api", "static/", "static/b.css", "templates/", "templates/a.html"}},
	} {
		names, said, err := build(t, nil, c.main, c.program, c.pack)
		if err != nil || !slices.Equal(names, c.want) {
			t.Errorf("%v %q\n%s", err, names, said)
		}
	}
	for _, c := range []struct {
		name, main, program, pack string
		change                    map[string]string
		says                      string
	}{
		{"no program", ".", "api", "", nil, "::error::"},
		{"not there", "./cmd/web", "api", "", nil, "::error::The program was not built."},
		{"a file that is not there", "./cmd/api", "api", "views", nil, "::error::The project has no views."},
		{"a folder outside", "./cmd/api", "api", "../x", nil, "::error::PACK names ../x."},
		{"a program outside", "./cmd/api", "../api", "", nil, "::error::PROGRAM names ../api."},
		{"a test fails", "./cmd/api", "api", "", map[string]string{"bad_test.go": "package shop\nimport \"testing\"\nfunc TestB(t *testing.T) { t.Fatal(\"no\") }\n"}, "FAIL"},
	} {
		if _, said, err := build(t, c.change, c.main, c.program, c.pack); err == nil || !strings.Contains(said, c.says) {
			t.Errorf("%s: %v\n%s", c.name, err, said)
		}
	}
}
