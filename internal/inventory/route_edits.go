// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/site"
)

// keptRouting is how many applied versions of the settings a site keeps.
const keptRouting = 50

var errRouteOpen = errors.New("another change of the routes is not finished; run keelstead site reconcile")

// RouteState is the main name of a site with everything else about its route.
type RouteState struct {
	Domain string      `json:"domain"`
	Route  *site.Route `json:"route,omitempty"`
}

// RouteEdit is a change of names, certificates or settings without a new
// release. The tables hold Before until the change is committed. Then they hold
// After, in the same transaction that ends the change. So an open one is always
// undone, apart from a Committed one.
type RouteEdit struct {
	ID, SiteID, Operation string
	Before, After         RouteState
	// Committed is true only for a new main name whose old release still has to
	// stop. That change can only be finished.
	Committed bool
}

// loadRoute reads what is in use. A name or certificate that waits after a
// restore is not.
func (s *Store) loadRoute(item *site.Site, version int) error {
	if version < RoutingSchemaVersion {
		return nil
	}
	var r site.Route
	if err := s.each("SELECT name,serves FROM site_names WHERE site_id=? AND enabled=1", item.ID, func(rows *sql.Rows) error {
		var n site.Name
		err := rows.Scan(&n.Name, &n.Serves)
		r.Names = append(r.Names, n)
		return err
	}); err != nil {
		return err
	}
	var err error
	if r.Certificates, err = s.certificatesIn(item.ID, "active"); err != nil {
		return err
	}
	var document sql.NullString
	err = s.db.QueryRow(`SELECT r.redirect_code,v.document FROM site_routing r
 LEFT JOIN routing_versions v ON v.site_id=r.site_id AND v.number=r.active WHERE r.site_id=?`, item.ID).Scan(&r.Code, &document)
	if errors.Is(err, sql.ErrNoRows) {
		r.Code = site.DefaultRedirect
	} else if err != nil {
		return err
	}
	if document.Valid {
		if r.Rules, err = site.ParseRouting([]byte(document.String)); err != nil {
			return fmt.Errorf("saved routing settings of %s: %w", item.Domain, err)
		}
	}
	item.Route = r.Clean()
	return nil
}

func (s *Store) each(query, id string, fn func(*sql.Rows) error) error {
	return s.eachOf(query, []any{id}, fn)
}

func (s *Store) eachOf(query string, args []any, fn func(*sql.Rows) error) error {
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err = fn(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}

// PendingRouteEdit returns the open change, or one without an ID.
func (s *Store) PendingRouteEdit() (e RouteEdit, err error) {
	v, err := s.schemaVersion()
	if err != nil || v < RoutingSchemaVersion {
		return e, err
	}
	var before, after string
	err = s.db.QueryRow("SELECT e.job_id,e.site_id,j.operation,e.before,e.after,e.finished FROM route_edits e JOIN jobs j ON j.id=e.job_id WHERE e.finished=0 OR j.finished_at IS NULL").
		Scan(&e.ID, &e.SiteID, &e.Operation, &before, &after, &e.Committed)
	if errors.Is(err, sql.ErrNoRows) {
		return RouteEdit{}, nil
	}
	if err == nil {
		err = errors.Join(json.Unmarshal([]byte(before), &e.Before), json.Unmarshal([]byte(after), &e.After))
	}
	return e, err
}

// BeginRouteEdit records a change before the first file is written. with adds
// rows that belong to the same job, such as a new certificate with its key.
func (s *Store) BeginRouteEdit(item site.Site, operation string, route *site.Route, with func(tx *sql.Tx, job string) error) (RouteEdit, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return RouteEdit{}, err
	}
	defer tx.Rollback()
	id := uuid.NewString()
	if _, err = tx.Exec("INSERT INTO jobs(id,operation,target,step) VALUES(?,?,?,'switching')", id, operation, item.ID); err != nil {
		return RouteEdit{}, err
	}
	if err = s.linkJob(tx, id); err != nil {
		return RouteEdit{}, err
	}
	if with != nil {
		if err = with(tx, id); err != nil {
			return RouteEdit{}, err
		}
	}
	e, err := beginRouteEdit(tx, id, item, RouteState{item.Domain, route})
	if err != nil {
		return RouteEdit{}, err
	}
	e.Operation = operation
	return e, s.commitOperation(tx, id)
}

// beginRouteEdit adds the journal row to a job. A new main name also has a
// release, and then a row in route_changes with the same job.
func beginRouteEdit(tx *sql.Tx, job string, item site.Site, after RouteState) (e RouteEdit, err error) {
	var v int
	if err = tx.QueryRow("PRAGMA user_version").Scan(&v); err != nil {
		return e, err
	}
	if v < RoutingSchemaVersion {
		return e, fmt.Errorf("this needs inventory schema %d; run keelstead inventory upgrade", RoutingSchemaVersion)
	}
	after.Route = after.Route.Clean()
	if err = after.Route.Validate(after.Domain); err != nil {
		return e, err
	}
	if r := after.Route; r != nil && len(r.Names)+len(r.Certificates) > 0 && (item.Private || item.Recovery) {
		return e, site.ErrPrivate
	}
	if after.Route != nil {
		if err = keepsRules(tx, after.Route.Rules); err != nil {
			return e, err
		}
	}
	var open bool
	if err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM route_edits WHERE finished=0 UNION ALL
 SELECT 1 FROM route_changes r JOIN jobs j ON j.id=r.job_id WHERE j.finished_at IS NULL AND r.job_id<>?)`, job).Scan(&open); err != nil {
		return e, err
	}
	if open {
		return e, errRouteOpen
	}
	own := map[string]bool{}
	for _, name := range allNames(RouteState{item.Domain, item.Route}) {
		own[name] = true
	}
	names := allNames(after)
	for _, name := range names {
		if own[name] {
			continue
		}
		taken, err := domainTaken(tx, name, item.ID)
		if err != nil {
			return e, err
		}
		if taken {
			return e, site.ErrConflict
		}
	}
	e = RouteEdit{ID: job, SiteID: item.ID, Before: RouteState{item.Domain, item.Route}, After: after}
	var data [3][]byte
	for i, v := range []any{e.Before, e.After, names} {
		if data[i], err = json.Marshal(v); err != nil {
			return e, err
		}
	}
	_, err = tx.Exec("INSERT INTO route_edits(job_id,site_id,before,after,names) VALUES(?,?,?,?,?)", job, item.ID, string(data[0]), string(data[1]), string(data[2]))
	return e, err
}

func allNames(s RouteState) []string {
	return append(s.Route.Serving(s.Domain), s.Route.Redirecting()...)
}

// CommitRouteEdit makes a verified change the current state and ends it.
func (s *Store) CommitRouteEdit(e RouteEdit, with func(*sql.Tx) error) error {
	if e.Before.Domain != e.After.Domain {
		return errors.New("a new main name needs a new release")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = commitRouteEdit(tx, e); err != nil {
		return err
	}
	if with != nil {
		if err = with(tx); err != nil {
			return err
		}
	}
	if err = change(tx, "UPDATE jobs SET step='complete',finished_at=CURRENT_TIMESTAMP WHERE id=? AND step='switching' AND finished_at IS NULL", e.ID); err != nil {
		return err
	}
	return tx.Commit()
}

// commitRouteEdit moves the tables from Before to After. The caller ends the
// job.
func commitRouteEdit(tx *sql.Tx, e RouteEdit) error {
	r := e.After.Route
	if r == nil {
		r = &site.Route{}
	}
	if err := change(tx, "UPDATE route_edits SET finished=1 WHERE job_id=? AND site_id=? AND finished=0", e.ID, e.SiteID); err != nil {
		return err
	}
	// Free the names first. A new main name was one of them, and the old main
	// name becomes one.
	if _, err := tx.Exec("DELETE FROM site_names WHERE site_id=? AND enabled=1", e.SiteID); err != nil {
		return err
	}
	if err := change(tx, "UPDATE sites SET domain=? WHERE id=? AND domain=?", e.After.Domain, e.SiteID, e.Before.Domain); err != nil {
		return err
	}
	for _, n := range r.Names {
		if _, err := tx.Exec(`INSERT INTO site_names(site_id,name,serves,enabled) VALUES(?,?,?,1)
 ON CONFLICT(site_id,name) DO UPDATE SET serves=excluded.serves,enabled=1`, e.SiteID, n.Name, n.Serves); err != nil {
			return err
		}
	}
	if err := commitCertificates(tx, e.SiteID, r.Certificates); err != nil {
		return err
	}
	active, err := commitRules(tx, e.ID, e.SiteID, r.Rules)
	if err != nil {
		return err
	}
	code := r.Code
	if code == 0 {
		// Without further names a route has no code. The saved one waits.
		if code, err = savedCode(tx, e.SiteID); err != nil {
			return err
		}
	}
	if _, err = tx.Exec(`INSERT INTO site_routing(site_id,active,redirect_code) VALUES(?,?,?)
 ON CONFLICT(site_id) DO UPDATE SET active=excluded.active,redirect_code=excluded.redirect_code`, e.SiteID, active, code); err != nil {
		return err
	}
	_, err = tx.Exec("DELETE FROM routing_versions WHERE site_id=?1 AND number<=(SELECT max(number) FROM routing_versions WHERE site_id=?1)-?2 AND number IS NOT ?3", e.SiteID, keptRouting, active)
	return err
}

func commitCertificates(tx *sql.Tx, id string, used []site.Certificate) error {
	// Names that wait after a restore keep their certificate until someone
	// decides about them.
	if _, err := tx.Exec("DELETE FROM certificate_names WHERE site_id=? AND certificate_id IN (SELECT id FROM certificates WHERE state='active')", id); err != nil {
		return err
	}
	if _, err := tx.Exec("UPDATE certificates SET state='retired' WHERE site_id=? AND state='active'", id); err != nil {
		return err
	}
	for _, c := range used {
		if err := change(tx, "UPDATE certificates SET state='active' WHERE id=? AND site_id=? AND fingerprint=?", c.ID, id, c.Fingerprint); err != nil {
			return err
		}
		for _, name := range c.Names {
			if _, err := tx.Exec("INSERT OR REPLACE INTO certificate_names(site_id,name,certificate_id) VALUES(?,?,?)", id, name, c.ID); err != nil {
				return err
			}
		}
	}
	return nil
}

// keepsRules refuses settings that the inventory is too old for. v0.4.6 opens it
// too, and could not read them.
func keepsRules(tx *sql.Tx, rules *site.Routing) error {
	if rules == nil || rules.Current().Format == 1 {
		return nil
	}
	var v int
	if err := tx.QueryRow("PRAGMA user_version").Scan(&v); err != nil || v >= ProtectionSchemaVersion {
		return err
	}
	return tooOld(v, ErrProtectionSchema)
}

// commitRules returns the number of the version in use, or nil without any.
// The same settings keep their number.
func commitRules(tx *sql.Tx, job, id string, rules *site.Routing) (any, error) {
	if rules == nil {
		return nil, nil
	}
	if err := keepsRules(tx, rules); err != nil {
		return nil, err
	}
	document, err := rules.Document()
	if err != nil {
		return nil, err
	}
	var number int64
	var current string
	err = tx.QueryRow("SELECT v.number,v.document FROM site_routing r JOIN routing_versions v ON v.site_id=r.site_id AND v.number=r.active WHERE r.site_id=?", id).Scan(&number, &current)
	if err == nil && current == string(document) {
		return number, nil
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	err = tx.QueryRow(`INSERT INTO routing_versions(site_id,number,job_id,document)
 SELECT ?1,coalesce(max(number),0)+1,?2,?3 FROM routing_versions WHERE site_id=?1 RETURNING number`, id, job, string(document)).Scan(&number)
	return number, err
}

// AbortRouteEdit ends a change after the old routes are back. A certificate
// that came with it was never in use, so its key goes too.
func (s *Store) AbortRouteEdit(id string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = change(tx, "UPDATE route_edits SET finished=1 WHERE job_id=? AND finished=0", id); err != nil {
		return err
	}
	if err = dropCertificates(tx, "job_id=? AND state='new'", id); err != nil {
		return err
	}
	if err = change(tx, "UPDATE jobs SET step='failed',finished_at=CURRENT_TIMESTAMP WHERE id=? AND step='switching' AND finished_at IS NULL", id); err != nil {
		return err
	}
	return tx.Commit()
}
