// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/keelstead/keelstead/internal/inspect"
)

// Read the identity and every static digest from the same reserved inventory
// as the archive. A discarded bundle can be absent from committed revisions.
func (s *Store) RetirementBinding(ctx context.Context, id string) (RetiredSite, []string, error) {
	var zero RetiredSite
	if !canonicalID(id) {
		return zero, nil, errors.New("invalid retirement identity")
	}
	q := inspect.Queries(s.db)
	version, err := purgeVersion(ctx, q)
	if err != nil {
		return zero, nil, err
	}
	rows, err := retiredRows(ctx, q, version, id)
	if err != nil {
		return zero, nil, err
	}
	if len(rows) != 1 {
		return zero, nil, errors.New("missing retirement binding")
	}
	var digests []string
	bundles := ""
	switch {
	case rows[0].Type == "static":
		bundles = `SELECT DISTINCT coalesce(a.digest,'') FROM candidates c
 LEFT JOIN route_artifacts a ON a.job_id=c.job_id WHERE c.site_id=?1 ORDER BY 1`
		if version >= StaticFilesSchemaVersion {
			// Files that were removed on purpose are nothing that a backup needs.
			bundles = strings.Replace(bundles, " ORDER", " AND NOT EXISTS(SELECT 1 FROM removed_files g WHERE g.site_id=?1 AND g.digest=a.digest) ORDER", 1)
		}
	case rows[0].Type == "proxy" && version >= FolderSchemaVersion:
		bundles = `SELECT DISTINCT f.files FROM candidates c
 JOIN release_folders f ON f.job_id=c.job_id WHERE c.site_id=? AND f.files<>'' ORDER BY 1`
	}
	if bundles != "" {
		items, e := s.db.QueryContext(ctx, bundles, id)
		if e != nil {
			return zero, nil, e
		}
		defer items.Close()
		for items.Next() {
			var digest string
			if e = items.Scan(&digest); e != nil {
				return zero, nil, e
			}
			if !sha.MatchString(digest) {
				return zero, nil, errors.New("invalid retired static deployment")
			}
			digests = append(digests, digest)
		}
		if e = items.Err(); e != nil {
			return zero, nil, e
		}
	}
	return rows[0], digests, nil
}

// The sealed archive carries the detailed projection. Only fingerprints,
// archive coordinates and a keyed binding are retained in the inventory.
type CoverageProof struct {
	Server, Inventory, Archive, Environment, Retirement, Completed string
	KeyVersion                                                     int
	Size                                                           int64
	Ciphertext, Coverage, Fingerprint                              string
}

func (p CoverageProof) tag(key []byte) ([]byte, error) {
	for _, id := range []string{p.Server, p.Inventory, p.Archive, p.Environment, p.Retirement} {
		if !canonicalID(id) {
			return nil, errors.New("invalid coverage identity")
		}
	}
	if _, err := time.Parse(time.RFC3339Nano, p.Completed); err != nil || p.KeyVersion < 1 || p.Size <= 0 || len(key) != 32 ||
		!sha.MatchString(p.Ciphertext) || !sha.MatchString(p.Coverage) || !sha.MatchString(p.Fingerprint) {
		return nil, errors.New("invalid archive evidence")
	}
	derive := hmac.New(sha256.New, key)
	derive.Write([]byte("keelstead/purge/coverage/v1"))
	mac := hmac.New(sha256.New, derive.Sum(nil))
	// Explicit ordered fields keep future struct extensions out of format 1.
	data, err := json.Marshal([]any{p.Server, p.Inventory, p.Archive, p.Environment, p.Retirement, p.Completed, p.KeyVersion, p.Size, p.Ciphertext, p.Coverage, p.Fingerprint})
	if err != nil {
		return nil, err
	}
	mac.Write(data)
	return mac.Sum(nil), nil
}

func (s *Store) RecordCoverage(ctx context.Context, key []byte, proofs []CoverageProof) error {
	if len(proofs) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	host, err := recordHost(tx)
	if err != nil {
		return err
	}
	for _, p := range proofs {
		if p.Inventory != host.lineage || p.Server != host.server {
			return errors.New("foreign coverage inventory")
		}
		tag, e := p.tag(key)
		if e != nil {
			return e
		}
		e = change(tx, `INSERT INTO purge_coverage SELECT ?,?,?,?,?,?,?,?,?,?,?,?
 WHERE EXISTS(SELECT 1 FROM archived_sites a JOIN environments e ON e.id=a.site_id
 WHERE a.site_id=? AND a.job_id=? AND e.retired=1)`, p.Server, p.Inventory, p.Archive, p.Environment, p.Retirement, p.Completed, p.KeyVersion, p.Size, p.Ciphertext, p.Coverage, p.Fingerprint, tag, p.Environment, p.Retirement)
		if e != nil {
			return fmt.Errorf("recording retirement coverage: %w", e)
		}
	}
	return tx.Commit()
}

// Check authenticated historical evidence, never current eligibility.
func (s *Store) VerifyCoverage(ctx context.Context, key []byte, p CoverageProof) error {
	want, err := p.tag(key)
	if err != nil {
		return err
	}
	var got []byte
	err = s.db.QueryRowContext(ctx, `SELECT tag FROM purge_coverage WHERE server_id=? AND inventory_id=? AND archive_id=? AND environment_id=?
 AND retirement_job=? AND completed=? AND key_version=? AND archive_size=? AND archive_sha256=? AND coverage_sha256=? AND fingerprint=?
 AND server_id=(SELECT id FROM server) AND inventory_id=(SELECT id FROM jobs WHERE operation IN ('init','host.restore') ORDER BY rowid DESC LIMIT 1)`,
		p.Server, p.Inventory, p.Archive, p.Environment, p.Retirement, p.Completed, p.KeyVersion, p.Size, p.Ciphertext, p.Coverage, p.Fingerprint).Scan(&got)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if !hmac.Equal(want, got) {
		return errors.New("missing or unauthenticated archive coverage")
	}
	return nil
}
