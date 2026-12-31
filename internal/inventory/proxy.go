// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/keelstead/keelstead/internal/site"
)

// Save what a version of a proxy sends to its service in the transaction that
// creates it. A version of the old form has no row, also after a rollback to it.
func saveForward(tx *sql.Tx, id string, c site.Candidate) error {
	if c.Host == "" {
		return nil
	}
	var v int
	if err := tx.QueryRow("PRAGMA user_version").Scan(&v); err != nil {
		return err
	}
	if v < AppsSchemaVersion {
		return tooOld(v, site.OriginUpgrade)
	}
	return change(tx, "INSERT INTO release_proxy(job_id,keep_host) VALUES(?,?)", id, c.Host == site.SendsVisitor)
}

func (s *Store) loadForward(item site.Site, c *site.Candidate) error {
	if item.Type != "proxy" {
		return nil
	}
	ready, err := s.AppsReady()
	if err != nil || !ready {
		return err
	}
	var visitor bool
	err = s.db.QueryRow("SELECT keep_host FROM release_proxy WHERE job_id=?", c.ID).Scan(&visitor)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	c.Host = site.SendsUpstream
	if visitor {
		c.Host = site.SendsVisitor
	}
	return err
}

// loadForwards reads what belongs to the whole site. A version that nothing can
// follow leaves the switch as it is, for the one after it.
func (s *Store) loadForwards(item *site.Site) error {
	ready, err := s.AppsReady()
	if err != nil || !ready {
		return err
	}
	err = s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM proxy_sites WHERE site_id=?1),
 EXISTS(SELECT 1 FROM release_proxy v JOIN route_changes r ON r.candidate_id=v.job_id WHERE r.site_id=?1 AND r.committed=1)`, item.ID).Scan(&item.Follows, &item.Forwarded)
	item.Follows = item.Follows && canFollow(*item)
	return err
}

func canFollow(item site.Site) bool {
	return item.Active.Host != "" && item.Active.Origin.CanFollow()
}

// Follow switches whether a proxy takes a new address of its service itself.
// Only a public HTTPS name can: its certificate proves who answers there.
func (s *Store) Follow(item site.Site, on bool) error {
	if item.Type != "proxy" {
		return errors.New("only a reverse proxy has this switch")
	}
	if ready, err := s.AppsReady(); err != nil || !ready {
		return errors.Join(err, s.TooOld(site.OriginUpgrade))
	}
	if on && !canFollow(item) {
		return site.OriginFollow
	}
	if !on {
		_, err := s.db.Exec("DELETE FROM proxy_sites WHERE site_id=?", item.ID)
		return err
	}
	_, err := s.db.Exec("INSERT INTO proxy_sites(site_id) VALUES(?) ON CONFLICT DO NOTHING", item.ID)
	return err
}

// BeginForward puts a version of a running proxy with another destination, name
// or health path online, for one switch. Its origin must be approved.
func (s *Store) BeginForward(item site.Site, c site.Candidate) (site.Candidate, error) {
	if item.Type != "proxy" || item.Revision == 0 || item.Stopped || item.Candidate.Open() || c.Host == "" {
		return c, errors.New("expected a running reverse proxy")
	}
	return s.stageArtifact(item, c, RuntimeOp, nil)
}

// ProxyNews is what Keelstead last found out about the service of a proxy. It
// speaks about one approved origin, and means nothing for any other.
type ProxyNews struct {
	URL     string `json:"upstream"`
	Address string `json:"address"`
	// Next is another address that DNS gives now, and Since when it did first.
	Next  string    `json:"next,omitempty"`
	Since time.Time `json:"since,omitzero"`
	// Problem is the code why Next was not taken, or cannot be.
	Problem string `json:"problem,omitempty"`
	// Taken are the times when Keelstead itself took an address.
	Taken []time.Time `json:"taken,omitempty"`
}

func (s *Store) ProxyNews(item site.Site) (n ProxyNews, err error) {
	ready, err := s.AppsReady()
	if err != nil || !ready || item.Type != "proxy" {
		return n, err
	}
	var raw []byte
	err = s.db.QueryRow("SELECT found FROM site_news WHERE site_id=?", item.ID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return n, nil
	}
	if err == nil {
		err = json.Unmarshal(raw, &n)
	}
	return n, err
}

func (s *Store) SaveProxyNews(item site.Site, n ProxyNews) error {
	if item.Type != "proxy" {
		return errors.New("expected a reverse proxy")
	}
	raw, err := json.Marshal(n)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT INTO site_news(site_id,found) VALUES(?,?)
 ON CONFLICT(site_id) DO UPDATE SET found=excluded.found,checked_at=CURRENT_TIMESTAMP`, item.ID, string(raw))
	return err
}
