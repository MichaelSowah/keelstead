// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/routing"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/static"
)

// CloneBaseline only journals or checks the source identity.
func (m SiteManager) CloneBaseline(source, target string, expected int64, checkID string) (b site.CloneBaseline, err error) {
	if err = site.CheckCustomerDomain(target); err != nil {
		return
	}
	target, err = site.Domain(target)
	if err != nil {
		return
	}
	if checkID == "" {
		if err = routing.CheckMode(target, "local"); err != nil {
			return
		}
	}
	err = m.writeSite(source, func(db *inventory.Store, prod site.Site) error {
		var e error
		b, e = db.CloneBaseline(prod, target, expected, checkID)
		return e
	})
	return
}

// AllocateStaging never activates a route. A failed resource allocation
// leaves the stage bound to its original baseline for a safe retry.
func (m SiteManager) AllocateStaging(ctx context.Context, source, target, id string) (stage site.Site, err error) {
	if err = site.CheckCustomerDomain(target); err != nil {
		return
	}
	target, err = site.Domain(target)
	if err != nil {
		return
	}
	err = m.updateSite(targets(ctx, target), source, false, func(db *inventory.Store, prod site.Site) error {
		var e error
		stage, e = db.AllocateStaging(prod, target, id)
		if e != nil || stage.Revision != 0 || stage.Candidate.Open() {
			return e
		}
		if !stage.Direct() {
			if prod.Database.ID != "" {
				if prod.Database.State != "complete" {
					return errors.New("finish production database provisioning before cloning")
				}
				if e = m.ensureDatabase(ctx, db, &stage, prod.Database.Name, true); e != nil {
					return fmt.Errorf("retry staging allocation after checking PostgreSQL: %w", e)
				}
			}
			if prod.Uploads {
				if e = m.ensureUploads(db, &stage, 65532); e != nil {
					return fmt.Errorf("retry staging allocation after checking uploads: %w", e)
				}
			}
			return nil
		}
		if stage.Type != "static" || stage.Candidate.ID != "" {
			return nil
		}
		ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
		defer cancel()
		if e = m.copyStatic(ctx, db, prod, &stage); e != nil {
			return fmt.Errorf("staging registered without a route; retry allocation after checking the static files: %w", e)
		}
		return nil
	})
	return
}

// LaunchStaging starts the exact source image under the stage identity.
// Revalidate while holding the same lock used to journal the candidate.
func (m SiteManager) LaunchStaging(ctx context.Context, source, target, id string) (result site.Candidate, err error) {
	source, err = site.Domain(source)
	if err != nil {
		return
	}
	err = m.updateSite(ctx, target, false, func(db *inventory.Store, stage site.Site) error {
		if !stage.Container() || stage.BaselineID != id || stage.Revision != 0 {
			return errors.New("expected a matching, inactive container stage")
		}
		prod, e := db.StagingSource(stage)
		if e != nil {
			return e
		}
		if prod.Domain != source {
			return site.ErrConflict
		}
		result, e = m.launchPrivate(ctx, db, stage, prod.Active.Image, prod.Active.Folder, 0, prod.Active.Runtime)
		return e
	})
	return
}

func (m SiteManager) copyStatic(ctx context.Context, db *inventory.Store, prod site.Site, stage *site.Site) error {
	if err := m.copySnapshot(ctx, db, prod, *stage); err != nil {
		return err
	}
	var err error
	stage.Candidate, err = db.StageArtifact(*stage, site.Candidate{Digest: prod.Active.Digest, IndexHash: prod.Active.IndexHash, Folder: prod.Active.Folder})
	return err
}

func (m SiteManager) copySnapshot(ctx context.Context, db *inventory.Store, source, target site.Site) error {
	if err := m.checkArtifact(ctx, db, source, source.Active); err != nil {
		return err
	}
	root := m.host.publicRoot()
	dir, err := static.Directory(root, source.ID, source.Active.Digest)
	if err != nil {
		return err
	}
	manifest, err := static.Publish(ctx, root, target.ID, filepath.Join(dir, "public"), source.Active.Folder, false)
	if err != nil {
		return err
	}
	if manifest.Digest() != source.Active.Digest || manifest.IndexAt(source.Active.Folder) != source.Active.IndexHash {
		return errors.New("static clone differs from its source")
	}
	return nil
}
