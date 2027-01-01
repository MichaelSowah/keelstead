// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"slices"
	"syscall"
	"time"

	"github.com/keelstead/keelstead/internal/inspect"
	"github.com/keelstead/keelstead/internal/vault"
	_ "modernc.org/sqlite"
)

// queueSchemaVersion is where every new or older queue starts. See
// factorSchemaVersion for the next one.
// Queue 6 is the last one without two-factor login. Every older queue passes
// through it on its way to teamSchemaVersion.
const queueSchemaVersion = 6

const schema = `CREATE TABLE IF NOT EXISTS control (
 singleton INTEGER PRIMARY KEY CHECK(singleton=1),paused INTEGER NOT NULL
) STRICT;
INSERT OR IGNORE INTO control VALUES(1,0);
CREATE TABLE IF NOT EXISTS requests(
 id TEXT PRIMARY KEY, operation TEXT NOT NULL, actor TEXT NOT NULL, domain TEXT NOT NULL, version TEXT NOT NULL,
 revision INTEGER NOT NULL, binding TEXT NOT NULL, priority INTEGER NOT NULL,
 state TEXT NOT NULL, step TEXT NOT NULL, submitted TEXT NOT NULL,
 started TEXT NOT NULL DEFAULT '', finished TEXT NOT NULL DEFAULT '', result TEXT NOT NULL DEFAULT '',
 fingerprint BLOB NOT NULL, payload BLOB
) STRICT;
CREATE TABLE IF NOT EXISTS dispatch_block(
 singleton INTEGER PRIMARY KEY CHECK(singleton=1), request_id TEXT NOT NULL, reason TEXT NOT NULL
) STRICT;
CREATE TABLE IF NOT EXISTS acknowledgements (
 id TEXT PRIMARY KEY, acknowledged TEXT NOT NULL
) STRICT;
CREATE VIEW IF NOT EXISTS review_holds AS SELECT id,domain,
 json_extract(binding,'$.Environment') AS environment,
 json_extract(binding,'$.StageID') AS stage
 FROM requests WHERE state IN ('review','switched')
 AND id NOT IN (SELECT id FROM acknowledgements);
CREATE INDEX IF NOT EXISTS pending ON requests(state,priority DESC);
DROP INDEX IF EXISTS single_executor;
CREATE UNIQUE INDEX IF NOT EXISTS executor_by_kind ON requests((operation='backup')) WHERE state IN ('waiting','running');`

type store struct {
	denied denialBuffer
	db     *sql.DB
	key    []byte
}

func open(path string, key []byte) (*store, error) {
	if len(key) != 32 {
		return nil, errors.New("invalid queue key")
	}
	db, err := queueDB(path, true)
	if err != nil {
		return nil, err
	}
	if err = prepareQueue(db, key); err != nil {
		db.Close()
		return nil, err
	}
	return &store{db: db, key: key}, nil
}

func queueDB(path string, create bool) (*sql.DB, error) {
	if create {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
		if err == nil {
			if err = f.Close(); err != nil {
				return nil, err
			}
		} else if !os.IsExist(err) {
			return nil, err
		}
	}
	info, err := os.Lstat(path)
	if err != nil || info.Mode() != 0600 || int(info.Sys().(*syscall.Stat_t).Uid) != os.Geteuid() || info.Sys().(*syscall.Stat_t).Nlink != 1 {
		return nil, errors.New("unsafe queue file")
	}
	// No WAL retaining old payloads. Terminal transitions clear payloads and
	// retain only a keyed duplicate check and bounded, non-sensitive metadata.
	u := url.URL{Scheme: "file", Path: path, RawQuery: "mode=rw&_pragma=secure_delete(ON)&_pragma=synchronous(FULL)&_pragma=busy_timeout(3000)"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	return db, nil
}

// The singleton agent lock covers this check and the migration. Check
// compatibility before changing even the persistent journal mode.
func prepareQueue(db *sql.DB, keys ...[]byte) error {
	var version int
	if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version < 0 || version > teamSchemaVersion {
		return fmt.Errorf("unsupported queue.db schema %d (agent supports up to %d)", version, teamSchemaVersion)
	}
	var mode string
	if err := db.QueryRow("PRAGMA journal_mode=DELETE").Scan(&mode); err != nil {
		return err
	}
	if mode != "delete" {
		return errors.New("queue requires SQLite DELETE journal mode")
	}
	if version == teamSchemaVersion {
		return nil
	}
	// Version zero covers both new files and unversioned v0.3.1 queues.
	// Keep the version marker atomic with the idempotent schema creation.
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	pinned := version > 3
	if version < queueSchemaVersion {
		if version == 0 {
			if err = tx.QueryRow("SELECT NOT EXISTS(SELECT 1 FROM sqlite_schema)").Scan(&pinned); err != nil {
				return err
			}
		}
		if err = upgradeQueue(tx, version, keys...); err != nil {
			return err
		}
		version = queueSchemaVersion
	}
	if err = moveToTeam(context.Background(), tx, version, pinned); err != nil {
		return err
	}
	return tx.Commit()
}

// Shared with offline export. Version 4 has no api_actions table yet.
const settledHistory = `NOT EXISTS(SELECT 1 FROM requests WHERE finished='' OR payload IS NOT NULL
 OR state NOT IN ('succeeded','failed','cancelled','review','switched'))
 AND NOT EXISTS(SELECT 1 FROM review_holds)
 AND NOT EXISTS(SELECT 1 FROM dispatch_block)
 AND NOT EXISTS(SELECT 1 FROM api_backups WHERE state IN ` + unfinishedStates + `)`

func upgradeQueue(tx *sql.Tx, version int, keys ...[]byte) error {
	var err error
	if version == 5 {
		var key []byte
		if len(keys) > 0 {
			key = keys[0]
		}
		return upgradeFive(tx, key)
	}
	if version == 4 {
		hash, e := inspect.LayoutHash(context.Background(), inspect.Queries(tx))
		if e != nil || hash != legacyHash {
			return errors.New("unrecognized schema 4 queue")
		}
		var settled bool
		if e := tx.QueryRow("SELECT " + settledHistory).Scan(&settled); e != nil {
			return e
		}
		if !settled {
			return errors.New("drain the schema 4 queue, clear dispatch blocks and acknowledge reviews with the previous agent before upgrading")
		}
	}
	if _, err = tx.Exec(schema); err != nil {
		return err
	}
	if version >= 2 && version <= 3 {
		var n int
		if err = tx.QueryRow("SELECT count(*) FROM requests WHERE state IN " + activeStates).Scan(&n); err != nil {
			return err
		}
		if n != 0 {
			return fmt.Errorf("drain the schema %d queue with the previous agent before upgrading", version)
		}
	}
	if _, err = tx.Exec(accountSchema); err != nil {
		return err
	}
	if _, err = tx.Exec(apiBackupSchema + actionSchema + "PRAGMA user_version=6;"); err != nil {
		return err
	}
	if version == 4 {
		var key []byte
		if len(keys) > 0 {
			key = keys[0]
		}
		return rebind(tx, key)
	}
	return nil
}

func now() string { return time.Now().UTC().Format(time.RFC3339Nano) }
func (s *store) mac(prefix string, data []byte) []byte {
	h := hmac.New(sha256.New, s.key)
	h.Write([]byte("keelstead/queue/v1/" + prefix + "\x00"))
	h.Write(data)
	return h.Sum(nil)
}
func (s *store) lookup(id string) (j Job, err error) {
	var binding string
	err = s.db.QueryRow(`SELECT id,operation,actor,domain,version,revision,binding,priority,state,step,submitted,started,finished,result FROM requests WHERE id=?`, id).Scan(&j.ID, &j.Operation, &j.Actor, &j.Domain, &j.Version, &j.ExpectedRevision, &binding, &j.Priority, &j.State, &j.Step, &j.Submitted, &j.Started, &j.Finished, &j.Result)
	if err == nil {
		err = json.Unmarshal([]byte(binding), &j.Binding)
	}
	return
}

func (s *store) matching(id string, data []byte) (bool, error) {
	var prev []byte
	err := s.db.QueryRow("SELECT fingerprint FROM requests WHERE id=? UNION ALL SELECT fingerprint FROM api_backups WHERE job=? LIMIT 1", id, id).Scan(&prev)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !hmac.Equal(prev, s.mac("input", data)) {
		return false, errors.New("request ID already used for other inputs")
	}
	return true, nil
}

func scope(id, version, binding string) vault.Scope {
	return vault.Scope{Site: id, Environment: version, Name: "queue/" + binding}
}

const localActor = "local-root"

func (s *store) fingerprint(actor, environment string, data []byte) []byte {
	if actor == localActor {
		return s.mac("input", data)
	}
	return s.mac("api/backup/"+actor+"/"+environment, data)
}

// The envelope authenticates the complete input. The durable attribution
// shared with inventory and offline exports binds only the draft and metadata.
func (s *store) requestFingerprint(actor, environment string, r Request, data []byte) []byte {
	if r.Selection != nil && (r.Selection.Value != nil || r.Selection.Variables != nil || r.Selection.Setup != nil || r.Selection.Password != "" || r.Selection.Token != nil || r.Selection.Logins != nil) {
		selection := *r.Selection
		selection.Value, selection.Password, selection.Token, selection.Logins = nil, "", nil, nil
		if selection.Variables != nil {
			selection.Variables = slices.Clone(selection.Variables)
			for i := range selection.Variables {
				selection.Variables[i].Value = nil
			}
		}
		if selection.Setup != nil {
			setup := selection.Setup.WithoutValues()
			selection.Setup = &setup
		}
		r.Selection = &selection
		data, _ = json.Marshal(r)
	}
	return s.fingerprint(actor, environment, data)
}

func (s *store) insert(ctx context.Context, db executor, actor string, r Request, b Binding, data []byte) error {
	binding, err := json.Marshal(b)
	if err != nil {
		return err
	}
	sealed, err := vault.Seal(s.mac("encryption", nil), scope(r.ID, Version, string(binding)), data)
	if err != nil {
		return err
	}
	blob, err := json.Marshal(sealed)
	if err != nil {
		return err
	}
	priority := 0
	if r.Operation == "rollback" {
		priority = 1
	}
	_, err = db.ExecContext(ctx, `INSERT INTO requests(id,operation,actor,domain,version,revision,binding,priority,state,step,submitted,fingerprint,payload)
 VALUES(?,?,?,?,?,?,?,?,'queued','dispatch',?,?,?)`, r.ID, r.Operation, actor, r.Domain, Version, r.ExpectedRevision, string(binding), priority, now(), s.requestFingerprint(actor, b.Environment, r, data), blob)
	return err
}

// Cache a proven terminal result without ever creating runnable work.
func (s *store) remember(j Job, data []byte) error {
	if j.Finished == "" {
		return errors.New("missing completion")
	}
	binding, err := json.Marshal(j.Binding)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT INTO requests(id,operation,actor,domain,version,revision,binding,priority,state,step,submitted,started,finished,result,fingerprint)
 VALUES(?,?,?,?,?,?,?,0,?,'done',?,?,?,?,?) ON CONFLICT(id) DO NOTHING`, j.ID, j.Operation, j.Actor, j.Domain, Version, j.ExpectedRevision, string(binding), j.State, j.Started, j.Started, j.Finished, j.Result, s.mac("input", data))
	if err != nil {
		return err
	}
	_, err = s.matching(j.ID, data)
	return err
}

func (s *store) decodeRequest(j *Job) (Request, error) {
	var data, stored []byte
	var rec vault.Record
	var r Request
	if err := s.db.QueryRow("SELECT payload,fingerprint FROM requests WHERE id=?", j.ID).Scan(&data, &stored); err != nil {
		return r, err
	}
	if err := json.Unmarshal(data, &rec); err != nil {
		return r, err
	}
	binding, _ := json.Marshal(j.Binding)
	raw, err := vault.Open(s.mac("encryption", nil), scope(j.ID, j.Version, string(binding)), rec)
	if err != nil {
		return r, err
	}
	defer clear(raw)
	if Decode(raw, &r) != nil {
		return r, errors.New("invalid request payload")
	}
	fp := s.requestFingerprint(j.Actor, j.Environment, r, raw)
	if !hmac.Equal(stored, fp) {
		return r, errors.New("request attribution changed")
	}
	copy(j.Fingerprint[:], fp)
	if !validSealed(r, j.Actor) || r.ID != j.ID || r.Operation != j.Operation || r.Domain != j.Domain || r.ExpectedRevision != j.ExpectedRevision {
		return r, errors.New("request metadata mismatch")
	}
	return r, nil
}

func (s *store) load(j *Job) (Request, error) {
	r, err := s.decodeRequest(j)
	if err != nil {
		return r, err
	}
	fp := j.Fingerprint[:]
	if j.Actor != localActor && j.Operation != "backup" {
		var valid bool
		err = s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM api_actions a
 WHERE job=? AND actor=? AND fingerprint=? AND coalesce(environment,'')=? AND server=? AND inventory=? AND revision=? AND domain=? AND operation=? AND state='queued' AND `+allowedActor+`)`, j.ID, j.Actor, fp, j.Environment, j.Server, j.Inventory, j.ExpectedRevision, j.Domain, j.Operation).Scan(&valid)
		if err != nil || !valid || j.Action == "" {
			return r, errAction
		}
	} else if j.Actor != localActor {
		if j.Operation != "backup" || r.Domain == "" || j.Environment == "" {
			return r, errors.New("invalid operator target")
		}
		var verified bool
		if err = s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM api_backups WHERE job=? AND actor=? AND fingerprint=? AND environment=? AND server=? AND inventory=? AND revision=? AND domain=?)", j.ID, j.Actor, fp, j.Environment, j.Server, j.Inventory, j.ExpectedRevision, j.Domain).Scan(&verified); err != nil || !verified {
			return r, errors.New("operator provenance unavailable")
		}
	}
	return r, nil
}

// Dispatch and inspection use the same blockers. Both ends of a promotion
// participate in ordering. A new site has nothing to share yet but its
// name. Match its domain, keeping the global ordering barrier for full backups. After start,
// the writer and reservations take over. Rollback needs a free change
// executor. Materialize the
// queue once in arrival order so a matching predecessor can stop the scan.
// An archive-only job never owns an environment. A live capture's
// remaining sites come from reservations, not the original target.
// Preserve full scope for retirement and review holds.
// The first parameter is what blockers holds.
var dispatchSQL = `WITH pending AS MATERIALIZED (
 SELECT rowid AS position,id,operation,domain,state,priority,` + wholeSQL + ` AS whole,
        operation IN (` + archiveOps + `) OR (state='background' AND operation IN (` + captureOps + `)) AS detached,
        operation IN ('host-schedule','host-unschedule') AS hostTimer,
        json_extract(binding,'$.Environment') AS env,
        ` + peerSQL + ` AS stage, coalesce(json_extract(binding,'$.Pair.Claim'),domain) AS claim,
        ` + heldSQL("?1,'$.open'") + ` AS held
 FROM requests WHERE state IN ('queued','waiting','background') ORDER BY rowid
), candidates AS (
 SELECT r.*,
 (SELECT a.id FROM requests a WHERE a.state IN ('waiting',` + claimedValues + `) AND
  CASE WHEN r.operation IN ('backup',` + captureOps + `) THEN
   (a.operation='backup' AND a.state IN ` + indexedStates + `) OR (a.state='background' AND a.step='capture')
  WHEN r.operation IN (` + ioOps + `) THEN a.state='background' AND a.step IN ('io','transfer')
  WHEN r.operation IN (` + updateOps + `) THEN a.state='background' AND a.step='update'
  ELSE a.state IN ` + indexedStates + ` AND a.operation<>'backup' END) AS executor,
 CASE WHEN r.operation!='rollback' THEN (
  SELECT older.id FROM pending older WHERE older.position < r.position AND NOT older.held
  AND CASE
   WHEN older.operation IN (` + retireOps + `) OR r.operation IN (` + retireOps + `) THEN
    older.whole OR r.whole OR older.env IN (r.env,r.stage) OR older.stage IN (r.env,r.stage) OR older.claim=r.claim
   WHEN older.detached OR r.detached THEN 0
   WHEN older.hostTimer OR r.hostTimer THEN older.hostTimer AND r.hostTimer
   WHEN older.whole OR r.whole THEN 1
   WHEN older.operation IN (` + newSiteOps + `) OR r.operation IN (` + newSiteOps + `) THEN older.claim=r.claim
   ELSE older.env IN (r.env,r.stage) OR older.stage IN (r.env,r.stage) END
  LIMIT 1) END AS earlier,
 CASE WHEN r.operation NOT IN ('rollback','backup') AND NOT r.detached AND NOT r.hostTimer THEN (
  SELECT b.value FROM json_each(?1,'$.reserved') b WHERE r.whole OR b.key IN (r.env,r.stage) LIMIT 1) END AS reserved,
 CASE WHEN r.operation!='rollback' THEN (
  SELECT h.id FROM (` + holdsSQL + `) h
  WHERE r.whole OR h.whole OR CASE WHEN h.operation='register' THEN h.domain=r.claim
             WHEN r.operation IN (` + newSiteOps + `) THEN h.environment='' OR coalesce(h.claim,h.domain)=r.domain
             ELSE h.environment='' OR r.env='' OR h.environment IN (r.env,r.stage) OR h.stage IN (r.env,r.stage) END
  ORDER BY h.id LIMIT 1) END AS hold
 FROM pending r WHERE r.state='queued'
)
`

// The change/ordinary backup dispatcher cannot execute long data jobs.
// They need a direct claim after writer admission, never a waiting row.
func (s *store) next(state blockers) (Job, error) {
	var id string
	err := s.db.QueryRow(dispatchSQL+`SELECT id FROM candidates
 WHERE operation NOT IN (`+backgroundOps+`) AND NOT held AND executor IS NULL AND earlier IS NULL AND reserved IS NULL AND hold IS NULL
 ORDER BY priority DESC,position LIMIT 1`, state.json()).Scan(&id)
	if err != nil {
		return Job{}, err
	}
	return s.lookup(id)
}

func (s *store) finish(id string, res Result) error {
	switch res.State {
	case Success, Cancelled, Failed, Review, Switched:
	default:
		return errors.New("invalid queue outcome")
	}
	if res.State == Success {
		var op string
		if err := s.db.QueryRow("SELECT operation FROM requests WHERE id=?", id).Scan(&op); err != nil {
			return err
		}
		if _, ok := expiryDays[op]; ok {
			return s.finishExpiry(id, res)
		}
	}
	r, err := s.db.Exec("UPDATE requests SET state=?,step='done',result=?,finished=?,payload=NULL WHERE id=? AND finished='' ", res.State, res.Info, now(), id)
	if err != nil {
		return err
	}
	if n, err := r.RowsAffected(); err != nil || n != 1 {
		if j, e := s.lookup(id); e == nil && j.State == Cancelled {
			return nil
		}
		return errors.New("job already finished")
	}
	return nil
}
