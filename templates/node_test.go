// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package templates

import (
	"archive/zip"
	"errors"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

var nodeShop = Node{Domain: "shop.example", Version: "26.15.1", Processor: "arm64", Pack: []string{".next/standalone/", ".next/static", "public"}}

// packaging/node/bases.txt names the small images that sites run on, and in its
// first lines their versions. Each one needs the complete image of that version.
func TestNodeImagesFitTheBases(t *testing.T) {
	raw, err := os.ReadFile("../packaging/node/bases.txt")
	if err != nil {
		t.Fatal(err)
	}
	found := 0
	for _, line := range strings.Split(string(raw), "\n") {
		base := strings.Fields(line)
		if len(base) != 3 || base[0] == "#" {
			continue
		}
		found++
		if !slices.ContainsFunc(slices.Collect(maps.Keys(NodeImages)), func(key string) bool {
			version, processor, _ := strings.Cut(key, "/")
			return strings.HasPrefix(version, base[0]+".") && processor == base[1] && strings.Contains(string(raw), version)
		}) {
			t.Error("no complete image for", line)
		}
	}
	if found != 4 {
		t.Error(found, "bases")
	}
}

func TestNodeWorkflow(t *testing.T) {
	read := func(v Node) (w workflow, text string) {
		t.Helper()
		text, ok := v.Workflow()
		if err := yaml.Unmarshal([]byte(text), &w); !ok || err != nil {
			t.Fatal(ok, err, text)
		}
		return w, text
	}
	w, text := read(nodeShop)
	if w.Env["PACK"] != ".next/standalone/\n.next/static\npublic\n" || w.Env["APP_DIR"] != "." || w.Env["BUILD_ENV"] != "CI=true\n" || w.Jobs["build"].RunsOn != "ubuntu-24.04-arm" || w.Jobs["deploy"].RunsOn != "ubuntu-24.04" {
		t.Fatalf("%+v", w)
	}
	intel := nodeShop
	intel.Processor, intel.Version = "amd64", "24.24.0"
	w, other := read(intel)
	if w.Jobs["build"].RunsOn != "ubuntu-24.04" || strings.Contains(text, NodeImages["24.24.0/amd64"]) || !strings.Contains(other, NodeImages["24.24.0/amd64"]) {
		t.Fatal(other)
	}
	// What deploys is the same text as for PHP.
	php, _ := phpShop.Workflow()
	_, one, _ := strings.Cut(php, "\n  deploy:")
	_, two, _ := strings.Cut(text, "\n  deploy:")
	if one != two || one == "" {
		t.Fatal("another deployment")
	}
	for _, change := range []func(*Node){
		func(v *Node) { v.Domain = "shop.example'" }, func(v *Node) { v.Version = "25.0.0" }, func(v *Node) { v.Processor = "riscv64" }, func(v *Node) { v.Pack = nil },
	} {
		v := nodeShop
		if change(&v); func() bool { _, ok := v.Workflow(); return ok }() {
			t.Errorf("%+v", v)
		}
	}
	for _, bad := range []string{"", "/etc", "../x", "a/../b", "a\nb", "${{ secrets.X }}", " a", "a ", "a\"b", "a//b", "./a", ".", "-a"} {
		v := nodeShop
		v.Pack = []string{"dist", bad}
		if _, ok := v.Workflow(); ok {
			t.Errorf("accepted %q", bad)
		}
	}
	v := nodeShop
	v.Pack = []string{"my file.txt", "@scope", "[id]", "#x", "a: b", "node_modules"}
	if w, _ = read(v); w.Env["PACK"] != strings.Join(v.Pack, "\n")+"\n" {
		t.Errorf("%q", w.Env["PACK"])
	}
}

// The build step runs here with a docker that notes what it should run and
// writes what a package manager and a build would.
func TestNodeBuildStep(t *testing.T) {
	for _, name := range []string{"bash", "jq", "git", "zip"} {
		if _, err := exec.LookPath(name); err != nil {
			t.Skip("needs", name)
		}
	}
	text, _ := nodeShop.Workflow()
	run := script(t, text, "build")
	build := func(t *testing.T, files map[string]string, pack, fail string) (names, ran []string, said string, err error) {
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
		tool(t, bin, "docker", `shift
while [[ $1 == -* ]]; do case $1 in --rm) shift;; -v) [[ $2 != *:/app ]] || at=${2%:/app}; shift 2;; -w) in=${2#/app/}; shift 2;; --env-file) cp "$2" "$RAN.env"; shift 2;; --entrypoint) program=$2; shift 2;; *) shift 2;; esac; done
shift
line="$program $*"
line=$(sed "s/^npx --yes corepack@[0-9.]* //" <<< "$line")
echo "$(basename "$at") $line" >> "$RAN"
if [[ $line == *"$FAIL"* ]]; then exit 1; fi
cd "$at/$in"
case $line in
  *" install --immutable") test -f .pnp.cjs || { mkdir -p node_modules/dev node_modules/a; echo x > node_modules/a/x; echo x > node_modules/dev/x; };;
  "npm ci"*|*" install --frozen"*) mkdir -p node_modules/dev node_modules/a; echo x > node_modules/a/x; echo x > node_modules/dev/x;;
  *"run build") mkdir -p dist .next/standalone/.next .next/static .next/cache node_modules/a/.next/cache; echo x > dist/main.js; echo x > .next/standalone/server.js; echo x > .next/standalone/.next/BUILD_ID; echo x > .next/static/a.css; echo x > .next/cache/x; echo x > node_modules/a/.next/cache/x;;
  *"run test") test -f dist/main.js && echo x > dist/written-by-a-test;;
  *prune*|*focus*|*--production*) rm -r node_modules/dev;;
esac`)
		if exec.Command("touch", "-d", "@0", filepath.Join(bin, "x")).Run() != nil {
			tool(t, bin, "touch", `/usr/bin/touch -h -t 198001010000 "${@:4}"`) // As for PHP.
		}
		git := exec.Command("bash", "-c", `git init -q && git add -A && git -c user.name=x -c user.email=x@example.com -c commit.gpgsign=false commit -qm x && echo local > not-committed.js`)
		git.Dir, git.Env = dir, append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null")
		if out, err := git.CombinedOutput(); err != nil {
			t.Fatal(string(out))
		}
		if fail == "" {
			fail = "never"
		}
		cmd := exec.Command("bash", "-e", "-c", run)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"), "RAN="+bin+"/ran", "FAIL="+fail, "APP_DIR=.", "PACK="+pack, "BUILD_ENV=CI=true\n\nNEXT_PUBLIC_A=b c\n", "NODE_IMAGE=node", "GITHUB_WORKSPACE="+dir, "TMPDIR="+t.TempDir())
		out, err := cmd.CombinedOutput()
		if raw, e := os.ReadFile(bin + "/ran"); e == nil {
			ran = strings.Split(strings.TrimSpace(string(raw)), "\n")
		}
		if err != nil {
			return nil, ran, string(out), err
		}
		if env, _ := os.ReadFile(bin + "/ran.env"); string(env) != "CI=true\nNEXT_PUBLIC_A=b c\n" {
			t.Errorf("variables %q", env)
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
	project := func(change map[string]string) map[string]string {
		m := map[string]string{"package.json": `{"scripts":{"build":"x","test":"x"}}`, "package-lock.json": "{}", "src/main.ts": "x", "public/a.png": "x"}
		maps.Copy(m, change)
		maps.DeleteFunc(m, func(_, text string) bool { return text == "" })
		return m
	}
	const api = "dist\nnode_modules\npackage.json\n"
	for _, c := range []struct {
		name, pack  string
		files       map[string]string
		ran, packed []string
	}{
		{"npm", api, project(nil),
			[]string{"release npm ci --no-audit --no-fund", "release npm run build", "tests npm run test", "release npm prune --omit=dev --ignore-scripts --no-audit --no-fund"},
			[]string{"dist/main.js", "node_modules/a/.next/cache/x", "node_modules/a/x", "package.json"}},
		{"pnpm", api, project(map[string]string{"package-lock.json": "", "pnpm-lock.yaml": "x"}),
			[]string{"release pnpm install --frozen-lockfile", "release pnpm run build", "tests pnpm run test", "release pnpm prune --prod --ignore-scripts"},
			[]string{"dist/main.js", "node_modules/a/.next/cache/x", "node_modules/a/x", "package.json"}},
		{"yarn 1", api, project(map[string]string{"package-lock.json": "", "yarn.lock": "# yarn lockfile v1\n"}),
			[]string{"release yarn install --frozen-lockfile", "release yarn run build", "tests yarn run test", "release yarn install --production --frozen-lockfile --ignore-scripts"},
			[]string{"dist/main.js", "node_modules/a/.next/cache/x", "node_modules/a/x", "package.json"}},
		{"yarn 4", api, project(map[string]string{"package-lock.json": "", "yarn.lock": "__metadata:\n  version: 8\n"}),
			[]string{"release yarn install --immutable", "release yarn run build", "tests yarn run test", "release yarn workspaces focus --all --production"},
			[]string{"dist/main.js", "node_modules/a/.next/cache/x", "node_modules/a/x", "package.json"}},
		// The build of Next.js brings its own packages.
		{"next", ".next/standalone/\n.next/static\npublic\n", project(nil),
			[]string{"release npm ci --no-audit --no-fund", "release npm run build", "tests npm run test"},
			[]string{".next/BUILD_ID", ".next/static/a.css", "public/a.png", "server.js"}},
		{"the whole .next", ".next", project(map[string]string{"package.json": `{"scripts":{"build":"x","test":"echo \"Error: no test specified\" && exit 1"}}`}),
			[]string{"release npm ci --no-audit --no-fund", "release npm run build"},
			[]string{".next/standalone/.next/BUILD_ID", ".next/standalone/server.js", ".next/static/a.css"}},
		{"a bundle with Plug'n'Play", "dist", project(map[string]string{"package-lock.json": "", "yarn.lock": "__metadata:\n", ".pnp.cjs": "x"}),
			[]string{"release yarn install --immutable", "release yarn run build", "tests yarn run test"}, []string{"dist/main.js"}},
		{"nothing to build", "src\nnode_modules", project(map[string]string{"package.json": "{}"}),
			[]string{"release npm ci --no-audit --no-fund", "release npm prune --omit=dev --ignore-scripts --no-audit --no-fund"},
			[]string{"node_modules/a/x", "src/main.ts"}},
	} {
		names, ran, said, err := build(t, c.files, c.pack, "")
		if err != nil || !slices.Equal(names, c.packed) || !slices.Equal(ran, c.ran) {
			t.Errorf("%s: %v\n%q\n%q\n%s", c.name, err, names, ran, said)
		}
	}
	for _, c := range []struct {
		name, pack, fail string
		files            map[string]string
		says             string
		ran              int
	}{
		{"no package.json", api, "", map[string]string{"a.js": "x"}, "::error::The folder . has no package.json.", 0},
		{"no lock file", api, "", project(map[string]string{"package-lock.json": ""}), "::error::There is no lock file.", 0},
		{"two lock files", api, "", project(map[string]string{"yarn.lock": "x"}), "::error::There is more than one lock file:", 0},
		{"packages fail", api, "npm ci", project(nil), "", 1},
		{"the build fails", api, "run build", project(nil), "", 2},
		{"a test fails", api, "run test", project(nil), "", 3},
		{"a missing folder", "dist\nbuild", "", project(nil), "::error::The build has no build.", 3},
		{"Yarn without node_modules", "src\nnode_modules", "", project(map[string]string{"package.json": "{}", "package-lock.json": "", "yarn.lock": "__metadata:\n", ".pnp.cjs": "x"}), "nodeLinker: node-modules", 1},
		{"a folder outside", "dist\n../x", "", project(nil), "::error::PACK names ../x.", 3},
		{"a link that leaves the project", "dist\nout/", "", project(map[string]string{"out": "-> ../.."}), "::error::PACK names out/, a link that leaves", 3},
		{"a folder behind such a link", "out/bin", "", project(map[string]string{"out": "-> /usr"}), "::error::PACK names out/bin, a link that leaves", 3},
		{"no list", "\n", "", project(nil), "::error::PACK is empty.", 3},
	} {
		if _, ran, said, err := build(t, c.files, c.pack, c.fail); err == nil || !strings.Contains(said, c.says) || len(ran) != c.ran {
			t.Errorf("%s: %v %q\n%s", c.name, err, ran, said)
		}
	}
}
