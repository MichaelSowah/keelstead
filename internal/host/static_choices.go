// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/routing"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/static"
)

// nextChoices is the version online with other answers: the same files, folder
// and origin.
func (m SiteManager) nextChoices(ctx context.Context, db *inventory.Store, s site.Site, a management.StaticAnswers) (next site.Candidate, err error) {
	if ready, err := db.StaticFilesReady(); err != nil {
		return next, err
	} else if !ready {
		return next, folderRefusal(site.StaticUpgrade)
	}
	if err = changesStatic(s); err != nil {
		return next, err
	}
	if routing.CheckMode(s.Domain, s.Mode) != nil {
		return next, agent.Refusal("invalid")
	}
	if err = presentFiles(ctx, db, s, s.Active); err != nil {
		return next, err
	}
	files, err := static.Read(m.host.publicRoot(), s.ID, s.Active.Digest)
	if err != nil {
		return next, err
	}
	next = site.Candidate{Digest: s.Active.Digest, Folder: s.Active.Folder, Label: s.Active.Label, Static: s.Active.Static}
	c := &next.Static
	if !c.Chosen() {
		c.Rule, c.Origin = site.TerminalRule, "terminal" // From before inventory 37.
	}
	off := c.Missing == site.NoMissingPage
	c.Index, c.SPA, c.Clean, c.Missing = a.Index, a.SPA, true, a.NotFound
	if a.NotFound == "" && (off || !a.SPA && files.FileAt(next.Folder, site.MissingPage) != "") {
		c.Missing = site.NoMissingPage // The next version does not show it by itself.
	}
	if err = c.Validate(); err == nil {
		err = files.CheckChoice(next.Folder, *c)
	}
	next.IndexHash = files.IndexOf(next)
	return next, folderRefusal(err)
}

func (m SiteManager) choicesReview(ctx context.Context, db *inventory.Store, s site.Site, p *management.DeploymentPlan, in management.Selection) error {
	if s.Type != "static" || in.Static == nil || in.Serving() != (site.Serving{}) || in.PHP != nil || in.Restart {
		return agent.Refusal("invalid")
	}
	next, err := m.nextChoices(ctx, db, s, *in.Static)
	if err != nil {
		return err
	}
	p.CurrentStatic, p.Static, p.Reload = staticAnswers(s, s.Active), staticAnswers(s, next), !s.HasChoices()
	return losesFiles(ctx, db, s, next, p)
}

// ChangeStatic puts the same files online with other answers.
func (m SiteManager) ChangeStatic(ctx context.Context, domain string, a management.StaticAnswers, expected int64) error {
	return m.updateSite(ctx, domain, false, func(db *inventory.Store, s site.Site) error {
		if s.Type != "static" || s.Revision != expected {
			return errors.New("active revision changed")
		}
		next, err := m.nextChoices(ctx, db, s, a)
		if err != nil {
			return err
		}
		if err = m.checkArtifact(ctx, db, s, next); err != nil {
			return err
		}
		if s.Candidate, err = db.BeginStatic(s, next); err != nil {
			return err
		}
		if err = m.publish(ctx, db, s, s.Mode, inventory.RuntimeOp, nil); err != nil {
			return m.settleSwitch(db, nil, s, err)
		}
		return nil
	})
}

// staticModel is nil if there is nothing to choose, or the files cannot be read.
func (m SiteManager) staticModel(db *inventory.Store, s site.Site) (*management.StaticModel, error) {
	ready, err := db.StaticFilesReady()
	if err != nil || !ready || s.Type != "static" || s.Revision == 0 {
		return nil, err
	}
	files, err := static.Read(m.host.publicRoot(), s.ID, s.Active.Digest)
	if err != nil {
		return nil, nil
	}
	return &management.StaticModel{HTML: files.Pages(s.Active.Folder), StaticAnswers: *staticAnswers(s, s.Active)}, nil
}
