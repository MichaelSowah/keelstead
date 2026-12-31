// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package wheel

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/installer"
)

// The files are what uv 0.14.0 wrote. A new version of uv needs them again.
func TestExplain(t *testing.T) {
	for name, want := range map[string]installer.Refusal{
		"psy":     {Code: Missing, Packages: []installer.Named{{Name: "psycopg2", Use: "psycopg2-binary"}}},
		"mysql":   {Code: Missing, Packages: []installer.Named{{Name: "mysqlclient", Use: "PyMySQL"}}},
		"needs":   {Code: Missing, Packages: []installer.Named{{Name: "numpy"}}},
		"nopkg":   {Code: Failed},
		"nover":   {Code: Failed},
		"syntax":  {Code: Failed},
		"giturl":  {Code: Failed},
		"badhash": {Code: installer.ArchiveRefused, Package: "six"},
		"index":   {Code: installer.HostBlocked, Host: "pkgs.example.com", Reason: "only packages from PyPI are installed; send them with CI"},
		"off":     {Code: installer.HostBlocked, Host: "pypi.org", Reason: "this server could not reach it"},
	} {
		data, err := os.ReadFile(filepath.Join("testdata", name+".txt"))
		if err != nil {
			t.Fatal(err)
		}
		got := Explain(string(data))
		if got.Code != want.Code || got.Host != want.Host || got.Package != want.Package || !slices.Equal(got.Packages, want.Packages) || got.Code == Failed && got.Reason == "" || want.Reason != "" && got.Reason != want.Reason {
			t.Errorf("%s: %+v, %s", name, *got, got.Error())
		}
	}
	for text, what := range map[string]string{"error: x\n  cause: No space left on device (os error 28)": "folder"} {
		if got := Explain(text); got.Code != installer.TooLarge || got.What != what {
			t.Errorf("%q: %+v", text, *got)
		}
	}
	if got := Explain("\x1b[31mnothing known"); got.Code != Failed || got.Reason != "" {
		t.Errorf("%+v", *got)
	}
}

func TestFits(t *testing.T) {
	for _, c := range []struct {
		wanted, version string
		want            bool
	}{
		{">=3.13", "3.14.11", true}, {">=3.15", "3.14.11", false}, {">=3.13,<3.14", "3.14.0", false}, {">=3.13,<4", "3.15.3", true},
		{"==3.14.*", "3.14.11", true}, {"==3.13.*", "3.14.11", false}, {"~=3.13", "3.15.3", true}, {"~=3.13.2", "3.14.0", false}, {"~=3.13.2", "3.13.18", true},
		{"!=3.14.*", "3.14.11", false}, {"!=3.14.2", "3.14.11", true}, {">3.13", "3.14.0", true}, {"<=3.14.11", "3.14.11", true}, {"", "3.14.11", true}, {"what", "3.14.11", true},
	} {
		if got := Fits(c.wanted, c.version); got != c.want {
			t.Errorf("%s with %s: %v", c.wanted, c.version, got)
		}
	}
}

func TestList(t *testing.T) {
	for _, c := range []struct {
		files, want, command string
	}{
		{"requirements.txt", "requirements.txt", ""}, {"uv.lock pyproject.toml requirements.txt", "uv.lock", ""}, {"pylock.toml requirements.txt", "pylock.toml", ""},
		{"poetry.lock pyproject.toml", "", "poetry export -f requirements.txt -o requirements.txt"}, {"Pipfile.lock", "", "pipenv requirements > requirements.txt"},
		{"pyproject.toml", "", "uv lock"}, {"main.py", "", ""}, {"uv.lock", "", ""},
	} {
		got, refusal := List(func(name string) bool { return slices.Contains(strings.Fields(c.files), name) })
		if got != c.want || (refusal == nil) != (c.want != "") || refusal != nil && (refusal.Code != ListMissing || refusal.Command != c.command) {
			t.Errorf("%s: %q, %+v", c.files, got, refusal)
		}
	}
}

func TestProgram(t *testing.T) {
	sum := regexp.MustCompile(`^[0-9a-f]{64}$`)
	for _, arch := range []string{"amd64", "arm64"} {
		if p := Program(arch); !sum.MatchString(p.SHA256) || !sum.MatchString(p.Program) || !strings.Contains(p.Address, "/"+Version+"/uv-") {
			t.Errorf("%s: %+v", arch, p)
		}
	}
	if Program("riscv64") != (Pinned{}) {
		t.Error("another processor has a program")
	}
}

// python finds one that can read the lists. In the container it is always there.
func python(t *testing.T) string {
	for _, name := range []string{"python3", "python3.14", "python3.13", "python3.12"} {
		if at, err := exec.LookPath(name); err == nil && exec.Command(at, "-c", "import tomllib").Run() == nil {
			return at
		}
	}
	t.Skip("needs Python 3.11 or newer")
	return ""
}

func TestReader(t *testing.T) {
	program := python(t)
	const lock = "version = 1\nrequires-python = \">=3.13\"\n"
	for _, c := range []struct {
		name, kind string
		files      map[string]string
		groups     []string
		check      func(Answer) bool
		code       string
	}{
		{name: "plain", kind: "requirements.txt", files: map[string]string{"requirements.txt": "# c\nDjango==5.2.1  # web\npsycopg[binary]>=3.2 ; python_version >= \"3.9\"\n--no-binary :all:\n"}, check: func(a Answer) bool {
			return a.List == "Django==5.2.1\npsycopg[binary]>=3.2 ; python_version >= \"3.9\"\n" && slices.Equal(a.Pinned, []string{"django"}) && a.Open("requirements.txt") && !a.Exact("requirements.txt")
		}},
		{name: "exact", kind: "requirements.txt", files: map[string]string{"requirements.txt": "six==1.17.0 \\\n    --hash=sha256:aa \\\n    --hash=sha256:bb\n"}, check: func(a Answer) bool {
			return a.Exact("requirements.txt") && !a.Open("requirements.txt") && strings.Count(a.List, "\n") == 1
		}},
		{name: "nested", kind: "requirements.txt", files: map[string]string{"requirements.txt": "-r req/prod.txt", "req/prod.txt": "-r base.txt\n-c limits.txt\n-r prod.txt\ngunicorn\n", "req/base.txt": "flask", "req/limits.txt": "werkzeug<3.1"}, check: func(a Answer) bool {
			return a.List == "flask\ngunicorn\n" && a.Constraints == "werkzeug<3.1\n"
		}},
		{name: "outside", kind: "requirements.txt", files: map[string]string{"requirements.txt": "--extra-index-url https://user:secretpw@pkgs.example.com/simple\n-e ./lib\nmine @ git+https://github.com/a/b\n./local/x.whl\nhttps://example.com/x-1.0.tar.gz\n-i https://pypi.org/simple\nsix\n"}, code: Outside, check: func(a Answer) bool {
			return slices.Equal(a.Outside, []string{"pkgs.example.com", "./lib", "mine", "./local/x.whl", "https://example.com/x-1.0.tar.gz"})
		}},
		{name: "leaves the project", kind: "requirements.txt", files: map[string]string{"requirements.txt": "-r ../../etc/passwd"}, code: Failed},
		{name: "is not there", kind: "requirements.txt", files: map[string]string{"requirements.txt": "-r other.txt"}, code: Failed},
		// PowerShell writes the output of a command this way.
		{name: "UTF-16", kind: "requirements.txt", files: map[string]string{"requirements.txt": "\xff\xfes\x00i\x00x\x00\r\x00\n\x00"}, code: Failed, check: func(a Answer) bool {
			return strings.Contains(a.Reason, "requirements.txt") && strings.Contains(a.Reason, "UTF-8")
		}},
		{name: "groups", kind: "requirements.txt", files: map[string]string{"requirements.txt": "six"}, groups: []string{"web"}, code: Failed},
		{name: "pylock", kind: "pylock.toml", files: map[string]string{"pylock.toml": "lock-version='1.0'\nrequires-python='>=3.13'\nextras=['s3']\n[[packages]]\nname='six'\nversion='1.17.0'\nwheels=[{url='https://files.pythonhosted.org/packages/six.whl',hashes={}}]\n"}, groups: []string{"S3"}, check: func(a Answer) bool {
			return slices.Equal(a.Options, []string{"--extra", "s3"}) && a.Requires == ">=3.13" && a.Exact("pylock.toml")
		}},
		{name: "pylock with another source", kind: "pylock.toml", files: map[string]string{"pylock.toml": "[[packages]]\nname='mine'\nvcs={type='git'}\n[[packages]]\nname='yours'\nindex='https://pkgs.example.com/simple'\n"}, code: Outside, check: func(a Answer) bool {
			return slices.Equal(a.Outside, []string{"mine", "yours"})
		}},
		{name: "newer Python", kind: "pylock.toml", files: map[string]string{"pylock.toml": "requires-python='>=3.15'\n"}, code: Unsupported},
		{name: "broken", kind: "pylock.toml", files: map[string]string{"pylock.toml": "[["}, code: Failed},
		{name: "unknown group", kind: "uv.lock", files: map[string]string{"uv.lock": lock, "pyproject.toml": "[project]\nname='a'\n"}, groups: []string{"web"}, code: Failed},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			for name, text := range c.files {
				at := filepath.Join(dir, name)
				if os.MkdirAll(filepath.Dir(at), 0755) != nil || os.WriteFile(at, []byte(text), 0644) != nil {
					t.Fatal("cannot write")
				}
			}
			to := filepath.Join(t.TempDir(), "answer")
			words := Reader("/no/uv", c.kind, to, c.groups)
			cmd := exec.Command(program, words[1:]...)
			cmd.Dir = dir
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("%v: %s", err, out)
			}
			data, err := os.ReadFile(to)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(data), "secretpw") {
				t.Error("a password is in the answer")
			}
			a, refusal := Read(data, "3.14.11")
			if refusal == nil && c.code != "" || refusal != nil && refusal.Code != c.code || c.check != nil && !c.check(a) {
				t.Errorf("%+v, %+v", a, refusal)
			}
		})
	}
	for options, good := range map[string]bool{`[]`: true, `["--extra","s3","--group","web"]`: true, `["--prerelease=allow"]`: true,
		`["--index-url"]`: false, `["six"]`: false, `["--extra"]`: false, `["--extra","--group"]`: false, `["--group","web","six"]`: false, `["--extra","--prerelease=allow"]`: false} {
		if _, refusal := Read([]byte(`{"options":`+options+`}`), "3.14.11"); (refusal == nil) != good {
			t.Error(options, refusal)
		}
	}
}

func TestInstall(t *testing.T) {
	a := Answer{List: "six==1.17.0 --hash=sha256:aa\n", Pinned: []string{"six"}}
	for kind, want := range map[string]string{"uv.lock": "--no-deps --require-hashes -r /lists/list.txt", "pylock.toml": "-r /lists/pylock.toml", "requirements.txt": "-r /lists/list.txt --require-hashes"} {
		for _, offline := range []bool{true, false} {
			got := strings.Join(Install("/tool/uv", kind, "/lists", "/out", a, offline), " ")
			if !strings.HasSuffix(got, want) || !strings.Contains(got, " --no-build ") || strings.Contains(got, "--offline") != offline {
				t.Errorf("%s: %s", kind, got)
			}
		}
	}
}
