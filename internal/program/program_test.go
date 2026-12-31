// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package program

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestRead(t *testing.T) {
	dir := t.TempDir()
	write := func(name, text string) {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0644); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", "module example.com/shop\ngo 1.26\n")
	write("main.go", "package main\nfunc main() {}\n")
	write("cmd/api/main.go", "package main\nfunc main() {}\n")
	build := func(system, arch, pkg string, more ...string) []byte {
		t.Helper()
		out := filepath.Join(dir, "out")
		c := exec.Command("go", append(append([]string{"build", "-buildvcs=false", "-trimpath", "-o", out}, more...), pkg)...)
		c.Dir, c.Env = dir, append(os.Environ(), "CGO_ENABLED=0", "GOWORK=off", "GOFLAGS=", "GOOS="+system, "GOARCH="+arch)
		if text, err := c.CombinedOutput(); err != nil {
			t.Fatal(string(text), err)
		}
		data, err := os.ReadFile(out)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	// A program can have others inside, for example as downloads.
	write("cmd/shop/main.go", "package main\nimport \"embed\"\n//go:embed files\nvar files embed.FS\n//go:embed files/one\nvar text string\n//go:embed files/one\nvar data []byte\nfunc main() { println(files.ReadDir, len(text), len(data)); data[0]++ }\n")
	for name, system := range map[string]string{"one": "windows", "two": "linux"} {
		write("cmd/shop/files/"+name, string(build(system, "386", ".")))
	}
	version := strings.TrimPrefix(strings.Fields(string(must(exec.Command("go", "env", "GOVERSION").Output())))[0], "go")
	linux := build("linux", "arm64", "./cmd/api", "-ldflags=-s -w")
	for name, c := range map[string]struct {
		data []byte
		want Program
	}{
		"stripped":                {linux, Program{System: Linux, Arch: "arm64", Go: version, Main: "./cmd/api"}},
		"at the top":              {build("linux", "amd64", "."), Program{System: Linux, Arch: "amd64", Go: version, Main: "."}},
		"others inside":           {build("linux", "arm64", "./cmd/shop"), Program{System: Linux, Arch: "arm64", Go: version, Main: "./cmd/shop"}},
		"others inside, stripped": {build("linux", "amd64", "./cmd/shop", "-ldflags=-s -w"), Program{System: Linux, Arch: "amd64", Go: version, Main: "./cmd/shop"}},
		"macOS":                   {build("darwin", "arm64", "./cmd/api"), Program{System: MacOS, Arch: "arm64", Go: version, Main: "./cmd/api"}},
		"Windows":                 {build("windows", "amd64", "./cmd/api"), Program{System: Windows, Arch: "amd64", Go: version, Main: "./cmd/api"}},
	} {
		if got, ok := Read(bytes.NewReader(c.data)); !ok || got != c.want {
			t.Errorf("%s: %+v %v", name, got, ok)
		}
	}
	if p, _ := Read(bytes.NewReader(linux)); !p.Fits("arm64") || p.Fits("amd64") {
		t.Error("the wrong processor")
	}
	for _, text := range []string{"", "MZ", "#!/bin/sh\n", "\x7fELF", strings.Repeat("\x7fELF\x02\x01\x01", 9)} {
		if p, ok := Read(strings.NewReader(text)); ok && p.System == Linux {
			t.Errorf("%q is a program: %+v", text, p)
		}
	}
	// Whatever a damaged one says, reading it ends.
	for i := range 400 {
		bad := bytes.Clone(linux)
		if i < 200 {
			bad[i] ^= 0xff
		} else {
			bad = bad[:len(bad)*(i-199)/202]
		}
		Read(bytes.NewReader(bad))
	}
}

func must(data []byte, err error) []byte {
	if err != nil {
		panic(err)
	}
	return data
}

func TestVersions(t *testing.T) {
	for version, want := range map[string]string{"1.25.9": "1.25", "1.26": "", "1.26.12": "", "1.27.5": "", "1.9": "1.9", "2.0": "", "": ""} {
		if got := Old(version); got != want {
			t.Error(version, got)
		}
	}
	for _, c := range []struct {
		a, b string
		want bool
	}{{"2.42", "2.41", true}, {"2.41", "2.41", false}, {"2.9", "2.41", false}, {"PRIVATE", "2.41", false}, {"2.41.1", "2.41", true}} {
		if newer(c.a, c.b) != c.want {
			t.Error(c)
		}
	}
	for _, c := range [][3]string{{"example.com/a/cmd/x", "example.com/a", "./cmd/x"}, {"example.com/a", "example.com/a", "."}, {"command-line-arguments", "", ""},
		{"example.com/a/$(x)", "example.com/a", ""}, {"example.com/ab", "example.com/a", ""}} {
		if got := below(c[0], c[1]); got != c[2] {
			t.Error(c, got)
		}
	}
}
