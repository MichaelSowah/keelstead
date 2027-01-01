// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/keelstead/keelstead/internal/engine"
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
		key, e := os.ReadFile(m.host.key())
		if e != nil {
			return e
		}
		defer clear(key)
		stage, e = db.AllocateStaging(prod, target, id, key...)
		if e != nil || stage.Revision != 0 || stage.Candidate.Open() {
			return e
		}
		if e = m.approveOwnImage(db, prod, &stage); e != nil {
			return e
		}
		if !stage.Direct() {
			if prod.Database.ID != "" {
				if prod.Database.State != "complete" || prod.Provisioning() {
					return errors.New("finish production database provisioning before cloning")
				}
				for _, d := range prod.Databases() {
					if e = m.copyDatabase(ctx, db, &stage, d); e != nil {
						return fmt.Errorf("retry staging allocation after checking the database server: %w", e)
					}
				}
			}
			if e = m.copySettings(db, prod, &stage, key); e != nil {
				return e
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
		ctx, cancel := context.WithTimeout(ctx, 5*time.Minute+prod.MoreTime())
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
		r := prod.Active.Release()
		if stage.Port != prod.Port || stage.Health != prod.Health {
			r.Serving = site.Serving{} // Corrected for the copy before its first version.
		}
		result, e = m.launchPrivate(ctx, db, stage, r, 0, prod.Active.Runtime)
		return e
	})
	return
}

func (m SiteManager) copyStatic(ctx context.Context, db *inventory.Store, prod site.Site, stage *site.Site) error {
	if err := m.copySnapshot(ctx, prod, *stage); err != nil {
		return err
	}
	var err error
	stage.Candidate, err = db.StageArtifact(*stage, site.Candidate{Digest: prod.Active.Digest, IndexHash: prod.Active.IndexHash, Folder: prod.Active.Folder, Static: prod.Active.Static})
	return err
}

func (m SiteManager) copySnapshot(ctx context.Context, source, target site.Site) error {
	if err := m.checkFiles(ctx, source, source.Active); err != nil {
		return err
	}
	root := m.host.publicRoot()
	dir, err := static.Directory(root, source.ID, source.Bundle(source.Active))
	if err != nil {
		return err
	}
	_, err = static.Publish(ctx, root, target.ID, filepath.Join(dir, "public"), staticRule(source.Active), bundleCheck(source, source.Active), false)
	return err
}

// approveOwnImage gives a new copy the approval of production for the images of
// Keelstead. Nobody chose them, and production runs them. An image that the
// owner chose is approved for staging by the owner.
func (m SiteManager) approveOwnImage(db *inventory.Store, prod site.Site, stage *site.Site) error {
	if !m.runsOwnImage(prod) {
		return nil
	}
	if err := db.Authorize(*stage, prod.Repository); err != nil {
		return err
	}
	stage.Repository = prod.Repository
	return nil
}

// runsOwnImage reports a site from files on an image that Keelstead brings.
func (m SiteManager) runsOwnImage(s site.Site) bool {
	return s.Active.FromFiles() && s.Allows(s.Active.Image) == nil &&
		slices.ContainsFunc(m.images(s.Type), func(p engine.OwnImage) bool { return p.Image == s.Active.Image })
}
