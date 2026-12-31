// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/keelstead/keelstead/internal/site"
)

const (
	cutoverOp     = "site.cutover"
	publishOp     = "site.publish"
	prepareSuffix = ".prepare"
)

// PublishFailed is the outcome when the site is private as before.
const PublishFailed = "publish_failed"

// preparedFor names the only operation that may publish this release. It is
// empty for an ordinary one.
func (s *Store) preparedFor(id string) (string, error) {
	var op string
	err := s.db.QueryRow("SELECT operation FROM jobs WHERE id=?", id).Scan(&op)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	only, found := strings.CutSuffix(op, prepareSuffix)
	if err != nil || !found {
		return "", err
	}
	return only, nil
}

// OneSwitch reports whether a release was made for a single switch. It never
// waits for an operator. One that changes the name as well already runs as the
// site it would become.
func (s *Store) OneSwitch(id string) (single, renamed bool, err error) {
	only, err := s.preparedFor(id)
	return only != "", only == cutoverOp || only == publishOp, err
}

// PublishTarget describes a private site as it will be under its first public
// name. The caller chooses the mode.
func (s *Store) PublishTarget(item site.Site, domain string) (site.Site, error) {
	if !item.Private || item.EnvironmentName != "production" || item.Mode != "local" || item.Revision == 0 || item.Stopped {
		return site.Site{}, errors.New("expected a running private site")
	}
	if name, err := site.Domain(domain); err != nil || name != domain {
		return site.Site{}, errors.New("invalid public name")
	}
	if err := site.CheckCustomerDomain(domain); err != nil {
		return site.Site{}, err
	}
	taken, err := s.DomainTaken(context.Background(), domain)
	if err != nil {
		return site.Site{}, err
	}
	if taken {
		return site.Site{}, site.ErrConflict
	}
	if item.Type == "proxy" && item.Active.Origin.Validate(domain) != nil {
		return site.Site{}, errors.New("this proxy would forward to itself")
	}
	item.Private, item.Recovery, item.Domain = false, false, domain
	return item, item.Spec.Validate()
}

// BeginPublish repeats the running release under the new name.
func (s *Store) BeginPublish(item site.Site, domain string) (site.Candidate, error) {
	if _, err := s.PublishTarget(item, domain); err != nil {
		return site.Candidate{}, err
	}
	if item.Direct() {
		return s.stageArtifact(item, item.Active, publishOp, nil)
	}
	return s.beginCandidate(item, item.Active.Release(), item.Revision, "", "", publishOp, nil)
}

// BeginPublishRoute records the new name with the switch, so a repair knows
// both. The site keeps its private name until CommitPublish.
func (s *Store) BeginPublishRoute(item site.Site, domain, mode string) (Change, error) {
	if _, err := s.PublishTarget(item, domain); err != nil {
		return Change{}, err
	}
	return s.beginRoute(item, domain, mode, publishOp, nil)
}

// temporaryAddress reports whether a private site's saved address is the one
// Keelstead gave it. A restored copy still has the one of its source. Any other
// value is the developer's, also when it is the address of another private site.
func (s *Store) temporaryAddress(id, value string) (own bool, err error) {
	if host := site.TemporaryHost(value); host != "" {
		err = s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM sites s JOIN private_sites p ON p.site_id=s.id
 LEFT JOIN restored_sites r ON r.site_id=s.id WHERE s.id=? AND ? IN (s.domain,r.original_domain))`, id, host).Scan(&own)
	}
	return
}

// StartsMoved reports whether a release must start with its new address in
// place of the saved one. Only a release that puts its site online does.
func (s *Store) StartsMoved(id, candidate, saved string) (bool, error) {
	if only, err := s.preparedFor(candidate); err != nil || only != publishOp {
		return false, err
	}
	return s.temporaryAddress(id, saved)
}

// CommitPublish gives the site its public name in the transaction that makes
// the release current. It returns the settings revision, which is new when
// the saved address of the application was its temporary one.
func (s *Store) CommitPublish(p Change, item site.Site, key []byte) (int64, error) {
	if p.Address == "" || p.CandidateID != item.Candidate.ID || item.Candidate.Config != item.Config {
		return 0, errors.New("a private site goes online with its new name")
	}
	settings, err := s.Settings(item, item.Config, key)
	if err != nil {
		return 0, err
	}
	config := item.Config
	saved, found := settings[site.AddressVariable]
	moved := false
	if found {
		if moved, err = s.temporaryAddress(item.ID, saved.Value); err != nil {
			return 0, err
		}
	}
	if moved {
		config++
	}
	return config, s.commitRoute(p, func(tx *sql.Tx, target string) error {
		if target != item.ID {
			return errors.New("inconsistent route journal")
		}
		if err := change(tx, `UPDATE sites SET domain=? WHERE id=? AND domain=? AND config=?
 AND EXISTS(SELECT 1 FROM environments WHERE id=sites.id AND name='production' AND retired=0)
 AND EXISTS(SELECT 1 FROM address_changes a WHERE a.site_id=sites.id AND a.job_id=? AND a.previous=sites.domain AND a.domain=?)`,
			p.Address, item.ID, item.Domain, item.Config, p.ID, p.Address); err != nil {
			return err
		}
		if err := change(tx, "DELETE FROM private_sites WHERE site_id=?", item.ID); err != nil {
			return err
		}
		if item.Recovery {
			if err := change(tx, "DELETE FROM restored_sites WHERE site_id=?", item.ID); err != nil {
				return err
			}
		}
		if !moved {
			return nil
		}
		return moveAddress(tx, item, key, p.CandidateID, saved, site.URL(p.Address))
	})
}

// moveAddress saves the new address of the application as the next revision of
// the settings, and gives that revision to the release that started with it.
func moveAddress(tx *sql.Tx, item site.Site, key []byte, candidate string, saved site.Setting, value string) error {
	config := item.Config + 1
	sc := scope(item, site.AddressVariable, config)
	record, err := seal(tx, key, sc, []byte(value))
	if err != nil {
		return err
	}
	if err = put(tx, sc, record); err != nil {
		return err
	}
	if _, err = tx.Exec("INSERT INTO settings(site_id,revision,name,secret,removed) VALUES(?,?,?,?,0)", item.ID, config, site.AddressVariable, saved.Secret); err != nil {
		return err
	}
	if err = showSetting(tx, item, site.AddressVariable, config, saved); err != nil {
		return err
	}
	if err = change(tx, "UPDATE sites SET config=? WHERE id=? AND config=?", config, item.ID, item.Config); err != nil {
		return err
	}
	return change(tx, "UPDATE candidates SET config=? WHERE job_id=? AND config=?", config, candidate, item.Config)
}

// PublishOutcome reads from the journal how going online ended. An empty
// state means that visitors are on the new name and cleanup is still open.
func (s *Store) PublishOutcome(id string) (state, result string, err error) {
	jobs, err := s.RequestJobs(id)
	if err != nil {
		return "", "", err
	}
	return s.switchOutcome(id, jobs, publishOp, PublishFailed)
}

func (s *Store) switchOutcome(id string, jobs []JournalEntry, op, failed string) (state, result string, err error) {
	rev, err := s.RequestRevision(id)
	if err != nil {
		return "", "", err
	}
	for _, j := range jobs {
		if j.Open() || rev == 0 && j.Operation == op+prepareSuffix && j.Step == "ready" {
			if rev > 0 {
				return "", "", nil
			}
			return "review", "interrupted request: inspect journal and site state", nil
		}
	}
	switch {
	case rev > 0:
		return "succeeded", "complete", nil
	case len(jobs) == 0:
		return "failed", "refused before changes", nil
	}
	return "failed", failed, nil
}

// OwnName reports whether a site has this main name now, or had it before it
// went online or got another one. Its older jobs keep the name they were made under.
func (s *Store) OwnName(ctx context.Context, item site.Site, name string) (bool, error) {
	if item.Domain == name {
		return true, nil
	}
	v, err := s.schemaVersion()
	if err != nil || v < SetupSchemaVersion {
		return false, err
	}
	var own bool
	err = s.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM address_changes WHERE site_id=? AND previous=? AND domain=?)", item.ID, name, item.Domain).Scan(&own)
	if err == nil && !own && v >= RoutingSchemaVersion {
		own, err = s.hadName(ctx, item, name)
	}
	return own, err
}
