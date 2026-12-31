// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"runtime"
	"slices"
	"strings"

	"github.com/keelstead/keelstead/internal/archive"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/program"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/tree"
)

// Codes of a finished program that cannot run here.
const (
	noProgram   = "program_missing"
	libcMissing = "libc_missing"
)

// maxPrograms is far more than a project has.
const maxPrograms = 50

func (o checkOrder) golang() bool { return o.site.Type == "go" }

// runnable gives a compiled program the right to run. A ZIP that was made on
// Windows does not have it.
type runnable struct{ *tree.Draft }

func (d runnable) File(name string, executable bool, size int64, src io.Reader) error {
	from := bufio.NewReader(src)
	if !executable && size >= program.HeadSize {
		head, err := from.Peek(program.HeadSize)
		if err != nil {
			return err
		}
		system, _ := program.Kind(head)
		executable = system == program.Linux
	}
	return d.Draft.File(name, executable, size, from)
}

// readyProgram is a finished program with its place.
type readyProgram struct {
	path string
	program.Program
}

// programsIn finds the finished programs among the files, for any system.
func programsIn(ctx context.Context, files fs.FS, list tree.List) (all []readyProgram, err error) {
	for _, e := range list.Entries {
		if e.Kind != "" || e.Bytes < program.HeadSize {
			continue
		}
		if err = ctx.Err(); err != nil {
			return nil, err
		}
		p, ok, err := programAt(files, e.Path)
		if err != nil {
			return nil, err
		}
		if ok {
			if all = append(all, readyProgram{e.Path, p}); len(all) == maxPrograms {
				break
			}
		}
	}
	return all, nil
}

func programAt(files fs.FS, name string) (p program.Program, ok bool, err error) {
	f, err := files.Open(name)
	if err != nil {
		return p, false, err
	}
	defer f.Close()
	at, ok := f.(io.ReaderAt)
	if !ok {
		return p, false, errors.New("these files cannot be read from the middle")
	}
	p, ok = program.Read(at)
	return p, ok, nil
}

// usable are the ones that run on this server.
func usable(all []readyProgram) (list []management.Program) {
	for _, p := range all {
		if p.Fits(runtime.GOARCH) {
			list = append(list, management.Program{Path: p.path, Go: p.Go, Arch: p.Arch, Main: p.Main, Unsupported: program.Old(p.Go)})
		}
	}
	return list
}

// unfit says why a program does not run on this server.
func unfit(name string, p program.Program) *management.CheckRefusal {
	shown := archive.Shown(name)
	r := &management.CheckRefusal{Code: wrongPlatform, Program: shown, Platform: p.System}
	if p.System == program.Linux {
		r.Platform = p.Arch
	}
	if p.System == program.Linux && p.Arch == runtime.GOARCH {
		return &management.CheckRefusal{Code: libcMissing, Program: shown, Text: shown + " needs C libraries that this server does not have; build it with CGO_ENABLED=0"}
	}
	r.Text = fmt.Sprintf("%s was built for %s, and this server needs linux/%s", shown, r.Platform, runtime.GOARCH)
	if p.Go != "" {
		main := p.Main
		if main == "" {
			main = "."
		}
		out := path.Base(strings.TrimSuffix(name, ".exe"))
		r.Command = site.CommandLine([]string{"CGO_ENABLED=0", "GOOS=linux", "GOARCH=" + runtime.GOARCH, "go", "build", "-o", out, main})
		r.Text += "; build it with: " + r.Command
	}
	return r
}

// inspectPrograms reads the programs of a Go site, suggests the start command
// and refuses what cannot start.
func (r *checkRun) inspectPrograms(ctx context.Context, files fs.FS, list tree.List) error {
	if err := r.step("packages"); err != nil {
		return err
	}
	limit, cancel := context.WithTimeout(ctx, unpackTime)
	defer cancel()
	all, err := programsIn(limit, files, list)
	if err != nil {
		return timed(limit, ctx, err, unpackTime)
	}
	if len(all) == 0 {
		return &management.CheckRefusal{Code: noProgram, Text: "there is no finished program among these files; build it first"}
	}
	v := &r.rec.View
	d := &management.Detected{Preset: "other", Root: ".", Writable: []management.WritableFolder{}, Commands: []management.CommandLine{}, Health: "/"}
	v.Detected, v.Programs = d, nil
	folders := r.folders()
	v.Programs = usable(all)
	for _, p := range v.Programs {
		if slices.ContainsFunc(folders, func(f string) bool { return strings.HasPrefix(p.Path, f+"/") }) {
			return folderRefusal(site.FoldersStart)
		}
	}
	if len(v.Programs) == 0 {
		return unfit(all[0].path, all[0].Program)
	}
	words, dir := r.start, r.site.Active.Folder
	if len(v.Programs) == 1 {
		found := []string{"./" + v.Programs[0].Path}
		d.Start = site.CommandLine(found)
		if words == nil {
			words, dir = found, "."
		}
	}
	if words == nil {
		return nil // Somebody has to choose one.
	}
	v.Command = site.CommandLine(words)
	return programStarts(tree.NewView(files, list), words, dir, folders)
}

// programStarts looks for the program of the start command. The site must not
// be able to change it.
func programStarts(b *tree.View, words []string, dir string, folders []string) error {
	name := words[0]
	if !strings.Contains(name, "/") {
		return folderRefusal(site.StartShell) // It would be a program of the system.
	}
	loaded, _ := site.StartFiles(words, path.Join(site.ProjectFolder, dir))
	if len(loaded) == 0 || path.IsAbs(loaded[0].Path) {
		return folderRefusal(site.StartShell)
	}
	file, ok := b.File(loaded[0].Path)
	if !ok {
		return &management.CheckRefusal{Code: string(site.StartMissing), Entry: archive.Shown(name), Text: site.StartMissing.Error() + ": " + archive.Shown(name)}
	}
	p, ok, err := programAt(b.Files, file)
	if err != nil {
		return err
	}
	if !ok {
		return folderRefusal(site.StartShell) // Such as a script.
	}
	if !p.Fits(runtime.GOARCH) {
		return unfit(file, p)
	}
	return startIsKept(b.List, words, dir, []string{file}, folders)
}
