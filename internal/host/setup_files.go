// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/tree"
	"github.com/keelstead/keelstead/internal/wordpress"
)

// plannedForm is the approved form of a setup as its site keeps it: without any
// value, and with the files that the site starts with.
type plannedForm struct {
	management.Setup
	Tree *site.Tree `json:"tree,omitempty"`
	// Static has the choices of a static site, and Digest is then the one of its
	// public folder.
	Static *site.Static `json:"static,omitempty"`
	// Origin is the approved destination of a reverse proxy.
	Origin *site.Origin `json:"origin,omitempty"`
}

// candidate is the version that the form asks for.
func (f plannedForm) candidate(image string) site.Candidate {
	if f.Static != nil {
		return site.Candidate{Digest: f.Digest, Static: *f.Static}
	}
	if f.Origin != nil {
		return f.forward(*f.Origin)
	}
	c := site.Candidate{Image: image, Folder: f.Spec().PlainFolder(*f.Folder)}
	if f.Tree != nil {
		c.Tree = *f.Tree
	}
	return c
}

// use puts checked files into the form. From then on it has an image, as every
// other form, and the site needs the check no more.
func (f plannedForm) use(n newFiles) plannedForm {
	f.Image = n.image.Image
	_, f.Digest, _ = strings.Cut(f.Image, "@")
	f.Prepared, f.Writable, f.Tree = n.prepared.ID, n.Folders, &n.tree
	f.Start = n.tree.StartLine()
	return f
}

// takes refuses a variable of the form that the version would not start with.
func (f plannedForm) takes(list []management.SetupVariable) error {
	for _, v := range list {
		if f.Tree != nil && f.Spec().Reserves(f.candidate(f.Image), v.Name) {
			return site.InField(v.Name, folderRefusal(site.SettingTaken(v.Name)))
		}
		if err := f.Spec().TakesVariables(f.candidate(f.Image), []string{v.Name + "=" + v.Value}); err != nil {
			return site.InField(v.Name, folderRefusal(err))
		}
	}
	return nil
}

// names are the variables that the site will have.
func (f plannedForm) names(p management.DeploymentPlan) []string {
	names := slices.Clone(p.Supplied)
	for _, v := range f.Variables {
		names = append(names, v.Name)
	}
	if f.Key != nil {
		names = append(names, "APP_KEY")
	}
	return names
}

// checkedFiles finds the files that a form for a new site was checked with.
func (m SiteManager) checkedFiles(db *inventory.Store, form management.Setup) (f newFiles, from site.Source, err error) {
	if ready, err := db.FilesReady(); err != nil {
		return f, from, err
	} else if !ready {
		return f, from, folderRefusal(site.FilesUpgrade)
	}
	r, err := m.newSiteCheck(form.Prepared)
	if err != nil {
		return f, from, err
	}
	kind := form.SiteWordPress()
	if w := form.WordPress; w != nil {
		if !r.Fetched || r.Language != cmp.Or(w.Language, wordpress.English) || r.View.Detected == nil || r.View.Detected.Preset != form.Preset {
			return f, from, agent.Refusal("prepared_changed")
		}
		form.Writable = wordpressFolders(w.Mode)
	} else if r.Fetched {
		return f, from, agent.Refusal("invalid") // Its form asks for an administrator.
	}
	if f.nextSettings, err = formFiles(form); err != nil {
		return f, from, err
	}
	images := m.images(form.Type)
	at := slices.IndexFunc(images, func(p engine.OwnImage) bool { return p.Image == r.Image })
	if at < 0 {
		return f, from, agent.Refusal("prepared_changed")
	}
	f.image = images[at]
	if form.Python != f.image.Python || !slices.Equal(form.Groups, r.Groups) {
		return f, from, agent.Refusal("prepared_changed") // The files were checked for something else.
	}
	f.groups = r.Groups
	if f.prepared, from, err = r.first(); err != nil {
		return f, from, err
	}
	p := f.prepared
	f.tree = f.of(site.Tree{Files: p.Files, Origin: p.Origin, Revision: p.Revision, Name: p.Name})
	if f.tree.WordPress, err = r.wordpressIn(kind.Mode); err != nil {
		return f, from, err
	}
	if form.WordPress != nil {
		f.tree.PHP = site.WordPressPHP().Encode()
	}
	return f, from, m.fitsForm(form.Type, f.tree, f.folders(), *form.Folder)
}

// newSiteCheck reads a finished check that belongs to no site, so that the
// inventory does not know it.
func (m SiteManager) newSiteCheck(id string) (r checkRecord, err error) {
	const changed = agent.Refusal("prepared_changed")
	if !backup.ValidID(id) {
		return r, changed
	}
	c, err := readCheck(filepath.Join(m.host.incoming(), checkPrefix+id))
	if errors.Is(err, fs.ErrNotExist) {
		return r, changed
	}
	if err != nil {
		return r, err
	}
	// Not old(): that one is false for a check that somebody holds.
	if c.bad || time.Since(c.started()) >= waitingTime || c.rec.View.State != "ready" || c.rec.View.Site != "" {
		return r, changed
	}
	return c.rec, nil
}

// first is what a new site keeps of its check, and where its files come from.
func (r checkRecord) first() (p inventory.Prepared, from site.Source, err error) {
	report, err := json.Marshal(r)
	if err != nil {
		return p, from, err
	}
	if from = r.From; r.Origin != "github" {
		from = site.Source{Folder: from.Folder}
	}
	return r.prepared(string(report)), from, nil
}

// formFiles are the first folders and commands of a site, before it has any.
func formFiles(form management.Setup) (f nextSettings, err error) {
	if _, err = management.WritableFolders(form.Writable, *form.Folder, form.Spec().OwnStart()); err != nil {
		return f, folderRefusal(err)
	}
	f.Folders, f.root = append([]management.WritableFolder{}, form.Writable...), *form.Folder
	if form.Spec().OwnStart() {
		words, err := site.ParseStart(form.Start)
		if err != nil {
			return f, folderRefusal(err)
		}
		f.start = site.EncodeStart(words)
	}
	if form.Commands != nil {
		// The password for the review of the form approves them.
		f.Set, f.Approved, f.commands = 1, true, site.EncodeCommands(form.Commands.Files)
	}
	return f, nil
}

// fits compares files with the folders that a form names. The version is checked
// again when it starts.
func (m SiteManager) fits(files string, folders []site.Folder, root string) error {
	list, err := tree.Read(m.host.treeRoot(), files)
	if err != nil {
		return errors.Join(agent.Refusal("prepared_changed"), err)
	}
	if !list.HasFolder(root) {
		return folderRefusal(site.FolderMissing)
	}
	var writable []string
	for _, w := range folders {
		if !list.HasFolder(w.Path) {
			return folderRefusal(site.FoldersMissing)
		}
		writable = append(writable, w.Path)
	}
	if _, err = list.Visitors(root, writable); err != nil {
		return errors.Join(folderRefusal(site.FoldersAddress), err)
	}
	return nil
}

// fitsForm does so for each type. The program of a site with a start command serves its files
// itself, but the site must not be able to change what it starts.
func (m SiteManager) fitsForm(kind string, t site.Tree, folders []site.Folder, root string) error {
	if t.Start == "" {
		return m.fits(t.Files, folders, root)
	}
	list, err := tree.Read(m.host.treeRoot(), t.Files)
	if err != nil {
		return errors.Join(agent.Refusal("prepared_changed"), err)
	}
	if !list.HasFolder(cmp.Or(root, ".")) {
		return folderRefusal(site.FolderMissing)
	}
	if slices.ContainsFunc(folders, func(f site.Folder) bool { return !list.HasFolder(f.Path) }) {
		return folderRefusal(site.FoldersMissing)
	}
	return m.startFits(kind, t.Files, t.Start, root, paths(folders))
}

// holdCheck keeps the clean-up away from the check of a new site until the site
// names its files itself. Call it before the lock of the server, see
// incoming.go. A clean-up that runs already ends first.
func (m SiteManager) holdCheck(ctx context.Context, id string) (func(), error) {
	short, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	done, err := m.host.openIncoming(short)
	if err != nil {
		return nil, err
	}
	defer done()
	f, err := tryLock(filepath.Join(m.host.incoming(), checkPrefix+id))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, agent.Refusal("prepared_changed")
	}
	if err != nil {
		return nil, err
	}
	if f == nil {
		return nil, context.DeadlineExceeded // Another request for it goes on.
	}
	return func() { f.Close() }, nil
}

// otherFiles takes another check for a setup that did not finish. What the first
// one changed on the site stays.
func (m SiteManager) otherFiles(ctx context.Context, db *inventory.Store, s site.Site, c inventory.PlannedChange, f plannedForm, given *management.Setup) (inventory.PlannedChange, plannedForm, newFiles, error) {
	var n newFiles
	if f.Tree == nil || s.Revision > 0 || given.SPA != nil || f.WordPress != nil {
		return c, f, n, agent.Refusal("invalid")
	}
	saved, err := nextFiles(db, s)
	if err != nil {
		return c, f, n, err
	}
	if given.Writable != nil {
		// They become the list of the site, as those of the first form did.
		if _, err = management.WritableFolders(given.Writable, *f.Folder, s.OwnStart()); err != nil {
			return c, f, n, folderRefusal(err)
		}
		saved.Folders, c.Folders = given.Writable, siteFolders(given.Writable)
	}
	if s.OwnStart() {
		// Until a version is online, the form has the command.
		words, e := site.ParseStart(cmp.Or(given.Start, f.Start))
		if e != nil {
			return c, f, n, folderRefusal(e)
		}
		saved.start, saved.root, saved.written = site.EncodeStart(words), *f.Folder, given.Start != ""
	}
	if n, err = m.filesFor(ctx, db, s, given.Prepared, saved); err != nil {
		return c, f, n, err
	}
	if err = m.fitsForm(s.Type, n.tree, n.folders(), *f.Folder); err != nil {
		return c, f, n, err
	}
	f = f.use(n)
	c, err = replan(c, f, n.image.Image)
	return c, f, n, err
}

// savedAgain goes on with the files of a setup. Its folders and commands can have
// been saved again since then. Changed says so.
func (m SiteManager) savedAgain(db *inventory.Store, s site.Site, c inventory.PlannedChange, f plannedForm) (_ inventory.PlannedChange, _ plannedForm, saved nextSettings, changed bool, err error) {
	if f.Tree == nil || s.Revision > 0 || f.Static != nil {
		return c, f, saved, false, nil
	}
	if saved, err = nextFiles(db, s); err != nil {
		return c, f, saved, false, err
	}
	saved.start, saved.root = f.Tree.Start, *f.Folder
	next := saved.of(*f.Tree)
	if changed = next != *f.Tree; !changed {
		return c, f, saved, false, nil
	}
	if err = m.fitsForm(s.Type, next, saved.folders(), *f.Folder); err != nil {
		return c, f, saved, false, err
	}
	f.Tree, f.Writable = &next, saved.Folders
	c, err = replan(c, f, c.Image)
	return c, f, saved, true, err
}

// replan lets a setup go on with another version. That one needs its own check
// and migration.
func replan(c inventory.PlannedChange, f plannedForm, image string) (inventory.PlannedChange, error) {
	options, err := json.Marshal(f)
	if err != nil {
		return c, err
	}
	c.Image, c.Options, c.Stages = image, string(options), slices.Clone(c.Stages)
	for i, v := range c.Stages {
		if v.Name == "check" || v.Name == "migrate" || v.Name == "online" {
			c.Stages[i].State = "planned"
		}
	}
	return c, nil
}
