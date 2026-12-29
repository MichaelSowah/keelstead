// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"database/sql"
	"errors"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/site"
)

// ErrRoutingSchema refuses routing settings in an older inventory.
var ErrRoutingSchema = errors.New("routing settings need inventory schema 32")

// RoutingReady reports whether this inventory can save routing settings.
func (s *Store) RoutingReady() (bool, error) {
	v, err := s.schemaVersion()
	return v >= RoutingSchemaVersion, err
}

// RoutingVersion is one applied document of a site.
type RoutingVersion struct {
	Number  int64
	Applied string
	Rules   *site.Routing
	Active  bool
}

// RoutingVersions lists the kept versions, the newest first.
func (s *Store) RoutingVersions(id string) ([]RoutingVersion, error) {
	if ready, err := s.RoutingReady(); err != nil || !ready {
		return nil, err
	}
	var out []RoutingVersion
	err := s.each(`SELECT v.number,v.applied_at,v.document,coalesce(r.active=v.number,0) FROM routing_versions v
 LEFT JOIN site_routing r ON r.site_id=v.site_id WHERE v.site_id=? ORDER BY v.number DESC`, id, func(rows *sql.Rows) error {
		var v RoutingVersion
		var document string
		err := rows.Scan(&v.Number, &v.Applied, &document, &v.Active)
		if err == nil {
			v.Rules, err = site.ParseRouting([]byte(document))
		}
		out = append(out, v)
		return err
	})
	return out, err
}

// RedirectCode is how further names of a site redirect, also while it has none
// and its route therefore says nothing about it.
func (s *Store) RedirectCode(id string) (int, error) {
	if ready, err := s.RoutingReady(); err != nil || !ready {
		return site.DefaultRedirect, err
	}
	return savedCode(s.db, id)
}

func savedCode(q rowReader, id string) (code int, err error) {
	err = q.QueryRow("SELECT redirect_code FROM site_routing WHERE site_id=?", id).Scan(&code)
	if errors.Is(err, sql.ErrNoRows) {
		return site.DefaultRedirect, nil
	}
	return code, err
}

// SetRedirectCode belongs in the commit of a route edit.
func SetRedirectCode(tx *sql.Tx, id string, code int) error {
	return change(tx, "UPDATE site_routing SET redirect_code=? WHERE site_id=?", code, id)
}

// startRouting gives a site that was just made its first settings. They get a
// job of their own, because the caller's can still be linked to a request.
func startRouting(tx *sql.Tx, id string, rules *site.Routing, code int) error {
	var active any
	if rules != nil {
		job := uuid.NewString()
		if _, err := tx.Exec("INSERT INTO jobs(id,operation,target,step,finished_at) VALUES(?,?,?,'complete',CURRENT_TIMESTAMP)", job, RoutingOperation, id); err != nil {
			return err
		}
		var err error
		if active, err = commitRules(tx, job, id, rules); err != nil {
			return err
		}
	}
	_, err := tx.Exec(`INSERT INTO site_routing(site_id,active,redirect_code) VALUES(?,?,?)
 ON CONFLICT(site_id) DO UPDATE SET active=excluded.active,redirect_code=excluded.redirect_code`, id, active, code)
	return err
}

// copyRouting gives a new staging copy the settings of its production site,
// once. Names and certificates stay behind, because they belong to one site. So
// do rules on addresses and Cloudflare. See StageRules.
func copyRouting(tx *sql.Tx, version int, from, to string) error {
	if version < RoutingSchemaVersion {
		return nil
	}
	code, err := savedCode(tx, from)
	if err != nil {
		return err
	}
	var document string
	err = tx.QueryRow("SELECT v.document FROM site_routing r JOIN routing_versions v ON v.site_id=r.site_id AND v.number=r.active WHERE r.site_id=?", from).Scan(&document)
	if errors.Is(err, sql.ErrNoRows) {
		return startRouting(tx, to, nil, code)
	}
	if err != nil {
		return err
	}
	rules, err := site.ParseRouting([]byte(document))
	if err != nil {
		return err
	}
	own := rules.StageRules()
	return startRouting(tx, to, &own, code)
}

// savedRouting is the part of a site archive that a single restore reads. The
// history stays in the archive, because its jobs do.
type savedRouting struct {
	Versions []struct {
		Site     string `json:"site_id"`
		Number   int64
		Document string
	} `json:"routing_versions"`
	Routing []struct {
		Site   string `json:"site_id"`
		Active *int64
		Code   int `json:"redirect_code"`
	} `json:"site_routing"`
}

// importRouting makes a restored site answer as its source did, also when that
// had no settings and a new site would have some.
func (s *Store) importRouting(item, source site.Site, saved savedRouting) error {
	var rules *site.Routing
	code := site.DefaultRedirect
	for _, r := range saved.Routing {
		if r.Site != source.ID || len(saved.Routing) > 1 {
			return errors.New("foreign routing settings")
		}
		code = r.Code
		for _, v := range saved.Versions {
			if v.Site != source.ID {
				return errors.New("foreign routing settings")
			}
			if r.Active != nil && v.Number == *r.Active {
				var err error
				if rules, err = site.ParseRouting([]byte(v.Document)); err != nil {
					return err
				}
			}
		}
		if r.Active != nil && rules == nil {
			return errors.New("missing routing settings")
		}
	}
	ready, err := s.RoutingReady()
	if err != nil {
		return err
	}
	if !ready {
		if rules != nil {
			return s.TooOld(ErrRoutingSchema)
		}
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if rules != nil && rules.Clear != nil {
		// Like every command of a backup, somebody has to confirm it here.
		own := *rules.Clear
		own.Approved, rules.Clear = false, &own
	}
	if err = startRouting(tx, item.ID, rules, code); err != nil {
		return err
	}
	return tx.Commit()
}

// SiteLogs says how long the access log or the error log of a site is kept. Its
// lines may be older than the settings in use.
type SiteLogs struct {
	SiteID string
	Errors bool
	// Days is the retention in use, or of the last version that had a log.
	Days int
	// Writing is a site whose log Caddy keeps open.
	Writing bool
}

// SiteLogs lists every site that has or had an access log or an error log, once
// for each, also a deleted one until it is removed for good.
func (s *Store) SiteLogs() ([]SiteLogs, error) {
	if ready, err := s.RoutingReady(); err != nil || !ready {
		return nil, err
	}
	rows, err := s.db.Query(`SELECT v.site_id,k.errors,json_extract(v.document,k.path),
 EXISTS(SELECT 1 FROM site_routing r JOIN sites s ON s.id=r.site_id WHERE r.site_id=v.site_id AND r.active=v.number AND s.domain NOT LIKE '@%')
 FROM routing_versions v JOIN (SELECT 0 AS errors,'$.logs.days' AS path UNION ALL SELECT 1,'$.errors.days') k
 WHERE json_extract(v.document,k.path) IS NOT NULL ORDER BY v.site_id,k.errors,v.number`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SiteLogs
	for rows.Next() {
		var l SiteLogs
		if err = rows.Scan(&l.SiteID, &l.Errors, &l.Days, &l.Writing); err != nil {
			return nil, err
		}
		last := len(out) - 1
		if last < 0 || out[last].SiteID != l.SiteID || out[last].Errors != l.Errors {
			out = append(out, l)
		} else if l.Writing || !out[last].Writing {
			out[last] = l // The version in use, or else the latest.
		}
	}
	return out, rows.Err()
}

const (
	// RoutingOperation is the job of a change of the settings.
	RoutingOperation = "site.routing"
	// RefusedBefore is the result of a request that changed nothing.
	RefusedBefore = "refused before changes"
)

// RoutingOutcome reads from the journal how a request to apply settings ended.
// One job ends together with the change it describes.
func (s *Store) RoutingOutcome(id string) (state, info string, err error) {
	jobs, err := s.RequestJobs(id)
	if err != nil {
		return "", "", err
	}
	switch {
	case len(jobs) == 0:
		return "failed", RefusedBefore, nil
	case len(jobs) == 1 && jobs[0].Operation == RoutingOperation && jobs[0].Step == "complete":
		return "succeeded", "complete", nil
	case len(jobs) == 1 && jobs[0].Operation == RoutingOperation && jobs[0].Step == "failed":
		return "failed", "route_failed", nil
	}
	return "review", "interrupted request: inspect journal and site state", nil
}
