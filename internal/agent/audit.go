// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"strings"
	"time"

	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/sshkeys"
)

// The two backup triggers participate in the request's own SQLite statement.
// Do not copy the payload, result text or caller-provided metadata into audit.
const accountSchema = `
CREATE TABLE IF NOT EXISTS operator (
 singleton INTEGER PRIMARY KEY CHECK(singleton=1), id TEXT NOT NULL,
 salt BLOB NOT NULL CHECK(length(salt)=16), verifier BLOB NOT NULL CHECK(length(verifier)=32),
 enabled INTEGER NOT NULL DEFAULT 0, generation INTEGER NOT NULL DEFAULT 1, failures INTEGER NOT NULL DEFAULT 0,
 last_failure INTEGER NOT NULL DEFAULT 0, retry INTEGER NOT NULL DEFAULT 0
) STRICT;
CREATE TABLE IF NOT EXISTS sessions (
 digest BLOB PRIMARY KEY CHECK(length(digest)=32), issued INTEGER NOT NULL, seen INTEGER NOT NULL
) STRICT;
CREATE TABLE IF NOT EXISTS audit (
 seq INTEGER PRIMARY KEY AUTOINCREMENT, at INTEGER NOT NULL DEFAULT(unixepoch()),
 actor TEXT NOT NULL, event TEXT NOT NULL, target TEXT NOT NULL DEFAULT '', revision INTEGER NOT NULL DEFAULT 0,
 request TEXT NOT NULL DEFAULT '', job TEXT NOT NULL DEFAULT '', outcome TEXT NOT NULL
) STRICT;
CREATE INDEX IF NOT EXISTS audit_time ON audit(at);
CREATE TABLE IF NOT EXISTS denials (
 minute INTEGER NOT NULL,reason TEXT NOT NULL,total INTEGER NOT NULL,
 PRIMARY KEY(minute,reason)
) STRICT;
CREATE TRIGGER IF NOT EXISTS trim_events AFTER INSERT ON audit BEGIN
 DELETE FROM audit WHERE seq<=NEW.seq-100000;
 DELETE FROM audit WHERE at<=unixepoch()-7776000;
END;
CREATE TRIGGER IF NOT EXISTS trim_denials AFTER INSERT ON denials BEGIN
 DELETE FROM denials WHERE minute<=NEW.minute-1440;
END;
CREATE TRIGGER IF NOT EXISTS backup_accepted AFTER INSERT ON requests WHEN NEW.operation='backup' BEGIN
 INSERT INTO audit(actor,event,target,revision,request,job,outcome)
 VALUES(NEW.actor,'backup.accepted',coalesce(json_extract(NEW.binding,'$.Environment'),''),NEW.revision,NEW.id,NEW.id,NEW.state);
END;
CREATE TRIGGER IF NOT EXISTS backup_transition AFTER UPDATE OF state ON requests
 WHEN NEW.operation='backup' AND OLD.state<>NEW.state BEGIN
 INSERT INTO audit(actor,event,target,revision,request,job,outcome)
 VALUES(NEW.actor,'backup.transition',coalesce(json_extract(NEW.binding,'$.Environment'),''),NEW.revision,NEW.id,NEW.id,NEW.state);
END;`

type executor interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

func record(ctx context.Context, db executor, actor, event, id string) error {
	_, err := db.ExecContext(ctx, "INSERT INTO audit(actor,event,request,outcome) VALUES(?,?,?,'success')", actor, event, id)
	return err
}

// Event records what root did in the terminal, or a scheduled backup. about names
// the key of CI or the backup that it is about. See auditRow.name.
func (a *Admin) Event(ctx context.Context, event, target, about string) error {
	_, err := a.db.ExecContext(ctx, "INSERT INTO audit(actor,event,target,request,outcome) VALUES(?,?,?,?,'success')", localActor, event, target, about)
	return err
}

// HasEvent reports an entry of Event.
func (a *Admin) HasEvent(ctx context.Context, event, about string) (found bool, err error) {
	err = a.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM audit WHERE actor=? AND event=? AND request=?)", localActor, event, about).Scan(&found)
	return
}

func denialAt(ctx context.Context, db executor, reason string, now time.Time) error {
	reason = denialReason(reason)
	_, err := db.ExecContext(ctx, `INSERT INTO denials(minute,reason,total) VALUES(?,?,1)
 ON CONFLICT(minute,reason) DO UPDATE SET total=total+1`, now.Unix()/60, reason)
	return err
}

type auditRow struct {
	Time     string `json:"time"`
	Actor    string `json:"actor"`
	Event    string `json:"event"`
	Target   string `json:"target,omitempty"`
	Revision int64  `json:"revision,omitempty"`
	Request  string `json:"requestId,omitempty"`
	Job      string `json:"jobId,omitempty"`
	Outcome  string `json:"outcome"`
	Count    int    `json:"count,omitempty"`
	// Fingerprint names a key of CI, as the page shows it.
	Fingerprint string `json:"fingerprint,omitempty"`
	// Backup is the one that a schedule deleted.
	Backup string `json:"backup,omitempty"`
	// Account names an SFTP account.
	Account string `json:"account,omitempty"`
	// ActorName is who did it, and Person the one whose account it is about.
	ActorName string `json:"actorName,omitempty"`
	Person    string `json:"person,omitempty"`
}

// names adds the people to the IDs.
func (r *auditRow) names(who people) {
	r.ActorName = who.label(r.Actor)
	if personEvents.MatchString(r.Event) {
		r.Person = who.label(r.Target)
	}
}

// sftpEntry stands before the name of an SFTP account in the column for the
// request, so it cannot be taken for an ID.
const sftpEntry = "sftp:"

// name takes the key or the account out of the column for the request. Entries
// about a key of CI keep its fingerprint there, which no ID of a request looks like.
func (r *auditRow) name() {
	if site.Fingerprint(r.Request) {
		r.Fingerprint, r.Request = sshkeys.Display(r.Request), r.Job
	} else if name, ok := strings.CutPrefix(r.Request, sftpEntry); ok {
		r.Account, r.Request = name, r.Job
	}
	if r.Event == management.BackupDeleted {
		r.Backup, r.Request = r.Request, r.Job
	}
}

// Page through a fixed upper bound. Never keep a read transaction open
// while waiting for an off-host consumer of the export.
func (a *Admin) Export(ctx context.Context, out io.Writer) error {
	var last, end int64
	who, err := readPeople(ctx, a.db)
	if err != nil {
		return err
	}
	if err := a.db.QueryRowContext(ctx, "SELECT coalesce(max(seq),0) FROM audit").Scan(&end); err != nil {
		return err
	}
	enc := json.NewEncoder(out)
	for index, query := range []string{
		`SELECT seq,at,actor,event,target,revision,request,job,outcome,0 FROM audit WHERE seq>? AND seq<=? AND at>unixepoch()-7776000 ORDER BY seq LIMIT 256`,
		`SELECT rowid,minute*60,'anonymous','denial','',0,'','',reason,total FROM denials WHERE rowid>? AND rowid<=? AND minute>unixepoch()/60-1440 ORDER BY rowid LIMIT 256`,
	} {
		for last < end {
			rows, err := a.db.QueryContext(ctx, query, last, end)
			if err != nil {
				return err
			}
			var batch []auditRow
			for rows.Next() {
				var r auditRow
				var stamp int64
				if err = rows.Scan(&last, &stamp, &r.Actor, &r.Event, &r.Target, &r.Revision, &r.Request, &r.Job, &r.Outcome, &r.Count); err != nil {
					rows.Close()
					return err
				}
				r.name()
				r.names(who)
				if r.Actor == CIActor {
					r.Actor = "ci"
				} else if r.Actor == OwnActor {
					r.Actor = "keelstead"
				}
				r.Time = time.Unix(stamp, 0).UTC().Format(time.RFC3339)
				batch = append(batch, r)
			}
			rows.Close()
			if err = rows.Err(); err != nil {
				return err
			}
			for _, r := range batch {
				if err = enc.Encode(r); err != nil {
					return err
				}
			}
			if len(batch) < 256 {
				break
			}
		}
		if index == 1 {
			break
		}
		last = 0
		if err := a.db.QueryRowContext(ctx, "SELECT coalesce(max(rowid),0) FROM denials").Scan(&end); err != nil {
			return err
		}
	}
	return nil
}

// The newest events the audit read returns.
const auditPage = 100

var auditOutcome = regexp.MustCompile(`^[a-z_]{1,32}$`)

// ownAudit leaves out what does not belong to the sites of a person. Those who see
// only their sites see no sign-ins, refusals and changes of accounts either.
func ownAudit(all, own string) string {
	return "(" + all + " OR target IN (SELECT value FROM json_each(" + own + ")))"
}

// personEvents are about an account or a destination and not about a site.
var personEvents = regexp.MustCompile(`^(account|operator|sessions|two_factor|destination)\.`)

// auditFilter asks for the events of one actor and one site or copy.
type auditFilter struct{ actor, site string }

// namedActors are the ones that are no person.
var namedActors = map[string]string{"terminal": localActor, "ci": CIActor, "keelstead": OwnActor, "anonymous": "anonymous"}

// readAuditFilter splits "person/site". Either can be empty.
func readAuditFilter(view string) (f auditFilter, ok bool) {
	if view == "" {
		return f, true
	}
	f.actor, f.site, ok = strings.Cut(view, "/")
	if named := namedActors[f.actor]; named != "" {
		f.actor = named
	} else if f.actor != "" && !backup.ValidID(f.actor) {
		return f, false
	}
	return f, ok && (f.site == "" || backup.ValidID(f.site))
}

// auditPeople names everybody who is in the part of the log that this person sees.
func (s *store) auditPeople(ctx context.Context, v visitor) ([]management.PersonRef, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT actor FROM audit WHERE at>unixepoch()-7776000 AND `+ownAudit("?1", "?2")+` ORDER BY 1`, v.administrator(), v.ownList())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var actors []string
	for rows.Next() {
		var actor string
		if err = rows.Scan(&actor); err != nil {
			return nil, err
		}
		actors = append(actors, actor)
	}
	if err = errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, err
	}
	who, err := s.people(ctx)
	out := []management.PersonRef{}
	for _, actor := range actors {
		if ref := who.ref(actor); ref != nil && len(out) < 200 {
			out = append(out, *ref)
		}
	}
	return out, err
}

// auditEvents reads the newest recorded events and refused requests for the
// dashboard. Only codes, times, revisions, IDs and the names of people leave. CI
// becomes "ci", Keelstead itself "keelstead" and the local CLI "server". Unknown
// events are left out; an unexpected outcome becomes "other".
func (s *store) auditEvents(ctx context.Context, v visitor, f auditFilter, limit int) ([]management.AuditEvent, error) {
	who, err := s.people(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT * FROM (
  SELECT at,seq,actor,event,target,revision,request,job,outcome,0 FROM audit WHERE at>unixepoch()-7776000 AND `+ownAudit("?1", "?2")+`
   AND (?4='' OR actor=?4) AND (?5='' OR target=?5)
  UNION ALL
  SELECT minute*60,rowid,'anonymous','denial','',0,'','',reason,total FROM denials WHERE minute>unixepoch()/60-1440 AND ?1 AND ?4 IN ('','anonymous') AND ?5=''
 ) ORDER BY 1 DESC,2 DESC LIMIT ?3`, v.administrator(), v.ownList(), limit*2, f.actor, f.site)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []management.AuditEvent{}
	for rows.Next() {
		var e management.AuditEvent
		var at, seq int64
		var actor string
		var r auditRow
		if err = rows.Scan(&at, &seq, &actor, &e.Event, &e.Target, &e.Revision, &r.Request, &r.Job, &e.Outcome, &e.Count); err != nil {
			return nil, err
		}
		r.Event = e.Event
		r.name()
		e.Job, e.Fingerprint, e.Backup, e.Account = r.Request, r.Fingerprint, r.Backup, r.Account
		if !management.AuditEvents[e.Event] || len(out) == limit {
			continue
		}
		switch {
		case actor == localActor:
			e.Actor = "server"
		case actor == OwnActor:
			e.Actor = "keelstead"
		case actor == "anonymous":
			e.Actor = "anonymous"
		case actor == CIActor:
			e.Actor = "ci"
		case backup.ValidID(actor):
			e.Actor, e.Person = "operator", who.ref(actor)
		default:
			continue
		}
		// The page takes a target for a site.
		if personEvents.MatchString(e.Event) {
			e.About = who.ref(e.Target)
		}
		if !backup.ValidID(e.Target) || e.About != nil {
			e.Target = ""
		}
		if e.Backup != "" && !backup.ValidID(e.Backup) {
			continue
		}
		if !backup.ValidID(e.Job) {
			e.Job = ""
		}
		if !auditOutcome.MatchString(e.Outcome) {
			e.Outcome = "other"
		}
		e.Revision = max(e.Revision, 0)
		e.Time = time.Unix(at, 0).UTC().Format(time.RFC3339)
		out = append(out, e)
	}
	return out, rows.Err()
}
