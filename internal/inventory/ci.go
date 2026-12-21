// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import "context"

// CIEntry joins an accepted request to its last route attempt. An interrupted
// switch can have a committed revision and a pending drain at the same time.
type CIEntry struct {
	Job       string `json:"job"`
	Started   string `json:"started_utc"`
	Actor     string `json:"key_sha256"`
	Mode      string `json:"mode"`
	Image     string `json:"image"`
	Expected  int64  `json:"expected_revision"`
	Candidate string `json:"candidate_step"`
	Switch    string `json:"route_step,omitempty"`
	Revision  int64  `json:"committed_revision,omitempty"`
}

func (s *Store) CIHistory(id string) ([]CIEntry, error) {
	return s.CIHistoryContext(context.Background(), id)
}

func (s *Store) CIHistoryContext(ctx context.Context, id string) ([]CIEntry, error) {
	entries := []CIEntry{}
	version, err := s.schemaVersion()
	if err != nil || version < 11 {
		return entries, err
	}
	// Limit the request set before joining attempts. Inventory 27 has no
	// candidate index on route_changes. A correlated lookup can rescan
	// the entire history per request, including for a failed candidate.
	rows, err := s.db.QueryContext(ctx, `WITH recent AS MATERIALIZED (
 SELECT q.rowid AS admitted,q.job_id,q.actor,q.mode,c.image,c.expected_revision
 FROM ci_requests q CROSS JOIN candidates c ON c.job_id=q.job_id
 WHERE c.site_id=? ORDER BY q.rowid DESC LIMIT 25
), latest AS (
 SELECT candidate_id,MAX(rowid) AS attempt FROM route_changes
 WHERE site_id=? AND candidate_id IN (SELECT job_id FROM recent) GROUP BY candidate_id
)
 SELECT q.job_id,j.started_at,q.actor,q.mode,q.image,q.expected_revision,j.step,
 COALESCE(a.step,''),CASE WHEN r.committed=1 THEN r.revision ELSE 0 END
 FROM recent q JOIN jobs j ON j.id=q.job_id
 LEFT JOIN latest l ON l.candidate_id=q.job_id
 LEFT JOIN route_changes r ON r.rowid=l.attempt
 LEFT JOIN jobs a ON a.id=r.job_id ORDER BY q.admitted DESC`, id, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var v CIEntry
		if err = rows.Scan(&v.Job, &v.Started, &v.Actor, &v.Mode, &v.Image, &v.Expected, &v.Candidate, &v.Switch, &v.Revision); err != nil {
			return nil, err
		}
		entries = append(entries, v)
	}
	return entries, rows.Err()
}
