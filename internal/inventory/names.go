// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"

	"github.com/keelstead/keelstead/internal/site"
)

// mainNameOp gives a site one of its further names as the main one. The same
// release starts again, because an application can know its own address.
const mainNameOp = "site.domain"

// ErrUnfit means that this name cannot be the main one now.
var ErrUnfit = errors.New("the new main name must be another name of a running production site")

// MainNameTarget describes a site as it will be under another main name. The
// old name stays and redirects.
func MainNameTarget(item site.Site, name string) (site.Site, error) {
	if item.Private || item.Recovery {
		return site.Site{}, site.ErrPrivate
	}
	if item.EnvironmentName != "production" || item.Revision == 0 || item.Stopped || item.Route == nil {
		return site.Site{}, ErrUnfit
	}
	at := slices.IndexFunc(item.Route.Names, func(n site.Name) bool { return n.Name == name })
	if at < 0 {
		return site.Site{}, ErrUnfit
	}
	route := *item.Route
	route.Names = slices.Clone(route.Names)
	route.Names[at] = site.Name{Name: item.Domain}
	next := item
	next.Domain, next.Route = name, route.Clean()
	if err := next.Route.Validate(name); err != nil {
		return site.Site{}, err
	}
	return next, next.Spec.Validate()
}

// BeginMainName repeats the running release for the new main name.
func (s *Store) BeginMainName(item site.Site, name string) (site.Candidate, error) {
	if _, err := MainNameTarget(item, name); err != nil {
		return site.Candidate{}, err
	}
	if item.Direct() {
		return s.stageArtifact(item, item.Active, mainNameOp, nil)
	}
	return s.beginCandidate(item, item.Active.Release(), item.Revision, "", "", mainNameOp, nil)
}

// BeginMainRoute records the switch of the release and of the names as one job.
// The site keeps its old name until CommitMainName.
func (s *Store) BeginMainRoute(item site.Site, name string) (Change, RouteEdit, error) {
	next, err := MainNameTarget(item, name)
	if err != nil {
		return Change{}, RouteEdit{}, err
	}
	var e RouteEdit
	p, err := s.beginRoute(item, "", item.Mode, mainNameOp, func(tx *sql.Tx, job string) error {
		var err error
		e, err = beginRouteEdit(tx, job, item, RouteState{next.Domain, next.Route})
		return err
	})
	e.Operation = mainNameOp
	return p, e, err
}

// CommitMainName moves the main name in the transaction that makes the release
// current. It returns the settings revision, which is new when the application
// had its old address saved.
func (s *Store) CommitMainName(p Change, e RouteEdit, item site.Site, key []byte) (int64, error) {
	if p.ID != e.ID || p.CandidateID != item.Candidate.ID || item.Candidate.Config != item.Config || e.Before.Domain != item.Domain {
		return 0, errors.New("inconsistent route journal")
	}
	settings, err := s.Settings(item, item.Config, key)
	if err != nil {
		return 0, err
	}
	config := item.Config
	saved, found := settings[site.AddressVariable]
	value, moved := movedAddress(saved.Value, e.Before.Domain, e.After.Domain)
	if moved = moved && found; moved {
		config++
	}
	return config, s.commitRoute(p, func(tx *sql.Tx, target string) error {
		if target != item.ID {
			return errors.New("inconsistent route journal")
		}
		if err := change(tx, "UPDATE sites SET config=config WHERE id=? AND domain=? AND config=?", item.ID, item.Domain, item.Config); err != nil {
			return err
		}
		if err := commitRouteEdit(tx, e); err != nil {
			return err
		}
		if !moved {
			return nil
		}
		return moveAddress(tx, item, key, p.CandidateID, saved, value)
	})
}

// movedAddress is a saved address of the application after a change of the main
// name. Only the plain address of the site is one. Anything else, such as one
// with a path, is the developer's own. A name that starts or stops being for
// this computer only changes the port as well.
func movedAddress(value, from, to string) (string, bool) {
	rest, found := strings.CutPrefix(value, "https://"+from)
	port, slash := strings.CutSuffix(rest, "/")
	if !found || port != "" && port != site.LocalPort {
		return "", false
	}
	end := ""
	if slash {
		end = "/"
	}
	if strings.HasSuffix(from, ".test") != strings.HasSuffix(to, ".test") {
		return site.URL(to) + end, true
	}
	return "https://" + to + port + end, true
}

// StartingAddress is the address a release must start with in place of the
// saved one. Only a release that moves its site to another name has one. s is
// the site under its new name.
func (s *Store) StartingAddress(item site.Site, candidate, saved string) (string, bool, error) {
	only, err := s.preparedFor(candidate)
	if err != nil || only != mainNameOp {
		moved, e := s.StartsMoved(item.ID, candidate, saved)
		return site.URL(item.Domain), moved, errors.Join(err, e)
	}
	var old string
	if err = s.db.QueryRow("SELECT domain FROM sites WHERE id=?", item.ID).Scan(&old); err != nil {
		return "", false, err
	}
	value, moved := movedAddress(saved, old, item.Domain)
	return value, moved, nil
}

// OwnOrigin reports whether the site itself is a proxy to this name.
func (s *Store) OwnOrigin(item site.Site, name string) (own bool, err error) {
	err = s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM origins WHERE site_id=?1 AND (url='https://'||?2 OR url LIKE 'https://'||?2||':%'))", item.ID, name).Scan(&own)
	return own, err
}

// MovesAddress reports whether the saved address of the application follows a
// change of the main name.
func (s *Store) MovesAddress(item site.Site, name string, key []byte) (bool, error) {
	settings, err := s.Settings(item, item.Config, key)
	if err != nil {
		return false, err
	}
	saved, found := settings[site.AddressVariable]
	_, moved := movedAddress(saved.Value, item.Domain, name)
	return found && moved, nil
}

// hadName reports whether a finished change took this main name from the site.
// Its older jobs keep the name they were made under.
func (s *Store) hadName(ctx context.Context, item site.Site, name string) (had bool, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM route_edits e JOIN route_changes r ON r.job_id=e.job_id
 WHERE e.site_id=? AND r.committed=1 AND json_extract(e.before,'$.domain')=? AND json_extract(e.after,'$.domain')<>?)`, item.ID, name, name).Scan(&had)
	return had, err
}

// MainNameFailed is the outcome when a site kept its old main name.
const MainNameFailed = "domain_failed"

// MainNameOutcome reads from the journal how a change of the main name ended.
// An empty state means that visitors are on the new name and cleanup is open.
func (s *Store) MainNameOutcome(id string) (state, result string, err error) {
	jobs, err := s.RequestJobs(id)
	if err != nil {
		return "", "", err
	}
	return s.switchOutcome(id, jobs, mainNameOp, MainNameFailed)
}

// nameOperation reports a request of the screen Domains.
func nameOperation(op string) bool {
	return strings.HasPrefix(op, "domain-") || strings.HasPrefix(op, "certificate-")
}

// DomainOutcome reads how a request of the screen Domains ended.
func (s *Store) DomainOutcome(op, id string) (state, result string, err error) {
	if op == "domain-main" {
		return s.MainNameOutcome(id)
	}
	return s.NamesOutcome(id)
}

// NamesOutcome reads how a change of names or certificates ended. It is one
// job that either finished or was undone.
func (s *Store) NamesOutcome(id string) (state, result string, err error) {
	jobs, err := s.RequestJobs(id)
	switch {
	case err != nil:
		return "", "", err
	case len(jobs) == 0:
		return "failed", "refused before changes", nil
	}
	last := jobs[len(jobs)-1]
	switch {
	case last.Finished == "":
		return "review", "interrupted request: inspect journal and site state", nil
	case last.Step == "complete":
		return "succeeded", "complete", nil
	}
	return "failed", NamesFailed, nil
}

// NamesFailed is the outcome when the old names and certificates are back.
const NamesFailed = "https_failed"

// WaitingNames are the names of a restored site that nobody has turned on yet.
type WaitingNames struct {
	Names        []site.Name
	Certificates []site.Certificate
	Code         int
}

// WaitingNames reads what waits until the site has its real name again.
func (s *Store) WaitingNames(item site.Site) (w WaitingNames, err error) {
	v, err := s.schemaVersion()
	if err != nil || v < RoutingSchemaVersion {
		return w, err
	}
	if err = s.each("SELECT name,serves FROM site_names WHERE site_id=? AND enabled=0 ORDER BY name", item.ID, func(rows *sql.Rows) error {
		var n site.Name
		err := rows.Scan(&n.Name, &n.Serves)
		w.Names = append(w.Names, n)
		return err
	}); err != nil {
		return w, err
	}
	err = s.db.QueryRow("SELECT redirect_code FROM site_routing WHERE site_id=?", item.ID).Scan(&w.Code)
	if errors.Is(err, sql.ErrNoRows) {
		w.Code, err = site.DefaultRedirect, nil
	}
	if err != nil {
		return w, err
	}
	w.Certificates, err = s.certificatesIn(item.ID, "new")
	return w, err
}

// DropWaiting forgets the names and certificates that still wait.
func (s *Store) DropWaiting(item site.Site) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = dropWaiting(tx, item.ID); err != nil {
		return err
	}
	return tx.Commit()
}

func dropWaiting(tx *sql.Tx, id string) error {
	if _, err := tx.Exec("DELETE FROM site_names WHERE site_id=? AND enabled=0", id); err != nil {
		return err
	}
	return dropCertificates(tx, "site_id=? AND state='new'", id)
}

// DropWaitingIn is DropWaiting as a part of the change that decides about them.
func DropWaitingIn(tx *sql.Tx, id string) error { return dropWaiting(tx, id) }
