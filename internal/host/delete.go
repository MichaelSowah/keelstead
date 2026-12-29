// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/site"
)

// Bind confirmation to the reviewed instance, releases and settings.
func Confirmation(s site.Site) string {
	return fmt.Sprintf("%s.%d.%d.%s.%t", s.ID, s.Revision, s.Config, s.Candidate.ID, s.Stopped)
}

func (m SiteManager) Delete(ctx context.Context, domain, confirmation string) error {
	return m.retire(ctx, domain, confirmation, false)
}
func (m SiteManager) retire(ctx context.Context, domain, confirmation string, timed bool) error {
	return m.updateSite(ctx, domain, true, func(db *inventory.Store, s site.Site) error {
		if Confirmation(s) != confirmation {
			return errors.New("site changed or confirmation incorrect; preview deletion again")
		}
		if slices.ContainsFunc(s.Further, func(d site.Database) bool { return d.State == site.DatabaseRemoving }) {
			return site.ErrRemoving
		}
		if s.Provisioning() {
			return errors.New("finish provisioning before retiring this site")
		}
		ctx, cancel := context.WithTimeout(ctx, 4*time.Minute)
		defer cancel()
		p, err := db.PendingRetirement()
		if err != nil {
			return err
		}
		recovering := p.ID != ""
		free, err := m.holdFiles(ctx, holdRetire, s)
		if err != nil {
			return err
		}
		defer free()
		if s.Uploads {
			// What checks a retired site expects this mode.
			if _, err = m.host.uploadDir(s, false, siteUser); err != nil && !recovering {
				return err
			}
		}
		// A long-running job must not leave a host-wide retirement pending.
		if !recovering {
			if err = db.CheckRetirement(s); err != nil {
				return err
			}
		}
		if err = m.syncProcesses(ctx, db, s, true, ""); err != nil {
			if !recovering && !s.Stopped {
				return errors.Join(err, m.resumeProcesses(db, s, true))
			}
			return err
		}
		if timed && recovering {
			return errors.New("pending retirement")
		}
		if !recovering {
			err = agent.CommitRetirement(ctx, timed, func() error { var begin error; p, begin = db.BeginRetirement(s); return begin })
			if err != nil {
				if timed && !s.Stopped {
					return errors.Join(err, m.resumeProcesses(db, s, true))
				}
				return err
			}
		}
		if s.Revision > 0 {
			next := s
			next.Revision = 0
			before, after, err := renderChange(db, next)
			if err != nil {
				return err
			}
			if err = m.router.Install(ctx, before, after, recovering); err != nil {
				return err
			}
		}
		if s.Direct() && s.Candidate.Open() {
			if err = db.DiscardArtifact(s); err != nil {
				return err
			}
		}
		if !s.Direct() && (s.Candidate.Open() || s.Revision > 0) {
			d, err := m.connect()
			if err != nil {
				return err
			}
			defer d.Close()
			if s.Candidate.Open() {
				if err = m.removeCandidate(db, d, s, "discarded"); err != nil {
					return err
				}
			}
			if s.Revision > 0 {
				s.Candidate = s.Active
				s.Candidate.Step = "draining"
				if err = d.Remove(ctx, s); err != nil {
					return err
				}
			}
		}
		for _, d := range s.Databases() {
			if err = serverOf(d).Disable(ctx, d); err != nil {
				return err
			}
		}
		// Nobody can connect any more, so the added users are gone too.
		if err = db.RemoveUsers(s); err != nil {
			return err
		}
		if err = db.Archive(p); err != nil {
			return err
		}
		// A file that cannot be deleted now goes at the next change of the routes.
		_ = m.sweepCertificates(db)
		return nil
	})
}
