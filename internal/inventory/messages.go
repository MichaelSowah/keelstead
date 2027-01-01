// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/google/uuid"
)

// MessageService is where messages of the server go: one email service and one
// Slack channel at most. Its key, password or webhook is sealed at MessageScope.
type MessageService struct {
	Kind, Service string
	MessageSettings
}

// MessageSettings are the sender address, and the server of an SMTP service.
type MessageSettings struct {
	From   string `json:"from,omitempty"`
	Server string `json:"server,omitempty"`
	Port   int    `json:"port,omitempty"`
	User   string `json:"user,omitempty"`
}

// MetricAlert reports a value of the server that is at its threshold or above.
type MetricAlert struct {
	ID, Metric            string
	Threshold             float64
	Email, Slack, Enabled bool
}

// Goes says where an alert arrives with these services. One that leads only to a
// service that is gone uses the other.
func (a MetricAlert) Goes(email, slack bool) (toEmail, toSlack bool) {
	if toEmail, toSlack = a.Email && email, a.Slack && slack; toEmail || toSlack {
		return
	}
	return email, slack
}

// DefaultCheckMinutes is how often a site without a choice is asked. 0 is never.
const DefaultCheckMinutes = 5

const metricAlertLimit = 32

var (
	ErrTooManyAlerts = errors.New("a server can have 32 alerts; remove one first")
	AlertsUpgrade    = errors.New("alerts need inventory 40")
)

// serverTable reads a list that an older inventory does not have yet.
func (s *Store) serverTable(ctx context.Context, query string, scan func(*sql.Rows) error) error {
	if ready, err := s.ServerReady(); err != nil || !ready {
		return err
	}
	rows, err := s.db.QueryContext(ctx, query)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err = scan(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}

func (s *Store) changeServerTable(ctx context.Context, run func(*sql.Tx) error) error {
	if ready, err := s.ServerReady(); err != nil {
		return err
	} else if !ready {
		return s.TooOld(AlertsUpgrade)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = run(tx); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) MessageServices(ctx context.Context) (list []MessageService, err error) {
	err = s.serverTable(ctx, "SELECT kind,service,settings FROM message_services ORDER BY kind", func(r *sql.Rows) error {
		var m MessageService
		var settings []byte
		if err := r.Scan(&m.Kind, &m.Service, &settings); err != nil {
			return err
		}
		list = append(list, m)
		return json.Unmarshal(settings, &list[len(list)-1].MessageSettings)
	})
	return
}

// SaveMessageService replaces the service of this kind with one that accepted a
// message.
func (s *Store) SaveMessageService(ctx context.Context, key []byte, m MessageService, secret []byte) error {
	settings, err := json.Marshal(m.MessageSettings)
	if err != nil {
		return err
	}
	if len(secret) == 0 {
		return errors.New("a message service needs its key")
	}
	return s.changeServerTable(ctx, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`INSERT INTO message_services(kind,service,settings) VALUES(?,?,?) ON CONFLICT(kind) DO UPDATE SET
 service=excluded.service,settings=excluded.settings,changed_at=CURRENT_TIMESTAMP`, m.Kind, m.Service, string(settings)); err != nil {
			return err
		}
		r, err := seal(tx, key, MessageScope(m.Kind), secret)
		if err != nil {
			return err
		}
		return put(tx, MessageScope(m.Kind), r)
	})
}

// RemoveMessageService takes its secret with it.
func (s *Store) RemoveMessageService(ctx context.Context, kind string) error {
	return s.changeServerTable(ctx, func(tx *sql.Tx) error {
		if _, err := tx.Exec("DELETE FROM message_services WHERE kind=?", kind); err != nil {
			return err
		}
		at := MessageScope(kind)
		_, err := tx.Exec("DELETE FROM secrets WHERE site=? AND environment=? AND name=?", at.Site, at.Environment, at.Name)
		return err
	})
}

// MutedEvents are the kinds of events that nobody is told about.
func (s *Store) MutedEvents(ctx context.Context) (list []string, err error) {
	err = s.serverTable(ctx, "SELECT event FROM muted_events ORDER BY event", func(r *sql.Rows) error {
		var event string
		err := r.Scan(&event)
		list = append(list, event)
		return err
	})
	return
}

func (s *Store) MuteEvent(ctx context.Context, event string, mute bool) error {
	query := "DELETE FROM muted_events WHERE event=?"
	if mute {
		query = "INSERT OR IGNORE INTO muted_events(event) VALUES(?)"
	}
	return s.changeServerTable(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(query, event)
		return err
	})
}

func (s *Store) MetricAlerts(ctx context.Context) (list []MetricAlert, err error) {
	err = s.serverTable(ctx, "SELECT id,metric,threshold,email,slack,enabled FROM metric_alerts ORDER BY created_at,rowid", func(r *sql.Rows) error {
		var a MetricAlert
		err := r.Scan(&a.ID, &a.Metric, &a.Threshold, &a.Email, &a.Slack, &a.Enabled)
		list = append(list, a)
		return err
	})
	return
}

// SaveMetricAlert adds an alert without an ID, and changes one with it.
func (s *Store) SaveMetricAlert(ctx context.Context, a MetricAlert) error {
	return s.changeServerTable(ctx, func(tx *sql.Tx) error {
		if a.ID != "" {
			return oneCredential(tx.Exec("UPDATE metric_alerts SET metric=?,threshold=?,email=?,slack=?,enabled=? WHERE id=?", a.Metric, a.Threshold, a.Email, a.Slack, a.Enabled, a.ID))
		}
		var n int
		if err := tx.QueryRow("SELECT count(*) FROM metric_alerts").Scan(&n); err != nil {
			return err
		}
		if n >= metricAlertLimit {
			return ErrTooManyAlerts
		}
		return change(tx, "INSERT INTO metric_alerts(id,metric,threshold,email,slack,enabled) VALUES(?,?,?,?,?,?)", uuid.NewString(), a.Metric, a.Threshold, a.Email, a.Slack, a.Enabled)
	})
}

func (s *Store) RemoveMetricAlert(ctx context.Context, id string) error {
	return s.changeServerTable(ctx, func(tx *sql.Tx) error {
		return oneCredential(tx.Exec("DELETE FROM metric_alerts WHERE id=?", id))
	})
}

// SiteChecks has only the sites with a choice of their own.
func (s *Store) SiteChecks(ctx context.Context) (map[string]int, error) {
	list := map[string]int{}
	err := s.serverTable(ctx, "SELECT site_id,minutes FROM site_checks", func(r *sql.Rows) error {
		var id string
		var minutes int
		err := r.Scan(&id, &minutes)
		list[id] = minutes
		return err
	})
	return list, err
}

// SetSiteCheck is for a site in use. Copies are not asked.
func (s *Store) SetSiteCheck(ctx context.Context, siteID string, minutes int) error {
	return s.changeServerTable(ctx, func(tx *sql.Tx) error {
		r, err := tx.Exec(`INSERT INTO site_checks(site_id,minutes) SELECT id,?2 FROM sites WHERE id=?1 AND domain NOT LIKE '@%'
 ON CONFLICT(site_id) DO UPDATE SET minutes=excluded.minutes`, siteID, minutes)
		return oneCredential(r, err)
	})
}

// Changing lists the sites that are deployed, started, stopped or moved right
// now. A change that was cut off does not count for longer than an hour.
func (s *Store) Changing(ctx context.Context) (map[string]bool, error) {
	list := map[string]bool{}
	err := s.serverTable(ctx, `SELECT DISTINCT target FROM jobs WHERE finished_at IS NULL AND operation GLOB 'site.*'
 AND operation NOT IN ('site.run','site.command') AND started_at>datetime('now','-1 hour')`, func(r *sql.Rows) error {
		var id string
		err := r.Scan(&id)
		list[id] = true
		return err
	})
	return list, err
}

// ShownName is the name that somebody gave this server, or empty.
func (s *Store) ShownName(ctx context.Context) (name string, err error) {
	err = s.serverTable(ctx, "SELECT display FROM server_details", func(r *sql.Rows) error { return r.Scan(&name) })
	return
}
