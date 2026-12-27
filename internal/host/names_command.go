// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

// Names lists the names of a site with their certificates, for the command line.
func (m SiteManager) Names(ctx context.Context, domain string) ([]management.Domain, error) {
	s, err := m.recorded(domain)
	if err != nil {
		return nil, err
	}
	return m.ManagementDomains(ctx, s.ID)
}

// ReviewNames describes a change of the names or certificates of a site. Its
// plan is the confirmation for ConfirmNames.
func (m SiteManager) ReviewNames(ctx context.Context, domain, op string, in management.Selection) (management.DeploymentPlan, error) {
	s, err := m.recorded(domain)
	if err != nil {
		return management.DeploymentPlan{}, err
	}
	p, _, err := m.ManagementDeployment(ctx, s.ID, op, in)
	return p, err
}

// ConfirmNames repeats the review under the writer lock and applies it.
func (m SiteManager) ConfirmNames(ctx context.Context, domain, op string, in management.Selection, plan string) error {
	return m.updateSite(ctx, domain, false, func(db *inventory.Store, s site.Site) error {
		id, err := db.InventoryID()
		if err != nil {
			return err
		}
		b := agent.Binding{Server: s.ServerID, Inventory: id, Environment: s.ID, Config: s.Config}
		p, err := m.deploymentPlan(ctx, db, s, b, op, in)
		switch {
		case err != nil:
			return err
		case management.Refused(p) != "":
			return agent.Refusal(management.Refused(p))
		case plan == "" || p.Plan != plan:
			return agent.Refusal("stale_plan")
		}
		ctx := context.WithValue(ctx, writerKey{}, queuedWriter{db, inventory.Server{ID: s.ServerID}})
		return m.changeNames(ctx, agent.Request{Domain: s.Domain, Operation: op, ExpectedRevision: s.Revision, Selection: &in})
	})
}
