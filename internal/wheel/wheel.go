// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

// Package wheel knows uv, which installs the packages of Python projects: its
// commands, the lists that it reads, and what its errors mean. Only finished
// packages, called wheels, are installed. So no code of a package runs. It
// starts nothing itself.
package wheel

import (
	_ "embed"
	"encoding/json"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/keelstead/keelstead/internal/installer"
)

// Runtime is what an installer.Refusal says about this installer.
const Runtime = "Python"

// Codes of a Refusal that only Python has.
const (
	ListMissing = "package_list_missing"
	Missing     = "wheel_missing"
	Outside     = "outside_pypi"
	Unsupported = "python_required"
	Failed      = "packages_failed"
)

//go:embed program.json
var programFile []byte

// Pinned is the one uv of this release for one processor. Program is the
// checksum of the file inside the archive.
type Pinned struct {
	Address string `json:"address"`
	SHA256  string `json:"sha256"`
	Program string `json:"program"`
}

var program = func() (p struct {
	Version string `json:"version"`
	AMD64   Pinned `json:"amd64"`
	ARM64   Pinned `json:"arm64"`
}) {
	if err := json.Unmarshal(programFile, &p); err != nil {
		panic(err)
	}
	return p
}()

// Version is that of uv.
var Version = program.Version

// Program is empty for a processor that Keelstead does not support.
func Program(arch string) Pinned {
	switch arch {
	case "amd64":
		return program.AMD64
	case "arm64":
		return program.ARM64
	}
	return Pinned{}
}

// Hosts are the only ones that packages come from.
var Hosts = []string{"pypi.org", "files.pythonhosted.org"}

// Lists are the files that can name the packages, the best one first.
var Lists = []string{"uv.lock", "pylock.toml", "requirements.txt"}

// List chooses the one that counts. Has reports a file at the top of the
// project.
func List(has func(string) bool) (string, *installer.Refusal) {
	for _, name := range Lists {
		if has(name) && (name != "uv.lock" || has("pyproject.toml")) {
			return name, nil
		}
	}
	r := &installer.Refusal{Code: ListMissing}
	switch {
	case has("poetry.lock"):
		r.Command = "poetry export -f requirements.txt -o requirements.txt"
	case has("Pipfile.lock"):
		r.Command = "pipenv requirements > requirements.txt"
	case has("pyproject.toml"):
		r.Command = "uv lock"
	}
	return "", r
}

// Reads reports a file that this list can need. Nothing else of the project
// goes into the container that reads it.
func Reads(list, name string) bool {
	switch list {
	case "uv.lock": // With the parts of a workspace.
		return name == list || path.Base(name) == "pyproject.toml"
	case "requirements.txt": // It can name others.
		return path.Ext(name) == ".txt" || path.Ext(name) == ".in"
	}
	return name == list
}

//go:embed list.py
var reader string

// Reader is the command that turns a list into a flat one, in the file to.
func Reader(uv, kind, to string, groups []string) []string {
	return append([]string{"python3", "-I", "-S", "-c", reader, kind, uv, to}, groups...)
}

// Answer is what it writes.
type Answer struct {
	// List and Constraints have one requirement on each line.
	List        string   `json:"list"`
	Constraints string   `json:"constraints"`
	Pinned      []string `json:"pinned"`
	Outside     []string `json:"outside"`
	Requires    string   `json:"requires"`
	Options     []string `json:"options"`
	Reason      string   `json:"reason"`
}

func (a Answer) lines() (all, hashed int) {
	for line := range strings.Lines(a.List) {
		if strings.TrimSpace(line) == "" {
			continue
		}
		if all++; strings.Contains(line, "--hash") {
			hashed++
		}
	}
	return all, hashed
}

// Exact reports a list that always gives the same packages. The two lock files
// name all of them. A list of requirements can leave out what its packages need,
// unless each has a checksum: then uv installs nothing else.
func (a Answer) Exact(kind string) bool {
	all, hashed := a.lines()
	return kind != "requirements.txt" || all == hashed && all == len(a.Pinned)
}

// Open reports a list with a package that has no exact version.
func (a Answer) Open(kind string) bool {
	all, _ := a.lines()
	return kind == "requirements.txt" && len(a.Pinned) < all
}

var groupName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// safeOptions accepts names of extras and groups, and packages before a release.
func safeOptions(list []string) bool {
	for len(list) > 0 {
		switch {
		case list[0] == "--prerelease=allow":
			list = list[1:]
		case (list[0] == "--extra" || list[0] == "--group") && len(list) > 1 && groupName.MatchString(list[1]):
			list = list[2:]
		default:
			return false
		}
	}
	return true
}

// Read checks the answer as the work of a stranger. Version is the exact one of
// Python in the image.
func Read(data []byte, version string) (a Answer, refusal *installer.Refusal) {
	if json.Unmarshal(data, &a) != nil || !safeOptions(a.Options) {
		return a, &installer.Refusal{Code: Failed, Reason: "the list of packages cannot be read"}
	}
	switch {
	case a.Reason != "":
		return a, &installer.Refusal{Code: Failed, Reason: installer.Plain(a.Reason)}
	case a.Requires != "" && !Fits(a.Requires, version):
		return a, &installer.Refusal{Code: Unsupported, Needs: installer.Plain(a.Requires)}
	case len(a.Outside) > 0:
		return a, &installer.Refusal{Code: Outside, Packages: named(a.Outside, false)}
	}
	return a, nil
}

// maxNamed is how many packages a refusal names.
const maxNamed = 50

func named(names []string, help bool) (list []installer.Named) {
	for _, n := range names[:min(len(names), maxNamed)] {
		p := installer.Named{Name: installer.Plain(n)}
		if help {
			p.Use = instead[Normal(n)]
		}
		list = append(list, p)
	}
	return list
}

// instead has packages that must be compiled, and what is the same as a
// finished one.
var instead = map[string]string{
	"psycopg2":      "psycopg2-binary",
	"psycopg-c":     "psycopg[binary]",
	"mysqlclient":   "PyMySQL",
	"mysql-python":  "PyMySQL",
	"pycrypto":      "pycryptodome",
	"uwsgi":         "gunicorn",
	"pil":           "pillow",
	"sklearn":       "scikit-learn",
	"python-ldap":   "ldap3",
	"pylibmc":       "pymemcache",
	"bjoern":        "gunicorn",
	"psycopg2cffi":  "psycopg2-binary",
	"pdftotext":     "pypdf",
	"python-snappy": "cramjam",
}

var separators = regexp.MustCompile(`[-_.]+`)

// Normal is the one form of a package's name.
func Normal(name string) string { return strings.ToLower(separators.ReplaceAllString(name, "-")) }

// Files are the flat lists, where the commands below look for them.
const (
	ListFile        = "list.txt"
	ConstraintsFile = "limits.txt"
)

// Environment is the same for every command. Python checks a prepared file by
// the content of its source: the time of a file changes when it is stored.
func Environment(cache string) []string {
	return []string{"HOME=/tmp", "NO_COLOR=1", "UV_NO_CONFIG=1", "UV_PYTHON_DOWNLOADS=never", "UV_CACHE_DIR=" + cache, "UV_NO_PROGRESS=1", "UV_HTTP_RETRIES=2",
		"UV_HTTP_TIMEOUT=30", "UV_CONCURRENT_DOWNLOADS=8", "UV_CONCURRENT_INSTALLS=2", "UV_KEYRING_PROVIDER=disabled", "UV_LINK_MODE=hardlink", "UV_SYSTEM_CERTS=1", "PYC_INVALIDATION_MODE=CHECKED_HASH"}
}

// Install is the command that puts the packages into a folder. It builds
// nothing, and an offline one asks nobody.
func Install(uv, kind, lists, to string, a Answer, offline bool) []string {
	args := []string{uv, "pip", "install", "--python", "/usr/local/bin/python3", "--no-build", "--no-sources", "--default-index", "https://pypi.org/simple", "--target", to}
	if offline {
		args = append(args, "--offline", "--compile-bytecode")
	}
	switch kind {
	case "uv.lock":
		args = append(args, "--no-deps", "--require-hashes", "-r", path.Join(lists, ListFile))
	case "pylock.toml":
		args = append(args, "-r", path.Join(lists, kind))
	default:
		args = append(args, "-r", path.Join(lists, ListFile))
		if a.Exact(kind) {
			args = append(args, "--require-hashes")
		}
		if a.Constraints != "" {
			args = append(args, "-c", path.Join(lists, ConstraintsFile))
		}
	}
	return append(args, a.Options...)
}

const nameOf = "([A-Za-z0-9][A-Za-z0-9._-]*)"

var (
	finished  = regexp.MustCompile("Wheels are required for `" + nameOf + "`")
	noWheel   = regexp.MustCompile(nameOf + `(?:\[[^\]]*\])?(?:==[^ ]+)? (?:has|have) no (?:usable )?wheels`)
	onlyBuild = regexp.MustCompile("(?i)(?:failed to (?:download and )?build|cannot be installed because|can't be installed because|distribution) `?" + nameOf)
	noFile    = regexp.MustCompile("(?i)(?:building source distributions|building from source|source distributions?) (?:is|are) disabled")
	wrongSum  = regexp.MustCompile("Hash mismatch for `" + nameOf)
	host      = regexp.MustCompile(`https?://([a-z0-9.-]+)`)
	full      = regexp.MustCompile(`(?i)no space left on device|disk quota exceeded`)
)

// Explain says why a run of uv ended with an error.
func Explain(out string) *installer.Refusal {
	out = strings.ReplaceAll(out, "\r", "")
	var names []string
	add := func(all [][]string) {
		for _, m := range all {
			if !slices.Contains(names, m[1]) && m[1] != "of" {
				names = append(names, m[1])
			}
		}
	}
	flat := strings.Join(strings.Fields(out), " ")
	if add(finished.FindAllStringSubmatch(flat, -1)); len(names) == 0 {
		add(noWheel.FindAllStringSubmatch(flat, -1))
	}
	if len(names) == 0 && noFile.MatchString(flat) {
		add(onlyBuild.FindAllStringSubmatch(flat, -1))
	}
	switch m := wrongSum.FindStringSubmatch(flat); {
	case full.MatchString(flat):
		return &installer.Refusal{Code: installer.TooLarge, What: "folder"}
	case len(names) > 0:
		return &installer.Refusal{Code: Missing, Packages: named(names, true)}
	case m != nil:
		return &installer.Refusal{Code: installer.ArchiveRefused, Package: installer.Plain(m[1]), Reason: "the checksum of " + installer.Plain(m[1]) + " is not the one in the list"}
	case strings.Contains(flat, "Failed to fetch") || strings.Contains(flat, "error sending request"):
		r := &installer.Refusal{Code: installer.HostBlocked, Host: Hosts[0], Reason: "this server could not reach it"}
		if m := host.FindStringSubmatch(flat); m != nil && installer.ValidHost(m[1]) {
			r.Host = m[1]
		}
		if !slices.Contains(Hosts, r.Host) {
			r.Reason = "only packages from PyPI are installed; send them with CI"
		}
		return r
	}
	return &installer.Refusal{Code: Failed, Reason: cause(out)}
}

// cause is the sentence that says most.
func cause(out string) string {
	for line := range strings.Lines(out) {
		if text, ok := strings.CutPrefix(strings.TrimSpace(line), "cause: "); ok {
			return installer.Plain(text)
		}
	}
	for line := range strings.Lines(out) {
		if text, ok := strings.CutPrefix(strings.TrimSpace(line), "error: "); ok {
			return installer.Plain(text)
		}
	}
	return ""
}
