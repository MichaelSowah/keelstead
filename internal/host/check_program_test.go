// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/tree"
)

// programs builds one small program for some systems.
func programs(t *testing.T, targets ...string) (all []string, version string) {
	t.Helper()
	dir := t.TempDir()
	must(t, os.MkdirAll(filepath.Join(dir, "cmd/api"), 0755))
	must(t, os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/shop\ngo 1.26\n"), 0644))
	must(t, os.WriteFile(filepath.Join(dir, "cmd/api/main.go"), []byte("package main\nfunc main() {}\n"), 0644))
	for _, target := range targets {
		system, arch, _ := strings.Cut(target, "/")
		out := filepath.Join(dir, system+arch)
		c := exec.Command("go", "build", "-buildvcs=false", "-trimpath", "-ldflags=-s -w", "-o", out, "./cmd/api")
		c.Dir, c.Env = dir, append(os.Environ(), "CGO_ENABLED=0", "GOWORK=off", "GOFLAGS=", "GOOS="+system, "GOARCH="+arch)
		if text, err := c.CombinedOutput(); err != nil {
			t.Fatal(string(text), err)
		}
		all = append(all, string(read(t, out)))
	}
	text, err := exec.Command("go", "env", "GOVERSION").Output()
	must(t, err)
	return all, strings.TrimPrefix(strings.Fields(string(text))[0], "go")
}

func TestProgramCheck(t *testing.T) {
	other := map[string]string{"arm64": "amd64", "amd64": "arm64"}[runtime.GOARCH]
	made, version := programs(t, "linux/"+runtime.GOARCH, "linux/"+other, "darwin/arm64")
	here, there, mac := made[0], made[1], made[2]
	x := sourceLabAt(t, 38)
	x.tools.goImages = func() []engine.OwnImage {
		return []engine.OwnImage{{Go: true, Version: "13", Image: "ghcr.io/keelstead/go@sha256:" + strings.Repeat("9", 64)}}
	}
	check := func(files map[string]string, in management.CheckInput) management.FileCheck {
		t.Helper()
		in.Type, in.Source, in.Upload = "go", "files", x.upload(t, zipFiles(t, files))
		return x.checked(t, "", in)
	}
	writable := func(name string) []management.WritableFolder {
		return []management.WritableFolder{{Path: name, Kind: management.VersionFolder}}
	}
	program := func(name string) management.Program {
		return management.Program{Path: name, Go: version, Arch: runtime.GOARCH, Main: "./cmd/api"}
	}
	c := check(map[string]string{"api": here, "templates/a.html": "", "migrations/1.sql": ""}, management.CheckInput{})
	if c.State != "ready" || c.Command != "./api" || c.Detected.Start != "./api" || !reflect.DeepEqual(c.Programs, []management.Program{program("api")}) || c.Node+c.PHP+c.Python != "" || !reflect.DeepEqual(c.Migrations, []string{"migrations/1.sql"}) {
		t.Fatalf("%+v %+v %+v", c, c.Refusal, c.Detected)
	}
	// The ZIP has no right to run it, as one from Windows.
	l, err := tree.Read(x.host.treeRoot(), x.oneTree(t))
	must(t, err)
	for _, e := range l.Entries {
		if e.Kind == "" && e.Executable != (e.Path == "api") {
			t.Error(e)
		}
	}
	// Two programs: somebody has to choose.
	if c = check(map[string]string{"bin/api": here, "bin/worker": here, "old": there}, management.CheckInput{}); c.State != "ready" || c.Command != "" || c.Detected.Start != "" || !reflect.DeepEqual(c.Programs, []management.Program{program("bin/api"), program("bin/worker")}) {
		t.Fatalf("%+v %+v", c, c.Refusal)
	}
	build := "CGO_ENABLED=0 GOOS=linux GOARCH=" + runtime.GOARCH + " go build -o api ./cmd/api"
	for name, c := range map[string]struct {
		files map[string]string
		in    management.CheckInput
		want  management.CheckRefusal
	}{
		"chosen":            {map[string]string{"bin/api": here, "bin/worker": here, "a.html": ""}, management.CheckInput{Start: "./bin/worker -queue mail", Writable: writable("data")}, management.CheckRefusal{}},
		"nothing":           {map[string]string{"main.go": "package main"}, management.CheckInput{}, management.CheckRefusal{Code: "program_missing"}},
		"a script":          {map[string]string{"api": here, "run.sh": "#!/bin/sh\n"}, management.CheckInput{Start: "./run.sh"}, management.CheckRefusal{Code: "start_shell"}},
		"no folder":         {map[string]string{"api": here}, management.CheckInput{Start: "api"}, management.CheckRefusal{Code: "start_shell"}},
		"not there":         {map[string]string{"api": here}, management.CheckInput{Start: "./server"}, management.CheckRefusal{Code: "start_missing", Entry: "./server"}},
		"another processor": {map[string]string{"api": there}, management.CheckInput{}, management.CheckRefusal{Code: "wrong_platform", Program: "api", Platform: other, Command: build}},
		"macOS":             {map[string]string{"api": mac}, management.CheckInput{}, management.CheckRefusal{Code: "wrong_platform", Program: "api", Platform: "macos", Command: build}},
		"chosen for macOS":  {map[string]string{"a": here, "api": mac}, management.CheckInput{Start: "./api"}, management.CheckRefusal{Code: "wrong_platform", Program: "api", Platform: "macos", Command: build}},
		"writable":          {map[string]string{"bin/api": here, "a.html": ""}, management.CheckInput{Writable: writable("bin")}, management.CheckRefusal{Code: "writable_start"}},
		"a link to one":     {map[string]string{"api": "-> bin/api", "bin/api": here}, management.CheckInput{Start: "./api", Writable: writable("bin")}, management.CheckRefusal{Code: "writable_start"}},
	} {
		got := check(c.files, c.in)
		if c.want.Code == "" {
			if got.State != "ready" {
				t.Errorf("%s: %+v", name, got.Refusal)
			}
			continue
		}
		if got.Refusal == nil {
			t.Errorf("%s: %+v", name, got)
			continue
		}
		got.Refusal.Text = ""
		if !reflect.DeepEqual(*got.Refusal, c.want) {
			t.Errorf("%s: %+v", name, *got.Refusal)
		}
	}
}
