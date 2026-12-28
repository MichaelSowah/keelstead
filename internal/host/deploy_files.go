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
	prepared inventory.Prepared
	image    engine.PHPImage
	tree     site.Tree
	folders  []site.Folder
}

// chosenFiles finds the files of a review again. Call it under the lock of the
// server, see preparedFor, and record the version before that lock ends.
func (m SiteManager) chosenFiles(ctx context.Context, db *inventory.Store, s site.Site, id string) (f newFiles, err error) {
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
	f.image = images[which]
	var commands string
	if f.folders, commands, err = nextFolders(s); err != nil {
		return f, err
	}
	if f.prepared, err = m.preparedFor(ctx, db, s, id, f.image, f.folders); err != nil {
		return f, err
	}
	p := f.prepared
	f.tree = site.Tree{Files: p.Files, Folders: site.EncodeFolders(f.folders), Commands: commands, Origin: p.Origin, Revision: p.Revision, Name: p.Name}
	return f, nil
}

// freeZip removes the ZIP of a check whose files are online now. Call it without
// the lock of the server. If it fails, the ZIP goes after a day or for a new one.
func (m SiteManager) freeZip(ctx context.Context, check string) {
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
// is now.
func (m SiteManager) reviewFiles(db *inventory.Store, s site.Site, f newFiles, p *management.DeploymentPlan) error {
	var r checkRecord
	if err := json.Unmarshal([]byte(f.prepared.Report), &r); err != nil {
		return err
	}
	list, err := tree.Read(m.host.treeRoot(), f.tree.Files)
	if err != nil {
		return errors.Join(agent.Refusal("prepared_changed"), err)
	}
	names, err := db.Settings(s, s.Config, nil)
	if err != nil {
		return err
	}
	run := checkRun{m: m, checkOrder: checkOrder{site: s, rec: r, names: slices.Collect(maps.Keys(names))}}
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
