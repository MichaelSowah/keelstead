// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"archive/tar"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/inspect"
	"github.com/keelstead/keelstead/internal/installer"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/tree"
	"github.com/keelstead/keelstead/internal/wheel"
)

// uv runs up to three times in a locked container, always with the Python image
// of the site:
//
//	check     only the files that list packages           no network
//	download  one flat list                              two hosts, kept downloads
//	finish    the same                                   no network
//
// It installs finished packages only, so nothing of a package runs, and no step
// ever sees the code of the project. There is no secret at all.
const (
	pythonProgramPath = "/usr/local/lib/keelstead/uv"
	pythonMaximum     = 64 << 20
	pythonMissing     = "the program that installs Python packages is missing or was changed; install uv of this Keelstead release again"

	inTool    = "/tool"
	uvAt      = inTool + "/uv"
	inLists   = "/lists"
	inWork    = "/work"
	uvCache   = "cache"
	uvAnswer  = "answer.json"
	uvAnswers = 16 << 20
)

type pythonJob struct {
	*packageJob
	list   string // The file that counts.
	answer wheel.Answer
}

func (m SiteManager) pythonPackages(ctx context.Context, d *tree.Draft, in packageRequest, step func(string)) (report packageReport, err error) {
	defer func() { err = packageCodes(err, wheel.Runtime) }()
	if step == nil {
		step = func(string) {}
	}
	if err = site.ValidGroups(in.Groups); err != nil {
		return report, err
	}
	base, err := m.packageJob(in, wheel.Failed, site.PackagesFolder)
	if err != nil {
		return report, err
	}
	source, err := inspect.Open(in.Project)
	if err != nil {
		return report, err
	}
	defer source.Close()
	j := &pythonJob{packageJob: base}
	var missing *installer.Refusal
	if j.list, missing = wheel.List(func(name string) bool { return hasFile(source, name) }); missing != nil {
		return report, missing
	}
	report.List = j.list
	err = m.alone(ctx, base, true, step, func(limited context.Context) error { return j.install(limited, d, source, step, &report) })
	return report, err
}

func (j *pythonJob) install(ctx context.Context, d *tree.Draft, source *os.File, step func(string), report *packageReport) error {
	if err := j.host.verifiedPython(j.tools.python); err != nil {
		return err
	}
	if err := j.read(ctx, source); err != nil {
		return err
	}
	if j.empty() {
		return nil
	}
	inputs, err := j.lists(source)
	if err != nil {
		return j.disk(err)
	}
	step("download")
	kept, err := j.useKept(ctx, inputs)
	if err != nil {
		return j.disk(err)
	}
	report.Unpinned = j.answer.Open(j.list)
	// The same exact list gives the same packages again. All of them are here,
	// and the last step asks nobody.
	if !kept || !j.answer.Exact(j.list) || j.finish(ctx) != nil {
		if err = j.download(ctx); err != nil {
			return err
		}
		step("finish")
		if err = j.finish(ctx); err != nil {
			return err
		}
	}
	at := filepath.Join(j.host.packageWork(), "app", j.result)
	if err = errors.Join(os.RemoveAll(filepath.Join(at, vendorKeeper)), os.RemoveAll(filepath.Join(at, ".lock"))); err != nil {
		return err
	}
	// The next deployment is only slower without them. uv gives a file in its
	// folder and in the result one place with two names, and collect takes no
	// such file. So the folder goes first.
	_ = j.keep(ctx, inputs)
	if err = errors.Join(ctx.Err(), os.RemoveAll(filepath.Join(j.host.packageWork(), uvCache))); err != nil {
		return err
	}
	if err = j.collect(ctx, d); err != nil {
		return err
	}
	report.Count, err = countPackages(at)
	return err
}

func (j *pythonJob) empty() bool {
	return j.list != "pylock.toml" && strings.TrimSpace(j.answer.List) == ""
}

// pythonProgram reads the uv of this server, like composerProgram.
func pythonProgram(file string) ([]byte, error) {
	sum := wheel.Program(runtime.GOARCH).Program
	if sum == "" {
		return nil, errors.New("Keelstead has no uv for this processor")
	}
	return bundledProgram(file, pythonMaximum, sum, "uv "+wheel.Version)
}

// verifiedPython copies uv after it was checked, as verifiedProgram does.
func (l layout) verifiedPython(file string) error {
	data, err := pythonProgram(file)
	if err != nil {
		return errors.Join(&installer.Refusal{Code: wheel.Failed, Reason: pythonMissing}, err)
	}
	dir := l.packageProgram()
	copied := filepath.Join(dir, "uv")
	return errors.Join(os.Mkdir(dir, 0755), os.Chmod(dir, 0755), os.WriteFile(copied, data, 0555), os.Chmod(copied, 0555))
}

func (j *pythonJob) folder(name string, writable bool) (string, error) {
	dir := filepath.Join(j.host.packageWork(), name)
	err := errors.Join(os.Mkdir(dir, 0755), os.Chmod(dir, 0755))
	if writable {
		err = errors.Join(err, os.Lchown(dir, siteUser, siteGroup))
	}
	return dir, err
}

func (j *pythonJob) tool() site.Mount {
	return site.Mount{Source: j.host.packageProgram(), Target: inTool}
}

// read turns the list of the project into a flat one.
func (j *pythonJob) read(ctx context.Context, source *os.File) error {
	project, err := j.folder("project", false)
	if err != nil {
		return j.disk(err)
	}
	out, err := j.folder("answer", true)
	if err != nil {
		return j.disk(err)
	}
	if err = j.copyLists(ctx, source, project); err != nil {
		return j.disk(err)
	}
	r, err := j.run(ctx, packageStep{args: wheel.Reader(uvAt, j.list, "/answer/"+uvAnswer, j.in.Groups), env: wheel.Environment("/tmp/cache"),
		folders: []site.Mount{{Source: project, Target: inApp}, j.tool(), {Source: out, Target: "/answer", Writable: true}}, limit: time.Minute})
	if err != nil {
		return err
	}
	if r.Code != 0 || r.TimedOut {
		return j.why(r)
	}
	data, err := inspect.Read(filepath.Join(out, uvAnswer), uvAnswers)
	if err != nil {
		return &installer.Refusal{Code: wheel.Failed, Reason: "the list of packages is too long or cannot be read"}
	}
	var refusal *installer.Refusal
	if j.answer, refusal = wheel.Read(data, j.in.Image.Version); refusal != nil {
		return refusal
	}
	return errors.Join(os.RemoveAll(project), os.RemoveAll(out))
}

// copyLists copies only files that can be part of the list, and no large ones.
func (j *pythonJob) copyLists(ctx context.Context, source *os.File, to string) error {
	left := int64(64 << 20)
	return walkProject(ctx, source, "", func(name string, size int64, f *os.File) error {
		if !wheel.Reads(j.list, name) || size > projectFile {
			return nil
		}
		if left -= size; left < 0 {
			return &installer.Refusal{Code: wheel.Failed, Reason: "the files that could list packages are too large"}
		}
		at := filepath.Join(to, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(at), 0755); err != nil {
			return err
		}
		for dir := filepath.Dir(at); dir != to; dir = filepath.Dir(dir) {
			if err := os.Chmod(dir, 0755); err != nil {
				return err
			}
		}
		_, err := copyNew(at, 0644, f)
		return err
	})
}

// walkProject visits the ordinary files of a project without its packages.
func walkProject(ctx context.Context, dir *os.File, at string, each func(name string, size int64, f *os.File) error) error {
	entries, err := dir.ReadDir(-1)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if err = ctx.Err(); err != nil {
			return err
		}
		name := filepath.Join(at, e.Name())
		if !e.IsDir() && !e.Type().IsRegular() || e.IsDir() && slices.Contains([]string{site.PackagesFolder, "node_modules", ".git", ".venv", "venv"}, e.Name()) {
			continue
		}
		f, err := inspect.Child(dir, e.Name())
		if err != nil {
			return err
		}
		i, err := f.Stat()
		switch {
		case err != nil:
		case i.IsDir():
			err = walkProject(ctx, f, name, each)
		case i.Mode().IsRegular():
			err = each(name, i.Size(), f)
		}
		if err = errors.Join(err, f.Close()); err != nil {
			return err
		}
	}
	return nil
}

// lists writes what the next two steps read. Its answer names exactly what the
// packages depend on.
func (j *pythonJob) lists(source *os.File) (string, error) {
	dir, err := j.folder("lists", false)
	if err != nil {
		return "", err
	}
	files := map[string][]byte{wheel.ListFile: []byte(j.answer.List), wheel.ConstraintsFile: []byte(j.answer.Constraints)}
	if j.list == "pylock.toml" {
		f, err := inspect.Child(source, j.list)
		if err != nil {
			return "", err
		}
		defer f.Close()
		data, err := inspect.ReadFile(f, projectFile)
		if err != nil {
			return "", err
		}
		files = map[string][]byte{j.list: data}
	}
	for name, data := range files {
		at := filepath.Join(dir, name)
		if err = errors.Join(os.WriteFile(at, data, 0644), os.Chmod(at, 0644)); err != nil {
			return "", err
		}
	}
	data, err := json.Marshal([]any{j.list, files, j.answer.Options, j.in.Image.Image, wheel.Program(runtime.GOARCH).Program})
	return fmt.Sprintf("%x", sha256.Sum256(data)), err
}

// uv runs one installation. The cache and the result are in one folder, so that
// a package that is in both needs its space only once.
func (j *pythonJob) uv(ctx context.Context, offline bool, hosts map[string][]netip.Addr) (engine.PackageResult, error) {
	work := j.host.packageWork()
	// The result is in app/, which belongs to root. It is emptied each time.
	result := filepath.Join(work, "app", j.result)
	if err := errors.Join(os.RemoveAll(filepath.Join(work, "app")), os.Mkdir(filepath.Join(work, "app"), 0755), os.Chmod(filepath.Join(work, "app"), 0755), os.Mkdir(result, 0755), os.Chmod(result, 0755), os.Lchown(result, siteUser, siteGroup)); err != nil {
		return engine.PackageResult{}, err
	}
	// uv starts the Python of the image, which reads the .pth files in
	// /app/python_packages. So nothing of a package may be below /app, which only
	// has to be there.
	return j.run(ctx, packageStep{
		args: wheel.Install(uvAt, j.list, inLists, inWork+"/app/"+j.result, j.answer, offline), env: wheel.Environment(inWork + "/" + uvCache), hosts: hosts,
		folders: []site.Mount{{Source: work, Target: inWork, Writable: true}, {Source: filepath.Join(work, "lists"), Target: inLists}, j.tool(), {Source: filepath.Join(work, "lists"), Target: inApp}},
	})
}

func (j *pythonJob) ended(r engine.PackageResult, err error) error {
	if err == nil && r.Code != 0 {
		return j.why(r)
	}
	return err
}

func (j *pythonJob) finish(ctx context.Context) error { return j.ended(j.uv(ctx, true, nil)) }

func (j *pythonJob) download(ctx context.Context) error {
	for _, h := range wheel.Hosts {
		if err := j.look(ctx, h); err != nil {
			return err
		}
	}
	return j.ended(j.online(ctx, j.open, func(ctx context.Context) (engine.PackageResult, error) { return j.uv(ctx, false, j.open) }))
}

func (j *pythonJob) why(r engine.PackageResult) *installer.Refusal {
	f := wheel.Explain(r.Raw)
	if r.OutOfMemory {
		f = &installer.Refusal{Code: installer.TooLarge, What: "memory", Limit: engine.PackageMemory << 20, Measured: engine.PackageMemory << 20}
	}
	if f.What == "folder" {
		f = j.full()
	}
	return j.withOutput(f, r)
}

// countPackages counts what uv installed: each has one such folder.
func countPackages(dir string) (n int, err error) {
	entries, err := os.ReadDir(dir)
	for _, e := range entries {
		if e.IsDir() && strings.HasSuffix(e.Name(), ".dist-info") {
			n++
		}
	}
	return n, err
}

// The kept downloads of a site are the folder of uv in one file, with the
// inputs of the run that made it. They are used again only for the same inputs.
const (
	keptWheels     = "wheels.tar"
	keptWheelsList = "wheels.json"
)

type keptCache struct {
	Inputs string `json:"inputs"`
	SHA256 string `json:"sha256"`
}

func (j *pythonJob) keep(ctx context.Context, inputs string) error {
	cache, err := inspect.Open(filepath.Join(j.host.packageWork(), uvCache))
	if err != nil {
		return err
	}
	defer cache.Close()
	store, err := j.host.siteStore(j.in.Site, keptDownloads)
	if err != nil {
		return err
	}
	if data, err := inspect.Read(filepath.Join(store, keptWheelsList), 4096); err == nil {
		var old keptCache
		if json.Unmarshal(data, &old) == nil && old.Inputs == inputs && j.answer.Exact(j.list) {
			return nil // It has the same packages.
		}
	}
	if err = j.host.packageSpace(ctx, store, workBytes); err != nil {
		return err
	}
	tmp := filepath.Join(store, "wheels.new")
	if err = errors.Join(os.RemoveAll(tmp), os.RemoveAll(filepath.Join(store, keptWheelsList))); err != nil {
		return err
	}
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	sum := sha256.New()
	w, total := tar.NewWriter(io.MultiWriter(out, sum)), int64(0)
	err = walkWith(ctx, inspect.Linked, cache, "", func(e tree.Entry, f *os.File) error {
		h := &tar.Header{Name: e.Path, Mode: 0755, Format: tar.FormatPAX}
		switch e.Kind {
		case tree.Folder:
			h.Typeflag = tar.TypeDir
		case tree.Link:
			h.Typeflag, h.Linkname = tar.TypeSymlink, e.Target
		default:
			h.Typeflag, h.Size = tar.TypeReg, e.Bytes
			if !e.Executable {
				h.Mode = 0644
			}
		}
		if total += h.Size; total > 2*keptBytes {
			return errors.New("the downloads are too large to keep")
		}
		if err := w.WriteHeader(h); err != nil || f == nil {
			return err
		}
		_, err := io.CopyN(w, f, e.Bytes)
		return err
	})
	if err = errors.Join(err, w.Close(), out.Close()); err != nil {
		return errors.Join(err, os.Remove(tmp), removeIfThere(filepath.Join(store, keptWheels)))
	}
	data, err := json.Marshal(keptCache{inputs, fmt.Sprintf("%x", sum.Sum(nil))})
	if err != nil {
		return err
	}
	return errors.Join(os.Rename(tmp, filepath.Join(store, keptWheels)), os.WriteFile(filepath.Join(store, keptWheelsList), data, 0600))
}

func removeIfThere(name string) error {
	if err := os.Remove(name); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// useKept unpacks the kept downloads if they are from the same inputs. Whatever
// is wrong with them, an empty folder is enough.
func (j *pythonJob) useKept(ctx context.Context, inputs string) (bool, error) {
	dir := filepath.Join(j.host.packageWork(), uvCache)
	empty := func() error {
		return errors.Join(os.RemoveAll(dir), os.Mkdir(dir, 0700), os.Lchown(dir, siteUser, siteGroup))
	}
	if err := empty(); err != nil {
		return false, err
	}
	store, err := j.host.siteStore(j.in.Site, keptDownloads)
	if err != nil {
		return false, nil
	}
	var kept keptCache
	data, err := inspect.Read(filepath.Join(store, keptWheelsList), 4096)
	if err != nil || json.Unmarshal(data, &kept) != nil || kept.Inputs != inputs {
		return false, nil
	}
	f, err := inspect.Open(filepath.Join(store, keptWheels))
	if err != nil {
		return false, nil
	}
	defer f.Close()
	root, err := os.OpenRoot(dir)
	if err != nil {
		return false, err
	}
	defer root.Close()
	sum := sha256.New()
	src := io.TeeReader(f, sum)
	if err = unpackKept(ctx, src, root); err == nil {
		_, err = io.Copy(sum, f) // What comes after the end of the archive.
	}
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	if err != nil || fmt.Sprintf("%x", sum.Sum(nil)) != kept.SHA256 {
		return false, empty()
	}
	return true, nil
}

func unpackKept(ctx context.Context, src io.Reader, root *os.Root) error {
	for r := tar.NewReader(src); ; {
		h, err := r.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err = errors.Join(err, ctx.Err()); err != nil {
			return err
		}
		if err = tree.ValidName(strings.TrimSuffix(h.Name, "/")); err != nil {
			return err
		}
		switch h.Typeflag {
		case tar.TypeDir:
			err = root.Mkdir(strings.TrimSuffix(h.Name, "/"), 0755)
		case tar.TypeSymlink:
			err = root.Symlink(h.Linkname, h.Name)
		case tar.TypeReg:
			var f *os.File
			if f, err = root.OpenFile(h.Name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, h.FileInfo().Mode().Perm()&0755); err == nil {
				_, err = io.Copy(f, r)
				err = errors.Join(err, f.Close())
			}
		default:
			err = errors.New("unexpected entry in the kept downloads")
		}
		if err = errors.Join(err, root.Lchown(h.Name, siteUser, siteGroup)); err != nil {
			return err
		}
	}
}
