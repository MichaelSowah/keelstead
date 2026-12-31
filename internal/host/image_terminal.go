// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"slices"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

// ImageChoice are the settings of a Docker site for its next version. Nil keeps
// what is saved.
type ImageChoice struct {
	Folders []string
	Overlap *bool
}

// ImageState is what the terminal shows of them.
type ImageState struct {
	management.ImageModel
	Folders []string
}

// ImageSettings saves a choice and returns what counts then.
func (m SiteManager) ImageSettings(ctx context.Context, domain string, change ImageChoice) (out ImageState, err error) {
	read := func(db *inventory.Store, s site.Site) error {
		if s.Type != "docker" {
			return agent.Refusal("invalid")
		}
		v, err := imageModel(db, s)
		if err != nil {
			return err
		}
		list, err := db.Folders(s.ID)
		out = ImageState{ImageModel: *v}
		for _, f := range savedRows(list) {
			out.Folders = append(out.Folders, f.Path)
		}
		return err
	}
	if change.Folders == nil && change.Overlap == nil {
		domain, err = site.Domain(domain)
		if err != nil {
			return out, err
		}
		err = m.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
			s, err := db.Site(domain)
			if err != nil {
				return err
			}
			return read(db, s)
		})
		return out, err
	}
	err = m.updateSite(ctx, domain, false, func(db *inventory.Store, s site.Site) error {
		if s.Type != "docker" {
			return agent.Refusal("invalid")
		}
		if err := db.CanSaveFolders(s); err != nil {
			return err
		}
		if change.Folders != nil {
			old, err := db.Folders(s.ID)
			if err != nil {
				return err
			}
			list := []inventory.SiteFolder{}
			for _, path := range change.Folders {
				f := inventory.SiteFolder{Folder: site.Folder{Path: path, Kept: true}, Listed: true}
				// What its backups leave out is set in the dashboard.
				if i := slices.IndexFunc(old, func(o inventory.SiteFolder) bool { return o.Folder == f.Folder }); i >= 0 {
					f.LeaveOut = old[i].LeaveOut
				}
				list = append(list, f)
			}
			if err = db.SaveFolders(s, list); err != nil {
				return err
			}
			if s, err = db.Site(s.Domain); err != nil {
				return err
			}
		}
		if v := change.Overlap; v != nil && *v != s.Overlap {
			if err := changeOverlap(db, s, *v); err != nil {
				return err
			}
			var err error
			if s, err = db.Site(s.Domain); err != nil {
				return err
			}
		}
		return read(db, s)
	})
	return out, err
}

// DeployImage starts a new image and puts it online at once. On a site with
// kept folders there is no other way: the version online stops for it, so
// nothing can wait for a second command.
func (m SiteManager) DeployImage(ctx context.Context, domain, image string, folder *string, expected int64) error {
	domain, err := site.Domain(domain)
	if err != nil {
		return err
	}
	return m.inventoryContext(targets(ctx, domain), true, func(db *inventory.Store, h inventory.Server) error {
		s, err := db.Site(domain)
		if err != nil {
			return err
		}
		if s.Revision == 0 {
			return agent.Refusal("deployment_required") // Its first switch chooses who can open it.
		}
		ctx := context.WithValue(ctx, writerKey{}, queuedWriter{db, h})
		c, err := m.LaunchFolder(inOneGo(ctx), domain, image, folder, expected)
		if err != nil {
			return err
		}
		if err = m.Activate(ctx, domain, c.ID, s.Mode, expected); err != nil {
			err = m.dropWaiting(db, domain, c.ID, err)
		}
		return err
	})
}
