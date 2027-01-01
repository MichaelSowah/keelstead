// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"strings"
	"time"
)

// alertTables keep what somebody was told and what still has to leave.
//
// alerts are the conditions that hold now. A notice is one thing to say about
// one: it began, is over, still holds, or happened once. It has codes and names,
// never a text, so nothing of a log, a key or a password can get in. A
// delivery is a notice on its way to one person, or to Slack. alert_failures has
// who got nothing for an hour. alert_marks are the last entry of the audit trail
// that was read, and when an alert for a value was last told.
//
// A notice and its deliveries are written with the alert itself. A delivery goes
// only after the service took the message. So a restart repeats no alert and
// loses none. Only if the agent ends between both, a message comes twice:
// twice is better than never.
const alertTables = `
CREATE TABLE alerts(
 event TEXT NOT NULL, subject TEXT NOT NULL, began INTEGER NOT NULL, told INTEGER NOT NULL, PRIMARY KEY(event,subject)
) STRICT;
CREATE TABLE notices(
 id INTEGER PRIMARY KEY AUTOINCREMENT, phase TEXT NOT NULL CHECK(phase IN ('began','over','still','once')),
 event TEXT NOT NULL, subject TEXT NOT NULL, site TEXT NOT NULL, name TEXT NOT NULL, code TEXT NOT NULL,
 value REAL NOT NULL, began INTEGER NOT NULL, at INTEGER NOT NULL
) STRICT;
CREATE TABLE deliveries(
 notice INTEGER NOT NULL, channel TEXT NOT NULL CHECK(channel IN ('email','slack')), account TEXT NOT NULL,
 created INTEGER NOT NULL, tries INTEGER NOT NULL DEFAULT 0, retry INTEGER NOT NULL DEFAULT 0,
 PRIMARY KEY(channel,account,notice), CHECK((channel='slack')=(account=''))
) STRICT;
CREATE TABLE alert_failures(
 channel TEXT NOT NULL, account TEXT NOT NULL, problem TEXT NOT NULL, at INTEGER NOT NULL, PRIMARY KEY(channel,account)
) STRICT;
CREATE TABLE alert_marks(name TEXT PRIMARY KEY, value INTEGER NOT NULL) STRICT`

var alertTableNames = []string{"alerts", "deliveries", "notices", "alert_failures", "alert_marks"}

const (
	remindAfter = 24 * time.Hour
	giveUpAfter = time.Hour
	// Ten wrong passwords in ten minutes are many, and it is over when a whole
	// hour had fewer.
	wrongPasswords = 10
)

const (
	EmailChannel = "email"
	SlackChannel = "slack"
)

// The events. A muted one is named like these, except that overdue belongs to
// backup, and metric has its own list.
const (
	EventBackup      = "backup"
	EventOverdue     = "overdue"
	EventCopy        = "copy"
	EventSite        = "site"
	EventDeployment  = "deployment"
	EventCertificate = "certificate"
	EventService     = "service"
	EventMetric      = "metric"
	EventAccount     = "account"
	EventPasswords   = "passwords"
)

// FindingState says what a check knows. Unsure changes nothing.
type FindingState int

const (
	Unsure FindingState = iota
	Fine
	Bad
)

// Finding is what one check says about one subject. Site is the production site
// it belongs to, and decides who may hear of it.
type Finding struct {
	Event, Subject, Site, Name, Code string
	Value                            float64
	State                            FindingState
	// NoEmail and NoSlack are for an alert about a value with its own choice.
	NoEmail, NoSlack, Muted bool
}

// RuleSubject begins with the ID of the alert. A changed one begins anew.
func RuleSubject(id, metric string, threshold float64) string {
	return fmt.Sprint(id, "/", metric, "/", threshold)
}

// Seen is one look at the server. Events has the kinds that could be read: an
// alert of these without a finding is about something that is gone.
type Seen struct {
	At           time.Time
	Email, Slack bool
	Events       map[string]bool
	Findings     []Finding
	// Muted are events that the agent finds itself.
	Muted map[string]bool
	// Owners leads from a site or a copy to its production site.
	Owners map[string]string
}

// Notice is one thing to tell.
type Notice struct {
	Phase, Event, Site, Name, Code string
	Value                          float64
	Began, At                      time.Time
	id                             int64
}

// Outgoing is everything that one recipient has not heard yet. Account, Email
// and Zone are empty for Slack.
type Outgoing struct {
	ID, Channel, Account, Email, Zone string
	Notices                           []Notice
}

// AlertFailure is why somebody got nothing for an hour.
type AlertFailure struct {
	Channel, Problem string
	At               time.Time
}

func (q *Queue) inAlerts(ctx context.Context, run func(*sql.Tx) error) error {
	tx, err := q.store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = run(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// Observe compares a look at the server with what was told before, and writes
// down what is new. Without a service it only forgets, so that a new one
// begins with what holds then.
func (q *Queue) Observe(ctx context.Context, seen Seen) error {
	return q.inAlerts(ctx, func(tx *sql.Tx) error {
		if !seen.Email && !seen.Slack {
			return forgetAlerts(ctx, tx)
		}
		w := &alertWriter{ctx, tx, seen, seen.At.Unix()}
		open, err := w.open()
		if err != nil {
			return err
		}
		passwords, err := w.passwords()
		if err != nil {
			return err
		}
		events := map[string]bool{EventPasswords: true}
		maps.Copy(events, seen.Events)
		for _, f := range append(seen.Findings, passwords) {
			if !events[f.Event] {
				continue
			}
			key := [2]string{f.Event, f.Subject}
			old, known := open[key]
			if !f.Muted {
				delete(open, key)
				if err = w.compare(f, old, known); err != nil {
					return err
				}
			}
		}
		for key := range open {
			if !events[key[0]] {
				continue
			}
			if err = w.close(key[0], key[1]); err != nil {
				return err
			}
		}
		if err = w.entries(); err != nil {
			return err
		}
		return w.tidy()
	})
}

// forgetAlerts writes nothing on a server that never had alerts.
func forgetAlerts(ctx context.Context, tx *sql.Tx) error {
	for _, table := range alertTableNames {
		if _, err := tx.ExecContext(ctx, "DELETE FROM "+table+" WHERE EXISTS(SELECT 1 FROM "+table+")"); err != nil {
			return err
		}
	}
	return nil
}

type openAlert struct{ began, told int64 }

type alertWriter struct {
	ctx  context.Context
	tx   *sql.Tx
	seen Seen
	now  int64
}

func (w *alertWriter) open() (map[[2]string]openAlert, error) {
	rows, err := w.tx.QueryContext(w.ctx, "SELECT event,subject,began,told FROM alerts")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[[2]string]openAlert{}
	for rows.Next() {
		var key [2]string
		var a openAlert
		if err = rows.Scan(&key[0], &key[1], &a.began, &a.told); err != nil {
			return nil, err
		}
		out[key] = a
	}
	return out, rows.Err()
}

func (w *alertWriter) close(event, subject string) error {
	_, err := w.tx.ExecContext(w.ctx, "DELETE FROM alerts WHERE event=? AND subject=?", event, subject)
	return err
}

func (w *alertWriter) compare(f Finding, old openAlert, known bool) error {
	phase := ""
	switch {
	case f.State == Fine && known:
		if err := w.close(f.Event, f.Subject); err != nil {
			return err
		}
		phase = "over"
	case f.State == Bad && !known:
		old, phase = openAlert{w.now, w.now}, "began"
	case f.State == Bad && w.now-old.told >= int64(remindAfter.Seconds()):
		old.told, phase = w.now, "still"
	default:
		return nil
	}
	if f.State == Bad {
		if _, err := w.tx.ExecContext(w.ctx, "INSERT OR REPLACE INTO alerts(event,subject,began,told) VALUES(?,?,?,?)", f.Event, f.Subject, old.began, old.told); err != nil {
			return err
		}
	}
	return w.tell(phase, f, old.began)
}

// tell writes a notice for everybody who may hear of it.
func (w *alertWriter) tell(phase string, f Finding, began int64) error {
	r, err := w.tx.ExecContext(w.ctx, "INSERT INTO notices(phase,event,subject,site,name,code,value,began,at) VALUES(?,?,?,?,?,?,?,?,?)",
		phase, f.Event, f.Subject, f.Site, f.Name, f.Code, f.Value, began, w.now)
	if err != nil {
		return err
	}
	id, err := r.LastInsertId()
	if err != nil {
		return err
	}
	if w.seen.Slack && !f.NoSlack {
		if _, err = w.tx.ExecContext(w.ctx, "INSERT INTO deliveries(notice,channel,account,created) VALUES(?,'slack','',?)", id, w.now); err != nil {
			return err
		}
	}
	if w.seen.Email && !f.NoEmail {
		if _, err = w.tx.ExecContext(w.ctx, "INSERT INTO deliveries(notice,channel,account,created) SELECT ?1,'email',a.id,?2 FROM accounts a JOIN notices n ON n.id=?1 WHERE "+mayHear, id, w.now); err != nil {
			return err
		}
	}
	if f.Event == EventMetric && phase != "over" {
		id, _, _ := strings.Cut(f.Subject, "/")
		return w.mark("rule:"+id, w.now)
	}
	return nil
}

// mayHear is asked when a notice is written and again before it leaves:
// administrators hear everything, site managers only of their own sites.
const mayHear = `a.enabled=1 AND a.notify=1 AND a.email<>'' AND (a.role='administrator' OR a.role='manager' AND n.site<>''
 AND (a.all_sites=1 OR EXISTS(SELECT 1 FROM account_sites s WHERE s.account=a.id AND s.site=n.site)))`

func (w *alertWriter) mark(name string, value int64) error {
	_, err := w.tx.ExecContext(w.ctx, "INSERT OR REPLACE INTO alert_marks(name,value) VALUES(?,?)", name, value)
	return err
}

func (w *alertWriter) passwords() (Finding, error) {
	f := Finding{Event: EventPasswords, Muted: w.seen.Muted[EventPasswords]}
	var recent, hour int
	err := w.tx.QueryRowContext(w.ctx, `SELECT coalesce(sum(total) FILTER(WHERE minute>?1-10),0),coalesce(sum(total),0) FROM denials
 WHERE reason IN ('login','reauth_denied','two_factor_denied') AND minute BETWEEN ?1-59 AND ?1`, w.now/60).Scan(&recent, &hour)
	switch {
	case recent >= wrongPasswords:
		f.State, f.Value = Bad, float64(recent)
	case hour < wrongPasswords:
		f.State = Fine
	}
	return f, err
}

// Deployments of a live site, in the dashboard and by CI.
const deployments = "('update','launch','activate','publish','rollback','stage-promote','setup','setup-continue')"

// entries tells what the audit trail has once: a deployment that failed, and a
// change of an account. Whatever was there before the first service is old.
func (w *alertWriter) entries() error {
	var last, end int64
	err := w.tx.QueryRowContext(w.ctx, "SELECT value FROM alert_marks WHERE name='audit'").Scan(&last)
	first := errors.Is(err, sql.ErrNoRows)
	if err != nil && !first {
		return err
	}
	if err = w.tx.QueryRowContext(w.ctx, "SELECT coalesce(max(seq),0) FROM audit").Scan(&end); err != nil || !first && end == last {
		return err
	}
	if !first {
		if err = w.newEntries(last, end); err != nil {
			return err
		}
	}
	return w.mark("audit", end)
}

func (w *alertWriter) newEntries(last, end int64) error {
	rows, err := w.tx.QueryContext(w.ctx, `SELECT CASE WHEN p.job IS NULL THEN 'account' ELSE 'deployment' END,a.target,a.at,
 CASE WHEN p.job IS NULL THEN a.event ELSE a.outcome END,
 CASE WHEN p.job IS NULL THEN coalesce((SELECT coalesce(nullif(name,''),email) FROM accounts WHERE id=coalesce(nullif(a.target,''),a.actor)),
  (SELECT name FROM former_accounts WHERE id=coalesce(nullif(a.target,''),a.actor)),'') ELSE p.domain END
 FROM audit a LEFT JOIN api_actions p ON p.job=a.job AND a.event=p.operation||'.transition' AND p.operation IN `+deployments+`
 WHERE a.seq>? AND a.seq<=? AND (p.job IS NOT NULL AND a.outcome IN ('failed','review','switched')
  OR a.outcome<>'failed' AND (a.event GLOB 'account.*' OR a.event IN ('operator.create','operator.reset','two_factor.on','two_factor.off','two_factor.remove'))) ORDER BY a.seq`, last, end)
	if err != nil {
		return err
	}
	defer rows.Close()
	type entry struct {
		Finding
		at int64
	}
	var list []entry
	for rows.Next() {
		var e entry
		if err = rows.Scan(&e.Event, &e.Subject, &e.at, &e.Code, &e.Name); err != nil {
			return err
		}
		if e.Event == EventDeployment {
			e.Site = w.seen.Owners[e.Subject]
		}
		if !w.seen.Muted[e.Event] {
			list = append(list, e)
		}
	}
	if err = errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	for _, e := range list {
		if err = w.tell("once", e.Finding, e.at); err != nil {
			return err
		}
	}
	return nil
}

// tidy drops what nobody waits for.
func (w *alertWriter) tidy() error {
	steps := []string{"DELETE FROM alert_failures WHERE account<>'' AND account NOT IN (SELECT id FROM accounts WHERE enabled=1 AND notify=1 AND email<>'')"}
	if !w.seen.Email {
		steps = append(steps, "DELETE FROM deliveries WHERE channel='email'", "DELETE FROM alert_failures WHERE channel='email'")
	}
	if !w.seen.Slack {
		steps = append(steps, "DELETE FROM deliveries WHERE channel='slack'", "DELETE FROM alert_failures WHERE channel='slack'")
	}
	for _, step := range append(steps, heardNotices) {
		if _, err := w.tx.ExecContext(w.ctx, step); err != nil {
			return err
		}
	}
	return nil
}

const heardNotices = "DELETE FROM notices WHERE id NOT IN (SELECT notice FROM deliveries)"

// Outgoing lists what a channel has to send now, with one message for each
// recipient. Somebody who may not hear of it any more gets nothing.
func (q *Queue) Outgoing(ctx context.Context, channel string, now time.Time) (list []Outgoing, err error) {
	err = q.inAlerts(ctx, func(tx *sql.Tx) error {
		if channel == EmailChannel {
			if _, err := tx.ExecContext(ctx, `DELETE FROM deliveries WHERE channel='email' AND NOT EXISTS(SELECT 1 FROM accounts a JOIN notices n ON n.id=notice WHERE a.id=account AND `+mayHear+")"); err != nil {
				return err
			}
		}
		rows, err := tx.QueryContext(ctx, `SELECT d.account,coalesce(a.email,''),coalesce(a.timezone,''),n.id,n.phase,n.event,n.site,n.name,n.code,n.value,n.began,n.at
 FROM deliveries d JOIN notices n ON n.id=d.notice LEFT JOIN accounts a ON a.id=d.account WHERE d.channel=?1
 AND EXISTS(SELECT 1 FROM deliveries x WHERE x.channel=d.channel AND x.account=d.account AND x.retry<=?2) ORDER BY d.account,n.id`, channel, now.Unix())
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			o := Outgoing{Channel: channel}
			var n Notice
			var began, at int64
			if err = rows.Scan(&o.Account, &o.Email, &o.Zone, &n.id, &n.Phase, &n.Event, &n.Site, &n.Name, &n.Code, &n.Value, &began, &at); err != nil {
				return err
			}
			n.Began, n.At = time.Unix(began, 0), time.Unix(at, 0)
			if len(list) == 0 || list[len(list)-1].Account != o.Account {
				list = append(list, o)
			}
			last := &list[len(list)-1]
			last.Notices = append(last.Notices, n)
		}
		return rows.Err()
	})
	for i := range list {
		list[i].ID = list[i].name()
	}
	return list, err
}

// name is the same after a restart, so a mailbox can know a repeated message.
func (o Outgoing) name() string {
	sum := sha256.Sum256(fmt.Append(nil, o.Channel, " ", o.Account, " ", o.ids()))
	return hex.EncodeToString(sum[:16])
}

func (o Outgoing) ids() string {
	ids := make([]int64, len(o.Notices))
	for i, n := range o.Notices {
		ids[i] = n.id
	}
	data, _ := json.Marshal(ids)
	return string(data)
}

// Delivered records how sending ended. Without a problem these notices are done.
// Otherwise they stay for the next try, one hour long.
func (q *Queue) Delivered(ctx context.Context, o Outgoing, problem string, now time.Time) error {
	return q.inAlerts(ctx, func(tx *sql.Tx) error {
		const these = " WHERE channel=?1 AND account=?2 AND notice IN (SELECT value FROM json_each(?3))"
		if problem == "" {
			if _, err := tx.ExecContext(ctx, "DELETE FROM deliveries"+these, o.Channel, o.Account, o.ids()); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "DELETE FROM alert_failures WHERE channel=? AND account=?", o.Channel, o.Account); err != nil {
				return err
			}
			_, err := tx.ExecContext(ctx, heardNotices)
			return err
		}
		// One, two, four and eight minutes later, then every ten, and last after an hour.
		if _, err := tx.ExecContext(ctx, "UPDATE deliveries SET tries=tries+1,retry=min(?4+60*min(10,1<<min(tries,4)),max(created+3600,?4+60))"+these, o.Channel, o.Account, o.ids(), now.Unix()); err != nil {
			return err
		}
		gone, err := tx.ExecContext(ctx, "DELETE FROM deliveries"+these+" AND created<=?4", o.Channel, o.Account, o.ids(), now.Add(-giveUpAfter).Unix())
		if err != nil {
			return err
		}
		if n, err := gone.RowsAffected(); err != nil || n == 0 {
			return err
		}
		if _, err = tx.ExecContext(ctx, "INSERT OR REPLACE INTO alert_failures(channel,account,problem,at) VALUES(?,?,?,?)", o.Channel, o.Account, problem, now.Unix()); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, heardNotices)
		return err
	})
}

// AlertFailure is the newest one that no later message of the same way ended.
// The times are of the last alert for each value.
func (s *store) alertState(ctx context.Context) (f *AlertFailure, told map[string]time.Time, err error) {
	var x AlertFailure
	var at int64
	err = s.db.QueryRowContext(ctx, "SELECT channel,problem,at FROM alert_failures ORDER BY at DESC LIMIT 1").Scan(&x.Channel, &x.Problem, &at)
	if err == nil {
		x.At = time.Unix(at, 0)
		f = &x
	} else if !errors.Is(err, sql.ErrNoRows) {
		return nil, nil, err
	}
	rows, err := s.db.QueryContext(ctx, "SELECT substr(name,6),value FROM alert_marks WHERE name GLOB 'rule:*'")
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	told = map[string]time.Time{}
	for rows.Next() {
		var id string
		if err = rows.Scan(&id, &at); err != nil {
			return nil, nil, err
		}
		told[id] = time.Unix(at, 0)
	}
	return f, told, rows.Err()
}

// clearAlertFailures ends the notice after a service accepted a test message.
func (s *store) clearAlertFailures(ctx context.Context, channel string) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM alert_failures WHERE channel=?", channel)
	return err
}
