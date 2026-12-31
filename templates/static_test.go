// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package templates

import (
	"archive/zip"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

var staticShop = Static{Domain: "shop.example", Output: "dist"}

func TestStaticWorkflow(t *testing.T) {
	text, ok := staticShop.Workflow()
	var w workflow
	if err := yaml.Unmarshal([]byte(text), &w); !ok || err != nil {
		t.Fatal(ok, err, text)
	}
	if w.Env["OUTPUT_DIR"] != "dist" || w.Env["APP_DIR"] != "." || w.Env["BUILD_ENV"] != "CI=true\n" || w.Jobs["build"].RunsOn != "ubuntu-24.04" || w.Jobs["deploy"].Environment != "shop.example" || strings.Contains(text, "@DOMAIN") || strings.Contains(text, "@BUILD") {
		t.Fatalf("%+v\n%s", w, text)
	}
	php, _ := phpShop.Workflow()
	_, one, _ := strings.Cut(php, "\n  deploy:")
	_, two, _ := strings.Cut(text, "\n  deploy:")
	if one != two || one == "" {
		t.Fatal("another deployment")
	}
	v := Static{Domain: "shop.example", Folder: "apps/web", Output: "public/site", Branch: "release/1", InRepository: true}
	text, ok = v.Workflow()
	w = workflow{}
	if err := yaml.Unmarshal([]byte(text), &w); !ok || err != nil || w.Env["OUTPUT_DIR"] != "public/site" || w.Env["APP_DIR"] != "apps/web" || !strings.Contains(w.Env["BRANCH_REF"], "release/1") || w.Jobs["deploy"].Environment != "" {
		t.Fatalf("%v %v %+v", ok, err, w)
	}
	for _, change := range []func(*Static){
		func(v *Static) { v.Domain = "shop.example'" }, func(v *Static) { v.Output = "" }, func(v *Static) { v.Output = "../x" }, func(v *Static) { v.Output = "a'b" },
		func(v *Static) { v.Output = "/etc" }, func(v *Static) { v.Folder = "a b" }, func(v *Static) { v.Branch = "a'b" },
	} {
		v := staticShop
		if change(&v); func() bool { _, ok := v.Workflow(); return ok }() {
			t.Errorf("%+v", v)
		}
	}
}

func TestStaticBuildStep(t *testing.T) {
	for _, name := range []string{"bash", "jq", "git", "zip"} {
		if _, err := exec.LookPath(name); err != nil {
			t.Skip("needs", name)
		}
	}
	text, _ := staticShop.Workflow()
	run := script(t, text, "build")
	build := func(t *testing.T, files map[string]string, output string) (names, ran []string, said string, err error) {
		t.Helper()
		dir, bin := t.TempDir(), t.TempDir()
		for name, text := range files {
			path := filepath.Join(dir, name)
			write := func() error { return os.WriteFile(path, []byte(text), 0644) }
			if target, link := strings.CutPrefix(text, "-> "); link {
				write = func() error { return os.Symlink(target, path) }
			}
			if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0755), write()); err != nil {
				t.Fatal(err)
			}
		}
		// It writes what a package manager and a build would.
		tool(t, bin, "docker", `shift
while [[ $1 == -* ]]; do case $1 in --rm) shift;; -v) [[ $2 != *:/app ]] || at=${2%:/app}; shift 2;; -w) in=${2#/app/}; shift 2;; --entrypoint) program=$2; shift 2;; *) shift 2;; esac; done
shift
echo "$(basename "$at") $program $*" >> "$RAN"
cd "$at/$in"
case $* in
  ci*|*install*) mkdir -p node_modules/a; echo x > node_modules/a/x;;
  *"run build") mkdir -p dist/assets empty bare; echo x > dist/index.html; echo x > dist/assets/a.js; echo x > bare/a.js; echo x > style.css;;
  *"run test") echo x > dist/written-by-a-test;;
esac`)
		if exec.Command("touch", "-d", "@0", filepath.Join(bin, "x")).Run() != nil {
			tool(t, bin, "touch", `/usr/bin/touch -h -t 198001010000 "${@:4}"`) // As for PHP.
		}
		git := exec.Command("bash", "-c", `git init -q && git add -A && git -c user.name=x -c user.email=x@example.com -c commit.gpgsign=false commit -qm x && echo local > not-committed.js`)
		git.Dir, git.Env = dir, append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null")
		if out, err := git.CombinedOutput(); err != nil {
			t.Fatal(string(out))
		}
		cmd := exec.Command("bash", "-e", "-c", run)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"), "RAN="+bin+"/ran", "APP_DIR=.", "OUTPUT_DIR="+output, "BUILD_ENV=CI=true\n", "NODE_IMAGE=node", "GITHUB_WORKSPACE="+dir, "TMPDIR="+t.TempDir())
		out, err := cmd.CombinedOutput()
		if raw, e := os.ReadFile(bin + "/ran"); e == nil {
			ran = strings.Split(strings.TrimSpace(string(raw)), "\n")
		}
		if err != nil {
			return nil, ran, string(out), err
		}
		z, e := zip.OpenReader(dir + "/release.zip")
		if e != nil {
			t.Fatal(e, string(out))
		}
		defer z.Close()
		for _, f := range z.File {
			if !f.FileInfo().IsDir() {
				names = append(names, f.Name)
			}
		}
		slices.Sort(names)
		return names, ran, string(out), nil
	}
	project := func(more ...string) map[string]string {
		m := map[string]string{"package.json": `{"scripts":{"build":"x","test":"x"}}`, "package-lock.json": "{}", "index.html": "source", "docs/index.html": "x", "docs/.well-known/a": "x"}
		for i := 0; i < len(more); i += 2 {
			if m[more[i]] = more[i+1]; more[i+1] == "" {
				delete(m, more[i])
			}
		}
		return m
	}
	npm := []string{"release npm ci --no-audit --no-fund", "release npm run build", "tests npm run test"}
	for _, c := range []struct {
		name, output string
		files        map[string]string
		ran, packed  []string
	}{
		{"npm", "dist", project(), npm, []string{"assets/a.js", "index.html"}},
		{"a slash at the end", "dist/", project(), npm, []string{"assets/a.js", "index.html"}},
		{"pnpm", "dist", project("package-lock.json", "", "pnpm-lock.yaml", "x"),
			[]string{"release npx --yes corepack@0.37.0 pnpm install --frozen-lockfile", "release npx --yes corepack@0.37.0 pnpm run build", "tests npx --yes corepack@0.37.0 pnpm run test"}, []string{"assets/a.js", "index.html"}},
		{"a build beside the sources", ".", project("package.json", `{"scripts":{"build":"x"}}`), npm[:2],
			[]string{"bare/a.js", "dist/assets/a.js", "dist/index.html", "docs/.well-known/a", "docs/index.html", "index.html", "package-lock.json", "package.json", "style.css"}},
		{"no package.json", "docs", project("package.json", "", "package-lock.json", ""), nil, []string{".well-known/a", "index.html"}},
		{"no build script, and no lock file", "docs", project("package.json", `{"scripts":{"test":"x"}}`, "package-lock.json", ""), nil, []string{".well-known/a", "index.html"}},
		{"everything as it is", ".", map[string]string{"index.html": "x", "a b.css": "x"}, nil, []string{"a b.css", "index.html"}},
	} {
		names, ran, said, err := build(t, c.files, c.output)
		if err != nil || !slices.Equal(names, c.packed) || !slices.Equal(ran, c.ran) {
			t.Errorf("%s: %v\n%q\n%q\n%s", c.name, err, names, ran, said)
		}
	}
	for _, c := range []struct {
		name, output string
		files        map[string]string
		says         string
	}{
		{"no lock file", "dist", project("package-lock.json", ""), "::error::There is no lock file."},
		{"a missing folder", "build", project(), "::error::There is no folder build after the build. Correct OUTPUT_DIR at the top of this file."},
		{"an empty folder", "empty", project(), "::error::The folder empty has no index.html."},
		{"no start page", "bare", project(), "::error::The folder bare has no index.html."},
		{"a file", "index.html", project(), "::error::There is no folder index.html after the build."},
		{"no folder", "", project(), "::error::OUTPUT_DIR is empty."},
		{"a folder outside", "../x", project(), "::error::OUTPUT_DIR is ../x. It has to stay inside ."},
		{"a link that leaves the project", "out", project("out", "-> /usr"), "::error::OUTPUT_DIR is out, a link that leaves"},
	} {
		if _, _, said, err := build(t, c.files, c.output); err == nil || !strings.Contains(said, c.says) {
			t.Errorf("%s: %v\n%s", c.name, err, said)
		}
	}
}
