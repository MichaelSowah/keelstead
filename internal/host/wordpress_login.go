// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"cmp"
	"context"
	"strings"
	"time"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/wordpress"
)

// ManagementWordPressLogin makes a pass for one login of an administrator, or of
// the one that the site was made with. WordPress itself checks that this person is
// one. A public site must say which browser may use it. A private address opens
// only in the browser that the dashboard let in, so there is none to name.
func (m SiteManager) ManagementWordPressLogin(ctx context.Context, id, administrator, browser string) (pass string, err error) {
	var save func(context.Context) error
	err = m.inventoryContext(ctx, false, func(db *inventory.Store, h inventory.Server) error {
		s, e := db.ActiveEnvironment(ctx, id)
		switch {
		case e != nil:
			return e
		case s.ServerID != h.ID:
			return site.ErrMissing
		case !ownWordPress(s) || (browser == "") != (s.GuardedHost() != ""):
			return agent.Refusal("invalid")
		case s.Revision == 0:
			return agent.Refusal("deployment_required")
		case s.Stopped:
			return agent.Refusal("site_stopped")
		}
		if c, e := db.OpenChange(s.ID); e != nil {
			return e
		} else if c.ID != "" {
			return agent.Refusal("setup_pending")
		}
		env, e := m.commandEnvironment(db, s, s.Active, false)
		if e != nil {
			return e
		}
		address := ""
		for _, v := range env.Values {
			if text, ok := strings.CutPrefix(v, site.AddressVariable+"="); ok {
				address = text
			}
		}
		now, l := time.Now(), wordpress.Login{}
		if pass, l, e = wordpress.NewLogin(address, cmp.Or(administrator, s.WordPress.Administrator), browser, now); e != nil {
			return e
		}
		server, password, prefix, e := m.wordpressTables(db, s)
		save = func(ctx context.Context) error {
			ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
			defer cancel()
			return server.SaveLogin(ctx, s.Database, password, prefix, l, now)
		}
		return e
	})
	if err == nil {
		err = save(ctx) // The other sites need not wait for this database.
	}
	if err != nil {
		return "", err
	}
	return pass, nil
}
