// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"cmp"
	"context"
	"os"
	"path"
	"runtime"
	"slices"
	"strings"

	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/tree"
	"github.com/keelstead/keelstead/templates"
)

// pythonWorkflow adds the workflow that installs the packages at GitHub.
func (m SiteManager) pythonWorkflow(s site.Site, source site.Source, groups []string, out *management.CIAccess) error {
	if !s.Active.FromFiles() {
		return nil
	}
	image, err := m.image("python", m.release(s))
	if err != nil || templates.PythonImages[image.Version+"/"+runtime.GOARCH] == "" {
		out.WorkflowReason = management.CIPythonVersion // The keys on this page still work.
		return nil
	}
	v := templates.Python{Domain: s.Domain, Folder: source.Folder, Version: image.Version, Processor: runtime.GOARCH, Branch: source.Branch, Groups: groups}
	text, ok := v.Workflow()
	if !ok {
		out.WorkflowReason = management.CIProjectFolder
		if source.Branch != "" && !templates.SafeBranch(source.Branch) {
			out.WorkflowReason = management.CIBranchName
		}
		return nil
	}
	v.InRepository = true
	other, _ := v.Workflow()
	out.Offer(text, other, templates.Path(s.Domain))
	return nil
}

// packageGroups are those of the next version of a Python site.
func packageGroups(db *inventory.Store, s site.Site) ([]string, error) {
	if s.Type != "python" {
		return nil, nil
	}
	return db.PackageGroups(s.ID)
}

// goWorkflow adds the workflow that builds the program that is online.
func (m SiteManager) goWorkflow(ctx context.Context, s site.Site, out *management.CIAccess) error {
	if !s.Active.FromFiles() {
		return nil
	}
	all, list, err := m.programsOf(ctx, s.Active)
	if err != nil {
		return err
	}
	at := startedProgram(s.Active)
	v := templates.Go{Domain: s.Domain, Main: ".", Program: at, Processor: runtime.GOARCH, Branch: out.Branch, Pack: besidePrograms(list, all)}
	if i := slices.IndexFunc(all, func(p readyProgram) bool { return p.path == at }); i >= 0 && templates.MainPackage(all[i].Main) {
		v.Main = all[i].Main
	}
	out.MainPackage = &v.Main
	text, ok := v.Workflow()
	if len(v.Pack) > maxPack || !ok {
		out.WorkflowReason = management.CIPackNames
		if out.Branch != "" && !templates.SafeBranch(out.Branch) {
			out.WorkflowReason = management.CIBranchName
		}
		return nil
	}
	out.Pack, v.InRepository = v.Pack, true
	other, _ := v.Workflow()
	out.Offer(text, other, templates.Path(s.Domain))
	return nil
}

// programsOf finds the finished programs of a version again.
func (m SiteManager) programsOf(ctx context.Context, c site.Candidate) (all []readyProgram, list tree.List, err error) {
	if list, err = tree.Read(m.host.treeRoot(), c.Tree.Files); err != nil {
		return nil, list, err
	}
	app, err := tree.Dir(m.host.treeRoot(), c.Tree.Files)
	if err != nil {
		return nil, list, err
	}
	root, err := os.OpenRoot(app)
	if err != nil {
		return nil, list, err
	}
	defer root.Close()
	all, err = programsIn(ctx, root.FS(), list)
	return all, list, err
}

// startedProgram is the place of the program that the start command names.
func startedProgram(c site.Candidate) string {
	words, err := c.Tree.StartWords()
	if err != nil || len(words) == 0 || path.IsAbs(words[0]) {
		return ""
	}
	return path.Join(cmp.Or(c.Folder, "."), words[0])
}

// besidePrograms names what a version has beside its programs, in as few lines
// as possible.
func besidePrograms(list tree.List, all []readyProgram) (names []string) {
	holds := func(name string) bool {
		return slices.ContainsFunc(all, func(p readyProgram) bool { return p.path == name || strings.HasPrefix(p.path, name+"/") })
	}
	named := map[string]bool{}
	for _, e := range list.Entries {
		// A folder comes before what is in it.
		if dir := path.Dir(e.Path); named[dir] {
			named[e.Path] = true
		} else if !holds(e.Path) {
			named[e.Path] = true
			names = append(names, e.Path)
		}
	}
	return names
}
