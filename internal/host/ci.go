// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/routing"
	"github.com/keelstead/keelstead/internal/site"
)

// Grant is fixed by the server's authorized_keys entry. CI supplies only
// the expected revision and the image, never a site, visibility or command.
// The line of an old key says it all. The line of a Listed one names only the
// site and the key, and the rest is looked up.
type Grant struct {
	Domain, SiteID, Mode, Actor string
	Listed                      bool
}

type CIResult struct {
	Revision  int64  `json:"revision"`
	Image     string `json:"image"`
	Job       string `json:"job"`
	State     string `json:"state"`
	Candidate string `json:"candidate,omitempty"`
	// Commands is ci_skipped_commands if the site has saved ones that CI left out,
	// because nobody turned on its switch.
	Commands string `json:"commands,omitempty"`
	// The address tells a workflow that it has the key of another site.
	Domain string `json:"domain,omitempty"`
	// A site from files also has the commit of its version and the SHA-256 if CI
	// sent it. Last is what became of what this key sent last, for an image only
	// if a job of the agent put it online.
	Commit string       `json:"commit,omitempty"`
	SHA256 string       `json:"sha256,omitempty"`
	Last   *CILastFiles `json:"last,omitempty"`
}

// CILastFiles are files that arrived complete, or the image of a job. Revision is
// the one of the site that their sender expected. State is running, done or
// failed, and only then it has a Reason, with its sentence as the Message.
type CILastFiles struct {
	ID       string   `json:"id"`
	Revision int64    `json:"revision"`
	Commit   string   `json:"commit,omitempty"`
	SHA256   string   `json:"sha256,omitempty"`
	Image    string   `json:"image,omitempty"`
	State    string   `json:"state"`
	Reason   CIReason `json:"reason,omitempty"`
	Message  string   `json:"message,omitempty"`
	Job      string   `json:"job,omitempty"`
}

func (g Grant) check(s site.Site) error {
	if !s.TakesCI() || s.ID != g.SiteID || s.Domain != g.Domain || g.Actor == "" || s.Repository == "" && !onlyFiles(s) || routing.CheckMode(s.Domain, g.Mode) != nil || (s.Mode != "" && s.Mode != g.Mode) {
		return errors.New("grant does not match a registered site with versions and its visibility")
	}
	return nil
}

// onlyFiles reports a site that takes files from CI and no image.
func onlyFiles(s site.Site) bool { return s.Type == "static" || s.Active.FromFiles() }

// ciReady reports an inventory that has what CI needs for this site.
func ciReady(db *inventory.Store, s site.Site) (bool, error) {
	ready, err := db.CIReady()
	if err == nil && ready && s.Type == "static" {
		ready, err = db.StaticFilesReady()
	}
	return ready, err
}

func (m SiteManager) BindCI(domain, mode, actor string) (Grant, error) {
	s, err := m.recorded(domain)
	if err != nil {
		return Grant{}, err
	}
	g := Grant{Domain: domain, SiteID: s.ID, Mode: mode, Actor: actor}
	if err = g.check(s); err != nil {
		return g, err
	}
	ended := false
	if err = m.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
		listed, e := db.ListedCIKey(actor)
		if e == nil && listed {
			e = inventory.CIKeyKnown
		}
		if e != nil {
			return e
		}
		// A key without an entry on a restored site: its earlier line is over,
		// and this one is new.
		if _, e = db.CIKey(s.ID, actor); e == nil {
			return g.allowed(db)
		}
		ended, e = db.CILineEnded(s.ID, actor)
		return e
	}); err != nil || !ended {
		return g, err
	}
	ctx := context.Background()
	return g, m.atOnce(ctx, func(db *inventory.Store) error {
		return db.WriteCILine(s.ID, actor, func() error { return m.auditTerminal(ctx, "ci.key", s.ID, actor) })
	})
}

// Read back only the committed identity and candidate job after a dropped
// connection. Never return site settings, logs, credentials or backend ports.
func (m SiteManager) CIStatus(g Grant) (CIResult, error) {
	s, err := m.recorded(g.Domain)
	if err != nil {
		return CIResult{}, err
	}
	if err = g.check(s); err != nil {
		return CIResult{}, err
	}
	if err = m.withInventory(false, func(db *inventory.Store, _ inventory.Server) error { return g.allowed(db) }); err != nil {
		return CIResult{}, err
	}
	// Without the agent, a job counts as running.
	_, _ = m.pushRuns(context.Background(), s.ID)
	result := CIResult{Revision: s.Revision, Image: s.Active.Image, Job: s.Active.ID, State: s.State(), Domain: s.Domain}
	if s.Candidate.Open() {
		result.Candidate = s.Candidate.ID
	}
	return result, m.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
		skipped, e := db.CISkipped(s.Active.ID)
		if skipped {
			result.Commands = management.CISkipped
		}
		if e != nil {
			return e
		}
		return m.ciFilesStatus(db, s, g, &result)
	})
}

func (m SiteManager) ciFilesStatus(db *inventory.Store, s site.Site, g Grant, r *CIResult) (err error) {
	if onlyFiles(s) {
		r.Commit = s.Active.Revision()
		if r.SHA256, err = db.CIFilesOf(s.Active.ID); err != nil {
			return err
		}
	}
	v, err := db.LastCIFiles(s.ID, g.Actor)
	if err != nil || v.ID == "" {
		return err
	}
	r.Last = &CILastFiles{ID: v.ID, Revision: v.Expected, Commit: v.Revision, SHA256: v.SHA256, Image: v.Image, State: v.State, Reason: CIReason(v.Reason), Message: ciMessage(v.Reason, v.Code), Job: v.Job}
	if v.State == inventory.CIFilesRunning && !v.Handed && !m.host.works(v.ID) {
		// It can have ended between the two looks.
		if v, err = db.LastCIFiles(s.ID, g.Actor); err == nil && v.ID == r.Last.ID && v.State == inventory.CIFilesRunning {
			r.Last.State, r.Last.Reason, r.Last.Message = inventory.CIFilesFailed, CIInterrupted, ciSentences[CIInterrupted]
		} else if err == nil {
			return m.ciFilesStatus(db, s, g, r)
		}
	}
	return err
}

func (m SiteManager) CIHistory(domain string) (history []inventory.CIEntry, err error) {
	item, err := m.recorded(domain)
	if err != nil {
		return nil, err
	}
	if !item.TakesCI() {
		return nil, errContainerOnly
	}
	err = m.withInventory(false, func(db *inventory.Store, h inventory.Server) error {
		var e error
		history, e = db.CIHistory(item.ID)
		return e
	})
	return
}

func (m SiteManager) DeployCI(ctx context.Context, g Grant, image string, expected int64) (result CIResult, err error) {
	// A stopped key does not even wait for its turn. It is checked again then.
	if e := m.withInventory(false, func(db *inventory.Store, _ inventory.Server) error { return g.allowed(db) }); errors.Is(e, inventory.CIStoppedKey) {
		return result, e
	}
	if e := m.siteRoom(ctx, g.SiteID, 0); e != nil {
		return result, e
	}
	if job, e := m.pushesImage(ctx, g, image, expected); e != nil || job {
		if e != nil {
			return result, e
		}
		return m.pushImage(ctx, g, image, expected)
	}
	err = m.updateSite(asCaller(ctx, ciWriter), g.Domain, false, func(db *inventory.Store, s site.Site) error {
		if e := g.check(s); e != nil {
			return e
		}
		if e := g.allowed(db); e != nil {
			return e
		}
		if onlyFiles(s) {
			return CIWrongKind
		}
		if e := s.Allows(image); e != nil {
			return e
		}
		if s.Revision != expected || s.Stopped || s.Candidate.Open() {
			return errors.New("revision changed, site stopped or candidate pending; inspect status before retrying")
		}
		for _, check := range m.services() {
			if check.Err != nil {
				return fmt.Errorf("%s unavailable", check.Name)
			}
		}
		if e := ctx.Err(); e != nil {
			return e
		}
		docker, e := m.connect()
		if e != nil {
			return e
		}
		defer docker.Close()
		ctx, cancel := context.WithTimeout(ctx, 7*time.Minute+s.MoreTime())
		defer cancel()
		if e = checkNewRelease(ctx, db, docker, s); e != nil {
			return e
		}
		// Service probes may have taken time since writer handoff.
		if report, ok := ctx.Value(reportKey{}).(func(string) error); ok {
			if err := report(""); err != nil {
				return err
			}
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		s.Candidate, e = db.BeginCI(s, image, g.Actor, g.Mode)
		if e != nil {
			return e
		}
		s.Candidate, e = m.launch(ctx, db, docker, s, "")
		if e != nil {
			return e
		}
		// Someone may have stopped the key while the version started.
		if e = g.allowed(db); e != nil {
			s.Candidate.Failure = e.Error()
			return errors.Join(e, m.removeCandidate(db, docker, s, "failed"))
		}
		if e = m.publish(ctx, db, s, g.Mode, "site.activate", docker); errors.Is(e, inventory.CIStoppedKey) {
			// Stopped during the switch. Without the way back, the repair needs
			// this version.
			if p, open := db.PendingRoute(); open != nil || p.ID != "" {
				return errors.Join(e, open)
			}
			return errors.Join(e, m.removeCandidate(db, docker, s, "failed"))
		} else if e != nil {
			return m.settleFirst(db, docker, s, e)
		}
		result = CIResult{Revision: expected + 1, Image: image, Job: s.Candidate.ID, State: g.Mode + "-active", Domain: s.Domain}
		// The version is online. A failed look at the commands changes nothing.
		if skipped, e := db.CISkipped(s.Candidate.ID); e == nil && skipped {
			result.Commands = management.CISkipped
		}
		return nil
	})
	return
}
