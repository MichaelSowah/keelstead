// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"

	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

func environmentOf(s site.Site) string {
	if s.EnvironmentName == "staging" {
		return "staging"
	}
	return "production"
}

// ManagementStaging reads a current site's staging copy, or for a staging
// copy its production source. Baselines, digests and grants stay here.
func (m SiteManager) ManagementStaging(ctx context.Context, id string) (out management.Staging, err error) {
	err = m.inventoryContext(ctx, false, func(db *inventory.Store, h inventory.Server) error {
		s, e := db.ActiveEnvironment(ctx, id)
		if e != nil {
			return e
		}
		if s.ServerID != h.ID {
			return site.ErrMissing
		}
		out.Environment = environmentOf(s)
		if out.Environment == "staging" {
			prod, e := db.ActiveEnvironment(ctx, s.ApplicationID)
			if e == nil && prod.ServerID == h.ID {
				p := summary(prod)
				out.Production = &p
			} else if e != nil && !errors.Is(e, site.ErrMissing) {
				return e
			}
			return nil
		}
		if !s.Recovery && s.Revision > 0 {
			out.BaselineID, out.StageDomain, e = db.PreparedStage(ctx, s, "")
			if e != nil {
				return e
			}
			if s.Database.State == "complete" {
				out.PolicyID, _, _ = m.host.stagePolicy(s.ID)
			}
		}
		stage, from, ok, e := db.StagingCopy(ctx, s)
		if e != nil || !ok || stage.ServerID != h.ID {
			return e
		}
		c := management.StageCopy{Summary: summary(stage), ClonedFrom: from, Database: "none", Uploads: stage.Uploads}
		c.ProductionChanged = from == 0 || from != s.Revision
		if stage.Database.ID != "" {
			c.Database = "separate"
		}
		out.Copy = &c
		return nil
	})
	return
}
