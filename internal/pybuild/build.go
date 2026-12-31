// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

// Package pybuild reads a Python project with its packages. It runs nothing of
// it. What it finds fills in a form or explains why a site would not start, so
// it says nothing that it cannot see in the files.
package pybuild

import (
	"bytes"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/tree"
	"github.com/keelstead/keelstead/internal/wheel"
)

const maxText = 2 << 20

// Build is the project.
type Build struct {
	*tree.View
	packages map[string]bool // By their normal name.
	// Anywhere says that a variable can name more folders with modules, so a
	// module can be in any folder of the project.
	Anywhere bool
	// Writable are the writable folders. No variable can name one of these.
	Writable []string
}

func New(files fs.FS, list tree.List) *Build {
	b := &Build{View: tree.NewView(files, list), packages: map[string]bool{}}
	for _, e := range list.Entries {
		dir, name := path.Split(e.Path)
		if dir != site.PackagesFolder+"/" || e.Kind != tree.Folder {
			continue
		}
		if name, ok := strings.CutSuffix(name, ".dist-info"); ok {
			name, _, _ = strings.Cut(name, "-")
			b.packages[wheel.Normal(name)] = true
		}
	}
	return b
}

// Packages counts those in the folder of the packages.
func (b *Build) Packages() int { return len(b.packages) }

func (b *Build) text(name string) string { return string(b.Read(name, maxText)) }

// Folder is a writable folder that the settings name.
type Folder struct {
	Path string
	Kept bool
}

// Found is what the files suggest. Every field can be empty.
type Found struct {
	Framework string // Django, FastAPI or Flask.
	Start     []string
	Folders   []Folder
	// Collect is the command that copies the static files of Django, and Migrate
	// the one that changes the database.
	Collect, Migrate string
	// Path is a value for PYTHONPATH, if the code is in the folder src.
	Path string
	// AsksHosts says that the settings have a fixed list of the names that Django
	// answers for. Hosts is this list.
	Hosts     []string
	AsksHosts bool
	// Debug is the settings file that turns it on.
	Debug string
}

var (
	wantedLine = regexp.MustCompile(`(?m)^\s*requires-python\s*=\s*["']([^"'\n]+)["']`)
	exactLine  = regexp.MustCompile(`^(?:cpython-|python)?(3\.\d+)(?:\.\d+)?$`)
)

// Wanted chooses one of these exact versions of Python, the preferred one first.
// It is empty if the project says nothing or if none fits.
func Wanted(read func(name string) []byte, versions []string) string {
	for line := range strings.Lines(string(read(".python-version"))) {
		if m := exactLine.FindStringSubmatch(strings.TrimSpace(line)); m != nil {
			for _, v := range versions {
				if strings.HasPrefix(v, m[1]+".") {
					return v
				}
			}
		}
	}
	for _, name := range []string{"pyproject.toml", "uv.lock", "pylock.toml"} {
		if m := wantedLine.FindSubmatch(read(name)); m != nil {
			for _, v := range versions {
				if wheel.Fits(string(m[1]), v) {
					return v
				}
			}
			return ""
		}
	}
	return ""
}

// Look reads the project.
func (b *Build) Look() (f Found) {
	switch {
	case b.Has("manage.py") && b.packages["django"]:
		f.Framework = "Django"
		b.django(&f)
	case b.packages["fastapi"] && !(b.packages["flask"] && b.onlyFlask()):
		f.Framework = "FastAPI"
		if module, name := b.application(fastAPI); module != "" && b.packages["uvicorn"] {
			f.Start = []string{"uvicorn", module + ":" + name}
			f.Path = b.sourceFolder(module)
		}
	case b.packages["flask"]:
		f.Framework = "Flask"
		module, name := b.application(flask)
		if module == "" {
			if module, _ = b.application(factory); module != "" {
				name = "create_app()"
			}
		}
		if module != "" && b.packages["gunicorn"] {
			f.Start = gunicorn(module + ":" + name)
			f.Path = b.sourceFolder(module)
		}
	}
	return f
}

// gunicorn has one process by default, so one slow page would stop all others.
func gunicorn(app string) []string { return []string{"gunicorn", app, "--workers", "2"} }

// onlyFlask decides for a project with both packages. Another package can bring
// the one that the project does not use.
func (b *Build) onlyFlask() bool {
	if module, _ := b.application(fastAPI); module != "" {
		return false
	}
	module, _ := b.application(flask)
	return module != ""
}

var (
	fastAPI = regexp.MustCompile(`(?m)^([A-Za-z_]\w*)\s*(?::[^=\n]+)?=\s*(?:fastapi\.)?FastAPI\(`)
	flask   = regexp.MustCompile(`(?m)^([A-Za-z_]\w*)\s*(?::[^=\n]+)?=\s*(?:flask\.)?Flask\(`)
	factory = regexp.MustCompile(`(?m)^def (create_app)\(\s*\)`)
	plain   = regexp.MustCompile(`^[A-Za-z_]\w*$`)
)

// application looks in the usual files for the line that makes the application.
// It returns the module, such as shop.main, and the name in it.
func (b *Build) application(line *regexp.Regexp) (module, name string) {
	usual := []string{"main", "app", "application", "server", "api", "wsgi", "asgi", "run", "__init__"}
	var dirs, nested []string
	for _, e := range b.List.Entries {
		if e.Kind != tree.Folder {
			continue
		}
		switch parent, base := path.Split(e.Path); {
		case !plain.MatchString(base) || base == "tests" || base == site.PackagesFolder || e.Path == "src":
		case parent == "":
			dirs = append(dirs, e.Path)
		case parent == "src/":
			nested = append(nested, e.Path)
		}
	}
	for _, dir := range slices.Concat([]string{""}, dirs, []string{"src"}, nested) {
		for _, u := range usual {
			at := path.Join(dir, u+".py")
			m := line.FindStringSubmatch(b.text(at))
			if m == nil {
				continue
			}
			at = strings.TrimPrefix(strings.TrimSuffix(at, ".py"), "src/")
			at = strings.ReplaceAll(strings.TrimSuffix(at, "/__init__"), "/", ".")
			if at != "__init__" {
				return at, m[1]
			}
		}
	}
	return "", ""
}

// sourceFolder is the value of PYTHONPATH that this module needs, if any.
func (b *Build) sourceFolder(module string) string {
	at := strings.ReplaceAll(module, ".", "/")
	if !b.module(at) && b.module("src/"+at) {
		return site.ProjectFolder + "/src"
	}
	return ""
}

// module reports a module or a folder with modules by its path.
func (b *Build) module(at string) bool {
	return b.Has(at+".py") || b.HasFolder(at) || b.Has(at+".so") || b.Has(at+".abi3.so")
}

var (
	settingsName = regexp.MustCompile(`DJANGO_SETTINGS_MODULE["']\s*,\s*["']([A-Za-z_][\w.]*)["']`)
	starImport   = regexp.MustCompile(`(?m)^from\s+(\.*[\w.]*)\s+import\s+\*`)
	debugOn      = regexp.MustCompile(`(?m)^DEBUG\s*(?::[^=\n]+)?=\s*(.*)$`)
	hostsLine    = regexp.MustCompile(`(?ms)^ALLOWED_HOSTS\s*(?::[^=\n]+)?=\s*(.*?)(?:^\S|\z)`)
	quoted       = regexp.MustCompile(`["']([^"'\n]*)["']`)
	elsewhere    = regexp.MustCompile(`environ|getenv|\benv\b|\bconfig\b|decouple|\*`)
)

func (b *Build) django(f *Found) {
	m := settingsName.FindStringSubmatch(b.text("manage.py"))
	if m == nil {
		return
	}
	f.Migrate = "python manage.py migrate --noinput"
	// The file for the server is beside the settings or above them.
	for dir := path.Dir(strings.ReplaceAll(m[1], ".", "/")); dir != "."; dir = path.Dir(dir) {
		name := strings.ReplaceAll(dir, "/", ".")
		if b.Has(dir+"/wsgi.py") && b.packages["gunicorn"] {
			f.Start = gunicorn(name + ".wsgi")
		} else if b.Has(dir+"/asgi.py") && b.packages["uvicorn"] {
			f.Start = []string{"uvicorn", name + ".asgi:application"}
		}
		if f.Start != nil {
			break
		}
	}
	type part struct{ file, text string }
	var parts []part
	seen := map[string]bool{}
	var read func(module string)
	read = func(module string) {
		at := strings.ReplaceAll(module, ".", "/")
		file, ok := b.File(at + ".py")
		if !ok {
			if file, ok = b.File(at + "/__init__.py"); ok {
				at += "/__init__"
			}
		}
		if !ok || seen[file] || len(seen) > 20 {
			return
		}
		seen[file] = true
		text := b.text(file)
		for _, m := range starImport.FindAllStringSubmatch(text, -1) {
			from := strings.TrimLeft(m[1], ".")
			if up := len(m[1]) - len(from); up > 0 {
				dir := at
				for range up {
					dir = path.Dir(dir)
				}
				from = strings.Trim(strings.ReplaceAll(dir, "/", ".")+"."+from, ".")
			}
			read(from)
		}
		parts = append(parts, part{file, text})
	}
	read(m[1])
	// Later files win over those that they import.
	f.AsksHosts = true
	for _, p := range parts {
		if all := debugOn.FindAllStringSubmatch(p.text, -1); all != nil {
			f.Debug = ""
			value, _, _ := strings.Cut(all[len(all)-1][1], "#")
			if strings.TrimSpace(value) == "True" {
				f.Debug = p.file
			}
		}
		if all := hostsLine.FindAllStringSubmatch(p.text, -1); all != nil {
			value := all[len(all)-1][1]
			f.Hosts, f.AsksHosts = nil, !elsewhere.MatchString(value)
			for _, m := range quoted.FindAllStringSubmatch(value, -1) {
				if f.AsksHosts {
					f.Hosts = append(f.Hosts, m[1])
				}
			}
		}
		if at := rootOf(p.text, "STATIC_ROOT"); at != "" {
			f.Folders = with(f.Folders, Folder{at, false})
			f.Collect = "python manage.py collectstatic --noinput"
		}
		if at := rootOf(p.text, "MEDIA_ROOT"); at != "" {
			f.Folders = with(f.Folders, Folder{at, true})
		}
	}
}

// with replaces the folder of the same kind.
func with(all []Folder, f Folder) []Folder {
	all = slices.DeleteFunc(all, func(o Folder) bool { return o.Kept == f.Kept || o.Path == f.Path })
	return append(all, f)
}

var (
	insideBase = regexp.MustCompile(`^(?:str\()?\(?BASE_DIR((?:\s*/\s*["'][\w./-]+["'])+)\)?\)?$`)
	joinedBase = regexp.MustCompile(`^os\.path\.join\(\s*BASE_DIR((?:\s*,\s*["'][\w./-]+["'])+)\s*,?\s*\)$`)
	fullPath   = regexp.MustCompile(`^["']/app/([\w./-]+)["']$`)
)

// rootOf reads the usual ways to write a folder of the project.
func rootOf(text, name string) string {
	value := ""
	for line := range strings.Lines(text) {
		if rest, ok := strings.CutPrefix(line, name); ok {
			if before, after, ok := strings.Cut(rest, "="); ok && (strings.TrimSpace(before) == "" || strings.HasPrefix(before, ":")) {
				value, _, _ = strings.Cut(after, " #")
				value = strings.TrimSpace(value)
			}
		}
	}
	var at string
	if m := fullPath.FindStringSubmatch(value); m != nil {
		at = m[1]
	} else {
		m := insideBase.FindStringSubmatch(value)
		if m == nil {
			m = joinedBase.FindStringSubmatch(value)
		}
		if m == nil {
			return ""
		}
		for _, q := range quoted.FindAllStringSubmatch(m[1], -1) {
			at = path.Join(at, q[1])
		}
	}
	if at = path.Clean(at); site.ValidFolder(at) != nil {
		return ""
	}
	return at
}

// Databases names the files of SQLite in the project that are outside the
// writable folders.
func (b *Build) Databases(folders []string) (names []string) {
	for _, e := range b.List.Entries {
		switch path.Ext(e.Path) {
		case ".sqlite3", ".sqlite", ".db":
		default:
			continue
		}
		if e.Kind != "" || inside(e.Path, append([]string{site.PackagesFolder}, folders...)) {
			continue
		}
		if f, err := b.Files.Open(e.Path); err == nil {
			head := make([]byte, 16)
			n, _ := f.Read(head)
			f.Close()
			if e.Bytes == 0 || bytes.Equal(head[:n], []byte("SQLite format 3\x00")) {
				names = append(names, e.Path)
			}
		}
	}
	return names
}

func inside(name string, folders []string) bool {
	return slices.ContainsFunc(folders, func(f string) bool { return strings.HasPrefix(name, f+"/") })
}

// Writes names files in writable folders that Python could load as code. Each
// new version starts with them, and the site can change them.
func (b *Build) Writes(folders []string) (names []string) {
	for _, e := range b.List.Entries {
		if e.Kind == "" && inside(e.Path, folders) && slices.Contains([]string{".py", ".pyc", ".pth", ".so"}, path.Ext(e.Path)) {
			names = append(names, e.Path)
		}
	}
	return names
}

// Find returns the real path of what a start command names, or an empty text.
// Python looks for a module in the folder of the program and among the packages.
func (b *Build) Find(l site.Loaded) string {
	if l.Folder {
		if real, err := b.Resolve(l.Path, nil); err == nil && b.HasFolder(l.Path) {
			return real
		}
		return ""
	}
	if !l.Dotted {
		real, ok := b.File(l.Path)
		if !ok {
			return ""
		}
		return real
	}
	at := strings.ReplaceAll(l.Name, ".", "/")
	for _, at := range []string{l.Path, at, "src/" + at, site.PackagesFolder + "/" + at} {
		for _, name := range []string{at + ".py", at + "/__init__.py", at + ".abi3.so", at + ".so"} {
			if real, ok := b.File(name); ok {
				return real
			}
		}
		if b.HasFolder(at) {
			real, _ := b.Resolve(at, nil)
			return real
		}
	}
	if b.Anywhere {
		for _, e := range b.List.Entries {
			if e.Kind == "" && !inside(e.Path, append([]string{site.PackagesFolder}, b.Writable...)) && (strings.HasSuffix(e.Path, "/"+at+".py") || strings.HasSuffix(e.Path, "/"+at+"/__init__.py")) {
				return e.Path
			}
		}
	}
	return ""
}

// Program reports whether a program that a command names without a folder is
// there: Python itself, or one of a package.
func (b *Build) Program(name string) bool {
	return !strings.Contains(name, "/") && (ownPython.MatchString(name) || b.Has(site.PackagesFolder+"/bin/"+name))
}

var ownPython = regexp.MustCompile(`^python(3(\.\d+)?)?$`)
