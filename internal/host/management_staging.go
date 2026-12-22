// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"time"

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
// copy its production source. Never return credentials or mask contents.
func (m SiteManager) ManagementStaging(ctx context.Context, id string) (management.Staging, error) {
	return m.ManagementStagingPage(ctx, id, 1, 25)
}
func (m SiteManager) ManagementStagingPage(ctx context.Context, id string, page, size int) (out management.Staging, err error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	err = m.inventoryContext(ctx, false, func(db *inventory.Store, h inventory.Server) error {
		s, e := db.ActiveEnvironment(ctx, id)
		if e != nil {
			return e
		}
		if s.ServerID != h.ID {
			return site.ErrMissing
		}
		if out.HistoryTotal, e = db.MigrationFacts(ctx, s.ID, page, size, func(id string, ok bool) {
			out.History = append(out.History, management.MigrationFact{ID: id, Applied: ok})
		}); e != nil {
			return e
		}
		out.Environment = environmentOf(s)
		out.Server = h.ID
		out.Inventory, e = db.InventoryID()
		if e != nil {
			return e
		}

		if out.Environment == "staging" {
			prod, e := db.ActiveEnvironment(ctx, s.ApplicationID)
			if e == nil && prod.ServerID == h.ID {
				out.CopyID, out.ParentID, out.Clone = s.ID, prod.ID, s.BaselineID
				p := summary(prod)
				out.Production = &p
				out.Facts = m.stageFacts(ctx, db, prod, s)
				if ctx.Err() != nil {
					return ctx.Err()
				}
				if s.Container() {
					out.SourceDigest = releaseDigest(prod.Active)
				}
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
		out.CopyID, out.ParentID, out.Clone = stage.ID, s.ID, stage.BaselineID
		out.Copy = &c
		out.Facts = m.stageFacts(ctx, db, s, stage)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !c.ProductionChanged && s.Container() {
			out.SourceDigest = releaseDigest(s.Active)
		}
		return nil
	})
	return
}

func (m SiteManager) stageFacts(ctx context.Context, db *inventory.Store, prod, stage site.Site) *management.StageFacts {
	f := &management.StageFacts{Revision: stage.Revision, Config: stage.Config, Ledger: "unknown", Egress: "unknown"}
	if stage.Revision > 0 {
		if a, e := deploymentArtifact(stage, stage.Active); e == nil {
			f.Release = &a
		}
	}
	if c := stage.Candidate; c.Open() && c.Step == "ready" && c.Config == stage.Config {
		if a, e := deploymentArtifact(stage, c); e == nil {
			f.Candidate = &management.PrivateCandidate{ID: c.ID, Step: c.Step, Artifact: a}
		}
	}
	if p, e := db.ReconcileMigrationsContext(ctx, prod, stage); e == nil {
		f.Ledger = "aligned"
		if len(p.Pending) > 0 {
			f.Ledger = "pending"
		}
	}
	if stage.Direct() {
		f.Egress = "no-container"
		return f
	}
	f.Memory = stage.MemoryLimit()
	if stage.Revision > 0 {
		stage.Candidate = stage.Active
	}
	if stage.Candidate.ID == "" || m.requireServices() != nil {
		return f
	}
	ctx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	if d, e := m.connect(); e == nil {
		defer d.Close()
		if port, e := d.Binding(ctx, stage); e == nil && port == stage.Candidate.Port && port != 0 {
			f.Egress = "blocked"
		}
	}
	return f
}
