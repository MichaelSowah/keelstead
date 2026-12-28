// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"encoding/json"
	"errors"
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
	prepared inventory.Prepared
	image    engine.PHPImage
	tree     site.Tree
	folders  []site.Folder
}

// chosenFiles finds the files of a review again. Call it under the lock of the
// server, see preparedFor, and record the version before that lock ends.
func (m SiteManager) chosenFiles(ctx context.Context, db *inventory.Store, s site.Site, id string) (f newFiles, err error) {
	folders, commands, err := nextFolders(s)
	if err != nil {
		return f, err
	}
	return m.filesFor(ctx, db, s, id, folders, commands)
}

func (m SiteManager) filesFor(ctx context.Context, db *inventory.Store, s site.Site, id string, folders []site.Folder, commands string) (f newFiles, err error) {
	const changed = agent.Refusal("prepared_changed")
	if err = takesFiles(db, s); err != nil {
		return f, err
	}
	ready, err := db.PreparedFiles(ctx, s.ID)
	if err != nil {
		return f, err
	}
	images := m.phpImages()
	at := slices.IndexFunc(ready, func(p inventory.Prepared) bool { return p.ID == id })
	which := -1
	if at >= 0 {
		which = slices.IndexFunc(images, func(p engine.PHPImage) bool { return p.Image == ready[at].Image })
	}
	if which < 0 {
		return f, changed
	}
	f.image, f.folders = images[which], folders
	if f.prepared, err = m.preparedFor(ctx, db, s, id, f.image, f.folders); err != nil {
		return f, err
	}
	p := f.prepared
	f.tree = site.Tree{Files: p.Files, Folders: site.EncodeFolders(f.folders), Commands: commands, Origin: p.Origin, Revision: p.Revision, Name: p.Name}
	return f, nil
}

// stageFiles are files that were checked for the site, for its staging copy. The
// copy keeps its own folders, and begins with those of the site.
func (m SiteManager) stageFiles(ctx context.Context, db *inventory.Store, prod, stage site.Site, id string) (f newFiles, err error) {
	owner := stage
	if !stage.Active.FromFiles() {
		owner = prod
	}
	folders, commands, err := nextFolders(owner)
	if err != nil {
		return f, err
	}
	if err = takesFiles(db, stage); err != nil {
		return f, err
	}
	return m.filesFor(ctx, db, prod, id, folders, commands)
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
		r := site.Release{Image: f.image.Image, Folder: stage.Active.Folder, Names: stage.Active.Names, Serving: in.Answers(), Tree: f.tree}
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
		f, e := m.chosenFiles(ctx, db, s, id)
		if e == nil && s.Active.ID == "" {
			f, e = m.firstFiles(ctx, db, s, f)
		}
		if e == nil {
			e = f.verified(ctx, m)
		}
		if e == nil {
			c, e = m.launchPrivate(ctx, db, s, site.Release{Image: f.image.Image, Folder: chosenFolder(s, folder), Names: s.Active.Names, Tree: f.tree}, expected, "")
		}
		return e
	})
	return
}

func (m SiteManager) firstFiles(ctx context.Context, db *inventory.Store, s site.Site, f newFiles) (newFiles, error) {
	var r checkRecord
	if err := json.Unmarshal([]byte(f.prepared.Report), &r); err != nil {
		return f, err
	}
	folders, err := management.WritableFolders(r.View.Writable)
	if err != nil {
		return f, folderRefusal(err)
	}
	return m.filesFor(ctx, db, s, f.prepared.ID, folders, "")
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

// nextFolders are the writable folders of the next version and its commands that
// create files. Until Step D of v0.4.5 saves them for the site, they are those of
// the version that is online.
func nextFolders(s site.Site) (folders []site.Folder, commands string, err error) {
	if s.Active.FromFiles() {
		folders, err = s.Active.WritableFolders()
	}
	return folders, s.Active.Tree.Commands, err
}

// verified reads every file again, so that damaged ones are refused before
// anything happens and not after the backup.
func (f newFiles) verified(ctx context.Context, m SiteManager) error {
	if _, err := tree.Verify(ctx, m.host.treeRoot(), f.tree.Files); err != nil {
		return errors.Join(agent.Refusal("prepared_changed"), err)
	}
	return nil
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
		v.Commit.Online = v.Commit.ID == s.Active.Tree.Revision
	}
	commands, err := f.tree.FileCommands()
	if err != nil {
		return err
	}
	for _, c := range commands {
		p.FileCommands = append(p.FileCommands, c.Text)
	}
	p.Project, p.Folders = v, management.FolderRows(f.folders)
	if s.Active.ID != "" {
		p.CurrentPHP = m.phpVersion(s)
	}
	return nil
}
