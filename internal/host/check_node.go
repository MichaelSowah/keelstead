// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"runtime"
	"slices"
	"strings"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/archive"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/nodebuild"
	"github.com/keelstead/keelstead/internal/pybuild"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/tree"
)

// Codes of a Node.js build that cannot run here.
const (
	packagesMissing = "packages_missing"
	wrongPlatform   = "wrong_platform"
)

func (o checkOrder) node() bool { return o.site.Type == "node" }

// look returns what reads the files of a type without a server of their own. It
// is nil for PHP.
func (r *checkRun) look() func(context.Context, fs.FS, tree.List) error {
	switch r.site.Type {
	case "node":
		return r.inspect
	case "python":
		return r.inspectPython
	case "go":
		return r.inspectPrograms
	case "static":
		return r.findPublic
	}
	return nil
}

// foundBuild describes a project of any type but PHP.
func (r *checkRun) foundBuild(res archive.Result) {
	v := &r.rec.View
	v.Files, v.Bytes = len(res.Files), res.Bytes
	v.Packages = &management.Packages{State: "none"}
	r.notice("left_out", res.LeftOut)
	if res.Pointers {
		r.notice("lfs", []string{".gitattributes"})
	}
	if r.site.OwnStart() {
		r.rec.Example = exampleNames(res.Texts[".env.example"])
	}
}

// inspect reads a Node.js build, suggests the values of the form and refuses
// what cannot start. It does so again for files that were checked before,
// because the version, the command and the folders can be others.
func (r *checkRun) inspect(ctx context.Context, files fs.FS, list tree.List) error {
	if err := r.step("packages"); err != nil {
		return err
	}
	limit, cancel := context.WithTimeout(ctx, unpackTime)
	defer cancel()
	images := r.m.images("node")
	var versions []string
	for _, p := range images {
		versions = append(versions, p.Version)
	}
	b := nodebuild.New(files, list)
	found := b.Look(versions)
	v := &r.rec.View
	d := &management.Detected{Preset: "other", Root: ".", Writable: []management.WritableFolder{}, Commands: []management.CommandLine{}, Health: "/"}
	v.Detected = d
	if at := slices.Index(versions, found.Node); at >= 0 {
		d.Node = images[at].Node
		if r.suggest {
			r.use(images[at])
		}
	}
	for _, name := range found.Folders {
		d.Writable = append(d.Writable, management.WritableFolder{Path: name, Kind: management.VersionFolder, LeaveOut: []string{}})
	}
	words, dir := r.start, r.site.Active.Folder
	if found.Start != nil {
		d.Start = site.CommandLine(found.Start)
	}
	if words == nil {
		words, dir = found.Start, "."
	}
	if found.NoStyles {
		r.notice("styles_missing", []string{".next/static"})
	}
	folders := r.folders()
	r.notice("writable_code", b.Writes(folders))
	if words != nil {
		v.Command = site.CommandLine(words)
		if err := startsFrom(b, list, words, dir, folders); err != nil {
			return err
		}
	}
	foreign, err := b.Foreign(limit, nodebuild.Server{Arch: runtime.GOARCH, ABI: r.image.ABI})
	if err != nil {
		return timed(limit, ctx, err, unpackTime)
	}
	if len(foreign) == 0 {
		return nil
	}
	refusal := &management.CheckRefusal{Code: wrongPlatform, Found: int64(len(foreign)), Text: "packages were compiled for another system: " + foreign[0].Package}
	for _, p := range foreign[:min(len(foreign), noticeItems)] {
		refusal.Packages = append(refusal.Packages, management.BuildPackage{Name: archive.Shown(p.Package), Systems: p.Systems})
	}
	return refusal
}

// startsFrom looks for what the start command loads, and for the packages that these
// files ask for. The site must not be able to change them.
func startsFrom(b *nodebuild.Build, list tree.List, words []string, dir string, folders []string) error {
	// What is unclear matters only beside writable folders, see below.
	loaded, _ := site.StartFiles(words, path.Join(site.ProjectFolder, dir))
	var files, missing []string
	for _, l := range loaded {
		if l.Package != "" {
			if !b.Installed(dir, l.Package) {
				missing = append(missing, l.Package)
			}
			continue
		}
		if path.IsAbs(l.Path) {
			continue // A part of the image, or one of the folders that the rule below refuses.
		}
		file := b.Find(l)
		if file != "" {
			files = append(files, file)
		} else if !l.Optional {
			return &management.CheckRefusal{Code: string(site.StartMissing), Entry: archive.Shown(l.Name), Text: site.StartMissing.Error() + ": " + archive.Shown(l.Name)}
		}
	}
	if err := startIsKept(list, words, dir, files, folders); err != nil {
		return err
	}
	for _, file := range files {
		missing = append(missing, b.Missing(file)...)
	}
	slices.Sort(missing)
	missing = slices.Compact(missing)
	if len(missing) == 0 {
		return nil
	}
	refusal := &management.CheckRefusal{Code: packagesMissing, Found: int64(len(missing)), Text: "the build has no package " + archive.Shown(missing[0]) + "; add node_modules without the development packages"}
	for _, p := range missing[:min(len(missing), noticeItems)] {
		refusal.Packages = append(refusal.Packages, management.BuildPackage{Name: archive.Shown(p)})
	}
	return refusal
}

// startIsKept refuses a start command whose files the site could change. Files
// are the real paths of what it loads.
func startIsKept(list tree.List, words []string, dir string, files, folders []string) error {
	var writable []site.Folder
	for _, f := range folders {
		writable = append(writable, site.Folder{Path: f})
	}
	if err := site.ValidStartFolders(writable, words, path.Join(site.ProjectFolder, dir)); err != nil {
		return folderRefusal(err)
	}
	resolve := list.Resolver()
	for _, file := range files {
		// The names were fine. Now where their links lead.
		if at, err := resolve(file, folders); err != nil || at != file {
			return folderRefusal(site.FoldersStart)
		}
	}
	return nil
}

// startFits looks again at the start command of a version, right before it is
// used: the command and the writable folders can be others than in the check.
func (m SiteManager) startFits(kind, files, start, dir string, folders []string) error {
	words, err := site.Tree{Start: start}.StartWords()
	if err != nil {
		return folderRefusal(err)
	}
	b, list, done, err := m.openBuild(files)
	if err != nil {
		return errors.Join(agent.Refusal("prepared_changed"), err)
	}
	defer done()
	switch kind {
	case "python":
		// The check knew the variables of the site, and refused what is missing.
		project := pybuild.New(b.Files, list)
		project.Anywhere, project.Writable = true, folders
		err = pythonStarts(project, words, dir, folders)
	case "go":
		err = programStarts(b.View, words, dir, folders)
	default:
		err = startsFrom(b, list, words, dir, folders)
	}
	var refusal *management.CheckRefusal
	if errors.As(err, &refusal) {
		return errors.Join(agent.Refusal(refusal.Code), err)
	}
	return err
}

// variablesFit follows the links of the build that a variable names. The names
// themselves were fine.
func (m SiteManager) variablesFit(s site.Spec, c site.Candidate, values, folders []string) error {
	if c.Tree.Start == "" || len(folders) == 0 {
		return nil
	}
	b, list, done, err := m.openBuild(c.Tree.Files)
	if err != nil {
		return err
	}
	defer done()
	resolve := list.Resolver()
	for _, v := range values {
		name, value, _ := strings.Cut(v, "=")
		for _, l := range s.LoadedByVariables(c, name, value) {
			if l.Package != "" || path.IsAbs(l.Path) {
				continue
			}
			for _, at := range b.Names(l) {
				real, err := resolve(at, folders)
				if err != nil || slices.ContainsFunc(folders, func(f string) bool { return real == f || strings.HasPrefix(real, f+"/") }) {
					if s.Type != "node" {
						return fmt.Errorf("%w: %s", site.ProgramSetting, name)
					}
					return fmt.Errorf("%w: %s", site.NodeSetting, name)
				}
			}
		}
	}
	return nil
}

func (m SiteManager) openBuild(files string) (*nodebuild.Build, tree.List, func() error, error) {
	list, err := tree.Read(m.host.treeRoot(), files)
	if err != nil {
		return nil, list, nil, err
	}
	app, err := tree.Dir(m.host.treeRoot(), files)
	if err != nil {
		return nil, list, nil, err
	}
	root, err := os.OpenRoot(app)
	if err != nil {
		return nil, list, nil, err
	}
	return nodebuild.New(root.FS(), list), list, root.Close, nil
}

// inspectTree is inspect for files that are published already.
func (r *checkRun) inspectTree(ctx context.Context, name string, list tree.List) error {
	if !r.site.OwnStart() {
		return nil
	}
	look := r.look()
	app, err := tree.Dir(r.m.host.treeRoot(), name)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(app)
	if err != nil {
		return err
	}
	defer root.Close()
	return look(ctx, root.FS(), list)
}

// startWords is the command that a check looks at: the one of the form, or the
// saved one of the site.
func (o *checkOrder) startWords(line string) (err error) {
	if !o.site.OwnStart() {
		if line != "" {
			return agent.Refusal("invalid")
		}
		return nil
	}
	if line != "" {
		if o.start, err = site.ParseStart(line); err == nil {
			o.rec.Start = site.EncodeStart(o.start)
		}
		return folderRefusal(err)
	}
	if o.site.Active.FromFiles() {
		o.start, err = o.site.Active.Tree.StartWords()
	}
	return folderRefusal(err)
}
