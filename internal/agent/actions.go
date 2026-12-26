// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"crypto/hmac"
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
	"regexp"

	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/inspect"
)

// Keep the accepted request's identity independently of the operator's
// current credentials. Registration acquires its environment on success.
// Frozen for the v0.3.9 return copy.
const fiveSchema = `
CREATE TABLE IF NOT EXISTS api_actions(
 actor TEXT NOT NULL,key_hash BLOB NOT NULL CHECK(length(key_hash)=32),
 job TEXT NOT NULL UNIQUE,generation INTEGER NOT NULL,operation TEXT NOT NULL CHECK(operation IN ('register','rollback')),
 server TEXT NOT NULL, inventory TEXT NOT NULL, environment TEXT, domain TEXT NOT NULL,
 revision INTEGER NOT NULL, fingerprint BLOB NOT NULL CHECK(length(fingerprint)=32),
 inputs BLOB NOT NULL CHECK(length(inputs)=32),accepted INTEGER NOT NULL,state TEXT NOT NULL,
 outcome TEXT NOT NULL DEFAULT '',
 CHECK((operation='rollback' OR state='succeeded')=(environment IS NOT NULL)),
 PRIMARY KEY(actor,key_hash)
) STRICT;
CREATE INDEX IF NOT EXISTS action_recent ON api_actions(actor,operation,accepted);
CREATE INDEX IF NOT EXISTS action_state ON api_actions(operation,state);
CREATE TRIGGER IF NOT EXISTS action_accepted AFTER INSERT ON requests
 WHEN NEW.actor<>'local-root' AND NEW.operation IN ('register','rollback') BEGIN
 INSERT INTO audit(actor,event,target,revision,request,job,outcome)
 VALUES(NEW.actor,NEW.operation||'.accepted',json_extract(NEW.binding,'$.Environment'),NEW.revision,NEW.id,NEW.id,NEW.state);
END;
CREATE TRIGGER IF NOT EXISTS action_progress AFTER UPDATE OF state ON requests
 WHEN NEW.actor<>'local-root' AND NEW.operation IN ('register','rollback') AND OLD.state<>NEW.state BEGIN
 UPDATE api_actions SET state=NEW.state,outcome=NEW.result, environment=CASE
 WHEN operation='register' AND NEW.state='succeeded' THEN NEW.result ELSE environment END
 WHERE job=NEW.id AND actor=NEW.actor AND operation=NEW.operation;
 SELECT CASE WHEN changes()<>1 THEN RAISE(ABORT,'missing action binding') END;
 INSERT INTO audit(actor,event,target,revision,request,job,outcome)
 SELECT actor,operation||'.transition',coalesce(environment,''),revision,job,job,state FROM api_actions WHERE job=NEW.id;
END;
CREATE TRIGGER IF NOT EXISTS action_withdraw AFTER UPDATE OF generation ON operator
 WHEN NEW.generation<>OLD.generation BEGIN
 UPDATE requests SET state='cancelled',result='operator access revoked',step='done',
 finished=strftime('%Y-%m-%dT%H:%M:%fZ','now'),payload=NULL
 WHERE actor=OLD.id AND operation IN ('register','rollback') AND state IN ('queued','waiting','incompatible');
 DELETE FROM dispatch_block WHERE request_id IN (SELECT job FROM api_actions WHERE actor=OLD.id AND state='cancelled');
END;`

const actionSchema = `
CREATE TABLE IF NOT EXISTS api_actions(
 actor TEXT NOT NULL,key_hash BLOB NOT NULL CHECK(length(key_hash)=32),
 job TEXT NOT NULL UNIQUE,generation INTEGER NOT NULL,operation TEXT NOT NULL CHECK(length(operation) BETWEEN 1 AND 48 AND operation<>'backup' AND operation GLOB '[a-z]*' AND operation NOT GLOB '*[^a-z0-9_-]*'),
 server TEXT NOT NULL, inventory TEXT NOT NULL, environment TEXT, domain TEXT NOT NULL,
 revision INTEGER NOT NULL, fingerprint BLOB NOT NULL CHECK(length(fingerprint)=32),
 inputs BLOB NOT NULL CHECK(length(inputs)=32),accepted INTEGER NOT NULL,state TEXT NOT NULL,
 outcome TEXT NOT NULL DEFAULT '',
 CHECK((operation<>'register' OR state='succeeded')=(environment IS NOT NULL)),
 PRIMARY KEY(actor,key_hash)
) STRICT;
CREATE INDEX IF NOT EXISTS action_recent ON api_actions(actor,operation,accepted);
CREATE INDEX IF NOT EXISTS action_state ON api_actions(operation,state);
CREATE TRIGGER IF NOT EXISTS action_accepted AFTER INSERT ON requests
 WHEN NEW.actor<>'local-root' AND NEW.operation<>'backup' BEGIN
 INSERT INTO audit(actor,event,target,revision,request,job,outcome)
 VALUES(NEW.actor,NEW.operation||'.accepted',json_extract(NEW.binding,'$.Environment'),NEW.revision,NEW.id,NEW.id,NEW.state);
END;
CREATE TRIGGER IF NOT EXISTS action_progress AFTER UPDATE OF state ON requests
 WHEN NEW.actor<>'local-root' AND NEW.operation<>'backup' AND OLD.state<>NEW.state BEGIN
 UPDATE api_actions SET state=NEW.state,outcome=NEW.result, environment=CASE
 WHEN operation='register' AND NEW.state='succeeded' THEN NEW.result ELSE environment END
 WHERE job=NEW.id AND actor=NEW.actor AND operation=NEW.operation;
 SELECT CASE WHEN changes()<>1 THEN RAISE(ABORT,'missing action binding') END;
 INSERT INTO audit(actor,event,target,revision,request,job,outcome)
 SELECT actor,operation||'.transition',coalesce(environment,''),revision,job,job,state FROM api_actions WHERE job=NEW.id;
END;
CREATE TRIGGER IF NOT EXISTS action_withdraw AFTER UPDATE OF generation ON operator
 WHEN NEW.generation<>OLD.generation BEGIN
 UPDATE requests SET state='cancelled',result='operator access revoked',step='done',
 finished=strftime('%Y-%m-%dT%H:%M:%fZ','now'),payload=NULL
 WHERE actor=OLD.id AND operation<>'backup' AND state IN ('queued','waiting','incompatible');
 DELETE FROM dispatch_block WHERE request_id IN (SELECT job FROM api_actions WHERE actor=OLD.id AND state='cancelled');
END;`

const legacyHash = "baf9d7e016869359f04603e99b1ec0309c3c0d8a75727a7f8a0c7fc9fc481f7b"
const currentHash = "bd5520f3b4c6f24c3cd1d48d6656207ceb32e420a076823926c05661eeaa18a8"
const fiveHash = "b0c237221fc74e3beab09a9c4e8c6ad81af3a9b2afabe25d19e11258298f5307"

// A signed copy travels with retained jobs through a schema-4 return.
// Rebuild only terminal attribution. Neither JSONL nor a payload is executed.
type actionStamp struct {
	KeyHash, Inputs      []byte
	Generation, Accepted int64
	Signature            []byte
	Version              int    `json:",omitempty"`
	Scope                string `json:",omitempty"`
}

type actionRow struct {
	Actor                        string
	KeyHash                      []byte
	Job                          string
	Generation                   int64
	Operation, Server, Inventory string
	Environment                  *string
	Domain                       string
	Revision                     int64
	Fingerprint, Inputs          []byte
	Accepted                     int64
	State, Outcome               string
}

func (a actionRow) signature(s *store) []byte {
	a.State, a.Outcome = "", ""
	if a.Operation == "register" {
		a.Environment = nil
	}
	data, _ := json.Marshal(a)
	if legacyVerb(a.Operation) {
		return s.mac("action/v1", data)
	}
	return s.mac("action/v2/environment", data)
}
func (a actionRow) stamp(s *store) string {
	v := actionStamp{KeyHash: a.KeyHash, Inputs: a.Inputs, Generation: a.Generation, Accepted: a.Accepted, Signature: a.signature(s)}
	if !legacyVerb(a.Operation) {
		v.Version, v.Scope = 2, "environment"
	}
	data, _ := json.Marshal(v)
	return string(data)
}
func (a actionRow) insert(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO api_actions VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, a.Actor, a.KeyHash, a.Job, a.Generation, a.Operation, a.Server, a.Inventory, a.Environment, a.Domain, a.Revision, a.Fingerprint, a.Inputs, a.Accepted, a.State, a.Outcome)
	return err
}

const actionJobs = `SELECT actor,id,operation,domain,revision,fingerprint,state,result,binding FROM requests WHERE ((actor<>'local-root' AND operation<>'backup') OR json_extract(binding,'$.Action')<>'')`

var errAction = errors.New("inconsistent or unverified dashboard action history")

func legacyVerb(op string) bool     { return op == "rollback" || op == "register" }
func runnableAction(op string) bool { return legacyVerb(op) || management.DeploymentAction(op) }

var verbPattern = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,47}$`)

func (v actionStamp) valid(op string) bool {
	if len(v.KeyHash) != 32 || len(v.Inputs) != 32 || len(v.Signature) != 32 || v.Generation < 1 {
		return false
	}
	if legacyVerb(op) {
		return v.Version == 0 && v.Scope == ""
	}
	return op != "backup" && verbPattern.MatchString(op) && v.Version == 2 && v.Scope == "environment"
}

func verifiedRow(rows *sql.Rows, s *store) (actionRow, error) {
	var a actionRow
	var binding string
	if err := rows.Scan(&a.Actor, &a.Job, &a.Operation, &a.Domain, &a.Revision, &a.Fingerprint, &a.State, &a.Outcome, &binding); err != nil {
		return a, err
	}
	var b Binding
	var stamp actionStamp
	if json.Unmarshal([]byte(binding), &b) != nil || Decode([]byte(b.Action), &stamp) != nil {
		return a, errAction
	}
	a.Server, a.Inventory = b.Server, b.Inventory
	a.KeyHash, a.Inputs, a.Generation, a.Accepted = stamp.KeyHash, stamp.Inputs, stamp.Generation, stamp.Accepted
	if a.Operation != "register" {
		a.Environment = &b.Environment
	} else if a.Operation == "register" && a.State == Success {
		a.Environment = &a.Outcome
	}
	domain, e := site.Domain(a.Domain)
	if !b.validScope(a.Operation, a.Domain, a.Revision) || !b.validSource(a, s, binding) || !b.validPair(a, s) || len(s.key) != 32 || !stamp.valid(a.Operation) || e != nil || domain != a.Domain || b.StageID != "" || a.Operation == "register" && b.Environment != "" || !backup.ValidID(a.Actor) || !backup.ValidID(a.Job) || !backup.ValidID(a.Server) || !backup.ValidID(a.Inventory) || a.Environment != nil && !backup.ValidID(*a.Environment) || !hmac.Equal(stamp.Signature, a.signature(s)) {
		return a, errAction
	}
	return a, nil
}

func rebind(tx *sql.Tx, key []byte) error {
	rows, err := tx.Query(actionJobs)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		a, e := verifiedRow(rows, &store{key: key})
		if e != nil {
			return e
		}
		switch a.State {
		case Success, Cancelled, Review, Switched, Failed:
		default:
			return errAction
		}
		if e = a.insert(context.Background(), tx); e != nil {
			return e
		}
	}
	return rows.Err()
}

func actionPairs(ctx context.Context, q inspect.Reader) error {
	return checkPairs(ctx, q, false)
}
func checkPairs(ctx context.Context, q inspect.Reader, returning bool) error {
	var mismatch bool
	err := q.QueryRowContext(ctx, `SELECT EXISTS(
 SELECT 1 FROM requests WHERE
  (state='background' AND (operation NOT IN (`+backgroundOps+`) OR actor='local-root' OR started='' OR finished<>'' OR payload IS NULL
    OR CASE WHEN operation IN (`+captureOps+`) THEN step NOT IN ('capture','await-transfer','transfer') WHEN operation IN (`+copyOps+`) THEN step<>'capture' WHEN operation IN (`+updateOps+`) THEN step<>'update' ELSE step<>'io' END))
  OR (operation IN (`+backgroundOps+`) AND (actor='local-root' OR state IN `+indexedStates+`))
  OR (operation IN (`+serverVerbs+`) AND actor='local-root')
  OR (operation='stage-copy-uploads' AND (actor='local-root' OR json_type(binding,'$.Source') IS NOT 'object'))
  OR (operation<>'stage-copy-uploads' AND json_type(binding,'$.Source') IS NOT NULL)
 UNION ALL SELECT 1 FROM api_actions a LEFT JOIN requests r ON a.job=r.id WHERE
 r.id IS NULL OR r.actor<>a.actor OR r.operation<>a.operation OR r.state<>a.state OR r.result<>a.outcome OR
 r.revision<>a.revision OR r.domain<>a.domain OR r.fingerprint<>a.fingerprint OR
 json_extract(r.binding,'$.Server') IS NOT a.server OR json_extract(r.binding,'$.Inventory') IS NOT a.inventory OR
 (a.operation<>'register' AND json_extract(r.binding,'$.Environment') IS NOT a.environment) OR
 (a.operation='register' AND a.state='succeeded' AND a.environment<>r.result)
 UNION ALL SELECT 1 FROM requests r WHERE actor<>'local-root' AND operation<>'backup' AND (?=0 OR operation IN ('register','rollback')) AND NOT EXISTS(SELECT 1 FROM api_actions WHERE job=r.id))`, returning).Scan(&mismatch)
	if err != nil {
		return err
	}
	if mismatch {
		return errAction
	}
	// These binary fields are stored as base64 in the retained request.
	// Check them as bytes too, even when inspection has no access to the key.
	rows, err := q.QueryContext(ctx, `SELECT json_extract(r.binding,'$.Action'),a.generation,a.accepted,a.key_hash,a.inputs,a.operation,a.state,r.finished,r.payload IS NOT NULL
 FROM api_actions a JOIN requests r ON r.id=a.job`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var stamp actionStamp
		var encoded, op, state, finished string
		var payload bool
		var generation, accepted int64
		var key, inputs []byte
		if err = rows.Scan(&encoded, &generation, &accepted, &key, &inputs, &op, &state, &finished, &payload); err != nil {
			return err
		}
		if claimPhase(op) != "" && !terminal(state) {
			if (state != "queued" && state != "incompatible" && state != background) || finished != "" || !payload {
				return errAction
			}
		} else if !runnableAction(op) && (!terminal(state) || finished == "" || payload) {
			return errAction
		}
		if Decode([]byte(encoded), &stamp) != nil || !stamp.valid(op) || stamp.Generation != generation || stamp.Accepted != accepted || !hmac.Equal(stamp.KeyHash, key) || !hmac.Equal(stamp.Inputs, inputs) {
			return errAction
		}
	}
	return rows.Err()
}

func terminal(state string) bool {
	switch state {
	case Success, Failed, Cancelled, Review, Switched:
		return true
	}
	return false
}

// Queue 5 can retain a newer operation only in requests. Reconstruct its
// attribution exclusively from authenticated metadata. Never decode a payload.
func upgradeFive(tx *sql.Tx, key []byte) error {
	ctx := context.Background()
	q := inspect.Queries(tx)
	if err := checkedLayout(ctx, q, fiveHash); err != nil {
		return err
	}
	var ready bool
	if err := tx.QueryRow("SELECT paused=1 AND NOT EXISTS(SELECT 1 FROM operator WHERE enabled) AND " + settledHistory + " FROM control WHERE singleton=1").Scan(&ready); err != nil || !ready {
		return errors.New("disable management, drain and pause queue 5, clear blocks and acknowledge reviews before upgrading")
	}
	// Verify retained pairs before replacing their table. Missing v1 rows
	// are corruption even when the associated request has a valid signature.
	if err := checkPairs(ctx, q, true); err != nil {
		return err
	}
	if _, err := tx.Exec(`DROP TRIGGER action_accepted; DROP TRIGGER action_progress; DROP TRIGGER action_withdraw;
 DROP TABLE api_actions; DELETE FROM sessions;` + actionSchema); err != nil {
		return err
	}
	if err := rebind(tx, key); err != nil {
		return err
	}
	if err := actionPairs(ctx, q); err != nil {
		return err
	}
	if err := checkedLayout(ctx, q, currentHash); err != nil {
		return err
	}
	_, err := tx.Exec("PRAGMA user_version=6")
	return err
}
