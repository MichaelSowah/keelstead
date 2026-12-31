// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"

	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/static"
)

// changedFolder describes the active release with another folder. It keeps
// the image, bundle, origin and files, and changes nothing.
func (m SiteManager) changedFolder(db *inventory.Store, s site.Site, folder string, load func(root, id, digest string) (static.Manifest, error)) (out Prepared, err error) {
	if s.Revision == 0 {
		return out, errors.New("activate a release before choosing another folder")
	}
	c, active := &out.Candidate, s.Active
	if active.Static.Rule == site.UploadRule {
		return out, folderRefusal(site.StaticFolder)
	}
	*c = site.Candidate{Image: active.Image, Digest: active.Digest, IndexHash: active.IndexHash, Origin: active.Origin, Files: active.Files, Folder: chosenFolder(s, &folder), Tree: active.Tree.Choice()}
	out.Site = s
	if c.Folder == active.Folder {
		return out, folderRefusal(site.FolderSame)
	}
	if err = checkFolderChoice(db, s, *c); err != nil || s.Bundle(*c) == "" && c.Tree.Start == "" {
		return out, err
	}
	if c.Tree.Start != "" {
		list, err := c.WritableFolders()
		if err != nil {
			return out, err
		}
		return out, m.fitsForm(s.Type, c.Tree, list, c.Folder)
	}
	manifest, err := load(m.host.publicRoot(), s.ID, s.Bundle(*c))
	if err != nil {
		return out, err
	}
	if s.Type == "static" {
		if ready, err := db.StaticFilesReady(); err != nil {
			return out, err
		} else if ready {
			from := site.Static{Rule: staticRule(active), Origin: "terminal"}
			c.Static = nextStatic(s, from, StaticChoice{}, c.Folder, manifest)
		}
		c.IndexHash = manifest.IndexOf(*c)
		return out, folderRefusal(manifest.CheckChoice(c.Folder, c.Static))
	}
	out.Served = manifest.Serves(c.Folder)
	return out, folderRefusal(manifest.CheckFiles(c.Folder, s.Health))
}

// served counts the files a proxy release sends without the application. An
// unreadable list still shows that there are files.
func (m SiteManager) served(owner site.Site, c site.Candidate) *management.Served {
	if owner.Type != "proxy" || c.Files == "" {
		return nil
	}
	manifest, err := static.Read(m.host.publicRoot(), owner.ID, c.Files)
	if err != nil {
		return new(management.Served)
	}
	n := manifest.Serves(c.Folder)
	return &management.Served{Files: n.Files, Bytes: n.Bytes}
}

// reviewFolder describes the change from the active release to the next one.
// The files of the next release may still belong to the other environment.
// Before schema 28 it adds nothing, so reviews and their digests stay as in
// v0.3.13.
func (m SiteManager) reviewFolder(p *management.DeploymentPlan, db *inventory.Store, s, owner site.Site, next site.Candidate) error {
	if ready, err := db.FoldersReady(); err != nil || !ready {
		return err
	}
	p.CurrentFolder, p.Folder = &s.Active.Folder, &next.Folder
	p.CurrentServed, p.Served = m.served(s, s.Active), m.served(owner, next)
	// The first folder or files of a direct site change its route, and so do the
	// first choices of a static one.
	p.Reload = s.Direct() && (!s.HasFolders() && (next.Folder != "" || next.Files != "") || !s.HasChoices() && next.Static.Chosen())
	return nil
}

// ChangeFolder prepares the active release again as a private candidate with
// another folder. An empty folder selects the default.
func (m SiteManager) ChangeFolder(ctx context.Context, domain, folder string, expected int64) (out Prepared, err error) {
	err = m.updateSite(ctx, domain, false, func(db *inventory.Store, s site.Site) error {
		if expected != s.Revision {
			return errors.New("active revision changed")
		}
		var e error
		out, e = m.changedFolder(db, s, folder, func(root, id, digest string) (static.Manifest, error) {
			return static.Verify(ctx, root, id, digest, staticRule(s.Active))
		})
		if e != nil {
			return e
		}
		if s.Container() {
			out.Candidate, e = m.launchPrivate(ctx, db, s, site.Release{Image: out.Image, Folder: out.Folder, Label: s.Active.Label, Names: s.Active.Names, Tree: out.Tree}, expected, s.Active.Runtime)
			return e
		}
		if s.Type == "proxy" {
			o, e := db.Approved(s, out.Origin.URL)
			if e != nil {
				return e
			}
			if o != out.Origin {
				return errOriginChanged
			}
			if e = probeOrigin(ctx, s, o); e != nil {
				return e
			}
		}
		out.Candidate, e = db.StageArtifact(s, out.Candidate)
		return e
	})
	return
}
