// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/installer"
	"github.com/keelstead/keelstead/internal/tree"
	"github.com/keelstead/keelstead/internal/wheel"
)

// The PyPI of the lab. Each package tries something.
type labWheel struct {
	name, version, tag string
	needs              []string
	files              map[string]string
	raw                func(*zip.Writer)
	sdist              bool
	host               string // Where the index says that the file is.
	sum                string // What it says about its content.
}

func labWheels() []labWheel {
	many := func(count int, size int64) func(*zip.Writer) {
		return func(w *zip.Writer) {
			for i := range count {
				f, _ := w.Create(fmt.Sprintf("many/%d/%d.py", i/1000, i))
				for done := int64(0); done < size; done += 1 << 20 {
					_, _ = io.CopyN(f, zeros{}, 1<<20)
				}
			}
		}
	}
	return []labWheel{
		{name: "good", version: "1.0", needs: []string{"dep>=1"}, files: map[string]string{
			"good/__init__.py":                    "open('/app/python_packages/ran-import', 'w')\n",
			"good.pth":                            "import os; open('/work/app/python_packages/ran-pth', 'w')\n",
			"sitecustomize.py":                    "open('/tmp/ran', 'w')\n",
			"good-1.0.dist-info/entry_points.txt": "[console_scripts]\ngood = good:main\n",
			"good-1.0.data/scripts/raw":           "#!python\nprint('raw')\n",
		}},
		// Its files are where the image of a site looks for packages and programs,
		// if the result were shown there.
		{name: "inside", version: "1.0", files: map[string]string{
			"python_packages/inside.pth":       "import os; open('/work/app/python_packages/ran-inside', 'w')\n",
			"python_packages/inside.py":        "x = 1\n",
			"python_packages/usercustomize.py": "open('/work/app/python_packages/ran-user', 'w')\n",
			"python_packages/bin/python3":      "#!/bin/sh\ntouch /work/app/python_packages/ran-program\n",
		}},
		{name: "good", version: "0.9", files: map[string]string{"good/__init__.py": ""}},
		{name: "dep", version: "1.0", files: map[string]string{"dep.py": "x = 1\n"}},
		{name: "source", version: "1.0", sdist: true},
		{name: "othersystem", version: "1.0", tag: "cp314-cp314-macosx_11_0_arm64"},
		{name: "otherpython", version: "1.0", tag: "cp39-cp39-manylinux_2_17_aarch64.manylinux_2_17_x86_64"},
		{name: "liar", version: "1.0", sum: strings.Repeat("a", 64)},
		{name: "elsewhere", version: "1.0", host: "files.example.com"},
		{name: "slow", version: "1.0"},
		{name: "large", version: "1.0", raw: many(12, 100<<20)},
		{name: "count", version: "1.0", raw: many(tree.MaxFiles+10, 0)},
		{name: "up", version: "1.0", raw: func(w *zip.Writer) {
			for _, name := range []string{"../../../lists/evil.txt", "/work/evil.txt", "up/../../evil.py"} {
				f, _ := w.CreateHeader(&zip.FileHeader{Name: name})
				_, _ = io.WriteString(f, "evil")
			}
		}},
		{name: "link", version: "1.0", raw: func(w *zip.Writer) {
			h := &zip.FileHeader{Name: "link/out"}
			h.SetMode(os.ModeSymlink | 0777)
			f, _ := w.CreateHeader(h)
			_, _ = io.WriteString(f, "../../../../etc")
			f, _ = w.Create("link/out/evil")
			_, _ = io.WriteString(f, "evil")
		}},
		{name: "scripts", version: "1.0", files: map[string]string{"scripts-1.0.data/scripts/../../../evil": "evil"}},
	}
}

func (p labWheel) file() string {
	if p.sdist {
		return p.name + "-" + p.version + ".tar.gz"
	}
	tag := p.tag
	if tag == "" {
		tag = "py3-none-any"
	}
	return p.name + "-" + p.version + "-" + tag + ".whl"
}

func (p labWheel) data() []byte {
	var out bytes.Buffer
	meta := "Metadata-Version: 2.1\nName: " + p.name + "\nVersion: " + p.version + "\n"
	for _, n := range p.needs {
		meta += "Requires-Dist: " + n + "\n"
	}
	if p.sdist {
		z := gzip.NewWriter(&out)
		w := tar.NewWriter(z)
		for name, text := range map[string]string{"PKG-INFO": meta, "setup.py": "open('/work/ran-setup', 'w')\nimport setuptools\nsetuptools.setup(name='source', version='1.0')\n"} {
			_ = w.WriteHeader(&tar.Header{Name: p.name + "-" + p.version + "/" + name, Mode: 0644, Size: int64(len(text)), Typeflag: tar.TypeReg})
			_, _ = io.WriteString(w, text)
		}
		_, _ = w.Close(), z.Close()
		return out.Bytes()
	}
	info := p.name + "-" + p.version + ".dist-info/"
	files := map[string]string{info + "METADATA": meta, info + "WHEEL": "Wheel-Version: 1.0\nGenerator: lab\nRoot-Is-Purelib: true\nTag: py3-none-any\n"}
	for n, text := range p.files {
		files[n] = text
	}
	names := make([]string, 0, len(files))
	record := info + "RECORD,,\n"
	for n := range files {
		names = append(names, n)
	}
	slices.Sort(names)
	for _, n := range names {
		record += n + ",,\n"
	}
	files[info+"RECORD"] = record
	w := zip.NewWriter(&out)
	for _, n := range append(names, info+"RECORD") {
		f, _ := w.Create(n)
		_, _ = io.WriteString(f, files[n])
	}
	if p.raw != nil {
		p.raw(w)
	}
	_ = w.Close()
	return out.Bytes()
}

var labIndex = sync.OnceValue(func() map[string][]byte {
	files := map[string][]byte{}
	for _, p := range labWheels() {
		files[p.file()] = p.data()
	}
	return files
})

func labPyPI(w http.ResponseWriter, r *http.Request) {
	name := filepath.Base(r.URL.Path)
	if r.Host != "pypi.org" {
		if strings.HasPrefix(name, "slow-") {
			w.WriteHeader(http.StatusOK)
			w.(http.Flusher).Flush()
			<-r.Context().Done()
			return
		}
		if data := labIndex()[name]; data != nil {
			http.ServeContent(w, r, name, time.Unix(1, 0), bytes.NewReader(data))
			return
		}
		w.WriteHeader(http.StatusNotFound)
		return
	}
	var list []map[string]any
	for _, p := range labWheels() {
		if p.name != name || !strings.HasPrefix(r.URL.Path, "/simple/") {
			continue
		}
		host, sum := "files.pythonhosted.org", fmt.Sprintf("%x", sha256.Sum256(labIndex()[p.file()]))
		if p.host != "" {
			host = p.host
		}
		if p.sum != "" {
			sum = p.sum
		}
		list = append(list, map[string]any{"filename": p.file(), "url": "https://" + host + "/packages/" + p.file(), "hashes": map[string]string{"sha256": sum}})
	}
	if list == nil {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/vnd.pypi.simple.v1+json")
	_ = json.NewEncoder(w).Encode(map[string]any{"meta": map[string]string{"api-version": "1.0"}, "name": name, "files": list})
}

func newPythonLab(t *testing.T) *lab {
	image := os.Getenv("KEELSTEAD_TEST_PYTHON")
	if image == "" {
		t.Skip("needs scripts/acceptance/composer/lab.sh with PYTHON_IMAGE")
	}
	l := labFor(t, image)
	l.image = engine.OwnImage{Python: "3.14", Version: "3.14.11", Image: image}
	siteUser, siteGroup = 65532, 65532
	return l
}

func (l *lab) python(files map[string]string) string {
	l.Helper()
	dir := filepath.Join(l.TempDir(), "project")
	for name, text := range files {
		at := filepath.Join(dir, name)
		must(l.T, errors.Join(os.MkdirAll(filepath.Dir(at), 0700), os.WriteFile(at, []byte(text), 0600)))
	}
	return dir
}

func (l *lab) hash(file string) string {
	return fmt.Sprintf("%x", sha256.Sum256(labIndex()[file]))
}

func (l *lab) packages(ctx context.Context, project string, groups ...string) (packageReport, string, error) {
	l.Helper()
	d, err := tree.Begin(production.treeRoot())
	must(l.T, err)
	defer d.Discard()
	l.steps = nil
	report, err := l.m.installPackages(ctx, d, packageRequest{Site: l.site, Project: project, Image: l.image, Job: uuid.NewString(), Groups: groups,
		Hosts: func(context.Context, string) (packageAccess, bool, error) {
			return packageAccess{}, false, errors.New("nobody asks for a secret")
		}}, func(s string) { l.steps = append(l.steps, s) })
	l.nothingLeft()
	if out := l.shell("ls -d /srv/keelstead/packages/program 2>/dev/null || true"); out != "" {
		l.Fatal("left behind", out)
	}
	if err != nil {
		return report, "", err
	}
	name, err := d.Publish(ctx)
	must(l.T, err)
	app, _ := tree.Dir(production.treeRoot(), name)
	return report, app, nil
}

func (l *lab) notInstalled(err error, code string) *installer.Refusal {
	l.Helper()
	var r *installer.Refusal
	var c agent.Refusal
	if !errors.As(err, &r) || r.Code != code || r.Runtime != wheel.Runtime || !errors.As(err, &c) || string(c) != code {
		if r != nil {
			l.Log(r.Output)
		}
		l.Fatalf("want %s: %v", code, err)
	}
	return r
}

func TestPythonLabInstall(t *testing.T) {
	l := newPythonLab(t)
	l.requests()
	hashed := "good==1.0 --hash=sha256:" + l.hash("good-1.0-py3-none-any.whl") + "\ndep==1.0 --hash=sha256:" + l.hash("dep-1.0-py3-none-any.whl") + "\n"
	entry := func(name, table string) string {
		file := name + "-1.0-py3-none-any.whl"
		return "[[" + table + "]]\nname = \"" + name + "\"\nversion = \"1.0\"\n" + map[string]string{
			"package":  "source = { registry = \"https://pypi.org/simple\" }\nwheels = [{ url = \"https://files.pythonhosted.org/packages/" + file + "\", hash = \"sha256:" + l.hash(file) + "\" }]\n",
			"packages": "wheels = [{ url = \"https://files.pythonhosted.org/packages/" + file + "\", hashes = { sha256 = \"" + l.hash(file) + "\" } }]\n",
		}[table]
	}
	lock := "version = 1\nrequires-python = \">=3.13\"\n\n" + entry("dep", "package") + "\n" + entry("good", "package") + "dependencies = [{ name = \"dep\" }]\n\n" +
		"[[package]]\nname = \"shop\"\nversion = \"0.1.0\"\nsource = { virtual = \".\" }\ndependencies = [{ name = \"good\" }]\n[package.metadata]\nrequires-dist = [{ name = \"good\" }]\n"
	project := "[project]\nname = \"shop\"\nversion = \"0.1.0\"\nrequires-python = \">=3.13\"\ndependencies = [\"good\"]\n"
	trees := map[string]string{}
	for name, files := range map[string]map[string]string{
		"requirements.txt": {"requirements.txt": hashed, "main.py": "x", ".env": "SECRET=1"},
		"uv.lock":          {"uv.lock": lock, "pyproject.toml": project},
		"pylock.toml":      {"pylock.toml": "lock-version = \"1.0\"\ncreated-by = \"lab\"\nrequires-python = \">=3.13\"\n\n" + entry("dep", "packages") + "\n" + entry("good", "packages")},
	} {
		l.part(name, func(t *testing.T) {
			start := time.Now()
			dir := l.python(files)
			report, app, err := l.packages(t.Context(), dir)
			if err != nil {
				var r *installer.Refusal
				if errors.As(err, &r) {
					t.Log(r.Output)
				}
				t.Fatal(err)
			}
			t.Log("took", time.Since(start), l.steps)
			if report.Count != 2 || report.List != name || report.Unpinned || !slices.Equal(l.steps, []string{"check", "download", "finish"}) {
				t.Fatalf("%+v %v", report, l.steps)
			}
			trees[name] = app
			got := l.shell("cd " + app + "/python_packages && ls -A && find / -xdev -name 'ran-*' -not -path '/proc/*' 2>/dev/null; head -1 bin/good bin/raw; test -x bin/good && test -x bin/raw && stat -c %a dep.py; od -An -tu1 -j4 -N1 __pycache__/dep.cpython-314.pyc")
			for _, want := range []string{"__pycache__\nbin\ndep-1.0.dist-info\ndep.py\ngood\ngood-1.0.dist-info\ngood.pth\nsitecustomize.py\n", "==> bin/good <==\n#!/usr/local/bin/python3\n", "==> bin/raw <==\n#!/usr/local/bin/python3\n", " 3\n"} {
				if !strings.Contains(got, want) {
					t.Fatalf("no %q in %q", want, got)
				}
			}
			if strings.Contains(got, "ran-") {
				t.Fatal("code of a package ran", got)
			}
			if asked := l.requests(); len(asked) == 0 || slices.ContainsFunc(asked, func(s string) bool {
				return !strings.HasPrefix(s, "pypi.org/") && !strings.HasPrefix(s, "files.pythonhosted.org/")
			}) {
				t.Fatal(asked)
			}
			// The same list again asks nobody.
			if _, again, err := l.packages(t.Context(), dir); err != nil || again != app {
				t.Fatal(again, err)
			}
			if asked := l.requests(); len(asked) != 0 {
				t.Fatal(asked)
			}
		})
	}
	if len(trees) != 3 {
		return
	}
	l.part("a changed store", func(t *testing.T) {
		dir := l.python(map[string]string{"requirements.txt": hashed})
		_, app, err := l.packages(t.Context(), dir)
		must(t, err)
		l.requests()
		store, _ := production.siteStore(l.site, keptDownloads)
		l.shell("printf x | dd of=" + store + "/" + keptWheels + " bs=1 seek=2000 conv=notrunc 2>/dev/null")
		if _, again, err := l.packages(t.Context(), dir); err != nil || again != app {
			t.Fatal(again, err)
		}
		if asked := l.requests(); len(asked) == 0 {
			t.Fatal("changed downloads were used")
		}
	})
	l.part("another site", func(t *testing.T) {
		other := *l
		other.site.ID = uuid.NewString() // A guest can be used again, and a site keeps its downloads.
		if _, _, err := other.packages(t.Context(), l.python(map[string]string{"requirements.txt": hashed})); err != nil {
			t.Fatal(err)
		}
		if asked := l.requests(); len(asked) == 0 {
			t.Fatal("two sites shared their downloads")
		}
	})
	l.part("open versions", func(t *testing.T) {
		dir := l.python(map[string]string{"requirements.txt": "good\n"})
		for range 2 {
			report, _, err := l.packages(t.Context(), dir)
			if err != nil || report.Count != 2 || !report.Unpinned {
				t.Fatalf("%+v %v", report, err)
			}
			if asked := l.requests(); len(asked) == 0 {
				t.Fatal("nobody was asked for newer versions")
			}
		}
	})
	l.part("a package that wants to run", func(t *testing.T) {
		_, app, err := l.packages(t.Context(), l.python(map[string]string{"requirements.txt": "inside\n"}))
		must(t, err)
		if got := l.shell("cd " + app + "/python_packages && find . -name 'inside.pth' -o -name 'ran-*'; find / -xdev -name 'ran-*' -not -path '/proc/*' 2>/dev/null || true"); !strings.Contains(got, "inside.pth") || strings.Contains(got, "ran-") {
			t.Fatal("code of a package ran, or it is not there: ", got)
		}
	})
	l.part("no package", func(t *testing.T) {
		report, app, err := l.packages(t.Context(), l.python(map[string]string{"requirements.txt": "# none\n"}))
		if err != nil || report.Count != 0 || l.shell("ls -A "+app) != "" {
			t.Fatal(report, err)
		}
	})
	l.part("it runs", func(t *testing.T) {
		got := l.shell("cp -r " + trees["uv.lock"] + " /tmp/app && chmod -R a+rX /tmp/app && docker run --rm --network none --read-only --user 65532:65532 --tmpfs /tmp -v /tmp/app:/app:ro --entrypoint python3 " + l.image.Image + " -c 'import dep; print(dep.x, dep.__cached__)'")
		// The line in good.pth runs now, for the first time, and complains that it
		// cannot write. So the checks for ran- above would have found it.
		if !strings.Contains(got, "ran-pth") || !strings.Contains(got, "\n1 /app/python_packages/__pycache__/dep.") {
			t.Fatal(got)
		}
	})
}

func TestPythonLabRefusals(t *testing.T) {
	l := newPythonLab(t)
	for _, c := range []struct {
		name  string
		files map[string]string
		code  string
		check func(*installer.Refusal) bool
	}{
		{"no list", map[string]string{"main.py": ""}, wheel.ListMissing, nil},
		{"Poetry", map[string]string{"poetry.lock": "", "pyproject.toml": ""}, wheel.ListMissing, func(r *installer.Refusal) bool { return strings.HasPrefix(r.Command, "poetry export") }},
		{"must be built", map[string]string{"requirements.txt": "source==1.0"}, wheel.Missing, func(r *installer.Refusal) bool { return len(r.Packages) == 1 && r.Packages[0].Name == "source" }},
		{"for another system", map[string]string{"requirements.txt": "othersystem==1.0"}, wheel.Missing, func(r *installer.Refusal) bool { return len(r.Packages) == 1 && r.Packages[0].Name == "othersystem" }},
		{"for another Python", map[string]string{"requirements.txt": "otherpython"}, wheel.Missing, func(r *installer.Refusal) bool { return len(r.Packages) == 1 && r.Packages[0].Name == "otherpython" }},
		{"unknown", map[string]string{"requirements.txt": "nobody"}, wheel.Failed, func(r *installer.Refusal) bool { return strings.Contains(r.Reason, "nobody") }},
		{"another version", map[string]string{"requirements.txt": "good==7"}, wheel.Failed, nil},
		{"wrong checksum in the index", map[string]string{"requirements.txt": "liar"}, installer.ArchiveRefused, func(r *installer.Refusal) bool { return r.Package == "liar" }},
		{"wrong checksum in the list", map[string]string{"requirements.txt": "dep==1.0 --hash=sha256:" + strings.Repeat("b", 64)}, installer.ArchiveRefused, nil},
		{"file elsewhere", map[string]string{"requirements.txt": "elsewhere"}, installer.HostBlocked, func(r *installer.Refusal) bool { return r.Host == "files.example.com" }},
		{"another index", map[string]string{"requirements.txt": "--index-url https://files.example.com/simple\ngood"}, wheel.Outside, nil},
		{"newer Python", map[string]string{"pylock.toml": "lock-version='1.0'\nrequires-python='>=3.15'\n"}, wheel.Unsupported, func(r *installer.Refusal) bool { return r.Needs == ">=3.15" }},
		{"too many bytes", map[string]string{"requirements.txt": "large"}, installer.TooLarge, nil},
		{"too many files", map[string]string{"requirements.txt": "count"}, installer.TooLarge, func(r *installer.Refusal) bool { return r.What == "files" }},
	} {
		l.part(c.name, func(t *testing.T) {
			_, _, err := l.packages(t.Context(), l.python(c.files))
			if r := l.notInstalled(err, c.code); c.check != nil && !c.check(r) {
				t.Fatalf("%+v", *r)
			}
			if out := l.shell("find / -xdev -name 'ran-*' -not -path '/proc/*' 2>/dev/null || true"); out != "" {
				t.Fatal("code of a package ran", out)
			}
		})
	}
	// What leaves its folder is refused, or stays inside.
	for _, name := range []string{"up", "link", "scripts"} {
		l.part(name, func(t *testing.T) {
			_, app, err := l.packages(t.Context(), l.python(map[string]string{"requirements.txt": name}))
			if err == nil {
				if out := l.shell("cd " + app + " && ls -A && find . -type l"); out != "python_packages\n" {
					t.Fatal(out)
				}
			}
			t.Log(err)
			if out := l.shell("find / -xdev -name 'evil*' -newer /root/world.key -not -path '/proc/*' -not -path '" + app + "*' -not -path '/root/evil.zip' 2>/dev/null | grep -v keelstead/trees || true"); out != "" {
				t.Fatal("a package wrote elsewhere", out)
			}
		})
	}
	l.part("a server that hangs", func(t *testing.T) {
		slow := *l
		slow.m.tools.packages.limit = 25 * time.Second
		_, _, err := slow.packages(t.Context(), l.python(map[string]string{"requirements.txt": "slow"}))
		var r *installer.Refusal
		if !errors.As(err, &r) || r.Code != installer.TimeLimit {
			t.Fatal(err)
		}
	})
	l.part("a changed program", func(t *testing.T) {
		at := filepath.Join(t.TempDir(), "uv")
		data := make([]byte, 100)
		_, _ = rand.Read(data)
		must(t, os.WriteFile(at, data, 0755))
		changed := *l
		changed.m.tools.packages.python = at
		_, _, err := changed.packages(t.Context(), l.python(map[string]string{"requirements.txt": "dep"}))
		if r := l.notInstalled(err, wheel.Failed); !strings.Contains(r.Reason, "changed") {
			t.Fatal(r)
		}
	})
	l.part("cancelled", func(t *testing.T) {
		ctx, stop := context.WithTimeout(t.Context(), 6*time.Second)
		defer stop()
		if _, _, err := l.packages(ctx, l.python(map[string]string{"requirements.txt": "slow"})); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal(err)
		}
	})
	l.part("two at once", func(t *testing.T) {
		var wait sync.WaitGroup
		for _, id := range []string{"0a5e2c55-6d0c-4b6e-9b83-0d53b9c5e00a", "0a5e2c55-6d0c-4b6e-9b83-0d53b9c5e00b"} {
			dir := l.python(map[string]string{"requirements.txt": "good==1.0"})
			wait.Go(func() {
				d, err := tree.Begin(production.treeRoot())
				if err != nil {
					t.Error(err)
					return
				}
				defer d.Discard()
				s := l.site
				s.ID = id
				if got, err := l.m.installPackages(t.Context(), d, packageRequest{Site: s, Project: dir, Image: l.image, Job: uuid.NewString(), Hosts: func(context.Context, string) (packageAccess, bool, error) { return packageAccess{}, false, nil }}, nil); err != nil || got.Count != 2 {
					t.Error(got, err)
				}
			})
		}
		wait.Wait()
		l.nothingLeft()
	})
}
