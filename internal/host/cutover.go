// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/routing"
	"github.com/keelstead/keelstead/internal/site"
)

type CutoverPlan struct {
	Domain, Confirmation string
	Revision             int64
}

// Recovery copies retain their site ID and data. Start a fresh web container
// with the production policy only after the private one is stopped.
func (m SiteManager) Cutover(ctx context.Context, domain, confirm string) (plan CutoverPlan, err error) {
	err = m.updateSite(ctx, domain, false, func(db *inventory.Store, s site.Site) error {
		if s.Candidate.Open() || s.Active.Config != s.Config {
			return errors.New("resolve pending deployment or settings before cutover")
		}
		next, e := db.CutoverTarget(s)
		if e != nil {
			return e
		}
		if e = routing.CheckMode(next.Domain, "public"); e != nil {
			return e
		}
		if e = m.requireServices(); e != nil {
			return e
		}
		var d candidateEngine
		if s.Direct() {
			if e = m.checkArtifact(ctx, db, next, s.Active); e != nil {
				return e
			}
		} else {
			d, e = m.connect()
			if e != nil {
				return e
			}
			defer d.Close()
			if e = d.CheckNewBridges(ctx, 1); e != nil {
				return e
			}
			old := s
			old.Candidate = old.Active
			state, e := d.Inspect(ctx, old)
			if e != nil {
				return e
			}
			if state.State != "stopped" {
				return errors.New("private web process is still running")
			}
			if _, e = m.environment(db, next, site.Candidate{Config: s.Config, Names: s.Active.Names}); e != nil {
				return e
			}
		}
		b, e := json.Marshal([]site.Site{s, next})
		if e != nil {
			return e
		}
		plan = CutoverPlan{next.Domain, fmt.Sprintf("%x", sha256.Sum256(append([]byte("cutover-v1/"), b...))), s.Revision}
		if confirm == "" {
			return nil
		}
		if confirm != plan.Confirmation {
			return errors.New("cutover changed; repeat --check")
		}
		if s.Direct() {
			s.Candidate, e = db.StageArtifact(s, s.Active)
		} else {
			next.Candidate, e = db.BeginCutover(s)
			if e == nil {
				s.Candidate, e = m.launch(ctx, db, d, next, s.Active.Runtime)
			}
		}
		if e != nil {
			return e
		}
		if e = m.publish(ctx, db, s, "public", "site.cutover", d); e != nil {
			// Do not guess the commit outcome. If reverting HTTPS already finished,
			// remove the production candidate before releasing the writer.
			if p, pe := db.PendingRoute(); pe == nil && p.ID == "" {
				if prior, pe := db.Site(domain); pe == nil && prior.Recovery && prior.Candidate.ID == s.Candidate.ID {
					if prior.Direct() {
						return errors.Join(e, db.DiscardArtifact(prior))
					}
					prior.Recovery = false
					return errors.Join(e, removeCandidate(db, d, prior, "failed"))
				}
			}
			return fmt.Errorf("cutover incomplete; inspect status and run site reconcile: %w", e)
		}
		return nil
	})
	return
}
