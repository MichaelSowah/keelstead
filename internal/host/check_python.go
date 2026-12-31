// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/archive"
	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/inspect"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/pybuild"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/tree"
	"github.com/keelstead/keelstead/internal/wheel"
)

// moduleMissing is the code for a start command that names a program or a module
// which is neither in the project nor in one of its packages.
const moduleMissing = "module_missing"

func (o checkOrder) python() bool { return o.site.Type == "python" }

// wantsPackages reports whether Keelstead has to install the packages. It
// leaves a folder alone that the project brings.
func (r *checkRun) wantsPackages(p archive.Plan) (bool, error) {
	if slices.ContainsFunc(r.folders(), inPackages) {
		// Such a folder would also look as if the project brought its packages.
		return false, folderRefusal(site.FoldersModules)
	}
	if p.HasFolder(site.PackagesFolder) {
		return false, nil
	}
	if r.rec.Origin == "ci" {
		return false, errors.Join(agent.Refusal("vendor_missing"), errors.New("files from CI need the folder "+site.PackagesFolder))
	}
	if _, missing := wheel.List(p.Has); missing != nil {
		return false, packageCodes(missing, wheel.Runtime)
	}
	return true, nil
}

// bringPackages chooses the version of Python for a new site and installs the
// packages for it.
func (r *checkRun) bringPackages(ctx context.Context, res archive.Result, draft *tree.Draft, install bool) error {
	if r.suggest {
		if err := r.choosePython(ctx, res, draft, install); err != nil {
			return err
		}
	}
	if install {
		return r.install(ctx, draft)
	}
	r.skip("packages")
	r.rec.View.Packages = &management.Packages{State: "sent", Count: len(pythonPackages(draft.List()))}
	return nil
}

func (r *checkRun) choosePython(ctx context.Context, res archive.Result, draft *tree.Draft, install bool) error {
	// The one for new sites comes first, then the newest.
	images := slices.Clone(r.m.images("python"))
	if at := slices.IndexFunc(images, func(i engine.OwnImage) bool { return i.Image == r.image.Image }); at > 0 {
		images = slices.Insert(slices.Delete(images, at, at+1), 0, r.image)
	}
	var versions []string
	for _, i := range images {
		versions = append(versions, i.Version)
	}
	if !install {
		// Packages that came with the files fit only one version.
		root, err := draft.Open()
		if err != nil {
			return err
		}
		defer root.Close()
		b := pybuild.New(root.FS(), draft.List())
		for _, i := range images {
			foreign, err := b.Foreign(ctx, runtime.GOARCH, i.Python)
			if err != nil {
				return err
			}
			if len(foreign) == 0 {
				r.use(i)
				return nil
			}
		}
		return nil
	}
	wanted := pybuild.Wanted(func(name string) []byte {
		if text, ok := res.Texts[name]; ok {
			return text
		}
		f, err := inspect.Open(filepath.Join(r.project(), name))
		if err != nil {
			return nil
		}
		defer f.Close()
		text, _ := io.ReadAll(io.LimitReader(f, 64<<10)) // It is at the top of a list.
		return text
	}, versions)
	if at := slices.Index(versions, wanted); at >= 0 {
		r.use(images[at])
	}
	return nil
}

// inspectPython reads the project with its packages, suggests the values of the
// form and refuses what cannot start.
func (r *checkRun) inspectPython(ctx context.Context, files fs.FS, list tree.List) error {
	limit, cancel := context.WithTimeout(ctx, unpackTime)
	defer cancel()
	b := pybuild.New(files, list)
	b.Anywhere = slices.ContainsFunc(r.names, func(name string) bool {
		return slices.Contains([]string{"PYTHONPATH", "GUNICORN_CMD_ARGS", "UVICORN_APP_DIR"}, name)
	})
	b.Writable = r.folders()
	found := b.Look()
	v := &r.rec.View
	d := &management.Detected{Preset: "other", Root: ".", Writable: []management.WritableFolder{}, Commands: []management.CommandLine{}, Health: "/",
		Python: v.Python, Framework: strings.ToLower(found.Framework), PythonPath: found.Path}
	v.Detected = d
	for _, f := range found.Folders {
		if b.Kind(f.Path) != "" && !b.HasFolder(f.Path) {
			continue // A file has this name.
		}
		d.Writable = append(d.Writable, management.NewFolder(site.Folder{Path: f.Path, Kept: f.Kept}, []string{}))
	}
	if found.Collect != "" {
		d.Commands = append(d.Commands, suggested(site.Command{Text: found.Collect, Limit: 5}))
	}
	if found.Migrate != "" {
		line := suggested(site.Command{Text: found.Migrate, Limit: 15})
		d.Migration = &line
	}
	words, dir := r.start, r.site.Active.Folder
	if found.Start != nil {
		d.Start = site.CommandLine(found.Start)
	}
	if words == nil {
		words, dir = found.Start, "."
	}
	folders := r.folders()
	r.notice("writable_code", b.Writes(folders))
	r.notice("sqlite", b.Databases(folders))
	if found.Debug != "" {
		r.notice("debug", []string{found.Debug})
	}
	if found.AsksHosts && !answersFor(found.Hosts, r.site.Domain) {
		hosts := found.Hosts
		if len(hosts) == 0 {
			hosts = []string{"ALLOWED_HOSTS"}
		}
		r.notice("allowed_hosts", hosts)
	}
	if words != nil {
		v.Command = site.CommandLine(words)
		if err := pythonStarts(b, words, dir, folders); err != nil {
			return err
		}
	}
	foreign, err := b.Foreign(limit, runtime.GOARCH, r.image.Python)
	if err != nil {
		return timed(limit, ctx, err, unpackTime)
	}
	if len(foreign) == 0 {
		return nil
	}
	refusal := &management.CheckRefusal{Code: wrongPlatform, Found: int64(len(foreign)), Text: "packages were compiled for another system or another version of Python: " + foreign[0].Package}
	for _, p := range foreign[:min(len(foreign), noticeItems)] {
		refusal.Packages = append(refusal.Packages, management.BuildPackage{Name: archive.Shown(p.Package), Systems: p.Systems})
	}
	return refusal
}

// answersFor reads ALLOWED_HOSTS as Django does. Nobody knows the domain of a
// new site yet.
func answersFor(hosts []string, domain string) bool {
	return domain != "" && slices.ContainsFunc(hosts, func(h string) bool {
		h = strings.ToLower(h)
		return h == domain || strings.HasPrefix(h, ".") && (strings.HasSuffix(domain, h) || h[1:] == domain)
	})
}

// pythonStarts looks for what the start command loads. The site must not be able
// to change it.
func pythonStarts(b *pybuild.Build, words []string, dir string, folders []string) error {
	missing := func(name string) error {
		return &management.CheckRefusal{Code: moduleMissing, Entry: archive.Shown(name), Text: "the start command names " + archive.Shown(name) + ", which is neither in the project nor in one of its packages"}
	}
	if program := words[0]; !strings.Contains(program, "/") && !b.Program(program) {
		return missing(program)
	}
	// What is unclear matters only beside writable folders, see startIsKept.
	loaded, _ := site.StartFiles(words, path.Join(site.ProjectFolder, dir))
	var files []string
	for _, l := range loaded {
		if path.IsAbs(l.Path) {
			continue
		}
		if file := b.Find(l); file != "" {
			files = append(files, file)
		} else if !l.Optional {
			return missing(l.Name)
		}
	}
	return startIsKept(b.List, words, dir, files, folders)
}

// pythonPackages are the installed packages with their versions.
func pythonPackages(list tree.List) map[string]string {
	all := map[string]string{}
	for _, e := range list.Entries {
		dir, name := path.Split(e.Path)
		if name, ok := strings.CutSuffix(name, ".dist-info"); ok && dir == site.PackagesFolder+"/" && e.Kind == tree.Folder {
			name, version, _ := strings.Cut(name, "-")
			all[wheel.Normal(name)] = version
		}
	}
	return all
}

// changedPackages counts what came, went or has another version.
func changedPackages(old, now map[string]string) (n int) {
	for name, version := range now {
		if was, ok := old[name]; !ok || was != version {
			n++
		}
	}
	for name := range old {
		if _, ok := now[name]; !ok {
			n++
		}
	}
	return n
}
