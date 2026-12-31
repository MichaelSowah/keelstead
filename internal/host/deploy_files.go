// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"path/filepath"
	"slices"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/tree"
)

// newFiles is the version that prepared files make.
type newFiles struct {
	nextSettings
	prepared inventory.Prepared
	image    engine.OwnImage
	tree     site.Tree
	// groups are the package groups that the files of a Python site were checked
	// with. They are nil if Keelstead does not install its packages.
	groups []string
	record checkRecord
}

// release is the version that these files make.
func (f newFiles) release(r site.Release) site.Release {
	r.Image, r.Tree, r.Saved, r.Groups = f.image.Image, f.tree, true, f.groups
	return r
}

// nextSettings are the writable folders of a next version and its commands that
// create files. Set is the number of the saved commands, and 0 if there are none.
type nextSettings struct {
	Set      int64
	Approved bool
	Folders  []management.WritableFolder
	commands string
	// start is the start command of a site that needs one, and root its folder.
	start, root string
	// written says that somebody wrote the command for this review. It counts
	// more than the one that the files were checked with.
	written bool
}

// nextFiles reads both as they are saved now, see nextTree.
func nextFiles(db *inventory.Store, s site.Site) (f nextSettings, err error) {
	if _, f.commands, err = nextTree(db, s); err != nil {
		return f, err
	}
	if f.Folders, err = listedFolders(db, s.ID); err != nil {
		return f, err
	}
	set, err := db.Commands(s.ID)
	f.Set, f.Approved = set.Number, set.Approved
	f.start, f.root = s.Active.Tree.Start, s.Active.Folder
	return f, err
}

// listedFolders is nil if nobody ever saved a list for the site.
func listedFolders(db *inventory.Store, siteID string) (rows []management.WritableFolder, err error) {
	list, err := db.Folders(siteID)
	if err != nil || len(list) == 0 {
		return nil, err
	}
	rows = []management.WritableFolder{}
	for _, f := range list {
		if f.Listed {
			rows = append(rows, folderSetting(f))
		}
	}
	return rows, nil
}

func (f nextSettings) folders() (list []site.Folder) {
	for _, w := range f.Folders {
		list = append(list, site.Folder{Path: w.Path, Kept: w.Kind == management.KeptFolder})
	}
	return
}

// leaveOut is what a first version brings for its kept folders.
func (f nextSettings) leaveOut() map[string][]string {
	out := map[string][]string{}
	for _, w := range f.Folders {
		if w.Kind == management.KeptFolder && w.LeaveOut != nil {
			out[w.Path] = w.LeaveOut
		}
	}
	return out
}

// of gives a version these folders and commands.
func (f nextSettings) of(t site.Tree) site.Tree {
	t.Folders, t.Commands, t.Start = site.EncodeFolders(f.folders()), f.commands, f.start
	return t
}

// review shows them. They come before the other commands, because they run first.
func (f nextSettings) review(p *management.DeploymentPlan) error {
	list, err := site.Tree{Commands: f.commands}.FileCommands()
	if err != nil {
		return err
	}
	rest := p.Commands
	p.Commands = nil
	listFileCommands(p, list)
	p.Commands = append(p.Commands, rest...)
	p.Writable = append([]management.WritableFolder{}, f.Folders...)
	if f.Set > 0 {
		p.Set, p.Approved = f.Set, f.Approved
	}
	return nil
}

// chosenFiles finds the files of a review again. Call it under the lock of the
// server, see preparedFor, and record the version before that lock ends.
func (m SiteManager) chosenFiles(ctx context.Context, db *inventory.Store, s site.Site, id string) (f newFiles, err error) {
	saved, err := nextFiles(db, s)
	if err != nil {
		return f, err
	}
	return m.filesFor(ctx, db, s, id, saved)
}

func (m SiteManager) filesFor(ctx context.Context, db *inventory.Store, s site.Site, id string, saved nextSettings) (f newFiles, err error) {
	const changed = agent.Refusal("prepared_changed")
	if err = takesFiles(db, s); err != nil {
		return f, err
	}
	ready, err := db.PreparedFiles(ctx, s.ID)
	if err != nil {
		return f, err
	}
	images := m.images(s.Type)
	at := slices.IndexFunc(ready, func(p inventory.Prepared) bool { return p.ID == id })
	which := -1
	if at >= 0 {
		which = slices.IndexFunc(images, func(p engine.OwnImage) bool { return p.Image == ready[at].Image })
	}
	if which < 0 {
		return f, changed
	}
	f.image, f.nextSettings = images[which], saved
	if err = json.Unmarshal([]byte(ready[at].Report), &f.record); err != nil {
		return f, err
	}
	if f.record.Mode != "" {
		f.Folders = foldersIn(f.Folders, f.record.Mode)
	}
	if f.prepared, err = m.preparedFor(ctx, db, s, id, f.image, f.folders()); err != nil {
		return f, err
	}
	p := f.prepared
	if s.OwnStart() {
		if err = m.takeStart(s.Type, &f); err != nil {
			return f, err
		}
	}
	f.tree = f.of(site.Tree{Files: p.Files, Origin: p.Origin, Revision: p.Revision, Name: p.Name})
	f.tree.WordPress, err = f.record.wordpressIn(s.WordPress.Mode)
	return f, err
}

// takeStart chooses the start command: what somebody wrote for these files, or
// the one of the site. A site without any gets the one that the check found.
func (m SiteManager) takeStart(kind string, f *newFiles) error {
	var r checkRecord
	if err := json.Unmarshal([]byte(f.prepared.Report), &r); err != nil {
		return err
	}
	if kind == "python" && r.Origin != "ci" {
		f.groups = append([]string{}, r.Groups...)
	}
	if r.Start != "" && !f.written {
		f.start = r.Start
	}
	if f.start == "" {
		words, err := site.ParseStart(r.View.Command)
		if r.View.Command == "" {
			err = site.StartRequired
		}
		if err != nil {
			return folderRefusal(err)
		}
		f.start = site.EncodeStart(words)
	}
	return m.startFits(kind, f.prepared.Files, f.start, f.root, paths(f.folders()))
}

func paths(folders []site.Folder) (list []string) {
	for _, f := range folders {
		list = append(list, f.Path)
	}
	return
}

// stageFiles are files that were checked for the site, for its staging copy. The
// copy has its own folders and commands, which began with those of the site.
func (m SiteManager) stageFiles(ctx context.Context, db *inventory.Store, prod, stage site.Site, id string) (f newFiles, err error) {
	if err = takesFiles(db, stage); err != nil {
		return f, err
	}
	saved, err := nextFiles(db, stage)
	if err != nil {
		return f, err
	}
	if stage.Revision == 0 {
		saved.start, saved.root = prod.Active.Tree.Start, prod.Active.Folder
	}
	return m.filesFor(ctx, db, prod, id, saved)
}

// launchStaged starts them. The plan is the reviewed one, so these are the files
// it showed.
func (m SiteManager) launchStaged(ctx context.Context, domain string, in management.Selection, expected int64) (c site.Candidate, err error) {
	err = m.updateSite(ctx, domain, false, func(db *inventory.Store, stage site.Site) error {
		prod, e := db.StagingSource(stage)
		if e != nil {
			return e
		}
		f, e := m.stageFiles(ctx, db, prod, stage, in.Prepared)
		if e == nil {
			e = f.verified(ctx, m)
		}
		if e != nil {
			return e
		}
		r := f.release(site.Release{Folder: stage.Active.Folder, Names: stage.Active.Names, Serving: in.Answers()})
		if stage.Revision == 0 {
			r.Folder, r.Names = prod.Active.Folder, prod.Active.Names
		}
		c, e = m.launchPrivate(ctx, db, stage, r, expected, "")
		return e
	})
	return
}

// LaunchPrepared starts checked files privately, for root in a terminal. The
// site keeps its own variables and folders, and activates it like an image. The
// first version gets the folders of the check.
func (m SiteManager) LaunchPrepared(ctx context.Context, domain, id string, folder *string, expected int64) (c site.Candidate, err error) {
	err = m.updateSite(ctx, domain, false, func(db *inventory.Store, s site.Site) error {
		var f newFiles
		saved, e := nextFiles(db, s)
		if saved.root = chosenFolder(s, folder); e == nil {
			f, e = m.filesFor(ctx, db, s, id, saved)
		}
		var leaveOut map[string][]string
		if settled, err := db.FoldersSettled(s.ID); e == nil && err == nil && !settled {
			f, e = m.firstFiles(ctx, db, s, f, chosenFolder(s, folder))
			leaveOut = f.leaveOut()
		} else if e == nil {
			e = err
		}
		if e == nil {
			e = f.verified(ctx, m)
		}
		if e == nil {
			c, e = m.launchPrivate(ctx, db, s, f.release(site.Release{Folder: chosenFolder(s, folder), Names: s.Active.Names, LeaveOut: leaveOut}), expected, "")
		}
		return e
	})
	return
}

// firstFiles does so, also if an earlier first version failed.
func (m SiteManager) firstFiles(ctx context.Context, db *inventory.Store, s site.Site, f newFiles, root string) (newFiles, error) {
	var r checkRecord
	if err := json.Unmarshal([]byte(f.prepared.Report), &r); err != nil {
		return f, err
	}
	if _, err := management.WritableFolders(r.View.Writable, root, s.OwnStart()); err != nil {
		return f, folderRefusal(err)
	}
	f.Folders, f.root = r.View.Writable, root
	return m.filesFor(ctx, db, s, f.prepared.ID, f.nextSettings)
}

// freeZip removes the ZIP of a check whose files are online now. Call it without
// the lock of the server. If it fails, the ZIP goes after a day or for a new one.
func (m SiteManager) freeZip(ctx context.Context, in management.Selection) {
	check := in.Prepared
	if in.Setup != nil {
		check = in.Setup.Prepared
	}
	if check == "" {
		return
	}
	if c, err := readCheck(filepath.Join(m.host.incoming(), checkPrefix+check)); err == nil && c.rec.Upload != "" {
		_ = m.UploadCancel(ctx, c.rec.Upload)
	}
}

// verified reads every file again, so that damaged ones are refused before
// anything happens and not after the backup.
func (f newFiles) verified(ctx context.Context, m SiteManager) error {
	return m.verifiedTree(ctx, f.tree.Files)
}

func (m SiteManager) verifiedTree(ctx context.Context, files string) error {
	if _, err := tree.Verify(ctx, m.host.treeRoot(), files); err != nil {
		return errors.Join(agent.Refusal("prepared_changed"), err)
	}
	return nil
}

// givenNames are the variables that a site has: the saved ones, and those that
// Keelstead supplies with its databases.
func givenNames(db *inventory.Store, s site.Site) ([]string, error) {
	saved, err := db.Settings(s, s.Config, nil)
	if err != nil {
		return nil, err
	}
	uses, err := db.UsesNames(s)
	if err != nil {
		return nil, err
	}
	own, err := copyAddress(db, s)
	if err != nil {
		return nil, err
	}
	if own != "" {
		saved[site.AddressVariable] = site.Setting{}
	}
	names := slices.Collect(maps.Keys(saved))
	for _, d := range s.Databases() {
		if d.State == "complete" {
			names = append(names, suppliedBy(s, d, saved, uses)...)
		}
	}
	return names, nil
}

// suppliedBy names what an application gets with one database of its site.
func suppliedBy(s site.Site, d site.Database, saved map[string]site.Setting, uses bool) (names []string) {
	main := d.ID == s.Database.ID
	if main && !d.MySQL() {
		names = append(names, "PGHOST", "PGPORT", "PGUSER", "PGPASSWORD", "PGDATABASE")
	}
	if !main || supplied(d, uses) {
		names = append(names, s.DatabaseVariables(d, saved)...)
	}
	return names
}

// reviewFiles adds to a review what the check found, compared with the site as it
// is now. Names are the variables that it will have.
func (m SiteManager) reviewFiles(s site.Site, names []string, f newFiles, p *management.DeploymentPlan) error {
	var r checkRecord
	if err := json.Unmarshal([]byte(f.prepared.Report), &r); err != nil {
		return err
	}
	list, err := tree.Read(m.host.treeRoot(), f.tree.Files)
	if err != nil {
		return errors.Join(agent.Refusal("prepared_changed"), err)
	}
	run := checkRun{m: m, checkOrder: checkOrder{site: s, rec: r, names: names}}
	v := &run.rec.View
	v.Notices = slices.DeleteFunc(v.Notices, func(n management.CheckNotice) bool { return n.Code == "variables_missing" })
	run.compare(list)
	if v.Commit != nil {
		v.Commit.Online = v.Commit.ID == s.Active.Revision()
	}
	p.Project = v
	switch {
	case s.Active.ID == "":
	case s.Type == "node":
		p.CurrentNode = m.release(s)
	case s.Type == "python":
		p.CurrentPython = m.release(s)
	case s.Type == "go":
	default:
		p.CurrentPHP = m.release(s)
	}
	return f.review(p)
}
