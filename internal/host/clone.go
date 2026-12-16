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

// AllocateStaging never activates a route. A failed static copy leaves a
// bound, empty stage which can retry against the same production baseline.
func (m SiteManager) AllocateStaging(ctx context.Context, source, target, id string) (stage site.Site, err error) {
	target, err = site.Domain(target)
	if err != nil {
		return
	}
	err = m.updateSite(ctx, source, false, func(db *inventory.Store, prod site.Site) error {
		var e error
		stage, e = db.AllocateStaging(prod, target, id)
		if e != nil || stage.Type != "static" || stage.Revision != 0 || stage.Candidate.ID != "" {
			return e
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

func (m SiteManager) copyStatic(ctx context.Context, db *inventory.Store, prod site.Site, stage *site.Site) error {
	if err := m.checkArtifact(ctx, db, prod, prod.Active); err != nil {
		return err
	}
	root := m.host.publicRoot()
	dir, err := static.Directory(root, prod.ID, prod.Active.Digest)
	if err != nil {
		return err
	}
	manifest, err := static.Publish(ctx, root, stage.ID, filepath.Join(dir, "public"), false)
	if err != nil {
		return err
	}
	if manifest.Digest() != prod.Active.Digest || manifest.Index() != prod.Active.IndexHash {
		return errors.New("static clone differs from its source")
	}
	stage.Candidate, err = db.StageArtifact(*stage, site.Candidate{Digest: manifest.Digest(), IndexHash: manifest.Index()})
	return err
}
