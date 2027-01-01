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
	// Returned are the other names of the site, which are on again.
	Returned ReturnedNames
}

// Recovery copies retain their site ID and data. Start a fresh web container
// with the production policy only after the private one is stopped.
func (m SiteManager) Cutover(ctx context.Context, domain, confirm string) (plan CutoverPlan, err error) {
	err = m.updateSite(ctx, domain, false, func(db *inventory.Store, s site.Site) (err error) {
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
			if s.Active.HasContents() && s.Active.Tree.Contents == "" {
				return errors.New("this version was never ready on this server; start the site and stop it again first")
			}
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
		plan = CutoverPlan{Domain: next.Domain, Confirmation: fmt.Sprintf("%x", sha256.Sum256(append([]byte("cutover-v1/"), b...))), Revision: s.Revision}
		if confirm == "" {
			return nil
		}
		if confirm != plan.Confirmation {
			return errors.New("cutover changed; repeat --check")
		}
		if s.Direct() {
			s.Candidate, e = db.StageArtifact(s, s.Active)
		} else {
			if e = m.addressBackup(ctx, db, s); e != nil {
				return e
			}
			defer func() { err = m.endMove(ctx, db, s, err) }()
			next.Candidate, e = db.BeginCutover(s)
			if e == nil {
				s.Candidate, e = m.launchMoved(ctx, db, d, s, next)
			}
		}
		if e != nil {
			return e
		}
		if e = m.publish(ctx, db, s, "public", "site.cutover", d); e != nil {
			return m.dropSwitch(db, d, s, e)
		}
		if s, e = db.Site(next.Domain); e == nil {
			plan.Returned, e = m.returnNames(ctx, db, s)
		}
		if e != nil {
			return fmt.Errorf("%s is online, but its other names and certificates are still off; run keelstead site domain %s --return: %w", next.Domain, next.Domain, e)
		}
		return nil
	})
	return
}
